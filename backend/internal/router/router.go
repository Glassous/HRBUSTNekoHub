package router

import (
	"context"
	"hrbust-nekohub/internal/audit"
	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/geoip"
	"hrbust-nekohub/internal/handler"
	"hrbust-nekohub/internal/mcp"
	"hrbust-nekohub/internal/metrics"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/moderation"
	"hrbust-nekohub/internal/notification"
	"hrbust-nekohub/internal/pkg/mailer"
	"hrbust-nekohub/internal/pkg/s3util"
	"hrbust-nekohub/internal/ratelimit"
	"hrbust-nekohub/internal/verification"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func New(db *gorm.DB, cfg *config.Config, m *mailer.Mailer, pool *s3util.Pool, logger *slog.Logger) *gin.Engine {
	if cfg.AppEnv == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	// Gin trusts every proxy by default; restrict it so c.ClientIP() cannot be
	// spoofed by clients while still honouring 1Panel/nginx. The default list
	// covers loopback plus Docker bridge ranges, because the published port
	// makes the nginx hop arrive from the bridge gateway (e.g. 172.20.0.1).
	if err := r.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		if logger != nil {
			logger.Error("invalid TRUSTED_PROXIES; falling back to no trusted proxies", "error", err)
		}
		_ = r.SetTrustedProxies(nil)
	}

	collector := metrics.New()
	recorder := audit.New(db, logger)
	startedAt := time.Now()

	limiters := newRateLimiters(cfg)
	r.Use(
		middleware.RequestID(),
		middleware.RealIP(logger, cfg.TrustedProxies),
		middleware.Recovery(logger),
		middleware.AccessLog(logger),
		middleware.Metrics(collector),
		middleware.SecurityHeaders(cfg.SecurityHeadersEnabled, cfg.HSTSEnabled),
		middleware.BodyLimit(cfg.MaxJSONBodyBytes),
		middleware.CORS(cfg.CORSAllowOrigins),
	)

	var mailSender verification.MailSender
	if m != nil {
		mailSender = m
	}
	verifySvc := verification.NewService(db, cfg.StudentIDHashSalt, mailSender)
	verifySvc.ConfigureSSO(cfg.BetterHRBUSTPublicKey, cfg.BetterHRBUSTExpectedAud)
	modSvc := moderation.NewService(db, moderation.Config{
		Enabled:         cfg.ModerationAPIEnabled,
		BaseURL:         cfg.ModerationAPIBaseURL,
		APIKey:          cfg.ModerationAPIKey,
		Model:           cfg.ModerationAPIModel,
		DisableThinking: cfg.ModerationThinkDisabled,
	})
	if modSvc.IsEnabled() {
		logger.Info("AI moderation enabled",
			"model", cfg.ModerationAPIModel,
			"base_url", cfg.ModerationAPIBaseURL,
			"disable_thinking", cfg.ModerationThinkDisabled)
	} else {
		logger.Info("AI moderation disabled",
			"enabled", cfg.ModerationAPIEnabled,
			"base_url_set", cfg.ModerationAPIBaseURL != "",
			"api_key_set", cfg.ModerationAPIKey != "")
	}

	notifSvc := notification.NewService(db, logger)

	var ipGeo *geoip.Resolver
	if cfg.IPGeoEnabled {
		ipGeo = geoip.New(cfg.IPGeoAPIURL, cfg.IPGeoTimeout, cfg.IPGeoCacheTTL)
	}
	if ipGeo != nil {
		if logger != nil {
			logger.Info("IP geolocation enabled", "api_url", cfg.IPGeoAPIURL)
		}
	} else if logger != nil {
		logger.Info("IP geolocation disabled")
	}

	authH := handler.NewAuthHandler(db, cfg, m, pool).
		WithVerification(verifySvc).
		WithRateLimit(limiters.loginGuard).
		WithAudit(recorder).
		WithModeration(modSvc)
	agentKeyH := handler.NewAgentUploadKeyHandler(db)
	verifyH := handler.NewVerificationHandler(verifySvc).WithAudit(recorder)
	catalogH := handler.NewCatalogHandler(db)
	matH := handler.NewMaterialHandler(db, cfg, pool).WithModeration(modSvc).WithAudit(recorder).WithNotification(notifSvc)
	colH := handler.NewCollectionHandler(db, matH)
	userSpaceH := handler.NewUserSpaceHandler(db, matH).WithNotification(notifSvc)
	cmtH := handler.NewCommentHandler(db).WithModeration(modSvc, cfg.CommentAutoHideThreshold).WithAudit(recorder).WithNotification(notifSvc)
	dynH := handler.NewDynamicHandler(db).WithModeration(modSvc).WithAudit(recorder).WithNotification(notifSvc)
	appealH := handler.NewAppealHandler(db)
	notifH := handler.NewNotificationHandler(db, notifSvc)
	adminH := handler.NewAdminHandler(db, pool, verifySvc).WithMetrics(collector).WithNotification(notifSvc).WithIPGeo(ipGeo)

	api := r.Group("/api")
	{
		api.GET("/health", func(c *gin.Context) {
			dbStatus := "ok"
			if db != nil {
				ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
				defer cancel()
				if err := db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
					dbStatus = "down"
				}
			}
			c.JSON(http.StatusOK, gin.H{
				"status":         "ok",
				"service":        "hrbust-nekohub",
				"mcp_enabled":    cfg.MCPEnabled,
				"version":        cfg.AppVersion,
				"commit":         cfg.AppCommit,
				"db":             dbStatus,
				"uptime_seconds": int64(time.Since(startedAt).Seconds()),
			})
		})

		// Readiness fails when the database is unreachable. The container
		// healthcheck and future deploy gates should use this endpoint.
		api.GET("/ready", func(c *gin.Context) {
			if db == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "db": "uninitialized"})
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			if err := db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "degraded", "db": "down"})
				return
			}
			c.JSON(http.StatusOK, gin.H{"status": "ready", "db": "ok"})
		})

		api.GET("/version", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"version": cfg.AppVersion,
				"commit":  cfg.AppCommit,
			})
		})

		// Public catalog (guests can browse directory & comments, no download links exposed)
		api.GET("/majors", catalogH.ListMajors)
		api.GET("/courses", catalogH.ListCourses)
		api.GET("/major-collections", colH.ListPublicMajorCollections)

		publicWithUser := api.Group("")
		publicWithUser.Use(middleware.OptionalAuth(db, cfg.JWTSecret, cfg.JWTTTL, cfg.AdminJWTTTL))
		{
			publicWithUser.GET("/materials", matH.List)
			publicWithUser.GET("/materials/:id", matH.Get)
			publicWithUser.GET("/collections/:id", colH.GetPublic)
			publicWithUser.POST("/materials/:id/share", matH.Share)
			publicWithUser.GET("/materials/:id/comments", cmtH.ListByMaterial)
			publicWithUser.GET("/comments/:id/replies", cmtH.ListReplies)
			publicWithUser.POST("/comments/:id/share", cmtH.Share)
			publicWithUser.GET("/users/:id/space", userSpaceH.GetSpace)
			publicWithUser.GET("/users/:id/materials", userSpaceH.ListMaterials)
			publicWithUser.GET("/users/:id/collections", userSpaceH.ListCollections)
			publicWithUser.GET("/users/:id/likes", userSpaceH.ListLikes)
			publicWithUser.GET("/users/:id/favorites", userSpaceH.ListFavorites)
			publicWithUser.GET("/users/:id/following", userSpaceH.ListFollowing)
			publicWithUser.GET("/users/:id/followers", userSpaceH.ListFollowers)
			publicWithUser.GET("/users/:id/dynamics", userSpaceH.ListDynamics)
			publicWithUser.GET("/dynamics", dynH.List)
			publicWithUser.GET("/dynamics/:id", dynH.Get)
			publicWithUser.GET("/dynamics/:id/comments", dynH.ListComments)
			publicWithUser.GET("/dynamic-comments/:id/replies", dynH.ListCommentReplies)
			publicWithUser.POST("/dynamics/:id/share", dynH.Share)
			publicWithUser.POST("/dynamic-comments/:id/share", dynH.ShareComment)
			publicWithUser.GET("/announcements", notifH.ListAnnouncements)
			publicWithUser.GET("/announcements/:id", notifH.GetAnnouncement)
		}

		// Auth
		api.POST("/auth/send-code", middleware.IPRateLimit(limiters.sendCodeIP, "发送验证码过于频繁，请稍后再试"), authH.SendCode)
		api.POST("/auth/register", middleware.IPRateLimit(limiters.registerIP, "注册请求过于频繁，请稍后再试"), authH.Register)
		api.POST("/auth/login", middleware.IPRateLimit(limiters.loginIP, "登录尝试过于频繁，请稍后再试"), authH.Login)
		api.POST("/auth/login/send-code", middleware.IPRateLimit(limiters.sendCodeIP, "发送验证码过于频繁，请稍后再试"), authH.SendLoginCode)
		api.POST("/auth/login/code", middleware.IPRateLimit(limiters.loginIP, "登录尝试过于频繁，请稍后再试"), authH.LoginWithCode)
		api.POST("/auth/password/send-reset-code", middleware.IPRateLimit(limiters.sendCodeIP, "发送验证码过于频繁，请稍后再试"), authH.SendResetPasswordCode)
		api.POST("/auth/password/reset", middleware.IPRateLimit(limiters.registerIP, "重置密码请求过于频繁，请稍后再试"), authH.ResetPassword)
		api.POST("/auth/betterhrbust/detect", middleware.IPRateLimit(limiters.miscIP, "请求过于频繁，请稍后再试"), authH.DetectBetterHRBUSTAccount)
		api.POST("/auth/betterhrbust/quick-login", middleware.IPRateLimit(limiters.miscIP, "请求过于频繁，请稍后再试"), authH.QuickLoginBetterHRBUST)
		api.GET("/users/:id/avatar", authH.GetUserAvatar)

		// Authenticated (banned users retain download & report permissions)
		authed := api.Group("")
		authed.Use(middleware.AuthRequired(db, cfg.JWTSecret, cfg.JWTTTL, cfg.AdminJWTTTL))
		{
			authed.GET("/auth/me", authH.Me)
			authed.POST("/auth/privacy/agree", authH.AgreePrivacy)
			authed.GET("/auth/agent-upload-key", agentKeyH.Status)
			authed.DELETE("/auth/agent-upload-key", agentKeyH.Revoke)
			authed.GET("/auth/agent-key", agentKeyH.Status)
			authed.POST("/auth/agent-key", agentKeyH.Issue)
			authed.DELETE("/auth/agent-key", agentKeyH.Revoke)
			authed.PATCH("/auth/profile", authH.UpdateProfile)
			authed.PATCH("/auth/space-privacy", authH.UpdateSpacePrivacy)
			authed.POST("/auth/password/change", authH.ChangePassword)
			authed.POST("/auth/avatar/presign", authH.PresignAvatarUpload)
			authed.POST("/auth/avatar/confirm", authH.ConfirmAvatarUpload)
			authed.DELETE("/auth/avatar", authH.DeleteAvatar)
			authed.GET("/auth/verification/methods", verifyH.ListMethods)
			authed.POST("/auth/verification/edu/send-code", verifyH.SendEduCode)
			authed.POST("/auth/verification/verify", verifyH.Verify)
			authed.GET("/my/stats", authH.MyStats)
			authed.GET("/my/materials", matH.ListMine)
			authed.GET("/my/likes", matH.ListLikes)
			authed.GET("/my/favorites", matH.ListFavorites)
			authed.GET("/my/favorite-comments", cmtH.ListMyFavorites)
			authed.GET("/my/liked-comments", cmtH.ListMyLikes)
			authed.GET("/my/reports", appealH.ListMyReports)
			authed.POST("/my/reports/:id/appeal", appealH.SubmitAppeal)
			authed.GET("/notifications/summary", notifH.Summary)
			authed.GET("/notifications", notifH.ListNotifications)
			authed.POST("/notifications/:id/read", notifH.MarkNotificationRead)
			authed.POST("/notifications/read-all", notifH.MarkAllNotificationsRead)
			authed.DELETE("/notifications/:id", notifH.DeleteNotification)
			authed.POST("/announcements/:id/read", notifH.MarkAnnouncementRead)
			authed.POST("/announcements/read-all", notifH.MarkAllAnnouncementsRead)
			authed.GET("/my/collections", colH.ListMine)
			authed.POST("/my/collections", colH.Create)
			authed.PATCH("/my/collections/:id", colH.Update)
			authed.PATCH("/my/collections/:id/parent", colH.MovePersonal)
			authed.DELETE("/my/collections/:id", colH.Delete)
			authed.POST("/my/collections/:id/items", colH.AddItems)
			authed.POST("/my/collections/:id/items/remove", colH.RemoveItems)
			authed.PATCH("/materials/:id", matH.Update)
			authed.DELETE("/materials/:id", matH.DeleteMine)
			authed.PATCH("/materials/:id/outdated", matH.SetOutdated)
			authed.GET("/materials/:id/outdated-feedbacks", matH.ListOutdatedFeedbacks)
			authed.POST("/materials/:id/outdated-feedbacks/dismiss", matH.DismissOutdatedFeedbacks)
			authed.POST("/materials/:id/outdated-feedback", middleware.NotBanned(), matH.SubmitOutdatedFeedback)
			authed.POST("/materials/:id/download", matH.Download)
			authed.POST("/materials/:id/preview", matH.Preview)
			authed.POST("/materials/:id/like", matH.ToggleLike)
			authed.POST("/materials/:id/favorite", matH.ToggleFavorite)
			authed.POST("/materials/:id/report", matH.Report)
			authed.GET("/my/dynamics", dynH.ListMine)
			authed.DELETE("/dynamics/:id", dynH.Delete)
			authed.POST("/dynamics/:id/like", dynH.ToggleLike)
			authed.POST("/dynamics/:id/report", dynH.Report)
			authed.POST("/dynamic-comments/:id/like", dynH.ToggleCommentLike)
			authed.POST("/dynamic-comments/:id/report", dynH.ReportComment)
			authed.DELETE("/dynamic-comments/:id", dynH.DeleteComment)
			authed.POST("/users/:id/follow", userSpaceH.ToggleFollow)
			authed.POST("/comments/:id/like", cmtH.ToggleLike)
			authed.POST("/comments/:id/favorite", cmtH.ToggleFavorite)
			authed.POST("/comments/:id/report", cmtH.Report)
			authed.DELETE("/comments/:id", cmtH.Delete)

			// Verified & Not Banned required for posting comments/replies & dynamics
			commenters := authed.Group("")
			commenters.Use(
				middleware.VerifiedAndNotBannedComment(),
				middleware.UserRateLimit(limiters.contentPost, "发表过于频繁，请稍后再试"),
			)
			{
				commenters.POST("/materials/:id/comments", cmtH.Create)
				commenters.POST("/dynamics", dynH.Create)
				commenters.POST("/dynamics/:id/comments", dynH.CreateComment)
			}

			// Verified & Not Banned required for uploading or adding missing majors/courses
			uploaders := authed.Group("")
			uploaders.Use(middleware.VerifiedAndNotBanned())
			{
				uploaders.POST("/majors", catalogH.CreateMajor)
				uploaders.POST("/courses", catalogH.CreateCourse)
				uploaders.POST("/major-collections", colH.CreatePublicMajorCollection)
				uploaders.POST("/courses/link-majors", catalogH.LinkCourseMajors)
				uploaders.DELETE("/courses/:id/majors/:majorId", catalogH.UnlinkCourseMajor)
				uploaders.POST("/materials/check-duplicate", matH.CheckDuplicate)
				uploaders.POST("/materials/presign-upload", middleware.UserRateLimit(limiters.uploadPresign, "上传请求过于频繁，请稍后再试"), matH.PresignUpload)
				uploaders.POST("/materials/:id/confirm", matH.ConfirmUpload)
				uploaders.POST("/auth/agent-upload-key", agentKeyH.Issue)
			}

			// Admin panel
			admin := authed.Group("/admin")
			admin.Use(
				middleware.AdminRequired(),
				middleware.UserRateLimit(limiters.adminWrite, "管理操作过于频繁，请稍后再试"),
				middleware.AdminAudit(recorder),
			)
			{
				admin.GET("/dashboard", adminH.Dashboard)
				admin.PATCH("/account/profile", adminH.UpdateMyProfile)
				admin.GET("/audit-logs", adminH.ListAuditLogs)
				admin.GET("/audit-logs/stats", adminH.AuditStats)
				admin.GET("/materials", adminH.ListMaterials)
				admin.PATCH("/materials/:id/feature", adminH.SetMaterialFeatured)
				admin.POST("/materials/batch-feature", adminH.BatchSetMaterialsFeatured)
				admin.PATCH("/materials/:id/outdated", adminH.SetMaterialOutdated)
				admin.POST("/materials/batch-outdated", adminH.BatchSetMaterialsOutdated)
				admin.DELETE("/materials/:id", adminH.DeleteMaterial)
				admin.POST("/materials/batch-delete", adminH.BatchDeleteMaterials)
				admin.GET("/reports", adminH.ListReports)
				admin.POST("/reports/:id/resolve", adminH.ResolveReport)
				admin.POST("/reports/:id/appeal", adminH.ResolveAppeal)
				admin.POST("/reports/batch-resolve", adminH.BatchResolveReports)
				admin.GET("/comments/moderation", adminH.ListHiddenComments)
				admin.POST("/comments/:id/approve", adminH.ApproveHiddenComment)
				admin.GET("/moderation/hidden", adminH.ListHiddenContents)
				admin.POST("/moderation/hide", adminH.HideContent)
				admin.POST("/moderation/restore", adminH.RestoreContent)
				admin.POST("/moderation/batch-restore", adminH.BatchRestoreContents)
				admin.POST("/moderation/delete", adminH.DeleteHiddenContent)
				admin.GET("/moderation/logs", adminH.ListModerationLogs)
				admin.GET("/ai-usage", adminH.GetAIUsage)
				admin.PUT("/ai-usage/pricing", adminH.UpdateAIPricing)
				admin.GET("/users", adminH.ListUsers)
				admin.PATCH("/users/:id/verify", adminH.SetUserVerified)
				admin.PATCH("/users/:id/featured-author", adminH.SetUserFeaturedAuthor)
				admin.PATCH("/users/:id/contributor", adminH.SetUserContributor)
				admin.PATCH("/users/:id/ban", adminH.SetUserBanned)
				admin.GET("/buckets", adminH.ListBuckets)
				admin.POST("/buckets", adminH.CreateBucket)
				admin.POST("/buckets/check", adminH.CheckAllBuckets)
				admin.PATCH("/buckets/:id", adminH.UpdateBucket)
				admin.DELETE("/buckets/:id", adminH.DeleteBucket)
				admin.POST("/buckets/:id/recalculate", adminH.RecalculateBucket)
				admin.POST("/buckets/:id/check", adminH.CheckBucket)
				admin.GET("/courses", adminH.ListCourses)
				admin.PUT("/courses/:id/sharing", adminH.UpdateCourseSharing)
				admin.DELETE("/courses/:id", adminH.DeleteCourse)
				admin.POST("/courses/import", adminH.ImportCourses)
				admin.GET("/announcements", notifH.AdminListAnnouncements)
				admin.POST("/announcements", notifH.AdminCreateAnnouncement)
				admin.PATCH("/announcements/:id", notifH.AdminUpdateAnnouncement)
				admin.DELETE("/announcements/:id", notifH.AdminDeleteAnnouncement)
				admin.POST("/notifications/send", notifH.AdminSendNotification)
				admin.GET("/notifications/sent", notifH.AdminListSentNotifications)
			}
		}

		registerAgentRoutes(api, db, cfg, agentKeyH, matH, colH, limiters)

		mcpDispatcher := newMCPDispatcher(db, cfg, agentKeyH, catalogH, matH, colH, cmtH, dynH, limiters)
		mcpServer := mcp.NewServer(db, cfg, mcpDispatcher)
		api.POST("/mcp", mcpServer.HandlePost)
		api.GET("/mcp", mcpServer.HandleGet)
		api.DELETE("/mcp", mcpServer.HandleDelete)
	}

	return r
}

func registerAgentRoutes(
	api *gin.RouterGroup,
	db *gorm.DB,
	cfg *config.Config,
	agentKeyH *handler.AgentUploadKeyHandler,
	matH *handler.MaterialHandler,
	colH *handler.CollectionHandler,
	limiters *rateLimiters,
) {
	agentBasic := api.Group("/agent")
	agentBasic.Use(middleware.AgentUploadAuth(db))
	{
		agentBasic.GET("/me", agentKeyH.Me)
		agentBasic.POST("/materials/:id/download", matH.Download)
		agentBasic.POST("/materials/:id/preview", matH.Preview)
	}

	agent := api.Group("/agent/uploads")
	agent.Use(middleware.AgentUploadAuth(db), middleware.VerifiedAndNotBanned())
	{
		agent.GET("/limits", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"max_file_size_bytes": cfg.MaxUploadSizeBytes})
		})
		agent.GET("/personal-collections", colH.ListMine)
		agent.POST("/personal-collections", colH.Create)
		agent.POST("/personal-collections/:id/items", colH.AddPersonalItems)
		agent.PATCH("/personal-collections/:id/parent", colH.MovePersonal)
		agent.DELETE("/personal-collections/:id", colH.DeleteEmptyPersonal)
		agent.GET("/mine", matH.ListMine)
		agent.GET("/collections", colH.ListPublicMajorCollections)
		agent.POST("/collections", colH.CreatePublicMajorCollection)
		agent.POST("/check-duplicate", matH.CheckDuplicate)
		agent.POST("/presign", middleware.UserRateLimit(limiters.uploadPresign, "上传请求过于频繁，请稍后再试"), matH.PresignAgentUpload)
		agent.POST("/:id/confirm", matH.ConfirmAgentUpload)
		agent.PATCH("/:id", matH.UpdateAgentUpload)
		agent.DELETE("/:id", matH.DeleteAgentUpload)
	}
}

func newMCPDispatcher(
	db *gorm.DB,
	cfg *config.Config,
	agentKeyH *handler.AgentUploadKeyHandler,
	catalogH *handler.CatalogHandler,
	matH *handler.MaterialHandler,
	colH *handler.CollectionHandler,
	cmtH *handler.CommentHandler,
	dynH *handler.DynamicHandler,
	limiters *rateLimiters,
) *gin.Engine {
	d := gin.New()
	// Same proxy trust as the main engine: replayed MCP requests must resolve
	// the client IP identically instead of trusting any X-Forwarded-For.
	_ = d.SetTrustedProxies(cfg.TrustedProxies)
	d.Use(gin.Recovery())
	api := d.Group("/api")
	api.GET("/majors", catalogH.ListMajors)
	api.GET("/courses", catalogH.ListCourses)
	api.GET("/major-collections", colH.ListPublicMajorCollections)

	publicWithUser := api.Group("")
	publicWithUser.Use(middleware.OptionalAuth(db, cfg.JWTSecret, cfg.JWTTTL, cfg.AdminJWTTTL))
	{
		publicWithUser.GET("/materials", matH.List)
		publicWithUser.GET("/materials/:id", matH.Get)
		publicWithUser.GET("/materials/:id/comments", cmtH.ListByMaterial)
		publicWithUser.GET("/collections/:id", colH.GetPublic)
		publicWithUser.GET("/dynamics", dynH.List)
	}

	registerAgentRoutes(api, db, cfg, agentKeyH, matH, colH, limiters)
	return d
}

type rateLimiters struct {
	sendCodeIP   *ratelimit.Limiter
	registerIP   *ratelimit.Limiter
	loginIP      *ratelimit.Limiter
	miscIP       *ratelimit.Limiter
	contentPost  *ratelimit.Limiter
	uploadPresign *ratelimit.Limiter
	adminWrite   *ratelimit.Limiter
	loginGuard   *ratelimit.FailureGuard
}

func newRateLimiters(cfg *config.Config) *rateLimiters {
	if cfg == nil || !cfg.RateLimitEnabled {
		return &rateLimiters{}
	}
	return &rateLimiters{
		sendCodeIP:    ratelimit.New(time.Hour, cfg.SendCodeIPLimitPerHour, nil),
		registerIP:    ratelimit.New(time.Hour, cfg.RegisterIPLimitPerHour, nil),
		loginIP:       ratelimit.New(time.Minute, cfg.LoginIPLimitPerMin, nil),
		miscIP:        ratelimit.New(time.Minute, cfg.LoginIPLimitPerMin, nil),
		contentPost:   ratelimit.New(10*time.Minute, cfg.ContentPostLimitPer10, nil),
		uploadPresign: ratelimit.New(time.Hour, cfg.UploadPresignPerHour, nil),
		adminWrite:    ratelimit.New(time.Minute, cfg.AdminRateLimitPerMin, nil),
		loginGuard:    ratelimit.NewFailureGuard(cfg.LoginEmailWindow, cfg.LoginEmailMaxFailures, nil),
	}
}

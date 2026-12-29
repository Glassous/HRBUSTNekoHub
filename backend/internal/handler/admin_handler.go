package handler

import (
	"context"
	"errors"
	"hrbust-nekohub/internal/geoip"
	"hrbust-nekohub/internal/metrics"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/moderation"
	"hrbust-nekohub/internal/notification"
	"hrbust-nekohub/internal/pkg/s3util"
	"hrbust-nekohub/internal/verification"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AdminHandler struct {
	db        *gorm.DB
	s3Pool    *s3util.Pool
	verifySvc *verification.Service
	metrics   *metrics.Collector
	notifSvc  *notification.Service
	ipGeo     *geoip.Resolver
}

func NewAdminHandler(db *gorm.DB, pool *s3util.Pool, verifySvc *verification.Service) *AdminHandler {
	return &AdminHandler{db: db, s3Pool: pool, verifySvc: verifySvc}
}

func (h *AdminHandler) WithMetrics(collector *metrics.Collector) *AdminHandler {
	h.metrics = collector
	return h
}

func (h *AdminHandler) WithNotification(svc *notification.Service) *AdminHandler {
	h.notifSvc = svc
	return h
}

// WithIPGeo enables read-time IP geolocation for audit log rows.
func (h *AdminHandler) WithIPGeo(resolver *geoip.Resolver) *AdminHandler {
	h.ipGeo = resolver
	return h
}

type listParams struct {
	Page     int
	PageSize int
	Sort     string
	Order    string
	HasSort  bool
}

// parseListParams reads page / page_size / sort / order. The sort key is matched
// against a whitelist, so it can never be used to inject SQL.
func parseListParams(c *gin.Context, allowedSorts map[string]string, defaultSort string) listParams {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}

	sortKey := strings.TrimSpace(c.Query("sort"))
	column, ok := allowedSorts[sortKey]
	if !ok {
		column = allowedSorts[defaultSort]
	}

	order := "DESC"
	if strings.EqualFold(strings.TrimSpace(c.Query("order")), "asc") {
		order = "ASC"
	}

	return listParams{Page: page, PageSize: pageSize, Sort: column, Order: order, HasSort: ok}
}

func parseDashboardDays(raw string) int {
	days, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || days < 1 {
		return 7
	}
	if days > 90 {
		return 90
	}
	return days
}

func (h *AdminHandler) Dashboard(c *gin.Context) {
	ctx := c.Request.Context()
	days := parseDashboardDays(c.Query("days"))

	// 1. Storage capacity across buckets
	var buckets []model.StorageBucket
	if err := h.db.WithContext(ctx).Order("created_at ASC").Find(&buckets).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取存储池统计失败"})
		return
	}
	var bucketCountRows []struct {
		BucketID string
		Count    int64
	}
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Select("bucket_id, COUNT(*) AS count").
		Where("status IN ?", []string{model.MaterialStatusActive, model.MaterialStatusHidden}).
		Group("bucket_id").
		Scan(&bucketCountRows).Error
	bucketMatCount := make(map[string]int64, len(bucketCountRows))
	for _, r := range bucketCountRows {
		bucketMatCount[r.BucketID] = r.Count
	}

	var totalQuota, totalUsed int64
	enabledBuckets := 0
	bucketStats := make([]gin.H, 0, len(buckets))
	for _, b := range buckets {
		totalQuota += b.QuotaBytes
		totalUsed += b.UsedBytes
		if b.Enabled {
			enabledBuckets++
		}
		avail := b.QuotaBytes - b.UsedBytes
		if avail < 0 {
			avail = 0
		}
		pct := 0.0
		if b.QuotaBytes > 0 {
			pct = math.Round((float64(b.UsedBytes)/float64(b.QuotaBytes))*1000) / 10
		}
		bucketStats = append(bucketStats, gin.H{
			"id":              b.ID,
			"name":            b.Name,
			"enabled":         b.Enabled,
			"used_bytes":      b.UsedBytes,
			"quota_bytes":     b.QuotaBytes,
			"available_bytes": avail,
			"usage_percent":   pct,
			"material_count":  bucketMatCount[b.ID],
		})
	}
	totalAvail := totalQuota - totalUsed
	if totalAvail < 0 {
		totalAvail = 0
	}
	totalStoragePct := 0.0
	if totalQuota > 0 {
		totalStoragePct = math.Round((float64(totalUsed)/float64(totalQuota))*1000) / 10
	}

	// 2. Core counts and engagement aggregates
	var matStatusRows []struct {
		Status string
		Count  int64
	}
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Select("status, COUNT(*) AS count").
		Group("status").
		Scan(&matStatusRows).Error
	var activeMaterials, pendingMaterials, hiddenMaterials, deletedMaterials int64
	for _, r := range matStatusRows {
		switch r.Status {
		case model.MaterialStatusActive:
			activeMaterials = r.Count
		case model.MaterialStatusPending:
			pendingMaterials = r.Count
		case model.MaterialStatusHidden:
			hiddenMaterials = r.Count
		case model.MaterialStatusDeleted:
			deletedMaterials = r.Count
		}
	}

	var outdatedMaterials, outdatedFeedbackMaterials int64
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = ? AND is_outdated = ?", model.MaterialStatusActive, true).
		Count(&outdatedMaterials).Error
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = ? AND outdated_feedback_count > 0", model.MaterialStatusActive).
		Count(&outdatedFeedbackMaterials).Error

	var featuredMaterials int64
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = ? AND is_featured = ?", model.MaterialStatusActive, true).
		Count(&featuredMaterials).Error

	var matAgg struct {
		Downloads int64
		Likes     int64
		Favorites int64
		Shares    int64
	}
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = ?", model.MaterialStatusActive).
		Select("COALESCE(SUM(download_count), 0) AS downloads, COALESCE(SUM(like_count), 0) AS likes, COALESCE(SUM(favorite_count), 0) AS favorites, COALESCE(SUM(share_count), 0) AS shares").
		Scan(&matAgg).Error

	var totalUsers, verifiedUsers, featuredAuthors, bannedUsers, adminUsers int64
	_ = h.db.WithContext(ctx).Model(&model.User{}).Count(&totalUsers).Error
	_ = h.db.WithContext(ctx).Model(&model.User{}).Where("is_verified = ?", true).Count(&verifiedUsers).Error
	_ = h.db.WithContext(ctx).Model(&model.User{}).Where("is_featured_author = ? AND is_verified = ? AND is_banned = ? AND role != ?", true, true, false, model.RoleAdmin).Count(&featuredAuthors).Error
	_ = h.db.WithContext(ctx).Model(&model.User{}).Where("is_banned = ?", true).Count(&bannedUsers).Error
	_ = h.db.WithContext(ctx).Model(&model.User{}).Where("role = ?", model.RoleAdmin).Count(&adminUsers).Error

	var totalComments, hiddenComments, totalCollections, hiddenCollections int64
	_ = h.db.WithContext(ctx).Model(&model.Comment{}).Where("status = ?", model.CommentStatusActive).Count(&totalComments).Error
	_ = h.db.WithContext(ctx).Model(&model.Comment{}).Where("status = ?", model.CommentStatusHidden).Count(&hiddenComments).Error
	_ = h.db.WithContext(ctx).Model(&model.Collection{}).Where("status = ? OR status = ''", model.CollectionStatusActive).Count(&totalCollections).Error
	_ = h.db.WithContext(ctx).Model(&model.Collection{}).Where("status = ?", model.CollectionStatusHidden).Count(&hiddenCollections).Error

	var totalDynamics, hiddenDynamics, hiddenDynamicComments int64
	if h.db.Migrator().HasTable(&model.DynamicPost{}) {
		_ = h.db.WithContext(ctx).Model(&model.DynamicPost{}).Where("status = ?", model.DynamicStatusActive).Count(&totalDynamics).Error
		_ = h.db.WithContext(ctx).Model(&model.DynamicPost{}).Where("status = ?", model.DynamicStatusHidden).Count(&hiddenDynamics).Error
	}
	if h.db.Migrator().HasTable(&model.DynamicComment{}) {
		_ = h.db.WithContext(ctx).Model(&model.DynamicComment{}).Where("status = ?", model.DynamicStatusHidden).Count(&hiddenDynamicComments).Error
	}

	var pendingMaterialReports, pendingCommentReports, pendingDynamicReports, resolvedReports, pendingAppeals int64
	_ = h.db.WithContext(ctx).Model(&model.Report{}).
		Where("status = ? AND (target_type = ? OR target_type = '')", model.ReportStatusPending, model.ReportTargetMaterial).
		Count(&pendingMaterialReports).Error
	_ = h.db.WithContext(ctx).Model(&model.Report{}).
		Where("status = ? AND target_type = ?", model.ReportStatusPending, model.ReportTargetComment).
		Count(&pendingCommentReports).Error
	_ = h.db.WithContext(ctx).Model(&model.Report{}).
		Where("status = ? AND target_type = ?", model.ReportStatusPending, model.ReportTargetDynamic).
		Count(&pendingDynamicReports).Error
	_ = h.db.WithContext(ctx).Model(&model.Report{}).
		Where("status != ?", model.ReportStatusPending).
		Count(&resolvedReports).Error
	_ = h.db.WithContext(ctx).Model(&model.Report{}).
		Where("appeal_status = ?", model.AppealStatusPending).
		Count(&pendingAppeals).Error

	// Operational aggregates for the enhanced dashboard.
	now := time.Now()
	loc := now.Location()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	cutoff24h := now.Add(-24 * time.Hour)
	var uploads24h, activeUploaders7d, stalePendingMaterials int64
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status != ? AND created_at >= ?", model.MaterialStatusDeleted, cutoff24h).
		Count(&uploads24h).Error
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status != ? AND created_at >= ?", model.MaterialStatusDeleted, now.AddDate(0, 0, -7)).
		Distinct("uploader_id").
		Count(&activeUploaders7d).Error
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status = ? AND created_at < ?", model.MaterialStatusPending, cutoff24h).
		Count(&stalePendingMaterials).Error

	var newDynamics7d, authFailures24h int64
	if h.db.Migrator().HasTable(&model.DynamicPost{}) {
		_ = h.db.WithContext(ctx).Model(&model.DynamicPost{}).
			Where("status = ? AND created_at >= ?", model.DynamicStatusActive, now.AddDate(0, 0, -7)).
			Count(&newDynamics7d).Error
	}
	auditToday := []gin.H{}
	recentAudit := []model.AuditLog{}
	if h.db.Migrator().HasTable(&model.AuditLog{}) {
		type auditCategoryCount struct {
			Category string
			Count    int64
		}
		var rows []auditCategoryCount
		_ = h.db.WithContext(ctx).Model(&model.AuditLog{}).
			Select("category, COUNT(*) AS count").
			Where("created_at >= ?", todayStart).
			Group("category").
			Scan(&rows).Error
		for _, r := range rows {
			auditToday = append(auditToday, gin.H{"category": r.Category, "count": r.Count})
		}
		_ = h.db.WithContext(ctx).Model(&model.AuditLog{}).
			Where("category = ? AND result = ? AND created_at >= ?", "auth", "failure", cutoff24h).
			Count(&authFailures24h).Error
		_ = h.db.WithContext(ctx).Model(&model.AuditLog{}).
			Order("created_at DESC, id DESC").
			Limit(10).
			Find(&recentAudit).Error
	}

	// 3. Daily trend computed in Go for cross-dialect Postgres/SQLite parity.
	since := todayStart.AddDate(0, 0, -(days - 1))

	type dayBucket struct {
		Date      string `json:"date"`
		Label     string `json:"label"`
		Materials int64  `json:"materials"`
		Users     int64  `json:"users"`
		Comments  int64  `json:"comments"`
	}
	trend := make([]dayBucket, days)
	dayIndex := make(map[string]int, days)
	for i := 0; i < days; i++ {
		d := since.AddDate(0, 0, i)
		key := d.Format("2006-01-02")
		trend[i] = dayBucket{
			Date:  key,
			Label: d.Format("01-02"),
		}
		dayIndex[key] = i
	}

	var recentMatTimes, recentUserTimes, recentCommentTimes []time.Time
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Where("status != ? AND created_at >= ?", model.MaterialStatusDeleted, since).
		Pluck("created_at", &recentMatTimes).Error
	for _, ts := range recentMatTimes {
		if idx, ok := dayIndex[ts.In(loc).Format("2006-01-02")]; ok {
			trend[idx].Materials++
		}
	}
	_ = h.db.WithContext(ctx).Model(&model.User{}).
		Where("created_at >= ?", since).
		Pluck("created_at", &recentUserTimes).Error
	for _, ts := range recentUserTimes {
		if idx, ok := dayIndex[ts.In(loc).Format("2006-01-02")]; ok {
			trend[idx].Users++
		}
	}
	_ = h.db.WithContext(ctx).Model(&model.Comment{}).
		Where("status = ? AND created_at >= ?", model.CommentStatusActive, since).
		Pluck("created_at", &recentCommentTimes).Error
	for _, ts := range recentCommentTimes {
		if idx, ok := dayIndex[ts.In(loc).Format("2006-01-02")]; ok {
			trend[idx].Comments++
		}
	}
	var newReports7d int64
	_ = h.db.WithContext(ctx).Model(&model.Report{}).Where("created_at >= ?", since).Count(&newReports7d).Error

	// 4. File format distribution
	var extRaw []struct {
		FileExt    string
		Count      int64
		TotalBytes int64
	}
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Select("file_ext, COUNT(*) AS count, COALESCE(SUM(file_size), 0) AS total_bytes").
		Where("status = ?", model.MaterialStatusActive).
		Group("file_ext").
		Scan(&extRaw).Error
	type extAggItem struct {
		FileExt    string `json:"file_ext"`
		Count      int64  `json:"count"`
		TotalBytes int64  `json:"total_bytes"`
	}
	extMap := make(map[string]*extAggItem)
	for _, r := range extRaw {
		key := strings.ToUpper(strings.TrimSpace(r.FileExt))
		if key == "" {
			key = "OTHER"
		}
		if cur, ok := extMap[key]; ok {
			cur.Count += r.Count
			cur.TotalBytes += r.TotalBytes
		} else {
			extMap[key] = &extAggItem{FileExt: key, Count: r.Count, TotalBytes: r.TotalBytes}
		}
	}
	extBreakdown := make([]extAggItem, 0, len(extMap))
	for _, v := range extMap {
		extBreakdown = append(extBreakdown, *v)
	}
	sort.Slice(extBreakdown, func(i, j int) bool {
		if extBreakdown[i].Count != extBreakdown[j].Count {
			return extBreakdown[i].Count > extBreakdown[j].Count
		}
		return extBreakdown[i].TotalBytes > extBreakdown[j].TotalBytes
	})
	if len(extBreakdown) > 8 {
		extBreakdown = extBreakdown[:8]
	}

	// 5. Top majors by active material count
	var majorAggRaw []struct {
		MajorID       uint
		MaterialCount int64
		DownloadCount int64
	}
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Select("major_id, COUNT(*) AS material_count, COALESCE(SUM(download_count), 0) AS download_count").
		Where("status = ?", model.MaterialStatusActive).
		Group("major_id").
		Scan(&majorAggRaw).Error
	var allMajors []model.Major
	_ = h.db.WithContext(ctx).Find(&allMajors).Error
	majorMap := make(map[uint]model.Major, len(allMajors))
	for _, m := range allMajors {
		majorMap[m.ID] = m
	}
	type topMajorItem struct {
		MajorID       uint   `json:"major_id"`
		MajorName     string `json:"major_name"`
		College       string `json:"college"`
		MaterialCount int64  `json:"material_count"`
		DownloadCount int64  `json:"download_count"`
	}
	topMajors := make([]topMajorItem, 0, len(majorAggRaw))
	for _, r := range majorAggRaw {
		m := majorMap[r.MajorID]
		name := m.Name
		if name == "" {
			name = "未知专业"
		}
		topMajors = append(topMajors, topMajorItem{
			MajorID:       r.MajorID,
			MajorName:     name,
			College:       m.College,
			MaterialCount: r.MaterialCount,
			DownloadCount: r.DownloadCount,
		})
	}
	sort.Slice(topMajors, func(i, j int) bool {
		if topMajors[i].MaterialCount != topMajors[j].MaterialCount {
			return topMajors[i].MaterialCount > topMajors[j].MaterialCount
		}
		return topMajors[i].DownloadCount > topMajors[j].DownloadCount
	})
	if len(topMajors) > 6 {
		topMajors = topMajors[:6]
	}

	// 6. Top engagement materials
	var hotRows []model.Material
	_ = h.db.WithContext(ctx).Model(&model.Material{}).
		Preload("Major").
		Where("status = ?", model.MaterialStatusActive).
		Order("(like_count * 3 + favorite_count * 3 + download_count) DESC, created_at DESC").
		Limit(5).
		Find(&hotRows).Error
	topMaterials := make([]gin.H, 0, len(hotRows))
	for _, m := range hotRows {
		majorName := ""
		if m.Major != nil {
			majorName = m.Major.Name
		}
		topMaterials = append(topMaterials, gin.H{
			"id":             m.ID,
			"title":          m.Title,
			"course_name":    m.CourseName,
			"major_name":     majorName,
			"file_ext":       m.FileExt,
			"file_size":      m.FileSize,
			"download_count": m.DownloadCount,
			"like_count":     m.LikeCount,
			"favorite_count": m.FavoriteCount,
			"comment_count":  m.CommentCount,
			"is_featured":    m.IsFeatured,
		})
	}

	collectorSnapshot := metrics.Snapshot{}
	if h.metrics != nil {
		collectorSnapshot = h.metrics.Snapshot()
	}

	c.JSON(http.StatusOK, gin.H{
		"generated_at": time.Now(),
		"range_days":   days,
		"ops":          collectorSnapshot,
		"audit": gin.H{
			"today_by_category": auditToday,
			"recent":            recentAudit,
		},
		"storage": gin.H{
			"total_quota_bytes":     totalQuota,
			"total_used_bytes":      totalUsed,
			"total_available_bytes": totalAvail,
			"usage_percent":         totalStoragePct,
			"bucket_count":          len(buckets),
			"enabled_bucket_count":  enabledBuckets,
			"buckets":               bucketStats,
		},
		"summary": gin.H{
			"active_materials":           activeMaterials,
			"pending_materials":          pendingMaterials,
			"hidden_materials":           hiddenMaterials,
			"deleted_materials":          deletedMaterials,
			"featured_materials":         featuredMaterials,
			"outdated_materials":         outdatedMaterials,
			"outdated_feedback_materials": outdatedFeedbackMaterials,
			"total_downloads":            matAgg.Downloads,
			"total_likes":                matAgg.Likes,
			"total_favorites":            matAgg.Favorites,
			"total_shares":               matAgg.Shares,
			"total_users":                totalUsers,
			"verified_users":             verifiedUsers,
			"featured_authors":           featuredAuthors,
			"banned_users":               bannedUsers,
			"admin_users":                adminUsers,
			"total_comments":             totalComments,
			"hidden_comments":            hiddenComments,
			"total_collections":          totalCollections,
			"hidden_collections":         hiddenCollections,
			"total_dynamics":             totalDynamics,
			"hidden_dynamics":            hiddenDynamics,
			"hidden_dynamic_comments":    hiddenDynamicComments,
			"total_hidden_contents":      hiddenMaterials + hiddenComments + hiddenDynamics + hiddenDynamicComments + hiddenCollections,
			"pending_reports":            pendingMaterialReports + pendingCommentReports + pendingDynamicReports,
			"pending_material_reports":   pendingMaterialReports,
			"pending_comment_reports":    pendingCommentReports,
			"pending_dynamic_reports":    pendingDynamicReports,
			"resolved_reports":           resolvedReports,
			"pending_appeals":            pendingAppeals,
			"new_materials_7d":           int64(len(recentMatTimes)),
			"new_users_7d":               int64(len(recentUserTimes)),
			"new_comments_7d":            int64(len(recentCommentTimes)),
			"new_reports_7d":             newReports7d,
			"new_dynamics_7d":            newDynamics7d,
			"uploads_24h":                uploads24h,
			"active_uploaders_7d":        activeUploaders7d,
			"stale_pending_materials":    stalePendingMaterials,
			"auth_failures_24h":          authFailures24h,
			"rate_limited_total":         collectorSnapshot.RateLimitedTotal,
		},
		"daily_trend":        trend,
		"file_ext_breakdown": extBreakdown,
		"top_majors":         topMajors,
		"top_materials":      topMaterials,
	})
}

func (h *AdminHandler) ListMaterials(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	featured := strings.TrimSpace(c.Query("featured"))
	outdated := strings.TrimSpace(c.Query("outdated"))
	q := strings.TrimSpace(c.Query("q"))

	params := parseListParams(c, map[string]string{
		"created_at":              "materials.created_at",
		"title":                   "materials.title",
		"file_size":               "materials.file_size",
		"download_count":          "materials.download_count",
		"like_count":              "materials.like_count",
		"favorite_count":          "materials.favorite_count",
		"featured_at":             "materials.featured_at",
		"outdated_feedback_count": "materials.outdated_feedback_count",
		"recommend":               "(materials.like_count * 3 + materials.favorite_count * 3 + materials.download_count)",
	}, "created_at")

	category := strings.TrimSpace(c.Query("category"))
	query := h.db.Model(&model.Material{}).Preload("Major").Preload("Uploader").Preload("Uploader.Major")
	if category == model.MaterialCategoryCourse {
		query = query.Where("(category = ? OR category = '')", model.MaterialCategoryCourse)
	} else if category == model.MaterialCategoryMajor {
		query = query.Where("category = ?", model.MaterialCategoryMajor)
	}
	if status != "" {
		query = query.Where("status = ?", status)
	} else {
		query = query.Where("status != ?", model.MaterialStatusDeleted)
	}
	if featured == "1" || strings.EqualFold(featured, "true") {
		query = query.Where("is_featured = ?", true)
	} else if featured == "0" || strings.EqualFold(featured, "false") {
		query = query.Where("is_featured = ?", false)
	}
	switch strings.ToLower(outdated) {
	case "1", "true", "only":
		query = query.Where("is_outdated = ?", true)
	case "0", "false", "exclude":
		query = query.Where("is_outdated = ?", false)
	case "has_feedback":
		query = query.Where("outdated_feedback_count > 0")
	}
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(LOWER(title) LIKE LOWER(?) OR LOWER(course_name) LIKE LOWER(?) OR LOWER(file_name) LIKE LOWER(?))", like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料总数失败"})
		return
	}

	var rows []model.Material
	if err := query.Order(params.Sort + " " + params.Order + ", materials.created_at DESC").
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取管理资料列表失败"})
		return
	}
	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		dto := toMaterialPublicDTO(&rows[i])
		items = append(items, gin.H{
			"id":                  dto.ID,
			"category":            dto.Category,
			"title":               dto.Title,
			"description":         dto.Description,
			"major_id":            dto.MajorID,
			"college":             dto.College,
			"major_name":          dto.MajorName,
			"course_name":         dto.CourseName,
			"grade":               dto.Grade,
			"file_name":           dto.FileName,
			"file_size":           dto.FileSize,
			"file_ext":            dto.FileExt,
			"bucket_id":           rows[i].BucketID,
			"status":              rows[i].Status,
			"uploader_id":         dto.UploaderID,
			"uploader_nickname":   dto.UploaderNickname,
			"uploader_badge":      dto.UploaderBadge,
			"uploader_badge_kind": dto.UploaderBadgeKind,
			"uploader_role":       dto.UploaderRole,
			"download_count":      dto.DownloadCount,
			"like_count":          dto.LikeCount,
			"favorite_count":      dto.FavoriteCount,
			"comment_count":       dto.CommentCount,
			"share_count":             dto.ShareCount,
			"is_featured":             dto.IsFeatured,
			"featured_at":             dto.FeaturedAt,
			"is_outdated":             dto.IsOutdated,
			"outdated_reason":         dto.OutdatedReason,
			"outdated_at":             dto.OutdatedAt,
			"outdated_feedback_count": dto.OutdatedFeedbackCount,
			"hidden_reason":           dto.HiddenReason,
			"hidden_at":               dto.HiddenAt,
			"created_at":              dto.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      params.Page,
		"page_size": params.PageSize,
	})
}

type setFeaturedReq struct {
	IsFeatured bool `json:"is_featured"`
}

func (h *AdminHandler) setMaterialFeaturedInternal(ctx context.Context, materialID, adminID uint, isFeatured bool) error {
	var mat model.Material
	if err := h.db.WithContext(ctx).First(&mat, materialID).Error; err != nil {
		return err
	}
	if mat.Status == model.MaterialStatusDeleted {
		return errors.New("资料已删除，无法操作精选状态")
	}
	if isFeatured && mat.Status != model.MaterialStatusActive {
		return errors.New("仅已发布资料可设为精选")
	}
	wasFeatured := mat.IsFeatured
	updates := map[string]any{
		"is_featured": isFeatured,
		"featured_at": nil,
		"featured_by": nil,
	}
	if isFeatured {
		now := time.Now()
		updates["featured_at"] = &now
		updates["featured_by"] = adminID
	}
	if err := h.db.WithContext(ctx).Model(&mat).Updates(updates).Error; err != nil {
		return err
	}
	if isFeatured && !wasFeatured && h.notifSvc != nil {
		h.notifSvc.NotifyMaterialFeatured(ctx, adminID, mat)
	}
	return nil
}

func (h *AdminHandler) SetMaterialFeatured(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	var req setFeaturedReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	admin := middleware.CurrentUser(c)
	if err := h.setMaterialFeaturedInternal(c.Request.Context(), uint(id), admin.ID, req.IsFeatured); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	msg := "已设为精选资料"
	if !req.IsFeatured {
		msg = "已取消精选"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "is_featured": req.IsFeatured})
}

type batchFeatureReq struct {
	IDs        []uint `json:"ids" binding:"required,min=1"`
	IsFeatured bool   `json:"is_featured"`
}

func (h *AdminHandler) BatchSetMaterialsFeatured(c *gin.Context) {
	var req batchFeatureReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供要操作的资料 ID 列表"})
		return
	}
	admin := middleware.CurrentUser(c)
	succeeded := make([]uint, 0, len(req.IDs))
	failed := make([]gin.H, 0)
	for _, id := range req.IDs {
		if err := h.setMaterialFeaturedInternal(c.Request.Context(), id, admin.ID, req.IsFeatured); err != nil {
			msg := err.Error()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				msg = "资料不存在"
			}
			failed = append(failed, gin.H{"id": id, "error": msg})
			continue
		}
		succeeded = append(succeeded, id)
	}
	c.JSON(http.StatusOK, gin.H{
		"succeeded": succeeded,
		"failed":    failed,
		"total":     len(req.IDs),
	})
}

func (h *AdminHandler) DeleteMaterial(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	admin := middleware.CurrentUser(c)

	if err := h.deleteMaterialInternal(c.Request.Context(), uint(id), admin.ID, "管理员删除资料"); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除资料失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "资料已删除"})
}

func (h *AdminHandler) deleteMaterialInternal(ctx context.Context, materialID, adminID uint, note string) error {
	var mat model.Material
	if err := h.db.WithContext(ctx).First(&mat, materialID).Error; err != nil {
		return err
	}
	return softDeleteMaterial(ctx, h.db, h.s3Pool, &mat, adminID, note)
}

func (h *AdminHandler) ListReports(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	targetType := strings.TrimSpace(c.Query("target_type"))
	appealStatus := strings.TrimSpace(c.Query("appeal_status"))
	params := parseListParams(c, map[string]string{
		"created_at": "created_at",
		"status":     "status",
	}, "created_at")

	query := h.db.Model(&model.Report{}).
		Preload("Material").Preload("Material.Major").Preload("Material.Uploader").
		Preload("Comment").Preload("Comment.User").
		Preload("Reporter")
	if h.db.Migrator().HasTable(&model.DynamicPost{}) {
		query = query.Preload("Dynamic").Preload("Dynamic.User")
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	switch targetType {
	case model.ReportTargetMaterial:
		query = query.Where("(target_type = ? OR target_type = '')", model.ReportTargetMaterial)
	case model.ReportTargetComment:
		query = query.Where("target_type = ?", model.ReportTargetComment)
	case model.ReportTargetDynamic:
		query = query.Where("target_type = ?", model.ReportTargetDynamic)
	}
	switch appealStatus {
	case "has_appeal":
		query = query.Where("appeal_status != ''")
	case model.AppealStatusPending, model.AppealStatusApproved, model.AppealStatusRejected:
		query = query.Where("appeal_status = ?", appealStatus)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询举报总数失败"})
		return
	}

	// 默认把待处理排在最前，其次待审申诉；显式指定 sort 时按用户选择排序。
	order := "CASE WHEN status = 'pending' THEN 0 WHEN appeal_status = 'pending' THEN 1 ELSE 2 END, created_at DESC"
	if params.HasSort {
		order = params.Sort + " " + params.Order
	}

	var rows []model.Report
	if err := query.Order(order).
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取举报列表失败"})
		return
	}

	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		r := rows[i]
		effTarget := r.TargetType
		if effTarget == "" {
			effTarget = model.ReportTargetMaterial
		}
		matTitle := r.Material.Title
		if matTitle == "" {
			matTitle = r.TargetTitle
		}
		var commentContent, commentStatus, commentAuthorName, commentAuthorBadge, commentAuthorBadgeKind, commentAuthorRole string
		var commentAutoHideImmune bool
		var commentModSource, commentModReason string
		if r.Comment != nil {
			commentContent = r.Comment.Content
			commentStatus = r.Comment.Status
			commentAuthorName = r.Comment.User.Nickname
			commentAuthorBadge = r.Comment.User.BadgeLabel()
			commentAuthorBadgeKind = r.Comment.User.BadgeKind()
			commentAuthorRole = r.Comment.User.Role
			commentAutoHideImmune = r.Comment.AutoHideImmune
			commentModSource = r.Comment.ModerationSource
			commentModReason = r.Comment.ModerationReason
		} else if effTarget == model.ReportTargetComment {
			commentContent = r.TargetSnippet
		}
		var dynamicContent, dynamicStatus, dynamicAuthorName, dynamicAuthorBadge, dynamicAuthorBadgeKind, dynamicAuthorRole string
		if r.Dynamic != nil {
			dynamicContent = r.Dynamic.Content
			dynamicStatus = r.Dynamic.Status
			dynamicAuthorName = r.Dynamic.User.Nickname
			dynamicAuthorBadge = r.Dynamic.User.BadgeLabel()
			dynamicAuthorBadgeKind = r.Dynamic.User.BadgeKind()
			dynamicAuthorRole = r.Dynamic.User.Role
		} else if effTarget == model.ReportTargetDynamic {
			dynamicContent = r.TargetSnippet
		}
		items = append(items, gin.H{
			"id":                        r.ID,
			"target_type":               effTarget,
			"material_id":               r.MaterialID,
			"material_title":            matTitle,
			"material_status":           r.Material.Status,
			"material_course":           r.Material.CourseName,
			"material_major":            r.Material.Major.Name,
			"comment_id":                r.CommentID,
			"comment_content":           commentContent,
			"comment_status":            commentStatus,
			"comment_auto_hide_immune":  commentAutoHideImmune,
			"comment_moderation_source": commentModSource,
			"comment_moderation_reason": commentModReason,
			"comment_author_name":       commentAuthorName,
			"comment_author_badge":      commentAuthorBadge,
			"comment_author_badge_kind": commentAuthorBadgeKind,
			"comment_author_role":       commentAuthorRole,
			"dynamic_id":                r.DynamicID,
			"dynamic_content":           dynamicContent,
			"dynamic_status":            dynamicStatus,
			"dynamic_author_name":       dynamicAuthorName,
			"dynamic_author_badge":      dynamicAuthorBadge,
			"dynamic_author_badge_kind": dynamicAuthorBadgeKind,
			"dynamic_author_role":       dynamicAuthorRole,
			"uploader_name":             r.Material.Uploader.Nickname,
			"uploader_badge":            r.Material.Uploader.BadgeLabel(),
			"uploader_badge_kind":       r.Material.Uploader.BadgeKind(),
			"uploader_role":             r.Material.Uploader.Role,
			"reporter_name":             r.Reporter.Nickname,
			"reporter_email":            r.Reporter.Email,
			"reason_type":               r.ReasonType,
			"detail":                    r.Detail,
			"status":                    r.Status,
			"admin_note":                r.AdminNote,
			"handled_at":                r.HandledAt,
			"appeal_status":             r.AppealStatus,
			"appeal_tag":                r.AppealTag,
			"appeal_detail":             r.AppealDetail,
			"appealed_at":               r.AppealedAt,
			"appeal_note":               r.AppealNote,
			"ai_review_status":          r.AIReviewStatus,
			"ai_review_reason":          r.AIReviewReason,
			"ai_reviewed_at":            r.AIReviewedAt,
			"created_at":                r.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      params.Page,
		"page_size": params.PageSize,
	})
}

type resolveReportReq struct {
	Action    string `json:"action" binding:"required"` // delete_material | delete_comment | delete_dynamic | delete_target | hide_target | dismiss
	AdminNote string `json:"admin_note"`
}

func isValidResolveAction(action string) bool {
	switch action {
	case "delete_material", "delete_comment", "delete_dynamic", "delete_target", "hide_target", "dismiss":
		return true
	default:
		return false
	}
}

func (h *AdminHandler) resolveSingleReport(ctx context.Context, rep *model.Report, action string, adminID uint, note string) (string, error) {
	effTarget := rep.TargetType
	if effTarget == "" {
		effTarget = model.ReportTargetMaterial
	}
	if action == "delete_target" {
		switch effTarget {
		case model.ReportTargetComment:
			action = "delete_comment"
		case model.ReportTargetDynamic:
			action = "delete_dynamic"
		default:
			action = "delete_material"
		}
	}

	var adminName string
	if adminID > 0 {
		_ = h.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", adminID).Pluck("nickname", &adminName).Error
	}

	now := time.Now()
	switch action {
	case "delete_material":
		if effTarget != model.ReportTargetMaterial {
			return "", errors.New("该举报目标不是资料")
		}
		if note == "" {
			note = "经核实违规，已删除资料"
		}
		if err := h.deleteMaterialInternal(ctx, rep.MaterialID, adminID, note); err != nil {
			return "", err
		}
		return "已删除被举报资料并完成处理", nil
	case "delete_comment":
		if effTarget != model.ReportTargetComment || rep.CommentID == nil {
			return "", errors.New("该举报目标不是评论")
		}
		if note == "" {
			note = "经核实违规，已删除评论"
		}
		err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var comment model.Comment
			if err := tx.First(&comment, *rep.CommentID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					updates := map[string]any{
						"status":     model.ReportStatusResolvedDeleted,
						"handled_by": adminID,
						"handled_at": &now,
						"admin_note": note,
					}
					if rep.AppealStatus == model.AppealStatusPending {
						updates["appeal_status"] = model.AppealStatusRejected
						updates["appeal_note"] = note
					}
					return tx.Model(rep).Updates(updates).Error
				}
				return err
			}
			return softDeleteCommentTx(tx, &comment, adminID, note)
		})
		if err != nil {
			return "", err
		}
		return "已删除被举报评论并完成处理", nil
	case "delete_dynamic":
		if effTarget != model.ReportTargetDynamic || rep.DynamicID == nil {
			return "", errors.New("该举报目标不是动态")
		}
		if note == "" {
			note = "经核实违规，已删除动态"
		}
		err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var dyn model.DynamicPost
			if err := tx.First(&dyn, *rep.DynamicID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					updates := map[string]any{
						"status":     model.ReportStatusResolvedDeleted,
						"handled_by": adminID,
						"handled_at": &now,
						"admin_note": note,
					}
					if rep.AppealStatus == model.AppealStatusPending {
						updates["appeal_status"] = model.AppealStatusRejected
						updates["appeal_note"] = note
					}
					return tx.Model(rep).Updates(updates).Error
				}
				return err
			}
			return softDeleteDynamicTx(tx, &dyn, adminID, adminName, note)
		})
		if err != nil {
			return "", err
		}
		return "已删除被举报动态并完成处理", nil
	case "hide_target":
		if note == "" {
			note = "经核实存在争议或待整改，已临时隐藏处理"
		}
		var targetID uint
		switch effTarget {
		case model.ReportTargetComment:
			if rep.CommentID == nil {
				return "", errors.New("缺少被举报评论 ID")
			}
			targetID = *rep.CommentID
		case model.ReportTargetDynamic:
			if rep.DynamicID == nil {
				return "", errors.New("缺少被举报动态 ID")
			}
			targetID = *rep.DynamicID
		default:
			targetID = rep.MaterialID
		}
		if err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if _, err := hideTargetTx(tx, effTarget, targetID, adminID, adminName, model.ModerationSourceReportAction, note); err != nil {
				return err
			}
			updates := map[string]any{
				"status":     model.ReportStatusResolvedHidden,
				"handled_by": adminID,
				"handled_at": &now,
				"admin_note": note,
			}
			if rep.AppealStatus == model.AppealStatusPending {
				updates["appeal_status"] = model.AppealStatusRejected
				updates["appeal_note"] = note
			}
			return tx.Model(rep).Updates(updates).Error
		}); err != nil {
			return "", err
		}
		return "已临时隐藏被举报内容并完成处理", nil
	case "dismiss":
		if note == "" {
			note = "经核实暂未违规，已驳回举报"
		}
		updates := map[string]any{
			"status":     model.ReportStatusDismissed,
			"handled_by": adminID,
			"handled_at": &now,
			"admin_note": note,
		}
		if rep.AppealStatus == model.AppealStatusPending {
			updates["appeal_status"] = model.AppealStatusApproved
			updates["appeal_note"] = note
		}
		var restoredFromHidden bool
		if err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(rep).Updates(updates).Error; err != nil {
				return err
			}
			if effTarget == model.ReportTargetComment && rep.CommentID != nil {
				var comment model.Comment
				if err := tx.First(&comment, *rep.CommentID).Error; err == nil {
					restored, err := moderation.RestoreHiddenCommentTx(tx, &comment)
					if err != nil {
						return err
					}
					restoredFromHidden = restored
				}
			}
			return nil
		}); err != nil {
			return "", err
		}
		if restoredFromHidden {
			return "已驳回举报并恢复评论显示（已设为免自动隐藏）", nil
		}
		return "已驳回该举报", nil
	default:
		return "", errors.New("不支持的处理动作")
	}
}

func (h *AdminHandler) ResolveReport(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的举报 ID"})
		return
	}
	var req resolveReportReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定处理动作"})
		return
	}
	if !isValidResolveAction(req.Action) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的处理动作"})
		return
	}

	var rep model.Report
	if err := h.db.First(&rep, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "举报记录不存在"})
		return
	}
	if rep.Status != model.ReportStatusPending {
		c.JSON(http.StatusConflict, gin.H{"error": "该举报已处理"})
		return
	}

	admin := middleware.CurrentUser(c)
	msg, err := h.resolveSingleReport(c.Request.Context(), &rep, req.Action, admin.ID, strings.TrimSpace(req.AdminNote))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if h.notifSvc != nil {
		var updatedRep model.Report
		if err := h.db.First(&updatedRep, rep.ID).Error; err == nil {
			h.notifSvc.NotifyReportResolved(c.Request.Context(), updatedRep, admin.ID, updatedRep.Status, strings.TrimSpace(req.AdminNote))
		}
	}
	c.JSON(http.StatusOK, gin.H{"message": msg})
}

type resolveAppealReq struct {
	Action    string `json:"action" binding:"required"` // approve | reject
	AdminNote string `json:"admin_note"`
}

func (h *AdminHandler) ResolveAppeal(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的举报 ID"})
		return
	}
	var req resolveAppealReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定申诉处理动作"})
		return
	}
	if req.Action != "approve" && req.Action != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的申诉处理动作"})
		return
	}

	var rep model.Report
	if err := h.db.First(&rep, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "举报记录不存在"})
		return
	}
	if rep.AppealStatus != model.AppealStatusPending {
		c.JSON(http.StatusConflict, gin.H{"error": "该举报当前没有待审申诉"})
		return
	}

	admin := middleware.CurrentUser(c)
	note := strings.TrimSpace(req.AdminNote)
	now := time.Now()
	effTarget := rep.TargetType
	if effTarget == "" {
		effTarget = model.ReportTargetMaterial
	}

	if req.Action == "reject" {
		if note == "" {
			note = "经核实维持原判，驳回申诉"
		}
		if err := h.db.Model(&rep).Updates(map[string]any{
			"appeal_status": model.AppealStatusRejected,
			"appeal_note":   note,
		}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "更新申诉状态失败"})
			return
		}
		if h.notifSvc != nil {
			h.notifSvc.NotifyAppealResolved(c.Request.Context(), rep, admin.ID, false, note)
		}
		c.JSON(http.StatusOK, gin.H{"message": "已驳回该申诉"})
		return
	}

	// approve
	if note == "" {
		note = "申诉审核通过"
	}
	var restoredTarget bool
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		repUpdates := map[string]any{
			"appeal_status": model.AppealStatusApproved,
			"appeal_note":   note,
		}
		if rep.Status == model.ReportStatusPending {
			repUpdates["status"] = model.ReportStatusDismissed
			repUpdates["handled_by"] = admin.ID
			repUpdates["handled_at"] = &now
			repUpdates["admin_note"] = note
		} else if rep.Status == model.ReportStatusResolvedHidden {
			var tid uint
			switch effTarget {
			case model.ReportTargetComment:
				if rep.CommentID != nil {
					tid = *rep.CommentID
				}
			case model.ReportTargetDynamic:
				if rep.DynamicID != nil {
					tid = *rep.DynamicID
				}
			default:
				tid = rep.MaterialID
			}
			if tid > 0 {
				restored, rErr := restoreTargetTx(tx, effTarget, tid, admin.ID, admin.Nickname, note, effTarget == model.ReportTargetComment)
				if rErr == nil && restored {
					repUpdates["status"] = model.ReportStatusDismissed
					repUpdates["handled_by"] = admin.ID
					repUpdates["handled_at"] = &now
					restoredTarget = true
				}
			}
		} else if effTarget == model.ReportTargetComment && rep.CommentID != nil {
			var comment model.Comment
			if err := tx.First(&comment, *rep.CommentID).Error; err == nil {
				if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).Update("auto_hide_immune", true).Error; err != nil {
					return err
				}
				if rep.Status == model.ReportStatusResolvedDeleted && (comment.Status == model.CommentStatusDeleted || comment.Status == model.CommentStatusHidden) {
					// Restore comment only when its parent material is still active.
					var mat model.Material
					if err := tx.Select("id, status").First(&mat, comment.MaterialID).Error; err == nil && mat.Status == model.MaterialStatusActive {
						if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).Update("status", model.CommentStatusActive).Error; err != nil {
							return err
						}
						if err := tx.Model(&model.Material{}).Where("id = ?", comment.MaterialID).
							Update("comment_count", gorm.Expr("comment_count + 1")).Error; err != nil {
							return err
						}
						if comment.RootID != nil {
							if err := tx.Model(&model.Comment{}).Where("id = ?", *comment.RootID).
								Update("reply_count", gorm.Expr("reply_count + 1")).Error; err != nil {
								return err
							}
						}
						repUpdates["status"] = model.ReportStatusDismissed
						repUpdates["handled_by"] = admin.ID
						repUpdates["handled_at"] = &now
						restoredTarget = true
					}
				}
			}
		}
		return tx.Model(&rep).Updates(repUpdates).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "通过申诉处理失败"})
		return
	}
	if h.notifSvc != nil {
		h.notifSvc.NotifyAppealResolved(c.Request.Context(), rep, admin.ID, true, note)
	}
	msg := "已通过申诉"
	if restoredTarget {
		msg = "已通过申诉并恢复原内容显示"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "restored": restoredTarget})
}

func (h *AdminHandler) ListUsers(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	featuredAuthor := strings.TrimSpace(c.Query("featured_author"))
	contributor := strings.TrimSpace(c.Query("contributor"))
	params := parseListParams(c, map[string]string{
		"created_at": "created_at",
		"nickname":   "nickname",
		"email":      "email",
	}, "created_at")

	query := h.db.Model(&model.User{})
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(LOWER(email) LIKE LOWER(?) OR LOWER(nickname) LIKE LOWER(?))", like, like)
	}
	if featuredAuthor == "1" || strings.EqualFold(featuredAuthor, "true") {
		query = query.Where("is_featured_author = ? AND is_verified = ? AND is_banned = ? AND role != ?", true, true, false, model.RoleAdmin)
	} else if featuredAuthor == "0" || strings.EqualFold(featuredAuthor, "false") {
		query = query.Where("is_featured_author = ?", false)
	}
	if contributor == "1" || strings.EqualFold(contributor, "true") {
		query = query.Where("is_contributor = ? AND is_verified = ? AND is_banned = ? AND role != ?", true, true, false, model.RoleAdmin)
	} else if contributor == "0" || strings.EqualFold(contributor, "false") {
		query = query.Where("is_contributor = ?", false)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询用户总数失败"})
		return
	}

	var users []model.User
	if err := query.Preload("Major").Order(params.Sort + " " + params.Order).
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户列表失败"})
		return
	}
	items := make([]gin.H, 0, len(users))
	for i := range users {
		items = append(items, userDTO(&users[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      params.Page,
		"page_size": params.PageSize,
	})
}

type setVerifiedReq struct {
	IsVerified bool   `json:"is_verified"`
	StudentID  string `json:"student_id"`
	Exempt     bool   `json:"exempt"`
}

func (h *AdminHandler) SetUserVerified(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}
	var req setVerifiedReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if h.verifySvc == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "认证服务未初始化"})
		return
	}

	var target model.User
	if err := h.db.First(&target, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询用户失败"})
		return
	}

	if req.IsVerified {
		studentID := strings.TrimSpace(req.StudentID)
		if studentID != "" {
			updated, err := h.verifySvc.VerifyUserWithStudentID(c.Request.Context(), uint(id), studentID, model.VerificationMethodManual)
			if err != nil {
				writeVerificationError(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"message": "已绑定学号并授予认证状态", "user": userDTO(updated)})
			return
		}
		if req.Exempt || target.Role == model.RoleAdmin {
			updated, err := h.verifySvc.AdminExemptVerify(c.Request.Context(), uint(id))
			if err != nil {
				writeVerificationError(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"message": "已通过无学号特批授予认证状态", "user": userDTO(updated)})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写学号以绑定校园身份，或勾选无学号特批"})
		return
	}

	updated, err := h.verifySvc.AdminRevokeVerification(c.Request.Context(), uint(id))
	if err != nil {
		writeVerificationError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已撤销认证状态", "user": userDTO(updated)})
}

type setFeaturedAuthorReq struct {
	IsFeaturedAuthor bool `json:"is_featured_author"`
}

func (h *AdminHandler) SetUserFeaturedAuthor(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}
	var req setFeaturedAuthorReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if h.db == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "数据库未初始化"})
		return
	}

	var target model.User
	if err := h.db.Preload("Major").First(&target, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询用户失败"})
		return
	}

	if req.IsFeaturedAuthor {
		if target.Role == model.RoleAdmin {
			c.JSON(http.StatusBadRequest, gin.H{"error": "管理员账号固定使用金标认证，无需设为精选作者"})
			return
		}
		if target.IsBanned {
			c.JSON(http.StatusConflict, gin.H{"error": "已封禁账号无法设为精选作者"})
			return
		}
		if !target.IsVerified {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请先完成校园认证，再设为精选作者"})
			return
		}
	}

	wasFeatured := target.IsFeaturedAuthor
	if err := h.db.Model(&target).Update("is_featured_author", req.IsFeaturedAuthor).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新精选作者状态失败"})
		return
	}
	target.IsFeaturedAuthor = req.IsFeaturedAuthor
	if req.IsFeaturedAuthor && !wasFeatured && h.notifSvc != nil {
		h.notifSvc.NotifyUserFeaturedAuthor(c.Request.Context(), middleware.CurrentUser(c).ID, target)
	}

	msg := "已取消精选作者"
	if req.IsFeaturedAuthor {
		msg = "已设为精选作者"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "user": userDTO(&target)})
}

type setContributorReq struct {
	IsContributor bool `json:"is_contributor"`
}

func (h *AdminHandler) SetUserContributor(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}
	var req setContributorReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if h.db == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "数据库未初始化"})
		return
	}

	var target model.User
	if err := h.db.Preload("Major").First(&target, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询用户失败"})
		return
	}

	if req.IsContributor {
		if target.Role == model.RoleAdmin {
			c.JSON(http.StatusBadRequest, gin.H{"error": "管理员账号固定使用金标认证，无需设为贡献者"})
			return
		}
		if target.IsBanned {
			c.JSON(http.StatusConflict, gin.H{"error": "已封禁账号无法设为贡献者"})
			return
		}
		if !target.IsVerified {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请先完成校园认证，再设为贡献者"})
			return
		}
	}

	wasContributor := target.IsContributor
	if err := h.db.Model(&target).Update("is_contributor", req.IsContributor).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新贡献者状态失败"})
		return
	}
	target.IsContributor = req.IsContributor
	if req.IsContributor && !wasContributor && h.notifSvc != nil {
		h.notifSvc.NotifyUserContributor(c.Request.Context(), middleware.CurrentUser(c).ID, target)
	}

	msg := "已取消贡献者"
	if req.IsContributor {
		msg = "已设为贡献者"
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "user": userDTO(&target)})
}

type setBannedReq struct {
	IsBanned bool `json:"is_banned"`
}

func (h *AdminHandler) SetUserBanned(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return
	}
	admin := middleware.CurrentUser(c)
	if uint(id) == admin.ID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能封禁当前登录的管理员账号"})
		return
	}
	var req setBannedReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	var target model.User
	if err := h.db.First(&target, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询用户失败"})
		return
	}
	if target.Role == model.RoleAdmin {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能封禁管理员账号"})
		return
	}
	var bannedAt *time.Time
	if req.IsBanned {
		now := time.Now()
		bannedAt = &now
	}
	if err := h.db.Model(&target).Updates(map[string]any{
		"is_banned": req.IsBanned,
		"banned_at": bannedAt,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新封禁状态失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已更新账号封禁状态"})
}

func (h *AdminHandler) ListBuckets(c *gin.Context) {
	var buckets []model.StorageBucket
	if err := h.db.Order("created_at ASC").Find(&buckets).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取存储池列表失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": buckets})
}

type createBucketReq struct {
	ID              string `json:"id" binding:"required"`
	Name            string `json:"name" binding:"required"`
	Endpoint        string `json:"endpoint" binding:"required"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket" binding:"required"`
	AccessKeyID     string `json:"access_key_id" binding:"required"`
	SecretAccessKey string `json:"secret_access_key" binding:"required"`
	ForcePathStyle  bool   `json:"force_path_style"`
	QuotaBytes      int64  `json:"quota_bytes"`
}

func (h *AdminHandler) CreateBucket(c *gin.Context) {
	var req createBucketReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的 R2/S3 存储桶配置"})
		return
	}
	if req.Region == "" {
		req.Region = "auto"
	}
	if req.QuotaBytes <= 0 {
		req.QuotaBytes = 10200547328 // ~9.5 GiB
	}
	bucket := model.StorageBucket{
		ID:              strings.TrimSpace(req.ID),
		Name:            strings.TrimSpace(req.Name),
		Endpoint:        strings.TrimSpace(req.Endpoint),
		Region:          strings.TrimSpace(req.Region),
		Bucket:          strings.TrimSpace(req.Bucket),
		AccessKeyID:     strings.TrimSpace(req.AccessKeyID),
		SecretAccessKey: strings.TrimSpace(req.SecretAccessKey),
		ForcePathStyle:  req.ForcePathStyle,
		QuotaBytes:      req.QuotaBytes,
		Enabled:         true,
	}
	if err := h.db.Create(&bucket).Error; err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "创建存储桶失败（ID 可能已存在）"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"item": bucket})
}

type updateBucketReq struct {
	Enabled         *bool   `json:"enabled"`
	QuotaBytes      *int64  `json:"quota_bytes"`
	Name            *string `json:"name"`
	Endpoint        *string `json:"endpoint"`
	Region          *string `json:"region"`
	Bucket          *string `json:"bucket"`
	AccessKeyID     *string `json:"access_key_id"`
	SecretAccessKey *string `json:"secret_access_key"`
	ForcePathStyle  *bool   `json:"force_path_style"`
}

func (h *AdminHandler) UpdateBucket(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var req updateBucketReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误"})
		return
	}
	updates := map[string]any{}
	connectionChanged := false

	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if req.QuotaBytes != nil {
		if *req.QuotaBytes <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "配额必须大于 0"})
			return
		}
		updates["quota_bytes"] = *req.QuotaBytes
	}
	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		if v == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "备注名称不能为空"})
			return
		}
		updates["name"] = v
	}
	if req.Endpoint != nil {
		v := strings.TrimSpace(*req.Endpoint)
		if v == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Endpoint 不能为空"})
			return
		}
		updates["endpoint"] = v
		connectionChanged = true
	}
	if req.Region != nil {
		v := strings.TrimSpace(*req.Region)
		if v == "" {
			v = "auto"
		}
		updates["region"] = v
		connectionChanged = true
	}
	if req.Bucket != nil {
		v := strings.TrimSpace(*req.Bucket)
		if v == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Bucket 名称不能为空"})
			return
		}
		updates["bucket"] = v
		connectionChanged = true
	}
	if req.AccessKeyID != nil {
		v := strings.TrimSpace(*req.AccessKeyID)
		if v == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Access Key ID 不能为空"})
			return
		}
		updates["access_key_id"] = v
		connectionChanged = true
	}
	if req.SecretAccessKey != nil {
		if v := strings.TrimSpace(*req.SecretAccessKey); v != "" {
			updates["secret_access_key"] = v
			connectionChanged = true
		}
	}
	if req.ForcePathStyle != nil {
		updates["force_path_style"] = *req.ForcePathStyle
		connectionChanged = true
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "没有需要更新的字段"})
		return
	}
	if connectionChanged {
		updates["last_check_at"] = nil
		updates["last_check_ok"] = nil
		updates["last_check_latency_ms"] = nil
		updates["last_check_error"] = ""
	}

	res := h.db.Model(&model.StorageBucket{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新存储桶失败"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "存储桶不存在"})
		return
	}
	var updated model.StorageBucket
	if err := h.db.Where("id = ?", id).First(&updated).Error; err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "已更新存储桶配置"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已更新存储桶配置", "item": updated})
}

func (h *AdminHandler) DeleteBucket(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var target model.StorageBucket
	if err := h.db.Where("id = ?", id).First(&target).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "存储桶不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询存储桶失败"})
		return
	}

	var matCount int64
	if err := h.db.Model(&model.Material{}).
		Where("bucket_id = ? AND status IN ?", id, []string{model.MaterialStatusPending, model.MaterialStatusActive, model.MaterialStatusHidden}).
		Count(&matCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检查存储桶关联资料失败"})
		return
	}
	if matCount > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "该存储桶下仍有资料文件，无法删除，请先停用"})
		return
	}

	var avatarCount int64
	if err := h.db.Model(&model.User{}).
		Where("avatar_bucket_id = ?", id).
		Count(&avatarCount).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检查存储桶关联头像失败"})
		return
	}
	if avatarCount > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "该存储桶下仍有用户头像文件，无法删除，请先停用"})
		return
	}

	if err := h.db.Delete(&model.StorageBucket{}, "id = ?", id).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除存储桶失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已删除存储桶"})
}

func (h *AdminHandler) RecalculateBucket(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var total int64
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// Lock the bucket before recalculation so a material confirmation or
		// deletion waiting to adjust its counter is not overwritten.
		var bucket model.StorageBucket
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", id).First(&bucket).Error; err != nil {
			return err
		}
		var materials, avatars int64
		if err := tx.Model(&model.Material{}).
			Where("bucket_id = ? AND status IN ?", id, []string{model.MaterialStatusActive, model.MaterialStatusHidden}).
			Select("COALESCE(SUM(file_size), 0)").Scan(&materials).Error; err != nil {
			return err
		}
		// Avatar confirmations and removals also adjust used_bytes. Reconcile
		// current avatar references as well as the published/hidden materials.
		if err := tx.Model(&model.User{}).
			Where("avatar_bucket_id = ? AND avatar_key <> '' AND avatar_size > 0", id).
			Select("COALESCE(SUM(avatar_size), 0)").Scan(&avatars).Error; err != nil {
			return err
		}
		total = materials + avatars
		return tx.Model(&model.StorageBucket{}).Where("id = ?", id).Update("used_bytes", total).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "存储桶不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "重算已用容量失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"used_bytes": total})
}

func (h *AdminHandler) CheckBucket(c *gin.Context) {
	if h.s3Pool == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "存储池服务未初始化"})
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	res, err := h.s3Pool.CheckBucket(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, s3util.ErrBucketNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "存储桶不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检测存储桶可用性失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"item": res})
}

func (h *AdminHandler) CheckAllBuckets(c *gin.Context) {
	if h.s3Pool == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "存储池服务未初始化"})
		return
	}
	results, err := h.s3Pool.CheckAllBuckets(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "检测存储池可用性失败"})
		return
	}
	available := 0
	for _, r := range results {
		if r.Available {
			available++
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"items":       results,
		"total":       len(results),
		"available":   available,
		"unavailable": len(results) - available,
	})
}

type importCourseItem struct {
	MajorCode        string         `json:"major_code"`
	Grade            int            `json:"grade"`
	Name             string         `json:"name" binding:"required"`
	ShareScope       string         `json:"share_scope"`
	SharedMajorCodes []string       `json:"shared_major_codes"`
	MajorGrades      map[string]int `json:"major_grades"`
}

func (h *AdminHandler) ImportCourses(c *gin.Context) {
	var items []importCourseItem
	if err := c.ShouldBindJSON(&items); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请传入课程 JSON 数组"})
		return
	}
	var majors []model.Major
	_ = h.db.Find(&majors).Error
	codeToID := make(map[string]uint, len(majors))
	for _, m := range majors {
		codeToID[m.Code] = m.ID
	}

	inserted := 0
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" || item.Grade < 0 || item.Grade > 4 {
			continue
		}
		var mid *uint
		majorCode := strings.TrimSpace(item.MajorCode)
		if majorCode != "" {
			id, ok := codeToID[majorCode]
			if !ok {
				continue
			}
			mid = &id
		}
		shareScope := strings.TrimSpace(item.ShareScope)
		if !isValidCourseShareScope(shareScope) {
			shareScope = ""
		}
		if mid == nil || strings.EqualFold(majorCode, "GENERAL") {
			shareScope = model.CourseShareAll
		}
		sharedMajorIDs := make([]uint, 0, len(item.SharedMajorCodes))
		for _, code := range item.SharedMajorCodes {
			if id, ok := codeToID[strings.TrimSpace(code)]; ok {
				sharedMajorIDs = append(sharedMajorIDs, id)
			}
		}
		var majorGrades map[uint]int
		if len(item.MajorGrades) > 0 {
			majorGrades = make(map[uint]int, len(item.MajorGrades))
			for code, g := range item.MajorGrades {
				if g < 0 || g > 4 {
					continue
				}
				if id, ok := codeToID[strings.TrimSpace(code)]; ok {
					majorGrades[id] = g
				}
			}
		}

		var existingCheck model.Course
		already := h.db.Where("LOWER(TRIM(name)) = LOWER(TRIM(?))", name).First(&existingCheck).Error == nil

		if err := h.db.Transaction(func(tx *gorm.DB) error {
			_, _, err := ensureAndSyncCourseSharingTx(tx, syncCourseSharingParams{
				CourseName:       name,
				AnchorMajorID:    mid,
				Grade:            item.Grade,
				HasGrade:         item.Grade > 0 || len(majorGrades) > 0,
				ForceGradeUpdate: len(majorGrades) > 0,
				MajorGrades:      majorGrades,
				ShareScope:       shareScope,
				SharedMajorIDs:   sharedMajorIDs,
				IsCustom:         false,
				BackfillMats:     true,
			})
			return err
		}); err == nil && !already {
			inserted++
		}
	}
	c.JSON(http.StatusOK, gin.H{"inserted": inserted})
}

func (h *AdminHandler) ListCourses(c *gin.Context) {
	ctx := c.Request.Context()
	// Ensure courses referenced only by active materials exist as Course rows so admins can manage their sharing.
	var unlinkedMats []model.Material
	_ = h.db.WithContext(ctx).
		Where("status = ? AND course_name != ''", model.MaterialStatusActive).
		Order("created_at ASC").
		Find(&unlinkedMats).Error
	if len(unlinkedMats) > 0 {
		seenNorm := make(map[string]bool)
		var existingCourses []model.Course
		_ = h.db.WithContext(ctx).Find(&existingCourses).Error
		for _, ec := range existingCourses {
			if key := normalizeCourseName(ec.Name); key != "" {
				seenNorm[key] = true
			}
		}
		for _, m := range unlinkedMats {
			key := normalizeCourseName(m.CourseName)
			if key == "" || seenNorm[key] {
				continue
			}
			seenNorm[key] = true
			uid := m.UploaderID
			_ = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				_, _, err := ensureAndSyncCourseSharingTx(tx, syncCourseSharingParams{
					CourseName:    m.CourseName,
					AnchorMajorID: m.MajorID,
					Grade:         m.Grade,
					UserID:        &uid,
					IsCustom:      true,
					BackfillMats:  true,
				})
				return err
			})
		}
	}

	q := strings.TrimSpace(c.Query("q"))
	scopeFilter := strings.TrimSpace(c.Query("share_scope"))
	params := parseListParams(c, map[string]string{
		"created_at": "created_at",
		"name":       "name",
		"grade":      "grade",
	}, "created_at")

	var majors []model.Major
	_ = h.db.WithContext(ctx).Order("sort_order ASC, id ASC").Find(&majors).Error
	majorMap := make(map[uint]model.Major, len(majors))
	for _, m := range majors {
		majorMap[m.ID] = m
	}
	generalID := generalMajorIDFromDB(h.db.WithContext(ctx))

	query := h.db.WithContext(ctx).Model(&model.Course{})
	if q != "" {
		query = query.Where("LOWER(name) LIKE LOWER(?)", "%"+escapeLike(q)+"%")
	}
	var allCourses []model.Course
	if err := query.Order(params.Sort + " " + params.Order + ", id ASC").Find(&allCourses).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询课程列表失败"})
		return
	}

	// Deduplicate by normalized name (canonical view) so admin edits reflect unified sharing cleanly.
	deduped := make([]model.Course, 0, len(allCourses))
	seen := make(map[string]bool, len(allCourses))
	for _, row := range allCourses {
		key := normalizeCourseName(row.Name)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, row)
	}

	dtos := hydrateCourseDTOs(h.db.WithContext(ctx), deduped, majorMap, generalID)
	if scopeFilter != "" {
		filtered := make([]courseDTO, 0, len(dtos))
		for _, dto := range dtos {
			if dto.ShareScope == scopeFilter {
				filtered = append(filtered, dto)
			}
		}
		dtos = filtered
	}

	total := int64(len(dtos))
	start := (params.Page - 1) * params.PageSize
	if start > len(dtos) {
		start = len(dtos)
	}
	end := start + params.PageSize
	if end > len(dtos) {
		end = len(dtos)
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     dtos[start:end],
		"total":     total,
		"page":      params.Page,
		"page_size": params.PageSize,
	})
}

type adminUpdateCourseSharingReq struct {
	ShareScope     string       `json:"share_scope" binding:"required"`
	SharedMajorIDs []uint       `json:"shared_major_ids"`
	Grade          *int         `json:"grade"`
	MajorGrades    map[uint]int `json:"major_grades"`
}

func (h *AdminHandler) UpdateCourseSharing(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的课程 ID"})
		return
	}
	var req adminUpdateCourseSharingReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定课程共享范围"})
		return
	}
	scope := strings.TrimSpace(req.ShareScope)
	if scope != model.CourseShareMajor && scope != model.CourseShareShared && scope != model.CourseShareAll {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的共享范围类型"})
		return
	}
	if req.Grade != nil && (*req.Grade < 0 || *req.Grade > 4) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "年级必须为 0（通用）或 1~4（大一~大四）"})
		return
	}

	var course model.Course
	if err := h.db.First(&course, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "课程不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询课程失败"})
		return
	}

	sharedIDs, hasGeneral, err := validateSharedMajorIDs(h.db, req.SharedMajorIDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cleanMajorGrades, gradeMajorIDs, hasGeneralInGrades, err := validateMajorGradesMap(h.db, req.MajorGrades)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if hasGeneral || hasGeneralInGrades {
		scope = model.CourseShareAll
	}
	allTargetSharedIDs := dedupePositiveUintIDs(append(append([]uint{}, sharedIDs...), gradeMajorIDs...))
	if scope == model.CourseShareShared && len(allTargetSharedIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "多专业共享至少需要选择 1 个专业"})
		return
	}

	admin := middleware.CurrentUser(c)
	var adminUID *uint
	if admin != nil {
		adminUID = &admin.ID
	}
	generalID := generalMajorIDFromDB(h.db)

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var siblingIDs []uint
		_ = tx.Model(&model.Course{}).Where("LOWER(TRIM(name)) = LOWER(TRIM(?))", course.Name).Pluck("id", &siblingIDs).Error
		if len(siblingIDs) == 0 {
			siblingIDs = []uint{course.ID}
		}

		prevGrades := make(map[uint]int)
		if tx.Migrator().HasTable(&model.CourseMajor{}) {
			var prevLinks []model.CourseMajor
			_ = tx.Where("course_id IN ?", siblingIDs).Find(&prevLinks).Error
			for _, pl := range prevLinks {
				if pl.Grade > 0 && (prevGrades[pl.MajorID] == 0 || pl.CourseID == course.ID) {
					prevGrades[pl.MajorID] = pl.Grade
				}
			}
			if err := tx.Where("course_id IN ?", siblingIDs).Delete(&model.CourseMajor{}).Error; err != nil {
				return err
			}
		}

		// When downgrading a GENERAL/nil-major course to major/shared, re-anchor its primary major_id
		// to the first selected major so GENERAL doesn't force it back to "all".
		targetPrimaryMajorID := course.MajorID
		if scope != model.CourseShareAll && (targetPrimaryMajorID == nil || (generalID > 0 && *targetPrimaryMajorID == generalID)) {
			if len(allTargetSharedIDs) > 0 {
				first := allTargetSharedIDs[0]
				targetPrimaryMajorID = &first
			}
		}

		effScope := scope
		if scope == model.CourseShareShared && len(allTargetSharedIDs) == 1 && targetPrimaryMajorID != nil && allTargetSharedIDs[0] == *targetPrimaryMajorID {
			effScope = model.CourseShareMajor
		}

		targetGrade := course.Grade
		if targetPrimaryMajorID != nil {
			if g, ok := cleanMajorGrades[*targetPrimaryMajorID]; ok {
				targetGrade = g
			} else if effScope == model.CourseShareMajor && req.Grade != nil {
				targetGrade = *req.Grade
			}
		} else if effScope == model.CourseShareMajor && req.Grade != nil {
			targetGrade = *req.Grade
		}

		if err := tx.Model(&model.Course{}).Where("id = ?", course.ID).Updates(map[string]any{
			"share_scope": effScope,
			"major_id":    targetPrimaryMajorID,
			"grade":       targetGrade,
		}).Error; err != nil {
			return err
		}
		if len(siblingIDs) > 1 {
			_ = tx.Model(&model.Course{}).Where("id IN ? AND id != ?", siblingIDs, course.ID).Updates(map[string]any{
				"share_scope": effScope,
				"major_id":    targetPrimaryMajorID,
				"grade":       targetGrade,
			}).Error
		}
		course.ShareScope = effScope
		course.MajorID = targetPrimaryMajorID
		course.Grade = targetGrade

		if tx.Migrator().HasTable(&model.CourseMajor{}) {
			var linkTargets []uint
			if effScope == model.CourseShareShared {
				linkTargets = allTargetSharedIDs
			} else if effScope == model.CourseShareAll {
				if len(cleanMajorGrades) > 0 {
					linkTargets = gradeMajorIDs
				} else if req.Grade != nil && len(sharedIDs) > 0 {
					linkTargets = sharedIDs
				}
			}
			for _, mid := range linkTargets {
				if targetPrimaryMajorID != nil && *targetPrimaryMajorID == mid {
					continue
				}
				linkGrade := prevGrades[mid]
				if g, ok := cleanMajorGrades[mid]; ok {
					linkGrade = g
				} else if req.Grade != nil {
					linkGrade = *req.Grade
				}
				if effScope == model.CourseShareAll && linkGrade == 0 {
					continue
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "course_id"}, {Name: "major_id"}},
					DoNothing: true,
				}).Create(&model.CourseMajor{
					CourseID:  course.ID,
					MajorID:   mid,
					Grade:     linkGrade,
					CreatedBy: adminUID,
				}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新课程共享设置失败"})
		return
	}

	var majors []model.Major
	_ = h.db.Order("sort_order ASC, id ASC").Find(&majors).Error
	majorMap := make(map[uint]model.Major, len(majors))
	for _, m := range majors {
		majorMap[m.ID] = m
	}
	dtos := hydrateCourseDTOs(h.db, []model.Course{course}, majorMap, generalID)
	c.JSON(http.StatusOK, gin.H{
		"message": "已更新课程共享设置",
		"item":    dtos[0],
	})
}

func (h *AdminHandler) DeleteCourse(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的课程 ID"})
		return
	}
	var course model.Course
	if err := h.db.First(&course, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "课程不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询课程失败"})
		return
	}
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&model.CourseMajor{}) {
			if err := tx.Where("course_id = ?", course.ID).Delete(&model.CourseMajor{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&model.Material{}).Where("course_id = ?", course.ID).Update("course_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&course).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除课程记录失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已删除课程记录"})
}

type batchIDsReq struct {
	IDs []uint `json:"ids" binding:"required,min=1"`
}

// BatchDeleteMaterials deletes several materials in one call and reports
// per-item results so the UI can surface partial failures.
func (h *AdminHandler) BatchDeleteMaterials(c *gin.Context) {
	var req batchIDsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供要删除的资料 ID 列表"})
		return
	}
	admin := middleware.CurrentUser(c)

	succeeded := make([]uint, 0, len(req.IDs))
	failed := make([]gin.H, 0)
	for _, id := range req.IDs {
		if err := h.deleteMaterialInternal(c.Request.Context(), id, admin.ID, "管理员批量删除资料"); err != nil {
			failed = append(failed, gin.H{"id": id, "error": err.Error()})
			continue
		}
		succeeded = append(succeeded, id)
	}

	c.JSON(http.StatusOK, gin.H{
		"succeeded": succeeded,
		"failed":    failed,
		"total":     len(req.IDs),
	})
}

type batchResolveReq struct {
	IDs       []uint `json:"ids" binding:"required,min=1"`
	Action    string `json:"action" binding:"required"`
	AdminNote string `json:"admin_note"`
}

// BatchResolveReports applies the same action to several pending reports.
func (h *AdminHandler) BatchResolveReports(c *gin.Context) {
	var req batchResolveReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供举报 ID 列表与处理动作"})
		return
	}
	if !isValidResolveAction(req.Action) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的处理动作"})
		return
	}

	admin := middleware.CurrentUser(c)
	note := strings.TrimSpace(req.AdminNote)

	succeeded := make([]uint, 0, len(req.IDs))
	failed := make([]gin.H, 0)

	for _, id := range req.IDs {
		var rep model.Report
		if err := h.db.First(&rep, id).Error; err != nil {
			failed = append(failed, gin.H{"id": id, "error": "举报记录不存在"})
			continue
		}
		if rep.Status != model.ReportStatusPending {
			failed = append(failed, gin.H{"id": id, "error": "该举报已处理"})
			continue
		}

		if _, err := h.resolveSingleReport(c.Request.Context(), &rep, req.Action, admin.ID, note); err != nil {
			failed = append(failed, gin.H{"id": id, "error": err.Error()})
			continue
		}
		succeeded = append(succeeded, id)
	}

	c.JSON(http.StatusOK, gin.H{
		"succeeded": succeeded,
		"failed":    failed,
		"total":     len(req.IDs),
	})
}

// ListHiddenComments lists comments currently in hidden status awaiting admin review.
func (h *AdminHandler) ListHiddenComments(c *gin.Context) {
	params := parseListParams(c, map[string]string{
		"created_at":     "comments.created_at",
		"auto_hidden_at": "comments.auto_hidden_at",
	}, "auto_hidden_at")

	query := h.db.Model(&model.Comment{}).
		Where("status = ?", model.CommentStatusHidden).
		Preload("User").
		Preload("Material")

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询待审评论总数失败"})
		return
	}

	var rows []model.Comment
	if err := query.Order(params.Sort + " " + params.Order + ", comments.created_at DESC").
		Offset((params.Page - 1) * params.PageSize).
		Limit(params.PageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取待审评论列表失败"})
		return
	}

	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		r := rows[i]
		items = append(items, gin.H{
			"id":                r.ID,
			"material_id":       r.MaterialID,
			"material_title":    r.Material.Title,
			"user_id":           r.UserID,
			"user_nickname":     r.User.Nickname,
			"user_badge":        r.User.BadgeLabel(),
			"user_badge_kind":   r.User.BadgeKind(),
			"user_role":         r.User.Role,
			"content":           r.Content,
			"moderation_source": r.ModerationSource,
			"moderation_reason": r.ModerationReason,
			"auto_hidden_at":    r.AutoHiddenAt,
			"auto_hide_immune":  r.AutoHideImmune,
			"created_at":        r.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      params.Page,
		"page_size": params.PageSize,
	})
}

// ApproveHiddenComment restores a hidden comment to active and marks it immune to auto-hiding.
func (h *AdminHandler) ApproveHiddenComment(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}

	var comment model.Comment
	if err := h.db.First(&comment, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询评论失败"})
		return
	}

	admin := middleware.CurrentUser(c)
	now := time.Now()
	if err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if _, err := moderation.RestoreCommentTx(tx, &comment, &admin.ID, admin.Nickname, "管理员审核放行，已恢复显示并设为免自动隐藏", true); err != nil {
			return err
		}
		return tx.Model(&model.Report{}).
			Where("target_type = ? AND comment_id = ? AND status = ?", model.ReportTargetComment, comment.ID, model.ReportStatusPending).
			Updates(map[string]any{
				"status":     model.ReportStatusDismissed,
				"handled_by": admin.ID,
				"handled_at": &now,
				"admin_note": "管理员审核放行，已恢复显示并设为免自动隐藏",
			}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "放行评论失败"})
		return
	}

	if h.notifSvc != nil {
		h.notifSvc.NotifyModerationAction(
			c.Request.Context(),
			comment.UserID,
			admin.ID,
			model.ModerationTargetComment,
			comment.ID,
			comment.Content,
			model.ModerationActionRestore,
			"管理员审核放行，已恢复显示",
			map[string]any{"material_id": comment.MaterialID, "comment_id": comment.ID},
		)
	}

	c.JSON(http.StatusOK, gin.H{"message": "已恢复评论显示并设为免自动隐藏"})
}

func roundRMB(val float64) float64 {
	return math.Round(val*1_000_000) / 1_000_000
}

func loadAIPricing(db *gorm.DB) model.AIPricingSetting {
	var setting model.AIPricingSetting
	if err := db.First(&setting, 1).Error; err != nil {
		setting = model.AIPricingSetting{ID: 1}
	}
	return setting
}

// GetAIUsage returns aggregated AI moderation token usage and RMB cost breakdown.
func (h *AdminHandler) GetAIUsage(c *gin.Context) {
	ctx := c.Request.Context()

	type aggRow struct {
		Scene            string
		CallCount        int64
		FailedCount      int64
		PromptTokens     int64
		CachedTokens     int64
		CompletionTokens int64
		TotalTokens      int64
	}

	var rows []aggRow
	if err := h.db.WithContext(ctx).Model(&model.AIUsageLog{}).
		Select("scene, COUNT(*) AS call_count, SUM(CASE WHEN success = false THEN 1 ELSE 0 END) AS failed_count, COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, COALESCE(SUM(cached_tokens), 0) AS cached_tokens, COALESCE(SUM(completion_tokens), 0) AS completion_tokens, COALESCE(SUM(total_tokens), 0) AS total_tokens").
		Group("scene").
		Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询 AI 用量统计失败"})
		return
	}

	var totalCalls, totalFailed, totalPrompt, totalCached, totalCompletion, totalTokens int64
	byScene := make(map[string]gin.H)
	for _, r := range rows {
		totalCalls += r.CallCount
		totalFailed += r.FailedCount
		totalPrompt += r.PromptTokens
		totalCached += r.CachedTokens
		totalCompletion += r.CompletionTokens
		totalTokens += r.TotalTokens
		uncached := r.PromptTokens - r.CachedTokens
		if uncached < 0 {
			uncached = 0
		}
		byScene[r.Scene] = gin.H{
			"call_count":            r.CallCount,
			"failed_count":          r.FailedCount,
			"prompt_tokens":         r.PromptTokens,
			"cached_tokens":         r.CachedTokens,
			"uncached_input_tokens": uncached,
			"completion_tokens":     r.CompletionTokens,
			"total_tokens":          r.TotalTokens,
		}
	}

	uncachedTotal := totalPrompt - totalCached
	if uncachedTotal < 0 {
		uncachedTotal = 0
	}

	pricing := loadAIPricing(h.db.WithContext(ctx))
	inputCost := (float64(uncachedTotal) / 1_000_000.0) * pricing.InputPricePerMillion
	cachedCost := (float64(totalCached) / 1_000_000.0) * pricing.CachedInputPricePerMillion
	outputCost := (float64(totalCompletion) / 1_000_000.0) * pricing.OutputPricePerMillion
	totalCost := inputCost + cachedCost + outputCost

	c.JSON(http.StatusOK, gin.H{
		"summary": gin.H{
			"call_count":            totalCalls,
			"failed_count":          totalFailed,
			"prompt_tokens":         totalPrompt,
			"cached_tokens":         totalCached,
			"uncached_input_tokens": uncachedTotal,
			"completion_tokens":     totalCompletion,
			"total_tokens":          totalTokens,
		},
		"by_scene": byScene,
		"pricing": gin.H{
			"input_price_per_million":        pricing.InputPricePerMillion,
			"cached_input_price_per_million": pricing.CachedInputPricePerMillion,
			"output_price_per_million":       pricing.OutputPricePerMillion,
			"updated_at":                     pricing.UpdatedAt,
		},
		"cost_rmb": gin.H{
			"input":        roundRMB(inputCost),
			"cached_input": roundRMB(cachedCost),
			"output":       roundRMB(outputCost),
			"total":        roundRMB(totalCost),
		},
	})
}

type updateAIPricingReq struct {
	InputPricePerMillion       float64 `json:"input_price_per_million"`
	CachedInputPricePerMillion float64 `json:"cached_input_price_per_million"`
	OutputPricePerMillion      float64 `json:"output_price_per_million"`
}

// UpdateAIPricing updates RMB unit prices per 1M tokens.
func (h *AdminHandler) UpdateAIPricing(c *gin.Context) {
	var req updateAIPricingReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的单价参数"})
		return
	}
	if req.InputPricePerMillion < 0 || req.CachedInputPricePerMillion < 0 || req.OutputPricePerMillion < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "单价不能为负数"})
		return
	}

	setting := model.AIPricingSetting{
		ID:                         1,
		InputPricePerMillion:       req.InputPricePerMillion,
		CachedInputPricePerMillion: req.CachedInputPricePerMillion,
		OutputPricePerMillion:      req.OutputPricePerMillion,
		UpdatedAt:                  time.Now(),
	}
	if err := h.db.WithContext(c.Request.Context()).Save(&setting).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存单价配置失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "AI 计费单价已保存",
		"pricing": setting,
	})
}

type updateAdminProfileReq struct {
	Nickname      string `json:"nickname" binding:"required"`
	MajorID       *uint  `json:"major_id"`
	CustomCollege string `json:"custom_college"`
	CustomMajor   string `json:"custom_major"`
	Grade         int    `json:"grade"`
}

// UpdateMyProfile updates the currently authenticated admin's own profile,
// allowing admin-exclusive custom college and major overrides.
func (h *AdminHandler) UpdateMyProfile(c *gin.Context) {
	var req updateAdminProfileReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的账户设置信息"})
		return
	}

	nickname, nickErr := validateNickname(req.Nickname)
	if nickErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": nickErr})
		return
	}
	if req.Grade < 0 || req.Grade > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择有效的年级（未设置、大一至大四或已毕业）"})
		return
	}

	customCollege := strings.TrimSpace(req.CustomCollege)
	customMajor := strings.TrimSpace(req.CustomMajor)
	if len([]rune(customCollege)) > 64 || len([]rune(customMajor)) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "自定义学院或专业名称不能超过 64 个字符"})
		return
	}

	user := middleware.CurrentUser(c)
	updates := map[string]any{
		"nickname":       nickname,
		"custom_college": customCollege,
		"custom_major":   customMajor,
		"grade":          req.Grade,
	}

	var resolvedMajor *model.Major
	if req.MajorID != nil && *req.MajorID > 0 {
		var major model.Major
		if err := h.db.WithContext(c.Request.Context()).First(&major, *req.MajorID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "所选专业不存在"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "查询专业信息失败"})
			return
		}
		resolvedMajor = &major
		updates["major_id"] = major.ID
	} else {
		updates["major_id"] = nil
	}

	if err := h.db.WithContext(c.Request.Context()).Model(user).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存账户设置失败"})
		return
	}

	user.Nickname = nickname
	user.CustomCollege = customCollege
	user.CustomMajor = customMajor
	user.Grade = req.Grade
	if resolvedMajor != nil {
		id := resolvedMajor.ID
		user.MajorID = &id
		user.Major = resolvedMajor
	} else {
		user.MajorID = nil
		user.Major = nil
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "账户设置已保存",
		"user":    userDTO(user),
	})
}

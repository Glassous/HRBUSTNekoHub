package handler

import (
	"errors"
	"fmt"
	"hrbust-nekohub/internal/audit"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/moderation"
	"hrbust-nekohub/internal/notification"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var allowedCommentReportReasons = map[string]bool{
	"abuse":      true,
	"spam":       true,
	"illegal":    true,
	"misleading": true,
	"other":      true,
}

type CommentHandler struct {
	db                *gorm.DB
	modSvc            *moderation.Service
	autoHideThreshold int
	audit             *audit.Recorder
	notifSvc          *notification.Service
}

func NewCommentHandler(db *gorm.DB) *CommentHandler {
	return &CommentHandler{db: db, autoHideThreshold: 3}
}

func (h *CommentHandler) WithModeration(modSvc *moderation.Service, threshold int) *CommentHandler {
	h.modSvc = modSvc
	h.autoHideThreshold = threshold
	return h
}

func (h *CommentHandler) WithAudit(rec *audit.Recorder) *CommentHandler {
	h.audit = rec
	return h
}

func (h *CommentHandler) WithNotification(svc *notification.Service) *CommentHandler {
	h.notifSvc = svc
	return h
}

func applyCommentVisibility(q *gorm.DB, user *model.User) *gorm.DB {
	if user != nil {
		return q.Where("(status = ? OR (status = ? AND user_id = ?))", model.CommentStatusActive, model.CommentStatusHidden, user.ID)
	}
	return q.Where("status = ?", model.CommentStatusActive)
}

type commentDTO struct {
	ID               uint         `json:"id"`
	MaterialID       uint         `json:"material_id"`
	UserID           uint         `json:"user_id"`
	UserNickname     string       `json:"user_nickname"`
	UserAvatarURL    string       `json:"user_avatar_url,omitempty"`
	UserBadge        string       `json:"user_badge"`
	UserBadgeKind     string       `json:"user_badge_kind"`
	UserIsContributor bool         `json:"user_is_contributor"`
	UserRole          string       `json:"user_role,omitempty"`
	IsUploader       bool         `json:"is_uploader"`
	RootID           *uint        `json:"root_id,omitempty"`
	ParentID         *uint        `json:"parent_id,omitempty"`
	ReplyToUserID    *uint        `json:"reply_to_user_id,omitempty"`
	ReplyToNickname  string       `json:"reply_to_nickname,omitempty"`
	Content          string       `json:"content"`
	Status           string       `json:"status,omitempty"`
	ModerationSource string       `json:"moderation_source,omitempty"`
	ModerationReason string       `json:"moderation_reason,omitempty"`
	HiddenBy         *uint        `json:"hidden_by,omitempty"`
	LikeCount        int64        `json:"like_count"`
	ReplyCount       int64        `json:"reply_count"`
	FavoriteCount    int64        `json:"favorite_count"`
	ShareCount       int64        `json:"share_count"`
	LikedByMe        bool         `json:"liked_by_me"`
	FavoritedByMe    bool         `json:"favorited_by_me"`
	CreatedAt        time.Time    `json:"created_at"`
	PreviewReplies   []commentDTO `json:"preview_replies,omitempty"`
}

func toCommentDTO(c *model.Comment, uploaderID uint) commentDTO {
	dto := commentDTO{
		ID:               c.ID,
		MaterialID:       c.MaterialID,
		UserID:           c.UserID,
		UserNickname:     c.User.Nickname,
		UserAvatarURL:    c.User.AvatarURL(),
		UserBadge:        c.User.BadgeLabel(),
		UserBadgeKind:     c.User.BadgeKind(),
		UserIsContributor: c.User.IsEffectiveContributor(),
		UserRole:          c.User.Role,
		IsUploader:       c.UserID == uploaderID,
		RootID:           c.RootID,
		ParentID:         c.ParentID,
		ReplyToUserID:    c.ReplyToUserID,
		Content:          c.Content,
		Status:           c.Status,
		ModerationSource: c.ModerationSource,
		ModerationReason: c.ModerationReason,
		HiddenBy:         c.HiddenBy,
		LikeCount:        c.LikeCount,
		ReplyCount:       c.ReplyCount,
		FavoriteCount:    c.FavoriteCount,
		ShareCount:       c.ShareCount,
		CreatedAt:        c.CreatedAt,
	}
	if c.ReplyToUser != nil {
		dto.ReplyToNickname = c.ReplyToUser.Nickname
	}
	return dto
}

func (h *CommentHandler) attachCommentUserStates(c *gin.Context, dtos []*commentDTO) {
	user := middleware.CurrentUser(c)
	if user == nil || len(dtos) == 0 || h.db == nil {
		return
	}
	ids := make([]uint, 0, len(dtos))
	for _, d := range dtos {
		ids = append(ids, d.ID)
	}

	var likes []model.CommentLike
	_ = h.db.Where("user_id = ? AND comment_id IN ?", user.ID, ids).Find(&likes).Error
	likedSet := make(map[uint]bool, len(likes))
	for _, l := range likes {
		likedSet[l.CommentID] = true
	}

	var favs []model.CommentFavorite
	_ = h.db.Where("user_id = ? AND comment_id IN ?", user.ID, ids).Find(&favs).Error
	favSet := make(map[uint]bool, len(favs))
	for _, f := range favs {
		favSet[f.CommentID] = true
	}

	for _, d := range dtos {
		d.LikedByMe = likedSet[d.ID]
		d.FavoritedByMe = favSet[d.ID]
	}
}

func (h *CommentHandler) ListByMaterial(c *gin.Context) {
	materialID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}

	var mat model.Material
	if err := h.db.Select("id, uploader_id, status").Where("id = ? AND status = ?", materialID, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	sortBy := strings.TrimSpace(c.DefaultQuery("sort", "hot"))

	user := middleware.CurrentUser(c)
	query := applyCommentVisibility(
		h.db.Model(&model.Comment{}).Where("material_id = ? AND root_id IS NULL", mat.ID),
		user,
	)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询评论总数失败"})
		return
	}

	orderClause := "like_count DESC, reply_count DESC, created_at DESC"
	if sortBy == "latest" {
		orderClause = "created_at DESC"
	}

	var roots []model.Comment
	if err := query.Preload("User").
		Order(orderClause).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&roots).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载评论失败"})
		return
	}

	items := make([]commentDTO, 0, len(roots))
	rootIDs := make([]uint, 0, len(roots))
	for i := range roots {
		items = append(items, toCommentDTO(&roots[i], mat.UploaderID))
		rootIDs = append(rootIDs, roots[i].ID)
	}

	if len(rootIDs) > 0 {
		var allReplies []model.Comment
		_ = applyCommentVisibility(h.db.Where("root_id IN ?", rootIDs), user).
			Preload("User").Preload("ReplyToUser").
			Order("like_count DESC, created_at ASC").
			Find(&allReplies).Error

		byRoot := make(map[uint][]commentDTO)
		for i := range allReplies {
			r := &allReplies[i]
			if r.RootID == nil {
				continue
			}
			if len(byRoot[*r.RootID]) < 2 {
				byRoot[*r.RootID] = append(byRoot[*r.RootID], toCommentDTO(r, mat.UploaderID))
			}
		}
		for i := range items {
			items[i].PreviewReplies = byRoot[items[i].ID]
		}
	}

	ptrs := make([]*commentDTO, 0, len(items)*3)
	for i := range items {
		ptrs = append(ptrs, &items[i])
		for j := range items[i].PreviewReplies {
			ptrs = append(ptrs, &items[i].PreviewReplies[j])
		}
	}
	h.attachCommentUserStates(c, ptrs)

	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *CommentHandler) ListReplies(c *gin.Context) {
	rootID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}

	user := middleware.CurrentUser(c)
	var root model.Comment
	if err := applyCommentVisibility(h.db.Where("id = ?", rootID), user).First(&root).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或已被删除"})
		return
	}

	var mat model.Material
	_ = h.db.Select("id, uploader_id").First(&mat, root.MaterialID).Error

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}

	query := applyCommentVisibility(
		h.db.Model(&model.Comment{}).Where("root_id = ?", root.ID),
		user,
	)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询回复总数失败"})
		return
	}

	var rows []model.Comment
	if err := query.Preload("User").Preload("ReplyToUser").
		Order("created_at ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载回复失败"})
		return
	}

	items := make([]commentDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toCommentDTO(&rows[i], mat.UploaderID))
	}
	ptrs := make([]*commentDTO, 0, len(items))
	for i := range items {
		ptrs = append(ptrs, &items[i])
	}
	h.attachCommentUserStates(c, ptrs)

	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

type createCommentReq struct {
	Content  string `json:"content" binding:"required"`
	ParentID *uint  `json:"parent_id"`
}

func validateCommentContent(raw string) (string, string) {
	content := strings.TrimSpace(raw)
	length := len([]rune(content))
	if length < 1 || length > 1000 {
		return "", "评论内容需在 1 到 1000 个字符之间"
	}
	return content, ""
}

func (h *CommentHandler) Create(c *gin.Context) {
	materialID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	var req createCommentReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入评论内容"})
		return
	}
	content, contentErr := validateCommentContent(req.Content)
	if contentErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": contentErr})
		return
	}

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", materialID, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	user := middleware.CurrentUser(c)
	comment := model.Comment{
		MaterialID: mat.ID,
		UserID:     user.ID,
		Content:    content,
		Status:     model.CommentStatusActive,
	}

	if user.Role != model.RoleAdmin && h.modSvc != nil {
		outcome := h.modSvc.EvaluateBeforeCreate(c.Request.Context(), content)
		switch outcome.Decision {
		case moderation.DecisionReject:
			c.JSON(http.StatusBadRequest, gin.H{
				"error": fmt.Sprintf("评论未通过安全审核（%s），无法发送", outcome.Reason),
			})
			return
		case moderation.DecisionRetry:
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "评论审核服务响应超时，本次未发布，请稍后重新发送",
			})
			return
		case moderation.DecisionHide:
			now := time.Now()
			comment.Status = model.CommentStatusHidden
			comment.ModerationSource = "auto_api"
			comment.ModerationReason = outcome.Reason
			comment.AutoHiddenAt = &now
		}
	}

	if req.ParentID != nil && *req.ParentID > 0 {
		var parent model.Comment
		if err := h.db.Preload("User").
			Where("id = ? AND material_id = ? AND status = ?", *req.ParentID, mat.ID, model.CommentStatusActive).
			First(&parent).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "被回复的评论不存在或已被删除"})
			return
		}
		if parent.RootID != nil {
			comment.RootID = parent.RootID
		} else {
			pid := parent.ID
			comment.RootID = &pid
		}
		pid := parent.ID
		comment.ParentID = &pid
		replyUID := parent.UserID
		comment.ReplyToUserID = &replyUID
		comment.ReplyToUser = &parent.User
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&comment).Error; err != nil {
			return err
		}
		if comment.Status == model.CommentStatusActive {
			if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).
				Update("comment_count", gorm.Expr("comment_count + 1")).Error; err != nil {
				return err
			}
			if comment.RootID != nil {
				if err := tx.Model(&model.Comment{}).Where("id = ?", *comment.RootID).
					Update("reply_count", gorm.Expr("reply_count + 1")).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "发表评论失败"})
		return
	}

	if comment.Status == model.CommentStatusActive && h.notifSvc != nil {
		h.notifSvc.NotifyMaterialCommented(c.Request.Context(), *user, mat, comment, comment.ReplyToUserID)
	}

	comment.User = *user
	c.JSON(http.StatusCreated, gin.H{"item": toCommentDTO(&comment, mat.UploaderID)})
}

// softDeleteCommentTx marks a comment (and any nested replies when deleting a root
// comment) as deleted, reconciles parent/material counters across SQLite and
// PostgreSQL, and closes any pending comment reports targeting affected comments.
func softDeleteCommentTx(tx *gorm.DB, comment *model.Comment, handledBy uint, reportNote string) error {
	now := time.Now()
	affectedIDs := []uint{comment.ID}

	if comment.Status == model.CommentStatusActive || comment.Status == model.CommentStatusHidden {
		prevStatus := comment.Status
		res := tx.Model(&model.Comment{}).
			Where("id = ? AND status = ?", comment.ID, prevStatus).
			Update("status", model.CommentStatusDeleted)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			var decrement int64
			if prevStatus == model.CommentStatusActive {
				decrement = 1
			}
			if comment.RootID == nil {
				var childIDs []uint
				if err := tx.Model(&model.Comment{}).
					Where("root_id = ? AND status IN ?", comment.ID, []string{model.CommentStatusActive, model.CommentStatusHidden}).
					Pluck("id", &childIDs).Error; err != nil {
					return err
				}
				if len(childIDs) > 0 {
					var activeChildCount int64
					_ = tx.Model(&model.Comment{}).
						Where("id IN ? AND status = ?", childIDs, model.CommentStatusActive).
						Count(&activeChildCount).Error
					if err := tx.Model(&model.Comment{}).
						Where("id IN ? AND status IN ?", childIDs, []string{model.CommentStatusActive, model.CommentStatusHidden}).
						Update("status", model.CommentStatusDeleted).Error; err != nil {
						return err
					}
					decrement += activeChildCount
					affectedIDs = append(affectedIDs, childIDs...)
				}
			} else if prevStatus == model.CommentStatusActive {
				if err := tx.Model(&model.Comment{}).Where("id = ?", *comment.RootID).
					Update("reply_count", gorm.Expr("CASE WHEN reply_count > 1 THEN reply_count - 1 ELSE 0 END")).Error; err != nil {
					return err
				}
			}
			if decrement > 0 {
				if err := tx.Model(&model.Material{}).Where("id = ?", comment.MaterialID).
					Update("comment_count", gorm.Expr("CASE WHEN comment_count > ? THEN comment_count - ? ELSE 0 END", decrement, decrement)).Error; err != nil {
					return err
				}
			}
		}
	}

	if err := tx.Model(&model.Report{}).
		Where("target_type = ? AND comment_id IN ? AND status = ?", model.ReportTargetComment, affectedIDs, model.ReportStatusPending).
		Updates(map[string]any{
			"status":        model.ReportStatusResolvedDeleted,
			"handled_by":    handledBy,
			"handled_at":    &now,
			"admin_note":    reportNote,
			"appeal_status": gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_status END", model.AppealStatusPending, model.AppealStatusRejected),
			"appeal_note":   gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_note END", model.AppealStatusPending, reportNote),
		}).Error; err != nil {
		return err
	}
	var opName string
	if handledBy > 0 {
		_ = tx.Model(&model.User{}).Where("id = ?", handledBy).Pluck("nickname", &opName).Error
	}
	var opPtr *uint
	if handledBy > 0 {
		opPtr = &handledBy
	}
	return moderation.RecordModerationLogTx(tx, model.ModerationTargetComment, comment.ID, comment.Content, model.ModerationActionDelete, opPtr, opName, model.ModerationSourceAdminManual, reportNote)
}

func (h *CommentHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var comment model.Comment
	if err := h.db.First(&comment, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		return
	}
	if comment.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "只能删除自己的评论"})
		return
	}
	if comment.Status == model.CommentStatusDeleted {
		c.JSON(http.StatusOK, gin.H{"message": "评论已删除"})
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		return softDeleteCommentTx(tx, &comment, user.ID, "评论已删除，相关举报同步关闭")
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除评论失败"})
		return
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.comment.delete",
		Result:      "success",
		TargetType:  "comment",
		TargetID:    comment.ID,
		TargetLabel: comment.Content,
	})

	c.JSON(http.StatusOK, gin.H{"message": "评论已删除"})
}

func (h *CommentHandler) Report(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	var req reportReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择举报原因"})
		return
	}
	reasonType := strings.TrimSpace(req.ReasonType)
	if !allowedCommentReportReasons[reasonType] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的举报原因类型"})
		return
	}

	var comment model.Comment
	if err := h.db.Where("id = ? AND status = ?", id, model.CommentStatusActive).First(&comment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或已被删除"})
		return
	}

	user := middleware.CurrentUser(c)
	var pendingDup int64
	if err := h.db.Model(&model.Report{}).
		Where("target_type = ? AND comment_id = ? AND reporter_id = ? AND status = ?", model.ReportTargetComment, comment.ID, user.ID, model.ReportStatusPending).
		Count(&pendingDup).Error; err == nil && pendingDup > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "你已举报过该评论，请等待管理员处理"})
		return
	}

	var mat model.Material
	_ = h.db.Select("id, title").First(&mat, comment.MaterialID).Error

	commentID := comment.ID
	report := model.Report{
		TargetType:     model.ReportTargetComment,
		MaterialID:     comment.MaterialID,
		CommentID:      &commentID,
		TargetAuthorID: comment.UserID,
		TargetTitle:    mat.Title,
		TargetSnippet:  comment.Content,
		ReporterID:     user.ID,
		ReasonType:     reasonType,
		Detail:         strings.TrimSpace(req.Detail),
		Status:         model.ReportStatusPending,
	}
	if err := h.db.Create(&report).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交举报失败"})
		return
	}

	autoHidden := false
	if !comment.AutoHideImmune && h.autoHideThreshold > 0 {
		var distinctReporters int64
		if err := h.db.Model(&model.Report{}).
			Where("target_type = ? AND comment_id = ? AND status = ?", model.ReportTargetComment, comment.ID, model.ReportStatusPending).
			Distinct("reporter_id").
			Count(&distinctReporters).Error; err == nil && distinctReporters >= int64(h.autoHideThreshold) {
			reason := fmt.Sprintf("收到 %d 名用户举报，已自动隐藏等待审核", distinctReporters)
			if err := moderation.HideCommentTx(h.db, comment.ID, "report_threshold", reason); err == nil {
				autoHidden = true
			}
		}
	}

	if h.modSvc != nil {
		h.modSvc.ReviewReportAsync(report.ID)
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.report.submit",
		Result:      "success",
		TargetType:  "report",
		TargetID:    report.ID,
		TargetLabel: comment.Content,
		Detail: map[string]any{
			"target_type": "comment",
			"target_id":   comment.ID,
			"reason_type": reasonType,
		},
	})

	c.JSON(http.StatusCreated, gin.H{
		"message":     "举报已提交，感谢反馈",
		"report_id":   report.ID,
		"auto_hidden": autoHidden,
	})
}

func (h *CommentHandler) ToggleLike(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var comment model.Comment
	if err := h.db.Where("id = ? AND status = ?", id, model.CommentStatusActive).First(&comment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或已被删除"})
		return
	}

	var liked bool
	var likeCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.CommentLike
		err := tx.Where("user_id = ? AND comment_id = ?", user.ID, comment.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).
				Update("like_count", gorm.Expr("GREATEST(0, like_count - 1)")).Error; err != nil {
				return err
			}
			liked = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.CommentLike{UserID: user.ID, CommentID: comment.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).
				Update("like_count", gorm.Expr("like_count + 1")).Error; err != nil {
				return err
			}
			liked = true
		} else {
			return err
		}
		return tx.Model(&model.Comment{}).Where("id = ?", comment.ID).Select("like_count").Scan(&likeCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "点赞操作失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"liked": liked, "like_count": likeCount})
}

func (h *CommentHandler) ToggleFavorite(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var comment model.Comment
	if err := h.db.Where("id = ? AND status = ?", id, model.CommentStatusActive).First(&comment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或已被删除"})
		return
	}

	var favorited bool
	var favCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.CommentFavorite
		err := tx.Where("user_id = ? AND comment_id = ?", user.ID, comment.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).
				Update("favorite_count", gorm.Expr("GREATEST(0, favorite_count - 1)")).Error; err != nil {
				return err
			}
			favorited = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.CommentFavorite{UserID: user.ID, CommentID: comment.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Comment{}).Where("id = ?", comment.ID).
				Update("favorite_count", gorm.Expr("favorite_count + 1")).Error; err != nil {
				return err
			}
			favorited = true
		} else {
			return err
		}
		return tx.Model(&model.Comment{}).Where("id = ?", comment.ID).Select("favorite_count").Scan(&favCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "收藏评论失败"})
		return
	}

	if favorited && h.notifSvc != nil {
		var mat model.Material
		_ = h.db.Select("id, title").First(&mat, comment.MaterialID).Error
		h.notifSvc.NotifyCommentFavorited(c.Request.Context(), *user, comment, mat.Title)
	}

	c.JSON(http.StatusOK, gin.H{"favorited": favorited, "favorite_count": favCount})
}

func (h *CommentHandler) Share(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}

	var comment model.Comment
	if err := h.db.Where("id = ? AND status = ?", id, model.CommentStatusActive).First(&comment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或已被删除"})
		return
	}

	_ = h.db.Model(&model.Comment{}).Where("id = ?", comment.ID).
		Update("share_count", gorm.Expr("share_count + 1")).Error

	var shareCount int64
	_ = h.db.Model(&model.Comment{}).Where("id = ?", comment.ID).Select("share_count").Scan(&shareCount).Error

	c.JSON(http.StatusOK, gin.H{"share_count": shareCount, "comment_id": comment.ID, "material_id": comment.MaterialID})
}

func (h *CommentHandler) ListMyFavorites(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.Comment
	if err := h.db.Model(&model.Comment{}).
		Joins("JOIN comment_favorites cf ON cf.comment_id = comments.id").
		Joins("JOIN materials m ON m.id = comments.material_id").
		Where("cf.user_id = ? AND comments.status = ? AND m.status = ?", user.ID, model.CommentStatusActive, model.MaterialStatusActive).
		Preload("User").Preload("ReplyToUser").Preload("Material").
		Order("cf.created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取收藏的评论失败"})
		return
	}

	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		r := rows[i]
		items = append(items, gin.H{
			"id":              r.ID,
			"material_id":     r.MaterialID,
			"material_title":  r.Material.Title,
			"user_id":         r.UserID,
			"user_nickname":   r.User.Nickname,
			"user_avatar_url": r.User.AvatarURL(),
			"user_badge":      r.User.BadgeLabel(),
			"user_badge_kind": r.User.BadgeKind(),
			"user_role":       r.User.Role,
			"content":         r.Content,
			"like_count":      r.LikeCount,
			"favorite_count":  r.FavoriteCount,
			"created_at":      r.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *CommentHandler) ListMyLikes(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.Comment
	if err := h.db.Model(&model.Comment{}).
		Joins("JOIN comment_likes cl ON cl.comment_id = comments.id").
		Joins("JOIN materials m ON m.id = comments.material_id").
		Where("cl.user_id = ? AND comments.status = ? AND m.status = ?", user.ID, model.CommentStatusActive, model.MaterialStatusActive).
		Preload("User").Preload("ReplyToUser").Preload("Material").
		Order("cl.created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取点赞的评论失败"})
		return
	}

	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		r := rows[i]
		items = append(items, gin.H{
			"id":              r.ID,
			"material_id":     r.MaterialID,
			"material_title":  r.Material.Title,
			"user_id":         r.UserID,
			"user_nickname":   r.User.Nickname,
			"user_avatar_url": r.User.AvatarURL(),
			"user_badge":      r.User.BadgeLabel(),
			"user_badge_kind": r.User.BadgeKind(),
			"user_role":       r.User.Role,
			"content":         r.Content,
			"like_count":      r.LikeCount,
			"favorite_count":  r.FavoriteCount,
			"created_at":      r.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

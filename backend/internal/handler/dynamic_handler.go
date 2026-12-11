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

type DynamicHandler struct {
	db       *gorm.DB
	modSvc   *moderation.Service
	audit    *audit.Recorder
	notifSvc *notification.Service
}

func NewDynamicHandler(db *gorm.DB) *DynamicHandler {
	return &DynamicHandler{db: db}
}

func (h *DynamicHandler) WithModeration(modSvc *moderation.Service) *DynamicHandler {
	h.modSvc = modSvc
	return h
}

func (h *DynamicHandler) WithAudit(rec *audit.Recorder) *DynamicHandler {
	h.audit = rec
	return h
}

func (h *DynamicHandler) WithNotification(svc *notification.Service) *DynamicHandler {
	h.notifSvc = svc
	return h
}

type dynamicMaterialRef struct {
	ID         uint   `json:"id"`
	Title      string `json:"title"`
	CourseName string `json:"course_name"`
	MajorName  string `json:"major_name"`
	FileExt    string `json:"file_ext"`
	FileSize   int64  `json:"file_size"`
	IsOutdated bool   `json:"is_outdated"`
	Available  bool   `json:"available"`
}

type dynamicDTO struct {
	ID                  uint                `json:"id"`
	UserID              uint                `json:"user_id"`
	UserNickname        string              `json:"user_nickname"`
	UserAvatarURL       string              `json:"user_avatar_url,omitempty"`
	UserBadge           string              `json:"user_badge"`
	UserBadgeKind       string              `json:"user_badge_kind"`
	UserIsContributor   bool                `json:"user_is_contributor"`
	UserRole            string              `json:"user_role,omitempty"`
	MajorID             *uint               `json:"major_id,omitempty"`
	MajorName           string              `json:"major_name,omitempty"`
	College             string              `json:"college,omitempty"`
	CourseName          string              `json:"course_name,omitempty"`
	MaterialID          *uint               `json:"material_id,omitempty"`
	Material            *dynamicMaterialRef `json:"material,omitempty"`
	MaterialUnavailable bool                `json:"material_unavailable"`
	Content             string              `json:"content"`
	Tags                []string            `json:"tags"`
	LikeCount           int64               `json:"like_count"`
	CommentCount        int64               `json:"comment_count"`
	ShareCount          int64               `json:"share_count"`
	LikedByMe           bool                `json:"liked_by_me"`
	Status              string              `json:"status"`
	ModerationSource    string              `json:"moderation_source,omitempty"`
	HiddenReason        string              `json:"hidden_reason,omitempty"`
	HiddenAt            *time.Time          `json:"hidden_at,omitempty"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
}

func toDynamicDTO(d *model.DynamicPost) dynamicDTO {
	dto := dynamicDTO{
		ID:               d.ID,
		UserID:           d.UserID,
		UserNickname:     d.User.Nickname,
		UserAvatarURL:    d.User.AvatarURL(),
		UserBadge:        d.User.BadgeLabel(),
		UserBadgeKind:    d.User.BadgeKind(),
		UserIsContributor: d.User.IsEffectiveContributor(),
		UserRole:         d.User.Role,
		MajorID:          d.MajorID,
		CourseName:       d.CourseName,
		MaterialID:       d.MaterialID,
		Content:          d.Content,
		Tags:             splitTags(d.Tags),
		LikeCount:        d.LikeCount,
		CommentCount:     d.CommentCount,
		ShareCount:       d.ShareCount,
		Status:           d.Status,
		ModerationSource: d.ModerationSource,
		HiddenReason:     d.HiddenReason,
		HiddenAt:         d.HiddenAt,
		CreatedAt:        d.CreatedAt,
		UpdatedAt:        d.UpdatedAt,
	}
	if d.Major != nil {
		dto.MajorName = d.Major.Name
		dto.College = d.Major.College
	}
	if d.MaterialID != nil {
		if d.Material != nil && d.Material.ID > 0 && d.Material.Status == model.MaterialStatusActive {
			dto.Material = &dynamicMaterialRef{
				ID:         d.Material.ID,
				Title:      d.Material.Title,
				CourseName: d.Material.CourseName,
				MajorName:  d.Material.Major.Name,
				FileExt:    d.Material.FileExt,
				FileSize:   d.Material.FileSize,
				IsOutdated: d.Material.IsOutdated,
				Available:  true,
			}
		} else {
			dto.MaterialUnavailable = true
		}
	}
	return dto
}

func attachDynamicUserStates(db *gorm.DB, c *gin.Context, items []dynamicDTO) {
	user := middleware.CurrentUser(c)
	if user == nil || len(items) == 0 || db == nil {
		return
	}
	ids := make([]uint, 0, len(items))
	for i := range items {
		ids = append(ids, items[i].ID)
	}
	var likes []model.DynamicLike
	_ = db.Where("user_id = ? AND dynamic_id IN ?", user.ID, ids).Find(&likes).Error
	likedSet := make(map[uint]bool, len(likes))
	for _, l := range likes {
		likedSet[l.DynamicID] = true
	}
	for i := range items {
		items[i].LikedByMe = likedSet[items[i].ID]
	}
}

func hydrateDynamicsList(db *gorm.DB, c *gin.Context, rows []model.DynamicPost) []dynamicDTO {
	items := make([]dynamicDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toDynamicDTO(&rows[i]))
	}
	attachDynamicUserStates(db, c, items)
	return items
}

func (h *DynamicHandler) hydrateDynamics(c *gin.Context, rows []model.DynamicPost) []dynamicDTO {
	return hydrateDynamicsList(h.db, c, rows)
}

func (h *DynamicHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}

	userIDStr := strings.TrimSpace(c.Query("user_id"))
	majorIDStr := strings.TrimSpace(c.Query("major_id"))
	course := strings.TrimSpace(c.Query("course"))
	tag := strings.TrimSpace(c.Query("tag"))
	sortBy := strings.TrimSpace(c.Query("sort"))
	q := strings.TrimSpace(c.Query("q"))

	query := h.db.Model(&model.DynamicPost{}).Where("status = ?", model.DynamicStatusActive)
	if userIDStr != "" {
		if uid, err := strconv.ParseUint(userIDStr, 10, 64); err == nil && uid > 0 {
			viewer := middleware.CurrentUser(c)
			if viewer == nil || viewer.ID != uint(uid) {
				var targetUser model.User
				if err := h.db.Select("id, allow_space_view, show_dynamics").First(&targetUser, uid).Error; err == nil {
					if !targetUser.AllowSpaceView || !targetUser.ShowDynamics {
						c.JSON(http.StatusOK, gin.H{
							"items":     []dynamicDTO{},
							"total":     0,
							"page":      page,
							"page_size": pageSize,
						})
						return
					}
				}
			}
			query = query.Where("user_id = ?", uid)
		}
	}
	if majorIDStr != "" {
		if mid, err := strconv.ParseUint(majorIDStr, 10, 64); err == nil && mid > 0 {
			query = query.Where("major_id = ?", mid)
		}
	}
	if course != "" {
		query = query.Where("LOWER(TRIM(course_name)) = LOWER(TRIM(?))", course)
	}
	if tag != "" {
		query = query.Where("(',' || tags || ',') LIKE ?", "%,"+escapeLike(tag)+",%")
	}
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(LOWER(content) LIKE LOWER(?) OR LOWER(course_name) LIKE LOWER(?))", like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询动态总数失败"})
		return
	}

	orderClause := "created_at DESC"
	if sortBy == "hot" {
		orderClause = "(like_count * 2 + comment_count * 3 + share_count) DESC, created_at DESC"
	}

	var rows []model.DynamicPost
	if err := query.Preload("User").Preload("Major").Preload("Material").Preload("Material.Major").
		Order(orderClause).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载校园动态失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":     h.hydrateDynamics(c, rows),
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *DynamicHandler) Get(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
		return
	}

	var dyn model.DynamicPost
	if err := h.db.Preload("User").Preload("Major").Preload("Material").Preload("Material.Major").
		First(&dyn, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或已被删除"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载动态失败"})
		return
	}

	viewer := middleware.CurrentUser(c)
	isOwnerOrAdmin := viewer != nil && (viewer.ID == dyn.UserID || viewer.Role == model.RoleAdmin)
	if dyn.Status == model.DynamicStatusDeleted || (dyn.Status == model.DynamicStatusHidden && !isOwnerOrAdmin) {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}

	dtos := h.hydrateDynamics(c, []model.DynamicPost{dyn})
	c.JSON(http.StatusOK, gin.H{"item": dtos[0]})
}

func (h *DynamicHandler) ListMine(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.DynamicPost
	if err := h.db.Preload("User").Preload("Major").Preload("Material").Preload("Material.Major").
		Where("user_id = ? AND status != ?", user.ID, model.DynamicStatusDeleted).
		Order("created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取我的动态失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": h.hydrateDynamics(c, rows)})
}

type createDynamicReq struct {
	Content    string   `json:"content" binding:"required"`
	MajorID    *uint    `json:"major_id"`
	CourseName string   `json:"course_name"`
	MaterialID *uint    `json:"material_id"`
	Tags       []string `json:"tags"`
}

func (h *DynamicHandler) Create(c *gin.Context) {
	var req createDynamicReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入动态内容"})
		return
	}
	content := strings.TrimSpace(req.Content)
	contentLen := len([]rune(content))
	if contentLen < 1 || contentLen > 800 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "动态内容需在 1 到 800 个字符之间"})
		return
	}

	courseName := trimRunes(req.CourseName, 120)
	tags := normalizeTags(req.Tags)

	var major *model.Major
	if req.MajorID != nil && *req.MajorID > 0 {
		var m model.Major
		if err := h.db.First(&m, *req.MajorID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "所选专业不存在"})
			return
		}
		major = &m
	}

	var linkedMat *model.Material
	if req.MaterialID != nil && *req.MaterialID > 0 {
		var mat model.Material
		if err := h.db.Preload("Major").Where("id = ? AND status = ?", *req.MaterialID, model.MaterialStatusActive).First(&mat).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "关联的资料不存在或暂不可见"})
			return
		}
		linkedMat = &mat
		if courseName == "" {
			courseName = mat.CourseName
		}
		if req.MajorID == nil && mat.MajorID != nil {
			req.MajorID = mat.MajorID
			major = mat.Major
		}
	}

	user := middleware.CurrentUser(c)
	dyn := model.DynamicPost{
		UserID:     user.ID,
		Content:    content,
		MajorID:    req.MajorID,
		CourseName: courseName,
		MaterialID: req.MaterialID,
		Tags:       strings.Join(tags, ","),
		Status:     model.DynamicStatusActive,
	}

	if user.Role != model.RoleAdmin && h.modSvc != nil {
		outcome := h.modSvc.EvaluateBeforeCreate(c.Request.Context(), content)
		switch outcome.Decision {
		case moderation.DecisionReject:
			c.JSON(http.StatusBadRequest, gin.H{
				"error": fmt.Sprintf("动态未通过安全审核（%s），无法发布", outcome.Reason),
			})
			return
		case moderation.DecisionRetry:
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "动态审核服务响应超时，本次未发布，请稍后重新发送",
			})
			return
		case moderation.DecisionHide:
			now := time.Now()
			dyn.Status = model.DynamicStatusHidden
			dyn.ModerationSource = model.ModerationSourceAutoAPI
			dyn.HiddenReason = outcome.Reason
			dyn.HiddenAt = &now
		}
	}

	if err := h.db.Create(&dyn).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "发布动态失败"})
		return
	}

	dyn.User = *user
	dyn.Major = major
	dyn.Material = linkedMat
	c.JSON(http.StatusCreated, gin.H{"item": toDynamicDTO(&dyn)})
}

func softDeleteDynamicTx(tx *gorm.DB, dyn *model.DynamicPost, operatorID uint, operatorName, reason string) error {
	if dyn == nil || dyn.Status == model.DynamicStatusDeleted {
		return nil
	}
	now := time.Now()
	res := tx.Model(&model.DynamicPost{}).
		Where("id = ? AND status != ?", dyn.ID, model.DynamicStatusDeleted).
		Updates(map[string]any{
			"status":        model.DynamicStatusDeleted,
			"hidden_reason": "",
			"hidden_at":     nil,
			"hidden_by":     nil,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return nil
	}
	if err := tx.Model(&model.DynamicComment{}).
		Where("dynamic_id = ? AND status != ?", dyn.ID, model.DynamicStatusDeleted).
		Update("status", model.DynamicStatusDeleted).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.Report{}).
		Where("target_type = ? AND dynamic_id = ? AND status = ?", model.ReportTargetDynamic, dyn.ID, model.ReportStatusPending).
		Updates(map[string]any{
			"status":        model.ReportStatusResolvedDeleted,
			"handled_by":    operatorID,
			"handled_at":    &now,
			"admin_note":    reason,
			"appeal_status": gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_status END", model.AppealStatusPending, model.AppealStatusRejected),
			"appeal_note":   gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_note END", model.AppealStatusPending, reason),
		}).Error; err != nil {
		return err
	}
	return moderation.RecordModerationLogTx(tx, model.ModerationTargetDynamic, dyn.ID, dyn.Content, model.ModerationActionDelete, &operatorID, operatorName, model.ModerationSourceAdminManual, reason)
}

func (h *DynamicHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var dyn model.DynamicPost
	if err := h.db.First(&dyn, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在"})
		return
	}
	if dyn.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "只能删除自己的动态"})
		return
	}
	if dyn.Status == model.DynamicStatusDeleted {
		c.JSON(http.StatusOK, gin.H{"message": "动态已删除"})
		return
	}

	reason := "发布者自行删除动态"
	if user.Role == model.RoleAdmin && dyn.UserID != user.ID {
		reason = "管理员删除动态"
	}
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		return softDeleteDynamicTx(tx, &dyn, user.ID, user.Nickname, reason)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除动态失败"})
		return
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.dynamic.delete",
		Result:      "success",
		TargetType:  "dynamic",
		TargetID:    dyn.ID,
		TargetLabel: dyn.Content,
	})
	c.JSON(http.StatusOK, gin.H{"message": "动态已删除"})
}

func (h *DynamicHandler) ToggleLike(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var dyn model.DynamicPost
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}

	var liked bool
	var likeCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.DynamicLike
		err := tx.Where("user_id = ? AND dynamic_id = ?", user.ID, dyn.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).
				Update("like_count", gorm.Expr("CASE WHEN like_count > 1 THEN like_count - 1 ELSE 0 END")).Error; err != nil {
				return err
			}
			liked = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.DynamicLike{UserID: user.ID, DynamicID: dyn.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).
				Update("like_count", gorm.Expr("like_count + 1")).Error; err != nil {
				return err
			}
			liked = true
		} else {
			return err
		}
		return tx.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).Select("like_count").Scan(&likeCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "点赞操作失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"liked": liked, "like_count": likeCount})
}

func (h *DynamicHandler) Share(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
		return
	}
	var dyn model.DynamicPost
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}
	_ = h.db.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).
		Update("share_count", gorm.Expr("share_count + 1")).Error
	var shareCount int64
	_ = h.db.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).Select("share_count").Scan(&shareCount).Error
	c.JSON(http.StatusOK, gin.H{"share_count": shareCount, "dynamic_id": dyn.ID})
}

func (h *DynamicHandler) Report(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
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

	var dyn model.DynamicPost
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}

	user := middleware.CurrentUser(c)
	var pendingDup int64
	if err := h.db.Model(&model.Report{}).
		Where("target_type = ? AND dynamic_id = ? AND reporter_id = ? AND status = ?", model.ReportTargetDynamic, dyn.ID, user.ID, model.ReportStatusPending).
		Count(&pendingDup).Error; err == nil && pendingDup > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "你已举报过该动态，请等待管理员处理"})
		return
	}

	dynID := dyn.ID
	rep := model.Report{
		TargetType:     model.ReportTargetDynamic,
		MaterialID:     0,
		DynamicID:      &dynID,
		TargetAuthorID: dyn.UserID,
		TargetTitle:    "校园动态",
		TargetSnippet:  dyn.Content,
		ReporterID:     user.ID,
		ReasonType:     reasonType,
		Detail:         strings.TrimSpace(req.Detail),
		Status:         model.ReportStatusPending,
	}
	if err := h.db.Create(&rep).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交举报失败"})
		return
	}
	if h.modSvc != nil {
		h.modSvc.ReviewReportAsync(rep.ID)
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.report.submit",
		Result:      "success",
		TargetType:  "report",
		TargetID:    rep.ID,
		TargetLabel: "校园动态",
		Detail: map[string]any{
			"target_type": "dynamic",
			"target_id":   dyn.ID,
			"reason_type": reasonType,
		},
	})
	c.JSON(http.StatusCreated, gin.H{"message": "举报已提交，感谢反馈", "report_id": rep.ID})
}

type dynamicCommentDTO struct {
	ID               uint                `json:"id"`
	DynamicID        uint                `json:"dynamic_id"`
	UserID           uint                `json:"user_id"`
	UserNickname     string              `json:"user_nickname"`
	UserAvatarURL    string              `json:"user_avatar_url,omitempty"`
	UserBadge        string              `json:"user_badge"`
	UserBadgeKind    string              `json:"user_badge_kind"`
	UserRole         string              `json:"user_role,omitempty"`
	IsAuthor         bool                `json:"is_author"`
	IsUploader       bool                `json:"is_uploader"`
	RootID           *uint               `json:"root_id,omitempty"`
	ParentID         *uint               `json:"parent_id,omitempty"`
	ReplyToUserID    *uint               `json:"reply_to_user_id,omitempty"`
	ReplyToNickname  string              `json:"reply_to_nickname,omitempty"`
	Content          string              `json:"content"`
	Status           string              `json:"status"`
	ModerationSource string              `json:"moderation_source,omitempty"`
	ModerationReason string              `json:"moderation_reason,omitempty"`
	HiddenBy         *uint               `json:"hidden_by,omitempty"`
	LikeCount        int64               `json:"like_count"`
	ReplyCount       int64               `json:"reply_count"`
	ShareCount       int64               `json:"share_count"`
	LikedByMe        bool                `json:"liked_by_me"`
	CreatedAt        time.Time           `json:"created_at"`
	PreviewReplies   []dynamicCommentDTO `json:"preview_replies,omitempty"`
}

func toDynamicCommentDTO(dc *model.DynamicComment, dynAuthorID uint) dynamicCommentDTO {
	isAuthor := dc.UserID == dynAuthorID
	dto := dynamicCommentDTO{
		ID:               dc.ID,
		DynamicID:        dc.DynamicID,
		UserID:           dc.UserID,
		UserNickname:     dc.User.Nickname,
		UserAvatarURL:    dc.User.AvatarURL(),
		UserBadge:        dc.User.BadgeLabel(),
		UserBadgeKind:    dc.User.BadgeKind(),
		UserRole:         dc.User.Role,
		IsAuthor:         isAuthor,
		IsUploader:       isAuthor,
		RootID:           dc.RootID,
		ParentID:         dc.ParentID,
		ReplyToUserID:    dc.ReplyToUserID,
		Content:          dc.Content,
		Status:           dc.Status,
		ModerationSource: dc.ModerationSource,
		ModerationReason: dc.ModerationReason,
		HiddenBy:         dc.HiddenBy,
		LikeCount:        dc.LikeCount,
		ReplyCount:       dc.ReplyCount,
		ShareCount:       dc.ShareCount,
		CreatedAt:        dc.CreatedAt,
	}
	if dc.ReplyToUser != nil {
		dto.ReplyToNickname = dc.ReplyToUser.Nickname
	}
	return dto
}

func (h *DynamicHandler) attachDynamicCommentUserStates(c *gin.Context, dtos []*dynamicCommentDTO) {
	user := middleware.CurrentUser(c)
	if user == nil || len(dtos) == 0 || h.db == nil {
		return
	}
	ids := make([]uint, 0, len(dtos))
	for _, d := range dtos {
		ids = append(ids, d.ID)
	}
	var likes []model.DynamicCommentLike
	_ = h.db.Where("user_id = ? AND dynamic_comment_id IN ?", user.ID, ids).Find(&likes).Error
	likedSet := make(map[uint]bool, len(likes))
	for _, l := range likes {
		likedSet[l.DynamicCommentID] = true
	}
	for _, d := range dtos {
		d.LikedByMe = likedSet[d.ID]
	}
}

func (h *DynamicHandler) ListComments(c *gin.Context) {
	dynID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
		return
	}
	var dyn model.DynamicPost
	if err := h.db.Select("id, user_id, status").Where("id = ? AND status = ?", dynID, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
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
	base := applyCommentVisibility(
		h.db.Model(&model.DynamicComment{}).Where("dynamic_id = ? AND root_id IS NULL", dyn.ID),
		user,
	)

	var total int64
	if err := base.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询动态评论总数失败"})
		return
	}

	orderClause := "like_count DESC, reply_count DESC, created_at DESC"
	if sortBy == "latest" {
		orderClause = "created_at DESC"
	}

	var roots []model.DynamicComment
	if err := base.Preload("User").
		Order(orderClause).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&roots).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载动态评论失败"})
		return
	}

	items := make([]dynamicCommentDTO, 0, len(roots))
	rootIDs := make([]uint, 0, len(roots))
	for i := range roots {
		items = append(items, toDynamicCommentDTO(&roots[i], dyn.UserID))
		rootIDs = append(rootIDs, roots[i].ID)
	}

	if len(rootIDs) > 0 {
		var allReplies []model.DynamicComment
		replyQ := applyCommentVisibility(
			h.db.Model(&model.DynamicComment{}).Where("dynamic_id = ? AND root_id IN ?", dyn.ID, rootIDs),
			user,
		)
		_ = replyQ.Preload("User").Preload("ReplyToUser").Order("created_at ASC").Find(&allReplies).Error

		grouped := make(map[uint][]dynamicCommentDTO)
		for i := range allReplies {
			r := allReplies[i]
			if r.RootID == nil {
				continue
			}
			rid := *r.RootID
			if len(grouped[rid]) < 2 {
				grouped[rid] = append(grouped[rid], toDynamicCommentDTO(&r, dyn.UserID))
			}
		}
		for i := range items {
			items[i].PreviewReplies = grouped[items[i].ID]
		}
	}

	allPtrs := make([]*dynamicCommentDTO, 0, len(items)*3)
	for i := range items {
		allPtrs = append(allPtrs, &items[i])
		for j := range items[i].PreviewReplies {
			allPtrs = append(allPtrs, &items[i].PreviewReplies[j])
		}
	}
	h.attachDynamicCommentUserStates(c, allPtrs)

	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *DynamicHandler) ListCommentReplies(c *gin.Context) {
	rootID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}

	var root model.DynamicComment
	if err := h.db.First(&root, rootID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		return
	}

	var dyn model.DynamicPost
	if err := h.db.Select("id, user_id, status").Where("id = ? AND status = ?", root.DynamicID, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}

	user := middleware.CurrentUser(c)
	var replies []model.DynamicComment
	if err := applyCommentVisibility(
		h.db.Model(&model.DynamicComment{}).Where("root_id = ?", root.ID),
		user,
	).Preload("User").Preload("ReplyToUser").Order("created_at ASC").Find(&replies).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载回复失败"})
		return
	}

	items := make([]dynamicCommentDTO, 0, len(replies))
	ptrs := make([]*dynamicCommentDTO, 0, len(replies))
	for i := range replies {
		items = append(items, toDynamicCommentDTO(&replies[i], dyn.UserID))
	}
	for i := range items {
		ptrs = append(ptrs, &items[i])
	}
	h.attachDynamicCommentUserStates(c, ptrs)

	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *DynamicHandler) CreateComment(c *gin.Context) {
	dynID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态 ID"})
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

	var dyn model.DynamicPost
	if err := h.db.Where("id = ? AND status = ?", dynID, model.DynamicStatusActive).First(&dyn).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "动态不存在或暂不可见"})
		return
	}

	user := middleware.CurrentUser(c)
	dc := model.DynamicComment{
		DynamicID: dyn.ID,
		UserID:    user.ID,
		Content:   content,
		Status:    model.DynamicStatusActive,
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
			dc.Status = model.DynamicStatusHidden
			dc.ModerationSource = model.ModerationSourceAutoAPI
			dc.ModerationReason = outcome.Reason
			dc.AutoHiddenAt = &now
		}
	}

	var rootIDToInc *uint
	if req.ParentID != nil && *req.ParentID > 0 {
		var parent model.DynamicComment
		if err := h.db.Preload("User").
			Where("id = ? AND dynamic_id = ? AND status = ?", *req.ParentID, dyn.ID, model.DynamicStatusActive).
			First(&parent).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "被回复的评论不存在或暂不可见"})
			return
		}
		pid := parent.ID
		replyUID := parent.UserID
		rid := parent.ID
		if parent.RootID != nil {
			rid = *parent.RootID
		}
		dc.RootID = &rid
		dc.ParentID = &pid
		dc.ReplyToUserID = &replyUID
		dc.ReplyToUser = &parent.User
		rootIDToInc = &rid
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&dc).Error; err != nil {
			return err
		}
		if dc.Status == model.DynamicStatusActive {
			if err := tx.Model(&model.DynamicPost{}).Where("id = ?", dyn.ID).
				Update("comment_count", gorm.Expr("comment_count + 1")).Error; err != nil {
				return err
			}
			if rootIDToInc != nil {
				if err := tx.Model(&model.DynamicComment{}).Where("id = ?", *rootIDToInc).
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

	if dc.Status == model.DynamicStatusActive && h.notifSvc != nil {
		h.notifSvc.NotifyDynamicCommented(c.Request.Context(), *user, dyn, dc, dc.ReplyToUserID)
	}

	dc.User = *user
	c.JSON(http.StatusCreated, gin.H{"item": toDynamicCommentDTO(&dc, dyn.UserID)})
}

func (h *DynamicHandler) ToggleCommentLike(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var dc model.DynamicComment
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dc).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或暂不可见"})
		return
	}

	var liked bool
	var likeCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.DynamicCommentLike
		err := tx.Where("user_id = ? AND dynamic_comment_id = ?", user.ID, dc.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.DynamicComment{}).Where("id = ?", dc.ID).
				Update("like_count", gorm.Expr("CASE WHEN like_count > 1 THEN like_count - 1 ELSE 0 END")).Error; err != nil {
				return err
			}
			liked = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.DynamicCommentLike{UserID: user.ID, DynamicCommentID: dc.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.DynamicComment{}).Where("id = ?", dc.ID).
				Update("like_count", gorm.Expr("like_count + 1")).Error; err != nil {
				return err
			}
			liked = true
		} else {
			return err
		}
		return tx.Model(&model.DynamicComment{}).Where("id = ?", dc.ID).Select("like_count").Scan(&likeCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "点赞操作失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"liked": liked, "like_count": likeCount})
}

func (h *DynamicHandler) ShareComment(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的评论 ID"})
		return
	}
	var dc model.DynamicComment
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dc).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或暂不可见"})
		return
	}
	_ = h.db.Model(&model.DynamicComment{}).Where("id = ?", dc.ID).
		Update("share_count", gorm.Expr("share_count + 1")).Error
	var shareCount int64
	_ = h.db.Model(&model.DynamicComment{}).Where("id = ?", dc.ID).Select("share_count").Scan(&shareCount).Error
	c.JSON(http.StatusOK, gin.H{"share_count": shareCount, "comment_id": dc.ID})
}

func (h *DynamicHandler) ReportComment(c *gin.Context) {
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

	var dc model.DynamicComment
	if err := h.db.Where("id = ? AND status = ?", id, model.DynamicStatusActive).First(&dc).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在或暂不可见"})
		return
	}

	user := middleware.CurrentUser(c)
	var pendingDup int64
	if err := h.db.Model(&model.Report{}).
		Where("target_type = ? AND dynamic_comment_id = ? AND reporter_id = ? AND status = ?", model.ReportTargetDynamicComment, dc.ID, user.ID, model.ReportStatusPending).
		Count(&pendingDup).Error; err == nil && pendingDup > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "你已举报过该评论，请等待管理员处理"})
		return
	}

	dcID := dc.ID
	dynID := dc.DynamicID
	rep := model.Report{
		TargetType:       model.ReportTargetDynamicComment,
		MaterialID:       0,
		DynamicID:        &dynID,
		DynamicCommentID: &dcID,
		TargetAuthorID:   dc.UserID,
		TargetTitle:      "动态评论",
		TargetSnippet:    dc.Content,
		ReporterID:       user.ID,
		ReasonType:       reasonType,
		Detail:           strings.TrimSpace(req.Detail),
		Status:           model.ReportStatusPending,
	}
	if err := h.db.Create(&rep).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交举报失败"})
		return
	}
	if h.modSvc != nil {
		h.modSvc.ReviewReportAsync(rep.ID)
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.report.submit",
		Result:      "success",
		TargetType:  "report",
		TargetID:    rep.ID,
		TargetLabel: "动态评论",
		Detail: map[string]any{
			"target_type": "dynamic_comment",
			"target_id":   dc.ID,
			"reason_type": reasonType,
		},
	})
	c.JSON(http.StatusCreated, gin.H{"message": "举报已提交，感谢反馈", "report_id": rep.ID})
}

func (h *DynamicHandler) DeleteComment(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的动态评论 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var dc model.DynamicComment
	if err := h.db.First(&dc, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "评论不存在"})
		return
	}
	if dc.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "只能删除自己的评论"})
		return
	}
	if dc.Status == model.DynamicStatusDeleted {
		c.JSON(http.StatusOK, gin.H{"message": "评论已删除"})
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		prevStatus := dc.Status
		res := tx.Model(&model.DynamicComment{}).
			Where("id = ? AND status = ?", dc.ID, prevStatus).
			Update("status", model.DynamicStatusDeleted)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 && prevStatus == model.DynamicStatusActive {
			if err := tx.Model(&model.DynamicPost{}).Where("id = ?", dc.DynamicID).
				Update("comment_count", gorm.Expr("CASE WHEN comment_count > 1 THEN comment_count - 1 ELSE 0 END")).Error; err != nil {
				return err
			}
			if dc.RootID != nil {
				if err := tx.Model(&model.DynamicComment{}).Where("id = ?", *dc.RootID).
					Update("reply_count", gorm.Expr("CASE WHEN reply_count > 1 THEN reply_count - 1 ELSE 0 END")).Error; err != nil {
					return err
				}
			}
		}
		return moderation.RecordModerationLogTx(tx, model.ModerationTargetDynamicComment, dc.ID, dc.Content, model.ModerationActionDelete, &user.ID, user.Nickname, model.ModerationSourceAdminManual, "删除动态评论")
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除评论失败"})
		return
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.comment.delete",
		Result:      "success",
		TargetType:  "dynamic_comment",
		TargetID:    dc.ID,
		TargetLabel: dc.Content,
	})
	c.JSON(http.StatusOK, gin.H{"message": "评论已删除"})
}

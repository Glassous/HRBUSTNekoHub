package handler

import (
	"errors"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/notification"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type UserSpaceHandler struct {
	db       *gorm.DB
	matH     *MaterialHandler
	notifSvc *notification.Service
}

func NewUserSpaceHandler(db *gorm.DB, matH *MaterialHandler) *UserSpaceHandler {
	return &UserSpaceHandler{db: db, matH: matH}
}

func (h *UserSpaceHandler) WithNotification(svc *notification.Service) *UserSpaceHandler {
	h.notifSvc = svc
	return h
}

func (h *UserSpaceHandler) loadAccessibleSpaceUser(c *gin.Context) (*model.User, *model.User, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的用户 ID"})
		return nil, nil, false
	}

	var target model.User
	if err := h.db.Preload("Major").First(&target, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return nil, nil, false
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加载用户信息失败"})
		return nil, nil, false
	}

	viewer := middleware.CurrentUser(c)
	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.AllowSpaceView && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":         "该用户已关闭个人主页访问",
			"space_private": true,
		})
		return nil, nil, false
	}

	return &target, viewer, true
}

func publicUserBriefDTO(u *model.User) gin.H {
	college, majorName := u.DisplayCollegeMajor()
	return gin.H{
		"id":                 u.ID,
		"nickname":           u.Nickname,
		"major_id":           u.MajorID,
		"college":            college,
		"major_name":         majorName,
		"grade":              u.Grade,
		"role":               u.Role,
		"is_verified":        u.IsVerified,
		"is_featured_author": u.IsEffectiveFeaturedAuthor(),
		"is_contributor":     u.IsEffectiveContributor(),
		"is_banned":          u.IsBanned,
		"badge":              u.BadgeKind(),
		"badge_label":        u.BadgeLabel(),
		"avatar_url":         u.AvatarURL(),
		"created_at":         u.CreatedAt,
	}
}

func (h *UserSpaceHandler) GetSpace(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}

	var agg struct {
		UploadCount    int64
		TotalDownloads int64
		TotalLikes     int64
	}
	if err := h.db.Model(&model.Material{}).
		Where("uploader_id = ? AND status = ?", target.ID, model.MaterialStatusActive).
		Select("COUNT(*) AS upload_count, COALESCE(SUM(download_count), 0) AS total_downloads, COALESCE(SUM(like_count), 0) AS total_likes").
		Scan(&agg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "统计用户主页信息失败"})
		return
	}

	var collectionCount int64
	_ = h.db.Model(&model.Collection{}).
		Where("user_id = ? AND (scope = ? OR scope = '') AND (status = ? OR status = '')", target.ID, model.CollectionScopePersonal, model.CollectionStatusActive).
		Count(&collectionCount).Error

	isSelf := viewer != nil && viewer.ID == target.ID
	var dynamicCount int64
	if h.db.Migrator().HasTable(&model.DynamicPost{}) {
		_ = h.db.Model(&model.DynamicPost{}).
			Where("user_id = ? AND status = ?", target.ID, model.DynamicStatusActive).
			Count(&dynamicCount).Error
	}

	var followerCount int64
	_ = h.db.Model(&model.UserFollow{}).Where("following_id = ?", target.ID).Count(&followerCount).Error

	var followingCount int64
	_ = h.db.Model(&model.UserFollow{}).Where("follower_id = ?", target.ID).Count(&followingCount).Error

	isFollowing := false
	if viewer != nil && !isSelf {
		var cnt int64
		_ = h.db.Model(&model.UserFollow{}).
			Where("follower_id = ? AND following_id = ?", viewer.ID, target.ID).
			Count(&cnt).Error
		isFollowing = cnt > 0
	}

	c.JSON(http.StatusOK, gin.H{
		"user": publicUserBriefDTO(target),
		"stats": gin.H{
			"upload_count":     agg.UploadCount,
			"collection_count": collectionCount,
			"dynamic_count":    dynamicCount,
			"follower_count":   followerCount,
			"following_count":  followingCount,
			"total_downloads":  agg.TotalDownloads,
			"total_likes":      agg.TotalLikes,
			"badge":            computeIncentiveBadge(agg.UploadCount, agg.TotalDownloads, agg.TotalLikes),
		},
		"privacy": gin.H{
			"allow_space_view": target.AllowSpaceView,
			"show_uploads":     target.ShowUploads,
			"show_collections": target.ShowCollections,
			"show_likes":       target.ShowLikes,
			"show_favorites":   target.ShowFavorites,
			"show_dynamics":    target.ShowDynamics,
			"show_following":   target.ShowFollowing,
			"show_followers":   target.ShowFollowers,
		},
		"is_self":      isSelf,
		"is_following": isFollowing,
	})
}

func (h *UserSpaceHandler) ListMaterials(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}
	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowUploads && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户已关闭上传资料列表对外展示",
			"section_private": true,
		})
		return
	}

	q := h.db.Model(&model.Material{}).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Where("materials.uploader_id = ? AND materials.status = ?", target.ID, model.MaterialStatusActive)

	if colIDStr := strings.TrimSpace(c.Query("collection_id")); colIDStr != "" {
		colID, err := strconv.ParseUint(colIDStr, 10, 64)
		if err != nil || colID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
			return
		}
		q = q.Joins("JOIN collection_items ci ON ci.material_id = materials.id").
			Where("ci.collection_id = ?", colID)
	}

	if keyword := strings.TrimSpace(c.Query("q")); keyword != "" {
		like := "%" + escapeLike(keyword) + "%"
		q = q.Where("(LOWER(materials.title) LIKE LOWER(?) OR LOWER(materials.course_name) LIKE LOWER(?) OR LOWER(materials.file_name) LIKE LOWER(?))", like, like, like)
	}

	var rows []model.Material
	if err := q.Order("materials.created_at DESC").Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户上传资料失败"})
		return
	}

	var items []materialPublicDTO
	if h.matH != nil {
		items = h.matH.hydrateMaterials(c, rows)
	} else {
		items = make([]materialPublicDTO, 0, len(rows))
		for i := range rows {
			items = append(items, toMaterialPublicDTO(&rows[i]))
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *UserSpaceHandler) ListCollections(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}
	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowCollections && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户已关闭合集列表对外展示",
			"section_private": true,
		})
		return
	}

	var cols []model.Collection
	if err := h.db.Where("user_id = ? AND (scope = ? OR scope = '') AND (status = ? OR status = '')", target.ID, model.CollectionScopePersonal, model.CollectionStatusActive).
		Order("updated_at DESC, id DESC").
		Find(&cols).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户合集失败"})
		return
	}

	items := make([]collectionDTO, 0, len(cols))
	if len(cols) == 0 {
		c.JSON(http.StatusOK, gin.H{"items": items})
		return
	}

	colIDs := make([]uint, 0, len(cols))
	for _, col := range cols {
		colIDs = append(colIDs, col.ID)
	}

	var rows []struct {
		CollectionID  uint
		MaterialID    uint
		DownloadCount int64
	}
	_ = h.db.Table("collection_items ci").
		Select("ci.collection_id, ci.material_id, m.download_count").
		Joins("JOIN materials m ON m.id = ci.material_id").
		Where("ci.collection_id IN ? AND m.status = ?", colIDs, model.MaterialStatusActive).
		Order("ci.sort_order ASC, ci.created_at DESC").
		Scan(&rows).Error

	type colAgg struct {
		count          int64
		totalDownloads int64
		materialIDs    []uint
	}
	aggMap := make(map[uint]*colAgg, len(cols))
	for _, r := range rows {
		a := aggMap[r.CollectionID]
		if a == nil {
			a = &colAgg{}
			aggMap[r.CollectionID] = a
		}
		a.count++
		a.totalDownloads += r.DownloadCount
		a.materialIDs = append(a.materialIDs, r.MaterialID)
	}

	for _, col := range cols {
		a := aggMap[col.ID]
		dto := collectionDTO{
			ID:          col.ID,
			UserID:      col.UserID,
			Title:       col.Title,
			Description: col.Description,
			MaterialIDs: []uint{},
			CreatedAt:   col.CreatedAt,
			UpdatedAt:   col.UpdatedAt,
		}
		if a != nil {
			dto.ItemCount = a.count
			dto.TotalItemCount = a.count
			dto.TotalDownloads = a.totalDownloads
			if a.materialIDs != nil {
				dto.MaterialIDs = a.materialIDs
			}
		}
		items = append(items, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *UserSpaceHandler) buildCommentActivityDTOs(rows []model.Comment) []gin.H {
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
	return items
}

func (h *UserSpaceHandler) ListLikes(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}

	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowLikes && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户未公开点赞记录",
			"section_private": true,
		})
		return
	}

	var matRows []model.Material
	if err := h.db.Model(&model.Material{}).
		Joins("JOIN material_likes ml ON ml.material_id = materials.id").
		Where("ml.user_id = ? AND materials.status = ?", target.ID, model.MaterialStatusActive).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order("ml.created_at DESC").
		Find(&matRows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取点赞资料失败"})
		return
	}

	var cmtRows []model.Comment
	if err := h.db.Model(&model.Comment{}).
		Joins("JOIN comment_likes cl ON cl.comment_id = comments.id").
		Joins("JOIN materials m ON m.id = comments.material_id").
		Where("cl.user_id = ? AND comments.status = ? AND m.status = ?", target.ID, model.CommentStatusActive, model.MaterialStatusActive).
		Preload("User").Preload("Material").
		Order("cl.created_at DESC").
		Find(&cmtRows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取点赞评论失败"})
		return
	}

	var materials []materialPublicDTO
	if h.matH != nil {
		materials = h.matH.hydrateMaterials(c, matRows)
	} else {
		materials = make([]materialPublicDTO, 0, len(matRows))
		for i := range matRows {
			materials = append(materials, toMaterialPublicDTO(&matRows[i]))
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"materials": materials,
		"comments":  h.buildCommentActivityDTOs(cmtRows),
	})
}

func (h *UserSpaceHandler) ListFavorites(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}

	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowFavorites && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户未公开收藏记录",
			"section_private": true,
		})
		return
	}

	var matRows []model.Material
	if err := h.db.Model(&model.Material{}).
		Joins("JOIN material_favorites mf ON mf.material_id = materials.id").
		Where("mf.user_id = ? AND materials.status = ?", target.ID, model.MaterialStatusActive).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order("mf.created_at DESC").
		Find(&matRows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取收藏资料失败"})
		return
	}

	var cmtRows []model.Comment
	if err := h.db.Model(&model.Comment{}).
		Joins("JOIN comment_favorites cf ON cf.comment_id = comments.id").
		Joins("JOIN materials m ON m.id = comments.material_id").
		Where("cf.user_id = ? AND comments.status = ? AND m.status = ?", target.ID, model.CommentStatusActive, model.MaterialStatusActive).
		Preload("User").Preload("Material").
		Order("cf.created_at DESC").
		Find(&cmtRows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取收藏评论失败"})
		return
	}

	var materials []materialPublicDTO
	if h.matH != nil {
		materials = h.matH.hydrateMaterials(c, matRows)
	} else {
		materials = make([]materialPublicDTO, 0, len(matRows))
		for i := range matRows {
			materials = append(materials, toMaterialPublicDTO(&matRows[i]))
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"materials": materials,
		"comments":  h.buildCommentActivityDTOs(cmtRows),
	})
}

func (h *UserSpaceHandler) ToggleFollow(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}
	if viewer == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	if viewer.ID == target.ID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能关注自己"})
		return
	}

	var existing model.UserFollow
	err := h.db.Where("follower_id = ? AND following_id = ?", viewer.ID, target.ID).First(&existing).Error
	following := false
	switch {
	case err == nil:
		if delErr := h.db.Delete(&existing).Error; delErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "取消关注失败"})
			return
		}
		following = false
	case errors.Is(err, gorm.ErrRecordNotFound):
		rec := model.UserFollow{
			FollowerID:  viewer.ID,
			FollowingID: target.ID,
		}
		if createErr := h.db.Create(&rec).Error; createErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "关注用户失败"})
			return
		}
		following = true
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "操作关注状态失败"})
		return
	}

	if following && h.notifSvc != nil {
		h.notifSvc.NotifyUserFollowed(c.Request.Context(), *viewer, target.ID)
	}

	var followerCount int64
	_ = h.db.Model(&model.UserFollow{}).Where("following_id = ?", target.ID).Count(&followerCount).Error

	c.JSON(http.StatusOK, gin.H{
		"following":      following,
		"follower_count": followerCount,
	})
}

type followListRow struct {
	User       model.User
	FollowedAt time.Time
}

func (h *UserSpaceHandler) serializeFollowRows(viewer *model.User, rows []followListRow) []gin.H {
	if len(rows) == 0 {
		return []gin.H{}
	}

	followingSet := make(map[uint]bool)
	if viewer != nil {
		userIDs := make([]uint, 0, len(rows))
		for i := range rows {
			userIDs = append(userIDs, rows[i].User.ID)
		}
		var myFollows []model.UserFollow
		_ = h.db.Where("follower_id = ? AND following_id IN ?", viewer.ID, userIDs).Find(&myFollows).Error
		for _, f := range myFollows {
			followingSet[f.FollowingID] = true
		}
	}

	items := make([]gin.H, 0, len(rows))
	for i := range rows {
		dto := publicUserBriefDTO(&rows[i].User)
		dto["followed_at"] = rows[i].FollowedAt
		dto["is_following"] = followingSet[rows[i].User.ID]
		dto["is_self"] = viewer != nil && viewer.ID == rows[i].User.ID
		items = append(items, dto)
	}
	return items
}

func (h *UserSpaceHandler) ListFollowing(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}
	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowFollowing && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户已关闭关注列表对外展示",
			"section_private": true,
		})
		return
	}

	var follows []model.UserFollow
	if err := h.db.Preload("Following").Preload("Following.Major").
		Where("follower_id = ?", target.ID).
		Order("created_at DESC").
		Find(&follows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取关注列表失败"})
		return
	}

	rows := make([]followListRow, 0, len(follows))
	for i := range follows {
		if follows[i].Following.ID == 0 {
			continue
		}
		rows = append(rows, followListRow{
			User:       follows[i].Following,
			FollowedAt: follows[i].CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": h.serializeFollowRows(viewer, rows)})
}

func (h *UserSpaceHandler) ListFollowers(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}
	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowFollowers && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户已关闭粉丝列表对外展示",
			"section_private": true,
		})
		return
	}

	var follows []model.UserFollow
	if err := h.db.Preload("Follower").Preload("Follower.Major").
		Where("following_id = ?", target.ID).
		Order("created_at DESC").
		Find(&follows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取粉丝列表失败"})
		return
	}

	rows := make([]followListRow, 0, len(follows))
	for i := range follows {
		if follows[i].Follower.ID == 0 {
			continue
		}
		rows = append(rows, followListRow{
			User:       follows[i].Follower,
			FollowedAt: follows[i].CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": h.serializeFollowRows(viewer, rows)})
}

func (h *UserSpaceHandler) ListDynamics(c *gin.Context) {
	target, viewer, ok := h.loadAccessibleSpaceUser(c)
	if !ok {
		return
	}

	isSelf := viewer != nil && viewer.ID == target.ID
	if !target.ShowDynamics && !isSelf {
		c.JSON(http.StatusForbidden, gin.H{
			"error":           "该用户已关闭动态对外展示",
			"section_private": true,
		})
		return
	}

	if !h.db.Migrator().HasTable(&model.DynamicPost{}) {
		c.JSON(http.StatusOK, gin.H{"items": []dynamicDTO{}})
		return
	}

	var rows []model.DynamicPost
	if err := h.db.Preload("User").Preload("Major").Preload("Material").Preload("Material.Major").
		Where("user_id = ? AND status = ?", target.ID, model.DynamicStatusActive).
		Order("created_at DESC").
		Limit(50).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取用户动态失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"items": hydrateDynamicsList(h.db, c, rows)})
}

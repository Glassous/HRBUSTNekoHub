package handler

import (
	"errors"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type CollectionHandler struct {
	db   *gorm.DB
	matH *MaterialHandler
}

func NewCollectionHandler(db *gorm.DB, matH *MaterialHandler) *CollectionHandler {
	return &CollectionHandler{db: db, matH: matH}
}

type collectionDTO struct {
	ID             uint       `json:"id"`
	UserID         uint       `json:"user_id"`
	Scope          string     `json:"scope,omitempty"`
	ParentID       *uint      `json:"parent_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Status         string     `json:"status"`
	HiddenReason   string     `json:"hidden_reason,omitempty"`
	HiddenAt       *time.Time `json:"hidden_at,omitempty"`
	ItemCount      int64      `json:"item_count"`
	TotalItemCount int64      `json:"total_item_count"`
	TotalDownloads int64      `json:"total_downloads"`
	MaterialIDs    []uint     `json:"material_ids"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type collectionPublicDTO struct {
	ID               uint      `json:"id"`
	UserID           uint      `json:"user_id"`
	Scope            string    `json:"scope,omitempty"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	CreatorNickname  string    `json:"creator_nickname"`
	CreatorAvatarURL string    `json:"creator_avatar_url,omitempty"`
	CreatorBadge     string    `json:"creator_badge"`
	CreatorBadgeKind string    `json:"creator_badge_kind"`
	CreatorMajorName string    `json:"creator_major_name,omitempty"`
	ItemCount        int64     `json:"item_count"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func validateCollectionMeta(rawTitle, rawDesc string) (string, string, string) {
	title := strings.TrimSpace(rawTitle)
	desc := strings.TrimSpace(rawDesc)
	if len([]rune(title)) < 2 || len([]rune(title)) > 80 {
		return "", "", "合集名称长度需在 2 到 80 个字符之间"
	}
	if len([]rune(desc)) > 500 {
		return "", "", "合集简介不能超过 500 个字符"
	}
	return title, desc, ""
}

func (h *CollectionHandler) ListMine(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var cols []model.Collection
	query := personalCollectionQuery(h.db, user.ID)
	if raw, ok := c.GetQuery("parent_id"); ok {
		parent, err := strconv.ParseUint(raw, 10, 32)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的上级合集 ID"})
			return
		}
		if parent == 0 {
			query = query.Where("parent_id IS NULL")
		} else {
			query = query.Where("parent_id = ?", parent)
		}
	}
	if err := query.Order("updated_at DESC, id DESC").Find(&cols).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取合集列表失败"})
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
		Status        string
		DownloadCount int64
	}
	_ = h.db.Table("collection_items ci").
		Select("ci.collection_id, ci.material_id, m.status, m.download_count").
		Joins("JOIN materials m ON m.id = ci.material_id").
		Where("ci.collection_id IN ? AND m.status != ?", colIDs, model.MaterialStatusDeleted).
		Order("ci.sort_order ASC, ci.created_at DESC").
		Scan(&rows).Error

	type colAgg struct {
		activeCount    int64
		totalCount     int64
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
		a.totalCount++
		a.materialIDs = append(a.materialIDs, r.MaterialID)
		if r.Status == model.MaterialStatusActive {
			a.activeCount++
			a.totalDownloads += r.DownloadCount
		}
	}

	for _, col := range cols {
		a := aggMap[col.ID]
		status := col.Status
		if status == "" {
			status = model.CollectionStatusActive
		}
		dto := collectionDTO{
			ID:           col.ID,
			UserID:       col.UserID,
			ParentID:     col.ParentID,
			Title:        col.Title,
			Description:  col.Description,
			Status:       status,
			HiddenReason: col.HiddenReason,
			HiddenAt:     col.HiddenAt,
			MaterialIDs:  []uint{},
			CreatedAt:    col.CreatedAt,
			UpdatedAt:    col.UpdatedAt,
		}
		if a != nil {
			dto.ItemCount = a.activeCount
			dto.TotalItemCount = a.totalCount
			dto.TotalDownloads = a.totalDownloads
			if a.materialIDs != nil {
				dto.MaterialIDs = a.materialIDs
			}
		}
		items = append(items, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type createCollectionReq struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
	MaterialIDs []uint `json:"material_ids"`
	ParentID    *uint  `json:"parent_id"`
}

func (h *CollectionHandler) Create(c *gin.Context) {
	var req createCollectionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写合集名称"})
		return
	}
	title, desc, errMsg := validateCollectionMeta(req.Title, req.Description)
	if errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	user := middleware.CurrentUser(c)
	col := model.Collection{
		UserID:      user.ID,
		Scope:       model.CollectionScopePersonal,
		Title:       title,
		Description: desc,
		Status:      model.CollectionStatusActive,
	}

	col.ParentID = normalizeCollectionParent(req.ParentID)
	var attachedIDs []uint
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollectionTree(tx, user.ID); err != nil {
			return err
		}
		if err := validateCollectionParent(tx, user.ID, 0, col.ParentID, 1); err != nil {
			return err
		}
		if err := tx.Create(&col).Error; err != nil {
			return err
		}
		if len(req.MaterialIDs) > 0 {
			var mats []model.Material
			if err := tx.Select("id").
				Where("id IN ? AND uploader_id = ? AND status != ?", req.MaterialIDs, user.ID, model.MaterialStatusDeleted).
				Find(&mats).Error; err != nil {
				return err
			}
			for idx, m := range mats {
				if err := tx.Create(&model.CollectionItem{
					CollectionID: col.ID,
					MaterialID:   m.ID,
					SortOrder:    idx,
				}).Error; err != nil {
					return err
				}
				attachedIDs = append(attachedIDs, m.ID)
			}
		}
		return nil
	}); err != nil {
		collectionTreeError(c, err, "创建合集失败")
		return
	}

	if attachedIDs == nil {
		attachedIDs = []uint{}
	}
	c.JSON(http.StatusCreated, gin.H{
		"item": collectionDTO{
			ID:             col.ID,
			UserID:         col.UserID,
			ParentID:       col.ParentID,
			Title:          col.Title,
			Description:    col.Description,
			Status:         col.Status,
			ItemCount:      int64(len(attachedIDs)),
			TotalItemCount: int64(len(attachedIDs)),
			MaterialIDs:    attachedIDs,
			CreatedAt:      col.CreatedAt,
			UpdatedAt:      col.UpdatedAt,
		},
	})
}

type updateCollectionReq struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
}

func (h *CollectionHandler) Update(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return
	}
	var req updateCollectionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写合集名称"})
		return
	}
	title, desc, errMsg := validateCollectionMeta(req.Title, req.Description)
	if errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	user := middleware.CurrentUser(c)
	var col model.Collection
	if err := h.db.First(&col, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "合集不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询合集失败"})
		return
	}
	if col.Scope == model.CollectionScopePublic && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "公共合集不支持个人编辑"})
		return
	}
	if col.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改此合集"})
		return
	}
	if col.Status == model.CollectionStatusHidden && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "该合集已被临时隐藏，暂不可编辑"})
		return
	}

	if err := h.db.Model(&col).Updates(map[string]any{
		"title":       title,
		"description": desc,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新合集失败"})
		return
	}
	col.Title = title
	col.Description = desc
	c.JSON(http.StatusOK, gin.H{"message": "合集已更新", "item": col})
}

func (h *CollectionHandler) Delete(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return
	}
	user := middleware.CurrentUser(c)
	var col model.Collection
	if err := h.db.First(&col, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "合集不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询合集失败"})
		return
	}
	if col.Scope == model.CollectionScopePublic && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "公共合集不支持个人删除"})
		return
	}
	if col.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权删除此合集"})
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollectionTree(tx, col.UserID); err != nil {
			return err
		}
		if err := lockCollectionForDelete(tx, col.ID); err != nil {
			return err
		}
		if err := ensureNoCollectionChildren(tx, col.ID); err != nil {
			return err
		}
		if err := tx.Where("collection_id = ?", col.ID).Delete(&model.CollectionItem{}).Error; err != nil {
			return err
		}
		return tx.Delete(&col).Error
	}); err != nil {
		collectionTreeError(c, err, "删除合集失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "合集已解散（原资料文件已保留）"})
}

func (h *CollectionHandler) GetPublic(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return
	}

	var col model.Collection
	if err := h.db.Preload("User").Preload("User.Major").
		Where("id = ? AND (status = ? OR status = '')", id, model.CollectionStatusActive).
		First(&col).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "合集不存在或暂不可见"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取合集失败"})
		return
	}

	var rows []model.Material
	if err := h.db.Model(&model.Material{}).
		Joins("JOIN collection_items ci ON ci.material_id = materials.id").
		Where("ci.collection_id = ? AND materials.status = ?", col.ID, model.MaterialStatusActive).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order("ci.sort_order ASC, ci.created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取合集资料失败"})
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

	var creatorMajorName string
	if col.User.Major != nil {
		creatorMajorName = col.User.Major.Name
	}
	scope := col.Scope
	if scope == "" {
		scope = model.CollectionScopePersonal
	}
	c.JSON(http.StatusOK, gin.H{
		"collection": collectionPublicDTO{
			ID:               col.ID,
			UserID:           col.UserID,
			Scope:            scope,
			Title:            col.Title,
			Description:      col.Description,
			CreatorNickname:  col.User.Nickname,
			CreatorAvatarURL: col.User.AvatarURL(),
			CreatorBadge:     col.User.BadgeLabel(),
			CreatorBadgeKind: col.User.BadgeKind(),
			CreatorMajorName: creatorMajorName,
			ItemCount:        int64(len(items)),
			CreatedAt:        col.CreatedAt,
			UpdatedAt:        col.UpdatedAt,
		},
		"items": items,
	})
}

type collectionBatchItemsReq struct {
	MaterialIDs []uint `json:"material_ids" binding:"required,min=1"`
}

func (h *CollectionHandler) AddItems(c *gin.Context) {
	h.addItems(c, false)
}

// AddPersonalItems keeps Agent mutations limited to the caller's own personal collections.
func (h *CollectionHandler) AddPersonalItems(c *gin.Context) {
	h.addItems(c, true)
}

func (h *CollectionHandler) addItems(c *gin.Context, personalOnly bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return
	}
	var req collectionBatchItemsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择至少一份资料"})
		return
	}

	user := middleware.CurrentUser(c)
	var col model.Collection
	if err := h.db.First(&col, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "合集不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询合集失败"})
		return
	}
	if personalOnly && (col.UserID != user.ID || (col.Scope != model.CollectionScopePersonal && col.Scope != "")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "只能操作自己的个人合集"})
		return
	}
	if col.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权操作此合集"})
		return
	}

	var owned []model.Material
	if err := h.db.Select("id").
		Where("id IN ? AND uploader_id = ? AND status != ?", req.MaterialIDs, col.UserID, model.MaterialStatusDeleted).
		Find(&owned).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "校验资料归属失败"})
		return
	}
	if len(owned) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未找到属于你的有效资料"})
		return
	}

	ownedIDs := make([]uint, 0, len(owned))
	for _, m := range owned {
		ownedIDs = append(ownedIDs, m.ID)
	}

	var existing []model.CollectionItem
	_ = h.db.Where("collection_id = ? AND material_id IN ?", col.ID, ownedIDs).Find(&existing).Error
	existingSet := make(map[uint]bool, len(existing))
	for _, e := range existing {
		existingSet[e.MaterialID] = true
	}

	added := 0
	skipped := 0
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollectionForDelete(tx, col.ID); err != nil {
			return err
		}
		for _, mid := range ownedIDs {
			if existingSet[mid] {
				skipped++
				continue
			}
			if err := tx.Create(&model.CollectionItem{
				CollectionID: col.ID,
				MaterialID:   mid,
			}).Error; err != nil {
				return err
			}
			added++
		}
		return tx.Model(&model.Collection{}).Where("id = ?", col.ID).Update("updated_at", time.Now()).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "加入合集失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "已更新合集内容",
		"added":   added,
		"skipped": skipped,
	})
}

func (h *CollectionHandler) RemoveItems(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return
	}
	var req collectionBatchItemsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择至少一份资料"})
		return
	}

	user := middleware.CurrentUser(c)
	var col model.Collection
	if err := h.db.First(&col, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "合集不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询合集失败"})
		return
	}
	if col.UserID != user.ID && user.Role != model.RoleAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权操作此合集"})
		return
	}

	var removed int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("collection_id = ? AND material_id IN ?", col.ID, req.MaterialIDs).Delete(&model.CollectionItem{})
		if res.Error != nil {
			return res.Error
		}
		removed = res.RowsAffected
		return tx.Model(&model.Collection{}).Where("id = ?", col.ID).Update("updated_at", time.Now()).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "移出合集失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "已从合集移出",
		"removed": removed,
	})
}

// ListPublicMajorCollections lists all active public collections for 专业资料.
func (h *CollectionHandler) ListPublicMajorCollections(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	query := h.db.Model(&model.Collection{}).
		Where("scope = ? AND (status = ? OR status = '')", model.CollectionScopePublic, model.CollectionStatusActive)
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(LOWER(title) LIKE LOWER(?) OR LOWER(description) LIKE LOWER(?))", like, like)
	}
	var cols []model.Collection
	if err := query.Order("updated_at DESC, id DESC").Find(&cols).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取专业资料公共合集失败"})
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
		Scan(&rows).Error

	type pubAgg struct {
		count     int64
		downloads int64
	}
	aggMap := make(map[uint]*pubAgg, len(cols))
	for _, r := range rows {
		a := aggMap[r.CollectionID]
		if a == nil {
			a = &pubAgg{}
			aggMap[r.CollectionID] = a
		}
		a.count++
		a.downloads += r.DownloadCount
	}

	for _, col := range cols {
		a := aggMap[col.ID]
		dto := collectionDTO{
			ID:          col.ID,
			UserID:      col.UserID,
			Scope:       model.CollectionScopePublic,
			Title:       col.Title,
			Description: col.Description,
			Status:      model.CollectionStatusActive,
			MaterialIDs: []uint{},
			CreatedAt:   col.CreatedAt,
			UpdatedAt:   col.UpdatedAt,
		}
		if a != nil {
			dto.ItemCount = a.count
			dto.TotalItemCount = a.count
			dto.TotalDownloads = a.downloads
		}
		items = append(items, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type createPublicMajorCollectionReq struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
}

// CreatePublicMajorCollection creates (or returns existing by title) a public collection for 专业资料.
func (h *CollectionHandler) CreatePublicMajorCollection(c *gin.Context) {
	var req createPublicMajorCollectionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写公共合集名称"})
		return
	}
	title, desc, errMsg := validateCollectionMeta(req.Title, req.Description)
	if errMsg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": errMsg})
		return
	}

	var existing model.Collection
	if err := h.db.Where("scope = ? AND (status = ? OR status = '') AND LOWER(TRIM(title)) = LOWER(TRIM(?))",
		model.CollectionScopePublic, model.CollectionStatusActive, title).
		First(&existing).Error; err == nil {
		c.JSON(http.StatusOK, gin.H{
			"existed": true,
			"item": collectionDTO{
				ID:          existing.ID,
				UserID:      existing.UserID,
				Scope:       model.CollectionScopePublic,
				Title:       existing.Title,
				Description: existing.Description,
				Status:      model.CollectionStatusActive,
				MaterialIDs: []uint{},
				CreatedAt:   existing.CreatedAt,
				UpdatedAt:   existing.UpdatedAt,
			},
		})
		return
	}

	user := middleware.CurrentUser(c)
	col := model.Collection{
		UserID:      user.ID,
		Scope:       model.CollectionScopePublic,
		Title:       title,
		Description: desc,
		Status:      model.CollectionStatusActive,
	}
	if err := h.db.Create(&col).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建公共合集失败"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"existed": false,
		"item": collectionDTO{
			ID:          col.ID,
			UserID:      col.UserID,
			Scope:       model.CollectionScopePublic,
			Title:       col.Title,
			Description: col.Description,
			Status:      model.CollectionStatusActive,
			MaterialIDs: []uint{},
			CreatedAt:   col.CreatedAt,
			UpdatedAt:   col.UpdatedAt,
		},
	})
}

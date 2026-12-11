package handler

import (
	"errors"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxPersonalCollectionDepth = 8

var (
	errCollectionParent   = errors.New("上级合集必须是该账号自己的可编辑个人合集")
	errCollectionCycle    = errors.New("不能把合集移入自己或其下级")
	errCollectionDepth    = errors.New("个人合集最多嵌套 8 层")
	errCollectionChildren = errors.New("请先移走或解散下级合集")
	errCollectionNotEmpty = errors.New("只可删除空的个人合集")
)

func personalCollectionQuery(db *gorm.DB, userID uint) *gorm.DB {
	return db.Model(&model.Collection{}).Where("user_id = ? AND (scope = ? OR scope = '')", userID, model.CollectionScopePersonal)
}

func normalizeCollectionParent(id *uint) *uint {
	if id == nil || *id == 0 {
		return nil
	}
	return id
}

// Serialize structural edits for one owner. FK constraints backstop concurrent
// links from upload paths, separate sessions, and administrative handlers.
func lockCollectionTree(tx *gorm.DB, userID uint) error {
	var user model.User
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&user, userID).Error
}

func lockCollectionForDelete(tx *gorm.DB, id uint) error {
	var col model.Collection
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&col, id).Error
}

func ensureNoCollectionChildren(tx *gorm.DB, id uint) error {
	var count int64
	if err := tx.Model(&model.Collection{}).Where("parent_id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return errCollectionChildren
	}
	return nil
}

func validateCollectionParent(tx *gorm.DB, owner, moving uint, parent *uint, subtreeHeight int) error {
	seen := map[uint]bool{}
	if moving != 0 {
		seen[moving] = true
	}
	depth := subtreeHeight
	for id := parent; id != nil; {
		if seen[*id] {
			return errCollectionCycle
		}
		seen[*id] = true
		depth++
		if depth > maxPersonalCollectionDepth {
			return errCollectionDepth
		}
		var row model.Collection
		err := personalCollectionQuery(tx, owner).Where("id = ? AND (status = ? OR status = '')", *id, model.CollectionStatusActive).
			Select("id", "parent_id").First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errCollectionParent
		}
		if err != nil {
			return err
		}
		id = row.ParentID
	}
	if depth > maxPersonalCollectionDepth {
		return errCollectionDepth
	}
	return nil
}

func collectionSubtreeHeight(tx *gorm.DB, owner, root uint) (int, error) {
	level := []uint{root}
	seen := map[uint]bool{root: true}
	for depth := 1; depth <= maxPersonalCollectionDepth; depth++ {
		var children []uint
		if err := personalCollectionQuery(tx, owner).Where("parent_id IN ?", level).Pluck("id", &children).Error; err != nil {
			return 0, err
		}
		if len(children) == 0 {
			return depth, nil
		}
		for _, child := range children {
			if seen[child] {
				return 0, errCollectionCycle
			}
			seen[child] = true
		}
		level = children
	}
	return 0, errCollectionDepth
}

func collectionTreeError(c *gin.Context, err error, fallback string) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "找不到可操作的个人合集"})
	case errors.Is(err, errCollectionParent):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, errCollectionChildren), errors.Is(err, errCollectionNotEmpty):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, errCollectionCycle), errors.Is(err, errCollectionDepth):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": fallback})
	}
}

func collectionURLID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的合集 ID"})
		return 0, false
	}
	return uint(id), true
}

func (h *CollectionHandler) MovePersonal(c *gin.Context) {
	id, ok := collectionURLID(c)
	if !ok {
		return
	}
	var req struct {
		ParentID *uint `json:"parent_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ParentID == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定上级合集，0 表示移到顶层"})
		return
	}
	owner := middleware.CurrentUser(c).ID
	parent := normalizeCollectionParent(req.ParentID)
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollectionTree(tx, owner); err != nil {
			return err
		}
		var col model.Collection
		if err := personalCollectionQuery(tx, owner).Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND (status = ? OR status = '')", id, model.CollectionStatusActive).First(&col).Error; err != nil {
			return err
		}
		height, err := collectionSubtreeHeight(tx, owner, id)
		if err != nil {
			return err
		}
		if err := validateCollectionParent(tx, owner, id, parent, height); err != nil {
			return err
		}
		return tx.Model(&col).Update("parent_id", parent).Error
	}); err != nil {
		collectionTreeError(c, err, "移动合集失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "parent_id": parent})
}

func (h *CollectionHandler) DeleteEmptyPersonal(c *gin.Context) {
	id, ok := collectionURLID(c)
	if !ok {
		return
	}
	owner := middleware.CurrentUser(c).ID
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockCollectionTree(tx, owner); err != nil {
			return err
		}
		var col model.Collection
		if err := personalCollectionQuery(tx, owner).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&col).Error; err != nil {
			return err
		}
		// Atomic and non-cascading. All membership rows count, even when the
		// linked material is pending, hidden, or otherwise absent from UI lists.
		res := tx.Where("id = ? AND user_id = ? AND (scope = ? OR scope = '')", id, owner, model.CollectionScopePersonal).
			Where("NOT EXISTS (SELECT 1 FROM collection_items WHERE collection_id = ?)", id).
			Where("NOT EXISTS (SELECT 1 FROM collections WHERE parent_id = ?)", id).
			Delete(&model.Collection{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errCollectionNotEmpty
		}
		return nil
	}); err != nil {
		collectionTreeError(c, err, "删除合集失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "deleted": true})
}

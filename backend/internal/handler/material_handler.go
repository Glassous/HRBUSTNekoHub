package handler

import (
	"context"
	"errors"
	"fmt"
	"hrbust-nekohub/internal/audit"
	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/moderation"
	"hrbust-nekohub/internal/notification"
	"hrbust-nekohub/internal/pkg/s3util"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var allowedExtensions = map[string]bool{
	".pdf": true, ".doc": true, ".docx": true,
	".ppt": true, ".pptx": true, ".xls": true, ".xlsx": true,
	".zip": true, ".rar": true, ".7z": true,
	".md": true, ".txt": true, ".png": true, ".jpg": true, ".jpeg": true,
}

var previewContentTypes = map[string]string{
	"pdf":  "application/pdf",
	"png":  "image/png",
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"md":   "text/plain; charset=utf-8",
	"txt":  "text/plain; charset=utf-8",
	"doc":  "application/msword",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"ppt":  "application/vnd.ms-powerpoint",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"xls":  "application/vnd.ms-excel",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

func isValidSHA256(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := 0; i < len(hash); i++ {
		c := hash[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeTags(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		tag := strings.TrimSpace(strings.ReplaceAll(t, ",", ""))
		if tag == "" || len([]rune(tag)) > 16 {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func splitTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

var allowedReportReasons = map[string]bool{
	"mismatch":  true,
	"copyright": true,
	"spam":      true,
	"illegal":   true,
	"other":     true,
}

// escapeLike escapes SQL LIKE/ILIKE wildcard characters so user input is matched literally.
func escapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(q)
}

type MaterialHandler struct {
	db             *gorm.DB
	cfg            *config.Config
	s3Pool         *s3util.Pool
	limiter        *downloadLimiter
	previewLimiter *downloadLimiter
	modSvc         *moderation.Service
	audit          *audit.Recorder
	notifSvc       *notification.Service
}

func NewMaterialHandler(db *gorm.DB, cfg *config.Config, pool *s3util.Pool) *MaterialHandler {
	return &MaterialHandler{
		db:             db,
		cfg:            cfg,
		s3Pool:         pool,
		limiter:        newDownloadLimiter(time.Now),
		previewLimiter: newDownloadLimiter(time.Now),
	}
}

func (h *MaterialHandler) WithModeration(modSvc *moderation.Service) *MaterialHandler {
	h.modSvc = modSvc
	return h
}

func (h *MaterialHandler) WithAudit(rec *audit.Recorder) *MaterialHandler {
	h.audit = rec
	return h
}

func (h *MaterialHandler) WithNotification(svc *notification.Service) *MaterialHandler {
	h.notifSvc = svc
	return h
}

type downloadPair struct {
	userID     uint
	materialID uint64
}

type downloadLimiter struct {
	mu       sync.Mutex
	userHits map[uint][]time.Time
	pairLast map[downloadPair]time.Time
	nowFn    func() time.Time
}

func newDownloadLimiter(nowFn func() time.Time) *downloadLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &downloadLimiter{
		userHits: make(map[uint][]time.Time),
		pairLast: make(map[downloadPair]time.Time),
		nowFn:    nowFn,
	}
}

const (
	downloadPairCooldown = 5 * time.Second
	downloadUserWindow   = time.Minute
	downloadUserLimit    = 15
)

func (l *downloadLimiter) allow(userID uint, materialID uint64) (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	windowStart := now.Add(-downloadUserWindow)
	pair := downloadPair{userID: userID, materialID: materialID}

	if len(l.pairLast) > 2048 {
		for k, ts := range l.pairLast {
			if now.Sub(ts) >= downloadPairCooldown {
				delete(l.pairLast, k)
			}
		}
	}
	if len(l.userHits) > 512 {
		for uid, list := range l.userHits {
			kept := list[:0]
			for _, ts := range list {
				if ts.After(windowStart) {
					kept = append(kept, ts)
				}
			}
			if len(kept) == 0 {
				delete(l.userHits, uid)
			} else {
				l.userHits[uid] = kept
			}
		}
	}

	if last, ok := l.pairLast[pair]; ok && now.Sub(last) < downloadPairCooldown {
		return false, "请勿短时间内重复获取同一资料的下载链接，请稍后再试"
	}

	recent := l.userHits[userID][:0]
	for _, ts := range l.userHits[userID] {
		if ts.After(windowStart) {
			recent = append(recent, ts)
		}
	}
	if len(recent) >= downloadUserLimit {
		l.userHits[userID] = recent
		return false, "获取下载链接过于频繁，请 1 分钟后再试"
	}

	l.userHits[userID] = append(recent, now)
	l.pairLast[pair] = now
	return true, ""
}

type materialCollectionRef struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
	Scope string `json:"scope,omitempty"`
}

type materialPublicDTO struct {
	ID                uint                    `json:"id"`
	Category          string                  `json:"category"`
	Title             string                  `json:"title"`
	Description       string                  `json:"description"`
	MajorID           *uint                   `json:"major_id"`
	College           string                  `json:"college"`
	MajorName         string                  `json:"major_name"`
	CourseID          *uint                   `json:"course_id,omitempty"`
	CourseName        string                  `json:"course_name"`
	Grade             int                     `json:"grade"`
	FileName          string                  `json:"file_name"`
	FileSize          int64                   `json:"file_size"`
	FileExt           string                  `json:"file_ext"`
	Semester          string                  `json:"semester"`
	Tags              []string                `json:"tags"`
	UploaderID        uint                    `json:"uploader_id"`
	UploaderNickname  string                  `json:"uploader_nickname"`
	UploaderAvatarURL string                  `json:"uploader_avatar_url,omitempty"`
	UploaderMajorID   *uint                   `json:"uploader_major_id,omitempty"`
	UploaderMajorName string                  `json:"uploader_major_name,omitempty"`
	UploaderCollege   string                  `json:"uploader_college,omitempty"`
	UploaderVerified  bool                    `json:"uploader_verified"`
	UploaderBanned    bool                    `json:"uploader_banned"`
	UploaderBadge            string                  `json:"uploader_badge"`
	UploaderBadgeKind        string                  `json:"uploader_badge_kind"`
	UploaderRole             string                  `json:"uploader_role,omitempty"`
	UploaderIsFeaturedAuthor bool                    `json:"uploader_is_featured_author"`
	UploaderIsContributor    bool                    `json:"uploader_is_contributor"`
	Collections       []materialCollectionRef `json:"collections,omitempty"`
	DownloadCount     int64                   `json:"download_count"`
	LikeCount         int64                   `json:"like_count"`
	FavoriteCount     int64                   `json:"favorite_count"`
	CommentCount      int64                   `json:"comment_count"`
	ShareCount        int64                   `json:"share_count"`
	IsFeatured            bool       `json:"is_featured"`
	FeaturedAt            *time.Time `json:"featured_at,omitempty"`
	IsOutdated            bool       `json:"is_outdated"`
	OutdatedReason        string     `json:"outdated_reason,omitempty"`
	OutdatedAt            *time.Time `json:"outdated_at,omitempty"`
	OutdatedBy            *uint      `json:"outdated_by,omitempty"`
	OutdatedFeedbackCount int64      `json:"outdated_feedback_count"`
	OutdatedFeedbackByMe  bool       `json:"outdated_feedback_by_me"`
	HiddenReason          string     `json:"hidden_reason,omitempty"`
	HiddenAt              *time.Time `json:"hidden_at,omitempty"`
	LikedByMe             bool       `json:"liked_by_me"`
	FavoritedByMe         bool       `json:"favorited_by_me"`
	Status                string     `json:"status"`
	CreatedAt             time.Time  `json:"created_at"`
}

func toMaterialPublicDTO(m *model.Material) materialPublicDTO {
	var uploaderMajorName, uploaderCollege string
	if m.Uploader.Major != nil {
		uploaderMajorName = m.Uploader.Major.Name
		uploaderCollege = m.Uploader.Major.College
	}
	category := m.Category
	if category == "" {
		category = model.MaterialCategoryCourse
	}
	var college, majorName string
	if m.MajorID != nil && *m.MajorID > 0 && m.Major != nil {
		college = m.Major.College
		majorName = m.Major.Name
	}
	return materialPublicDTO{
		ID:                m.ID,
		Category:          category,
		Title:             m.Title,
		Description:       m.Description,
		MajorID:           m.MajorID,
		College:           college,
		MajorName:         majorName,
		CourseID:          m.CourseID,
		CourseName:        m.CourseName,
		Grade:             m.Grade,
		FileName:          m.FileName,
		FileSize:          m.FileSize,
		FileExt:           m.FileExt,
		Semester:          m.Semester,
		Tags:              splitTags(m.Tags),
		UploaderID:        m.UploaderID,
		UploaderNickname:  m.Uploader.Nickname,
		UploaderAvatarURL: m.Uploader.AvatarURL(),
		UploaderMajorID:   m.Uploader.MajorID,
		UploaderMajorName: uploaderMajorName,
		UploaderCollege:   uploaderCollege,
		UploaderVerified:  m.Uploader.IsVerified,
		UploaderBanned:    m.Uploader.IsBanned,
		UploaderBadge:            m.Uploader.BadgeLabel(),
		UploaderBadgeKind:        m.Uploader.BadgeKind(),
		UploaderRole:             m.Uploader.Role,
		UploaderIsFeaturedAuthor: m.Uploader.IsEffectiveFeaturedAuthor(),
		UploaderIsContributor:    m.Uploader.IsEffectiveContributor(),
		DownloadCount:     m.DownloadCount,
		LikeCount:         m.LikeCount,
		FavoriteCount:     m.FavoriteCount,
		CommentCount:      m.CommentCount,
		ShareCount:        m.ShareCount,
		IsFeatured:            m.IsFeatured,
		FeaturedAt:            m.FeaturedAt,
		IsOutdated:            m.IsOutdated,
		OutdatedReason:        m.OutdatedReason,
		OutdatedAt:            m.OutdatedAt,
		OutdatedBy:            m.OutdatedBy,
		OutdatedFeedbackCount: m.OutdatedFeedbackCount,
		HiddenReason:          m.HiddenReason,
		HiddenAt:              m.HiddenAt,
		Status:                m.Status,
		CreatedAt:             m.CreatedAt,
	}
}

func (h *MaterialHandler) attachCollections(items []materialPublicDTO) {
	if len(items) == 0 || h.db == nil {
		return
	}
	ids := make([]uint, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	var rows []struct {
		MaterialID   uint
		CollectionID uint
		Title        string
		Scope        string
	}
	if err := h.db.Table("collection_items ci").
		Select("ci.material_id AS material_id, c.id AS collection_id, c.title AS title, c.scope AS scope").
		Joins("JOIN collections c ON c.id = ci.collection_id").
		Where("ci.material_id IN ? AND (c.status = ? OR c.status = '')", ids, model.CollectionStatusActive).
		Order("ci.created_at ASC, c.id ASC").
		Scan(&rows).Error; err != nil {
		return
	}
	byMat := make(map[uint][]materialCollectionRef)
	for _, r := range rows {
		scope := r.Scope
		if scope == "" {
			scope = model.CollectionScopePersonal
		}
		byMat[r.MaterialID] = append(byMat[r.MaterialID], materialCollectionRef{
			ID:    r.CollectionID,
			Title: r.Title,
			Scope: scope,
		})
	}
	for i := range items {
		if cols := byMat[items[i].ID]; len(cols) > 0 {
			items[i].Collections = cols
		}
	}
}

func (h *MaterialHandler) hydrateMaterials(c *gin.Context, rows []model.Material) []materialPublicDTO {
	items := make([]materialPublicDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toMaterialPublicDTO(&rows[i]))
	}
	h.attachUserStates(c, items)
	h.attachCollections(items)
	return items
}

func (h *MaterialHandler) attachUserStates(c *gin.Context, items []materialPublicDTO) {
	user := middleware.CurrentUser(c)
	if user == nil || len(items) == 0 || h.db == nil {
		return
	}
	ids := make([]uint, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	var likes []model.MaterialLike
	_ = h.db.Where("user_id = ? AND material_id IN ?", user.ID, ids).Find(&likes).Error
	likedSet := make(map[uint]bool, len(likes))
	for _, l := range likes {
		likedSet[l.MaterialID] = true
	}

	var favs []model.MaterialFavorite
	_ = h.db.Where("user_id = ? AND material_id IN ?", user.ID, ids).Find(&favs).Error
	favSet := make(map[uint]bool, len(favs))
	for _, f := range favs {
		favSet[f.MaterialID] = true
	}

	outdatedFbSet := make(map[uint]bool)
	if h.db.Migrator().HasTable(&model.MaterialOutdatedFeedback{}) {
		var fbs []model.MaterialOutdatedFeedback
		_ = h.db.Where("user_id = ? AND material_id IN ? AND status = ?", user.ID, ids, model.OutdatedFeedbackPending).Find(&fbs).Error
		for _, fb := range fbs {
			outdatedFbSet[fb.MaterialID] = true
		}
	}

	for i := range items {
		items[i].LikedByMe = likedSet[items[i].ID]
		items[i].FavoritedByMe = favSet[items[i].ID]
		items[i].OutdatedFeedbackByMe = outdatedFbSet[items[i].ID]
	}
}

func (h *MaterialHandler) resolveSharedCourseNamesForMajors(majorIDs []uint) []string {
	return resolveVisibleCourseNamesForMajors(h.db, majorIDs)
}

func applyCourseGradeFilter(query *gorm.DB, db *gorm.DB, course string, majorID uint, grade int) *gorm.DB {
	if grade == 0 {
		return query.Where("materials.grade = 0")
	}
	if grade < 0 || grade > 4 || db == nil {
		return query
	}
	if majorID > 0 {
		vis := resolveVisibleCoursesForMajorsAndGrade(db, []uint{majorID}, grade)
		norm := normalizeCourseName(course)
		if slices.Contains(vis.FixedGradeNames, norm) {
			return query
		}
		if slices.Contains(vis.MultiGradeNames, norm) {
			return query.Where("(materials.grade = ? OR materials.grade = 0)", grade)
		}
		if slices.Contains(vis.OverriddenOtherNames, norm) {
			return query.Where("materials.major_id = ? AND materials.grade = ?", majorID, grade)
		}
		return query.Where("materials.grade = ?", grade)
	}

	var matchedCourses []model.Course
	_ = db.Where("LOWER(TRIM(name)) = LOWER(TRIM(?))", course).Find(&matchedCourses).Error
	if len(matchedCourses) == 0 {
		return query.Where("materials.grade = ?", grade)
	}
	hasGradeZero := false
	courseIDs := make([]uint, 0, len(matchedCourses))
	for _, mc := range matchedCourses {
		if mc.Grade == grade {
			return query
		}
		if mc.Grade == 0 {
			hasGradeZero = true
		}
		courseIDs = append(courseIDs, mc.ID)
	}
	if db.Migrator().HasTable(&model.CourseMajor{}) && len(courseIDs) > 0 {
		var cnt int64
		_ = db.Model(&model.CourseMajor{}).Where("course_id IN ? AND grade = ?", courseIDs, grade).Count(&cnt).Error
		if cnt > 0 {
			return query
		}
	}
	if hasGradeZero {
		return query.Where("(materials.grade = ? OR materials.grade = 0)", grade)
	}
	return query.Where("materials.grade = ?", grade)
}

func applyMajorsGradeFilter(query *gorm.DB, db *gorm.DB, majorIDs []uint, grade int, college string) *gorm.DB {
	if grade == 0 {
		return query.Where("materials.grade = 0")
	}
	if grade < 0 || grade > 4 || db == nil {
		return query
	}
	vis := resolveVisibleCoursesForMajorsAndGrade(db, majorIDs, grade)
	generalID := generalMajorIDFromDB(db)

	clauses := make([]string, 0, 4)
	args := make([]any, 0, 8)
	if college != "" {
		clauses = append(clauses, "(majors.college = ? AND materials.grade = ?)")
		args = append(args, college, grade)
	} else if len(majorIDs) > 0 {
		clauses = append(clauses, "(materials.major_id = ? AND materials.grade = ?)")
		args = append(args, majorIDs[0], grade)
	}
	if len(vis.FixedGradeNames) > 0 {
		clauses = append(clauses, "LOWER(TRIM(materials.course_name)) IN ?")
		args = append(args, vis.FixedGradeNames)
	}
	if len(vis.MultiGradeNames) > 0 {
		clauses = append(clauses, "(LOWER(TRIM(materials.course_name)) IN ? AND (materials.grade = ? OR materials.grade = 0))")
		args = append(args, vis.MultiGradeNames, grade)
	}
	if generalID > 0 {
		if len(vis.NonMatchedNames) > 0 {
			clauses = append(clauses, "(materials.major_id = ? AND (materials.grade = ? OR materials.grade = 0) AND LOWER(TRIM(materials.course_name)) NOT IN ?)")
			args = append(args, generalID, grade, vis.NonMatchedNames)
		} else {
			clauses = append(clauses, "(materials.major_id = ? AND (materials.grade = ? OR materials.grade = 0))")
			args = append(args, generalID, grade)
		}
	}
	if len(clauses) == 0 {
		return query.Where("materials.grade = ?", grade)
	}
	return query.Where("("+strings.Join(clauses, " OR ")+")", args...)
}

func (h *MaterialHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}

	category := strings.TrimSpace(c.Query("category"))
	college := strings.TrimSpace(c.Query("college"))
	majorIDStr := strings.TrimSpace(c.Query("major_id"))
	course := strings.TrimSpace(c.Query("course"))
	collectionIDStr := strings.TrimSpace(c.Query("collection_id"))
	gradeStr := strings.TrimSpace(c.Query("grade"))
	tag := strings.TrimSpace(c.Query("tag"))
	semester := strings.TrimSpace(c.Query("semester"))
	featured := strings.TrimSpace(c.Query("featured"))
	featuredAuthor := strings.TrimSpace(c.Query("featured_author"))
	contributor := strings.TrimSpace(c.Query("contributor"))
	outdated := strings.TrimSpace(c.Query("outdated"))
	sortBy := strings.TrimSpace(c.Query("sort"))
	q := strings.TrimSpace(c.Query("q"))

	gradeFilter := -1
	if gradeStr != "" {
		if g, err := strconv.Atoi(gradeStr); err == nil && g >= 0 && g <= 4 {
			gradeFilter = g
		}
	}
	var parsedMajorID uint
	if majorIDStr != "" {
		if mid, err := strconv.ParseUint(majorIDStr, 10, 64); err == nil && mid > 0 {
			parsedMajorID = uint(mid)
		}
	}

	query := h.db.Model(&model.Material{}).
		Joins("LEFT JOIN majors ON majors.id = materials.major_id").
		Where("materials.status = ?", model.MaterialStatusActive)

	if category == model.MaterialCategoryCourse {
		query = query.Where("(materials.category = ? OR materials.category = '')", model.MaterialCategoryCourse)
	} else if category == model.MaterialCategoryMajor {
		query = query.Where("materials.category = ?", model.MaterialCategoryMajor)
	}

	if collectionIDStr != "" {
		if cid, err := strconv.ParseUint(collectionIDStr, 10, 64); err == nil && cid > 0 {
			query = query.Joins("JOIN collection_items ci ON ci.material_id = materials.id").
				Joins("JOIN collections col_filter ON col_filter.id = ci.collection_id").
				Where("ci.collection_id = ? AND (col_filter.status = ? OR col_filter.status = '')", cid, model.CollectionStatusActive)
		}
	}

	// Selecting a specific course displays uploads for that same course across ALL majors.
	if course != "" {
		query = query.Where("LOWER(TRIM(materials.course_name)) = LOWER(TRIM(?))", course)
		if gradeFilter >= 0 {
			query = applyCourseGradeFilter(query, h.db, course, parsedMajorID, gradeFilter)
		}
	} else if parsedMajorID > 0 {
		if gradeFilter > 0 {
			query = applyMajorsGradeFilter(query, h.db, []uint{parsedMajorID}, gradeFilter, "")
		} else {
			sharedCourses := h.resolveSharedCourseNamesForMajors([]uint{parsedMajorID})
			if len(sharedCourses) > 0 {
				query = query.Where("(materials.major_id = ? OR LOWER(TRIM(materials.course_name)) IN ?)", parsedMajorID, sharedCourses)
			} else {
				query = query.Where("materials.major_id = ?", parsedMajorID)
			}
			if gradeFilter == 0 {
				query = query.Where("materials.grade = 0")
			}
		}
	} else if college != "" {
		var collegeMajorIDs []uint
		_ = h.db.Model(&model.Major{}).Where("college = ?", college).Pluck("id", &collegeMajorIDs).Error
		if gradeFilter > 0 && len(collegeMajorIDs) > 0 {
			query = applyMajorsGradeFilter(query, h.db, collegeMajorIDs, gradeFilter, college)
		} else {
			sharedCourses := h.resolveSharedCourseNamesForMajors(collegeMajorIDs)
			if len(sharedCourses) > 0 {
				query = query.Where("(majors.college = ? OR LOWER(TRIM(materials.course_name)) IN ?)", college, sharedCourses)
			} else {
				query = query.Where("majors.college = ?", college)
			}
			if gradeFilter >= 0 {
				query = query.Where("materials.grade = ?", gradeFilter)
			}
		}
	} else if gradeFilter >= 0 {
		query = query.Where("materials.grade = ?", gradeFilter)
	}
	if tag != "" {
		query = query.Where("(',' || materials.tags || ',') LIKE ?", "%,"+escapeLike(tag)+",%")
	}
	if semester != "" {
		query = query.Where("materials.semester = ?", semester)
	}
	if featured == "1" || strings.EqualFold(featured, "true") {
		query = query.Where("materials.is_featured = ?", true)
	}
	if featuredAuthor == "1" || strings.EqualFold(featuredAuthor, "true") {
		query = query.Joins("JOIN users uploader ON uploader.id = materials.uploader_id").
			Where("uploader.is_featured_author = ? AND uploader.is_verified = ? AND uploader.is_banned = ? AND uploader.role <> ?", true, true, false, model.RoleAdmin)
	}
	if contributor == "1" || strings.EqualFold(contributor, "true") {
		query = query.Joins("JOIN users contributor_uploader ON contributor_uploader.id = materials.uploader_id").
			Where("contributor_uploader.is_contributor = ? AND contributor_uploader.is_verified = ? AND contributor_uploader.is_banned = ? AND contributor_uploader.role <> ?", true, true, false, model.RoleAdmin)
	}
	switch strings.ToLower(outdated) {
	case "1", "true", "only":
		query = query.Where("materials.is_outdated = ?", true)
	case "0", "false", "exclude":
		query = query.Where("materials.is_outdated = ?", false)
	}
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		query = query.Where("(LOWER(materials.title) LIKE LOWER(?) OR LOWER(materials.course_name) LIKE LOWER(?) OR LOWER(materials.description) LIKE LOWER(?))", like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料总数失败"})
		return
	}

	orderClause := "materials.created_at DESC"
	switch sortBy {
	case "hot":
		orderClause = "materials.download_count DESC, materials.created_at DESC"
	case "likes":
		orderClause = "materials.like_count DESC, materials.created_at DESC"
	}

	var rows []model.Material
	if err := query.Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order(orderClause).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料列表失败"})
		return
	}

	items := h.hydrateMaterials(c, rows)
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *MaterialHandler) Get(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}

	var m model.Material
	if err := h.db.Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Where("id = ? AND status = ?", id, model.MaterialStatusActive).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料失败"})
		return
	}
	dto := h.hydrateMaterials(c, []model.Material{m})
	c.JSON(http.StatusOK, gin.H{"item": dto[0]})
}

func (h *MaterialHandler) ListMine(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.Material
	if err := h.db.Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Where("uploader_id = ? AND status != ?", user.ID, model.MaterialStatusDeleted).
		Order("created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取我的上传失败"})
		return
	}
	items := h.hydrateMaterials(c, rows)
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type presignUploadReq struct {
	Category       string   `json:"category"`
	MajorID        uint     `json:"major_id"`
	CourseID       *uint    `json:"course_id"`
	CourseName     string   `json:"course_name"`
	Grade          int      `json:"grade"`
	ShareScope     string   `json:"share_scope"`
	SharedMajorIDs []uint   `json:"shared_major_ids"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	FileName       string   `json:"file_name" binding:"required"`
	FileSize       int64    `json:"file_size" binding:"required"`
	ContentType    string   `json:"content_type"`
	FileHash       string   `json:"file_hash"`
	Semester             string   `json:"semester"`
	Tags                 []string `json:"tags"`
	CollectionID         *uint    `json:"collection_id"`
	PersonalCollectionID *uint    `json:"personal_collection_id"`
}

// overUploadDailyQuota enforces a rolling 24h per-user upload budget. It counts
// pending rows too, so repeatedly obtaining presign URLs cannot bypass it.
// Effective featured authors (IsFeaturedAuthor + verified + not banned, see
// model.User.IsEffectiveFeaturedAuthor) are exempt from the file-count cap
// only: the daily total-bytes cap, the single-file size cap and the presign
// rate limit still apply.
func (h *MaterialHandler) overUploadDailyQuota(c *gin.Context, user *model.User, size int64) bool {
	if user == nil || h.cfg == nil || h.db == nil {
		return false
	}
	if h.cfg.UploadDailyMaxFiles <= 0 && h.cfg.UploadDailyMaxBytes <= 0 {
		return false
	}
	var agg struct {
		Count int64
		Total int64
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	if err := h.db.Model(&model.Material{}).
		Select("COUNT(*) AS count, COALESCE(SUM(file_size), 0) AS total").
		Where("uploader_id = ? AND status != ? AND created_at >= ?", user.ID, model.MaterialStatusDeleted, cutoff).
		Scan(&agg).Error; err != nil {
		return false
	}
	if !user.IsEffectiveFeaturedAuthor() && h.cfg.UploadDailyMaxFiles > 0 && agg.Count >= int64(h.cfg.UploadDailyMaxFiles) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": fmt.Sprintf("过去 24 小时最多上传 %d 个文件，请明天再试", h.cfg.UploadDailyMaxFiles),
		})
		return true
	}
	if h.cfg.UploadDailyMaxBytes > 0 && agg.Total+size > h.cfg.UploadDailyMaxBytes {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error": fmt.Sprintf("过去 24 小时上传总量接近上限（%d MiB），请明天再试", h.cfg.UploadDailyMaxBytes/(1024*1024)),
		})
		return true
	}
	return false
}

func (h *MaterialHandler) PresignUpload(c *gin.Context) {
	h.presignUpload(c, false)
}

func (h *MaterialHandler) PresignAgentUpload(c *gin.Context) {
	h.presignUpload(c, true)
}

func validatePersonalCollectionAccess(db *gorm.DB, collectionID uint, ownerID uint, notFoundMsg, publicMsg, forbidMsg string) (int, string) {
	var col model.Collection
	if err := db.First(&col, collectionID).Error; err != nil {
		return http.StatusBadRequest, notFoundMsg
	}
	if col.Scope == model.CollectionScopePublic {
		return http.StatusBadRequest, publicMsg
	}
	if col.UserID != ownerID {
		return http.StatusForbidden, forbidMsg
	}
	return 0, ""
}

func validatePublicMajorCollectionAccess(db *gorm.DB, collectionID uint) (int, string) {
	var col model.Collection
	if err := db.Where("id = ? AND (status = ? OR status = '')", collectionID, model.CollectionStatusActive).
		First(&col).Error; err != nil {
		return http.StatusBadRequest, "所选专业专题不存在或不可用"
	}
	if col.Scope != model.CollectionScopePublic {
		return http.StatusBadRequest, "专业资料必须加入专业专题"
	}
	return 0, ""
}

func replaceMaterialCollectionsByScopeTx(tx *gorm.DB, materialID uint, scope string, newCollectionID uint) error {
	var scopeColIDs []uint
	q := tx.Model(&model.Collection{})
	if scope == model.CollectionScopePublic {
		q = q.Where("scope = ?", model.CollectionScopePublic)
	} else {
		q = q.Where("scope = ? OR scope = ''", model.CollectionScopePersonal)
	}
	if err := q.Pluck("id", &scopeColIDs).Error; err != nil {
		return err
	}
	if len(scopeColIDs) > 0 {
		if err := tx.Where("material_id = ? AND collection_id IN ?", materialID, scopeColIDs).Delete(&model.CollectionItem{}).Error; err != nil {
			return err
		}
	}
	if newCollectionID > 0 {
		var exists int64
		if err := tx.Model(&model.CollectionItem{}).Where("collection_id = ? AND material_id = ?", newCollectionID, materialID).Count(&exists).Error; err != nil {
			return err
		}
		if exists == 0 {
			if err := tx.Create(&model.CollectionItem{
				CollectionID: newCollectionID,
				MaterialID:   materialID,
			}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func resolveAndValidateCourseSharing(db *gorm.DB, major *model.Major, rawScope string, rawShared []uint) (string, []uint, error) {
	shareScope := strings.TrimSpace(rawScope)
	if !isValidCourseShareScope(shareScope) {
		return "", nil, errors.New("课程共享范围参数无效")
	}
	sharedMajorIDs, hasGeneralInShared, err := validateSharedMajorIDs(db, rawShared)
	if err != nil {
		return "", nil, err
	}
	if hasGeneralInShared || (major != nil && major.Code == "GENERAL") {
		shareScope = model.CourseShareAll
	}
	if shareScope == "" {
		if len(sharedMajorIDs) > 0 {
			shareScope = model.CourseShareShared
		} else {
			shareScope = model.CourseShareMajor
		}
	}
	return shareScope, sharedMajorIDs, nil
}

func (h *MaterialHandler) presignUpload(c *gin.Context, agent bool) {
	var req presignUploadReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请完整填写资料信息并选择要上传的文件"})
		return
	}
	category := strings.TrimSpace(req.Category)
	if category == "" {
		category = model.MaterialCategoryCourse
	}
	if category != model.MaterialCategoryCourse && category != model.MaterialCategoryMajor {
		c.JSON(http.StatusBadRequest, gin.H{"error": "资料分类参数无效（仅支持 course 或 major）"})
		return
	}
	if req.FileSize <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择有效的文件"})
		return
	}
	if req.FileSize > h.cfg.MaxUploadSizeBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("文件大小不能超过 %dMB", h.cfg.MaxUploadSizeBytes/(1024*1024))})
		return
	}

	safeName := filepath.Base(strings.TrimSpace(req.FileName))
	ext := strings.ToLower(filepath.Ext(safeName))
	if !allowedExtensions[ext] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的文件格式: " + ext})
		return
	}
	fileHash := strings.ToLower(strings.TrimSpace(req.FileHash))
	if fileHash != "" && !isValidSHA256(fileHash) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件哈希格式无效"})
		return
	}
	semester := strings.TrimSpace(req.Semester)
	if len([]rune(semester)) > 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "学期长度不能超过 32 个字符"})
		return
	}

	user := middleware.CurrentUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	if h.overUploadDailyQuota(c, user, req.FileSize) {
		return
	}
	var targetCollectionID uint
	var targetPersonalCollectionID uint
	var majorID *uint
	var courseID *uint
	var courseName string
	var grade int
	var shareScope string
	var sharedMajorIDs []uint
	var storageKey string

	if category == model.MaterialCategoryCourse {
		if req.MajorID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请选择所属专业"})
			return
		}
		courseName = strings.TrimSpace(req.CourseName)
		if courseName == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请填写课程名称"})
			return
		}
		if req.Grade < 0 || req.Grade > 4 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "年级必须为 0（通用）或 1~4（大一~大四）"})
			return
		}
		shareScope = strings.TrimSpace(req.ShareScope)
		if !isValidCourseShareScope(shareScope) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "课程共享范围参数无效"})
			return
		}

		var major model.Major
		if err := h.db.First(&major, req.MajorID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "所选专业不存在"})
			return
		}
		var err error
		shareScope, sharedMajorIDs, err = resolveAndValidateCourseSharing(h.db, &major, req.ShareScope, req.SharedMajorIDs)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if req.CollectionID != nil && *req.CollectionID > 0 {
			if st, msg := validatePersonalCollectionAccess(
				h.db, *req.CollectionID, user.ID,
				"所选合集不存在", "课程资料仅可加入个人合集", "只能将资料加入自己创建的合集",
			); st != 0 {
				c.JSON(st, gin.H{"error": msg})
				return
			}
			targetCollectionID = *req.CollectionID
		}

		mid := req.MajorID
		majorID = &mid
		courseID = req.CourseID
		grade = req.Grade
		storageKey = fmt.Sprintf("materials/%d/%d/%s%s", mid, grade, uuid.NewString(), ext)
	} else {
		if req.CollectionID == nil || *req.CollectionID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "专业资料必须选择或创建一个专业专题"})
			return
		}
		if st, msg := validatePublicMajorCollectionAccess(h.db, *req.CollectionID); st != 0 {
			c.JSON(st, gin.H{"error": msg})
			return
		}
		targetCollectionID = *req.CollectionID
		if req.PersonalCollectionID != nil && *req.PersonalCollectionID > 0 {
			if st, msg := validatePersonalCollectionAccess(
				h.db, *req.PersonalCollectionID, user.ID,
				"所选个人合集不存在", "个人合集不能选择专业专题", "只能将资料加入自己创建的个人合集",
			); st != 0 {
				c.JSON(st, gin.H{"error": msg})
				return
			}
			targetPersonalCollectionID = *req.PersonalCollectionID
		}
		storageKey = fmt.Sprintf("materials/major/%d/%s%s", targetCollectionID, uuid.NewString(), ext)
	}

	bucket, err := h.s3Pool.SelectBucketForUpload(c.Request.Context(), req.FileSize)
	if err != nil {
		status := http.StatusInternalServerError
		msg := "上传服务暂不可用，请稍后再试"
		if errors.Is(err, s3util.ErrNoAvailableBucket) {
			status = http.StatusInsufficientStorage
			msg = "当前可用上传空间不足，请联系管理员处理"
		}
		c.JSON(status, gin.H{"error": msg})
		return
	}

	ctx := c.Request.Context()
	var uploadURL string
	var signedHeaders http.Header
	if agent {
		uploadURL, signedHeaders, err = h.s3Pool.PresignAgentUpload(ctx, bucket.ID, storageKey, req.ContentType, req.FileSize, 15*time.Minute)
	} else {
		uploadURL, err = h.s3Pool.PresignUpload(ctx, bucket.ID, storageKey, req.ContentType, 15*time.Minute)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "上传初始化失败，请稍后重试"})
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSpace(strings.TrimSuffix(safeName, filepath.Ext(safeName)))
		if title == "" {
			title = safeName
		}
	}

	tags := normalizeTags(req.Tags)

	mat := model.Material{
		Category:            category,
		Title:               title,
		Description:         strings.TrimSpace(req.Description),
		MajorID:             majorID,
		CourseID:            courseID,
		CourseName:          courseName,
		Grade:               grade,
		FileName:            safeName,
		FileSize:            req.FileSize,
		FileExt:             strings.TrimPrefix(ext, "."),
		FileHash:            fileHash,
		Semester:            semester,
		Tags:                strings.Join(tags, ","),
		BucketID:            bucket.ID,
		StorageKey:          storageKey,
		UploaderID:          user.ID,
		PendingShareScope:   shareScope,
		PendingSharedMajors: formatUintIDsCSV(sharedMajorIDs),
		Status:              model.MaterialStatusPending,
	}
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&mat).Error; err != nil {
			return err
		}
		if targetCollectionID > 0 {
			if err := tx.Create(&model.CollectionItem{
				CollectionID: targetCollectionID,
				MaterialID:   mat.ID,
			}).Error; err != nil {
				return err
			}
		}
		if targetPersonalCollectionID > 0 && targetPersonalCollectionID != targetCollectionID {
			if err := tx.Create(&model.CollectionItem{
				CollectionID: targetPersonalCollectionID,
				MaterialID:   mat.ID,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存资料信息失败，请重试"})
		return
	}

	response := gin.H{
		"material_id": mat.ID,
		"upload_url":  uploadURL,
		"bucket_id":   bucket.ID,
	}
	if agent {
		response["upload_headers"] = signedHeaders
	}
	c.JSON(http.StatusOK, response)
}

func (h *MaterialHandler) ConfirmUpload(c *gin.Context) {
	h.confirmUpload(c, false)
}

func (h *MaterialHandler) ConfirmAgentUpload(c *gin.Context) {
	h.confirmUpload(c, true)
}

func (h *MaterialHandler) confirmUpload(c *gin.Context, agent bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var mat model.Material
	if err := h.db.First(&mat, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料记录不存在"})
		return
	}
	if mat.UploaderID != user.ID && (agent || user.Role != model.RoleAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权操作此资料"})
		return
	}
	if mat.Status == model.MaterialStatusActive {
		c.JSON(http.StatusOK, gin.H{"message": "资料已发布", "material_id": mat.ID})
		return
	}
	if mat.Status != model.MaterialStatusPending {
		c.JSON(http.StatusBadRequest, gin.H{"error": "资料状态不可确认"})
		return
	}

	actualSize, err := h.s3Pool.HeadObject(c.Request.Context(), mat.BucketID, mat.StorageKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未检测到已上传的文件，请重试上传"})
		return
	}
	if actualSize <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "上传的文件为空，请重新上传"})
		return
	}
	if actualSize > h.cfg.MaxUploadSizeBytes {
		_ = h.s3Pool.DeleteObject(c.Request.Context(), mat.BucketID, mat.StorageKey)
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("文件实际大小超过 %dMB 限制，已拒绝发布", h.cfg.MaxUploadSizeBytes/(1024*1024))})
		return
	}
	if agent && actualSize != mat.FileSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "已上传文件的大小与提交时声明的大小不符"})
		return
	}
	mat.FileSize = actualSize

	var alreadyActive, invalidStatus bool
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Material{}).
			Where("id = ? AND status = ?", mat.ID, model.MaterialStatusPending).
			Updates(map[string]any{
				"status":    model.MaterialStatusActive,
				"file_size": mat.FileSize,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// Another request may have confirmed or deleted the material
			// while HeadObject was in flight. Only active is a successful retry.
			var current model.Material
			if err := tx.Select("status").First(&current, mat.ID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					invalidStatus = true
					return nil
				}
				return err
			}
			alreadyActive = current.Status == model.MaterialStatusActive
			invalidStatus = !alreadyActive
			return nil
		}
		if err := tx.Model(&model.StorageBucket{}).
			Where("id = ?", mat.BucketID).
			Update("used_bytes", gorm.Expr("used_bytes + ?", mat.FileSize)).Error; err != nil {
			return err
		}
		if mat.Category != model.MaterialCategoryMajor && strings.TrimSpace(mat.CourseName) != "" {
			uid := mat.UploaderID
			course, _, err := ensureAndSyncCourseSharingTx(tx, syncCourseSharingParams{
				CourseID:       mat.CourseID,
				CourseName:     mat.CourseName,
				AnchorMajorID:  mat.MajorID,
				Grade:          mat.Grade,
				HasGrade:       mat.Grade > 0,
				ShareScope:     mat.PendingShareScope,
				SharedMajorIDs: parseUintIDsCSV(mat.PendingSharedMajors),
				UserID:         &uid,
				IsCustom:       true,
				BackfillMats:   true,
			})
			if err != nil {
				return err
			}
			if course != nil && (mat.CourseID == nil || *mat.CourseID != course.ID) {
				if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).Update("course_id", course.ID).Error; err != nil {
					return err
				}
				mat.CourseID = &course.ID
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "确认发布失败"})
		return
	}
	if invalidStatus {
		c.JSON(http.StatusBadRequest, gin.H{"error": "资料状态不可确认"})
		return
	}
	if alreadyActive {
		c.JSON(http.StatusOK, gin.H{"message": "资料已发布", "material_id": mat.ID})
		return
	}

	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.material.confirm",
		Result:      "success",
		TargetType:  "material",
		TargetID:    mat.ID,
		TargetLabel: mat.Title,
		Detail: map[string]any{
			"bucket_id": mat.BucketID,
			"file_size": mat.FileSize,
			"category":  mat.Category,
		},
	})

	c.JSON(http.StatusOK, gin.H{
		"message":     "资料已发布",
		"material_id": mat.ID,
		"course_id":   mat.CourseID,
	})
}

type updateMaterialReq struct {
	Category             *string   `json:"category"`
	Title                *string   `json:"title"`
	Description          *string   `json:"description"`
	Semester             *string   `json:"semester"`
	Tags                 *[]string `json:"tags"`
	MajorID              *uint     `json:"major_id"`
	CourseID             *uint     `json:"course_id"`
	CourseName           *string   `json:"course_name"`
	Grade                *int      `json:"grade"`
	ShareScope           *string   `json:"share_scope"`
	SharedMajorIDs       *[]uint   `json:"shared_major_ids"`
	CollectionID         *uint     `json:"collection_id"`
	PersonalCollectionID *uint     `json:"personal_collection_id"`
}

func hasAnyUpdateField(req updateMaterialReq) bool {
	return req.Category != nil ||
		req.Title != nil ||
		req.Description != nil ||
		req.Semester != nil ||
		req.Tags != nil ||
		req.MajorID != nil ||
		req.CourseID != nil ||
		req.CourseName != nil ||
		req.Grade != nil ||
		req.ShareScope != nil ||
		req.SharedMajorIDs != nil ||
		req.CollectionID != nil ||
		req.PersonalCollectionID != nil
}

// Update allows the material uploader or an admin to edit metadata in-place without re-uploading S3 objects.
func (h *MaterialHandler) Update(c *gin.Context) {
	h.updateMaterial(c, false)
}

// UpdateAgentUpload allows an agent upload key holder to edit metadata of their own active material in-place.
func (h *MaterialHandler) UpdateAgentUpload(c *gin.Context) {
	h.updateMaterial(c, true)
}

func (h *MaterialHandler) updateMaterial(c *gin.Context, agent bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	var req updateMaterialReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式错误"})
		return
	}
	if !hasAnyUpdateField(req) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请至少提供一个需要修改的字段"})
		return
	}

	if req.Category != nil {
		cat := strings.TrimSpace(*req.Category)
		if cat == "" {
			cat = model.MaterialCategoryCourse
		}
		if cat != model.MaterialCategoryCourse && cat != model.MaterialCategoryMajor {
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料分类参数无效（仅支持 course 或 major）"})
			return
		}
	}
	var nextTitle string
	if req.Title != nil {
		nextTitle = strings.TrimSpace(*req.Title)
		if nextTitle == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料标题不能为空"})
			return
		}
		if len([]rune(nextTitle)) > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料标题长度不能超过 200 个字符"})
			return
		}
	}
	var nextSemester string
	if req.Semester != nil {
		nextSemester = strings.TrimSpace(*req.Semester)
		if len([]rune(nextSemester)) > 32 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "学期长度不能超过 32 个字符"})
			return
		}
	}
	if req.Grade != nil && (*req.Grade < 0 || *req.Grade > 4) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "年级必须为 0（通用）或 1~4（大一~大四）"})
		return
	}
	if req.ShareScope != nil && !isValidCourseShareScope(*req.ShareScope) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "课程共享范围参数无效"})
		return
	}
	if h.db == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "数据库未初始化"})
		return
	}

	user := middleware.CurrentUser(c)
	var mat model.Material
	if err := h.db.First(&mat, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料失败"})
		return
	}
	isAdmin := !agent && user != nil && user.Role == model.RoleAdmin
	if user == nil || (mat.UploaderID != user.ID && !isAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改此资料"})
		return
	}
	if mat.Status != model.MaterialStatusActive {
		switch mat.Status {
		case model.MaterialStatusDeleted:
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料已删除，无法修改"})
		case model.MaterialStatusPending:
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料尚未发布，无法修改"})
		case model.MaterialStatusHidden:
			c.JSON(http.StatusBadRequest, gin.H{"error": "资料当前处于隐藏状态，暂无法修改"})
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "仅支持修改已发布的资料"})
		}
		return
	}

	curCategory := strings.TrimSpace(mat.Category)
	if curCategory == "" {
		curCategory = model.MaterialCategoryCourse
	}
	targetCategory := curCategory
	if req.Category != nil {
		cat := strings.TrimSpace(*req.Category)
		if cat == "" {
			cat = model.MaterialCategoryCourse
		}
		targetCategory = cat
	}

	updates := map[string]any{
		"category": targetCategory,
	}
	if req.Title != nil {
		updates["title"] = nextTitle
	}
	if req.Description != nil {
		updates["description"] = strings.TrimSpace(*req.Description)
	}
	if req.Semester != nil {
		updates["semester"] = nextSemester
	}
	if req.Tags != nil {
		updates["tags"] = strings.Join(normalizeTags(*req.Tags), ",")
	}

	var effectiveMajorID uint
	var effectiveCourseID *uint
	var effectiveCourseName string
	var effectiveGrade int
	var shareScope string
	var sharedMajorIDs []uint
	var needSyncCourse bool

	if targetCategory == model.MaterialCategoryCourse {
		if req.MajorID != nil {
			if *req.MajorID == 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "请选择所属专业"})
				return
			}
			effectiveMajorID = *req.MajorID
		} else if curCategory == model.MaterialCategoryCourse && mat.MajorID != nil && *mat.MajorID > 0 {
			effectiveMajorID = *mat.MajorID
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请选择所属专业"})
			return
		}

		var major model.Major
		if err := h.db.First(&major, effectiveMajorID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "所选专业不存在"})
			return
		}

		if curCategory == model.MaterialCategoryCourse {
			effectiveCourseID = mat.CourseID
			effectiveCourseName = strings.TrimSpace(mat.CourseName)
		}
		if req.CourseID != nil {
			if *req.CourseID == 0 {
				effectiveCourseID = nil
			} else {
				var targetCourse model.Course
				if err := h.db.First(&targetCourse, *req.CourseID).Error; err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "所选课程不存在"})
					return
				}
				cid := targetCourse.ID
				effectiveCourseID = &cid
				if req.CourseName == nil {
					effectiveCourseName = strings.TrimSpace(targetCourse.Name)
				} else if normalizeCourseName(*req.CourseName) != normalizeCourseName(targetCourse.Name) {
					c.JSON(http.StatusBadRequest, gin.H{"error": "所选课程 ID 与课程名称不匹配"})
					return
				}
			}
		}
		if req.CourseName != nil {
			trimmed := strings.TrimSpace(*req.CourseName)
			if trimmed == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "请填写课程名称"})
				return
			}
			if len([]rune(trimmed)) > 128 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "课程名称长度不能超过 128 个字符"})
				return
			}
			if req.CourseID == nil && effectiveCourseID != nil && normalizeCourseName(trimmed) != normalizeCourseName(mat.CourseName) {
				effectiveCourseID = nil
			}
			effectiveCourseName = trimmed
		}
		if effectiveCourseName == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请填写课程名称"})
			return
		}

		if req.Grade != nil {
			effectiveGrade = *req.Grade
		} else if curCategory == model.MaterialCategoryCourse {
			effectiveGrade = mat.Grade
		}

		rawScope := ""
		if req.ShareScope != nil {
			rawScope = *req.ShareScope
		}
		var rawShared []uint
		if req.SharedMajorIDs != nil {
			rawShared = *req.SharedMajorIDs
		}
		shareScope, sharedMajorIDs, err = resolveAndValidateCourseSharing(h.db, &major, rawScope, rawShared)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if req.CollectionID != nil && *req.CollectionID > 0 {
			forbidMsg := "只能将资料加入自己创建的合集"
			if isAdmin && user.ID != mat.UploaderID {
				forbidMsg = "只能将资料加入上传者自己创建的合集"
			}
			if st, msg := validatePersonalCollectionAccess(
				h.db, *req.CollectionID, mat.UploaderID,
				"所选合集不存在", "课程资料仅可加入个人合集", forbidMsg,
			); st != 0 {
				c.JSON(st, gin.H{"error": msg})
				return
			}
		}

		updates["major_id"] = effectiveMajorID
		updates["course_id"] = effectiveCourseID
		updates["course_name"] = effectiveCourseName
		updates["grade"] = effectiveGrade
		if req.ShareScope != nil || req.SharedMajorIDs != nil || curCategory != model.MaterialCategoryCourse {
			updates["pending_share_scope"] = shareScope
			updates["pending_shared_majors"] = formatUintIDsCSV(sharedMajorIDs)
		}

		needSyncCourse = curCategory != model.MaterialCategoryCourse ||
			req.MajorID != nil ||
			req.CourseID != nil ||
			req.CourseName != nil ||
			req.Grade != nil ||
			req.ShareScope != nil ||
			req.SharedMajorIDs != nil ||
			effectiveCourseID == nil
	} else {
		if req.CollectionID != nil {
			if *req.CollectionID == 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "专业资料必须选择或创建一个专业专题"})
				return
			}
			if st, msg := validatePublicMajorCollectionAccess(h.db, *req.CollectionID); st != 0 {
				c.JSON(st, gin.H{"error": msg})
				return
			}
		} else {
			var pubCount int64
			if h.db.Migrator().HasTable(&model.CollectionItem{}) && h.db.Migrator().HasTable(&model.Collection{}) {
				_ = h.db.Table("collection_items ci").
					Joins("JOIN collections col ON col.id = ci.collection_id").
					Where("ci.material_id = ? AND col.scope = ? AND (col.status = ? OR col.status = '')",
						mat.ID, model.CollectionScopePublic, model.CollectionStatusActive).
					Count(&pubCount).Error
			}
			if curCategory != model.MaterialCategoryMajor || pubCount == 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "专业资料必须选择或创建一个专业专题"})
				return
			}
		}

		if req.PersonalCollectionID != nil && *req.PersonalCollectionID > 0 {
			forbidMsg := "只能将资料加入自己创建的个人合集"
			if isAdmin && user.ID != mat.UploaderID {
				forbidMsg = "只能将资料加入上传者自己创建的个人合集"
			}
			if st, msg := validatePersonalCollectionAccess(
				h.db, *req.PersonalCollectionID, mat.UploaderID,
				"所选个人合集不存在", "个人合集不能选择专业专题", forbidMsg,
			); st != 0 {
				c.JSON(st, gin.H{"error": msg})
				return
			}
		}

		updates["major_id"] = nil
		updates["course_id"] = nil
		updates["course_name"] = ""
		updates["grade"] = 0
		updates["pending_share_scope"] = ""
		updates["pending_shared_majors"] = ""
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).Updates(updates).Error; err != nil {
			return err
		}
		if targetCategory == model.MaterialCategoryCourse {
			if curCategory == model.MaterialCategoryMajor && tx.Migrator().HasTable(&model.CollectionItem{}) {
				if err := replaceMaterialCollectionsByScopeTx(tx, mat.ID, model.CollectionScopePublic, 0); err != nil {
					return err
				}
			}
			if req.CollectionID != nil && tx.Migrator().HasTable(&model.CollectionItem{}) {
				if err := replaceMaterialCollectionsByScopeTx(tx, mat.ID, model.CollectionScopePersonal, *req.CollectionID); err != nil {
					return err
				}
			}
			if needSyncCourse {
				uid := mat.UploaderID
				mid := effectiveMajorID
				forceGradeUpdate := false
				if req.Grade != nil && curCategory == model.MaterialCategoryCourse && mat.Grade > 0 && *req.Grade != mat.Grade {
					var otherCnt int64
					_ = tx.Model(&model.Material{}).
						Where("id != ? AND status = ? AND major_id = ? AND LOWER(TRIM(course_name)) = LOWER(TRIM(?)) AND grade = ?",
							mat.ID, model.MaterialStatusActive, mid, effectiveCourseName, mat.Grade).
						Count(&otherCnt).Error
					if otherCnt == 0 {
						forceGradeUpdate = true
					}
				}
				course, _, err := ensureAndSyncCourseSharingTx(tx, syncCourseSharingParams{
					CourseID:         effectiveCourseID,
					CourseName:       effectiveCourseName,
					AnchorMajorID:    &mid,
					Grade:            effectiveGrade,
					HasGrade:         req.Grade != nil || effectiveGrade > 0,
					ForceGradeUpdate: forceGradeUpdate,
					ShareScope:       shareScope,
					SharedMajorIDs:   sharedMajorIDs,
					UserID:           &uid,
					IsCustom:         true,
					BackfillMats:     true,
				})
				if err != nil {
					return err
				}
				if course != nil && (effectiveCourseID == nil || *effectiveCourseID != course.ID) {
					if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).Update("course_id", course.ID).Error; err != nil {
						return err
					}
				}
			}
		} else {
			if req.CollectionID != nil && tx.Migrator().HasTable(&model.CollectionItem{}) {
				if err := replaceMaterialCollectionsByScopeTx(tx, mat.ID, model.CollectionScopePublic, *req.CollectionID); err != nil {
					return err
				}
			}
			if req.PersonalCollectionID != nil && tx.Migrator().HasTable(&model.CollectionItem{}) {
				if err := replaceMaterialCollectionsByScopeTx(tx, mat.ID, model.CollectionScopePersonal, *req.PersonalCollectionID); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新资料信息失败"})
		return
	}

	_ = h.db.Preload("Major").Preload("Uploader").Preload("Uploader.Major").First(&mat, mat.ID).Error
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.material.update",
		Result:      "success",
		TargetType:  "material",
		TargetID:    mat.ID,
		TargetLabel: mat.Title,
	})
	dto := h.hydrateMaterials(c, []model.Material{mat})
	c.JSON(http.StatusOK, gin.H{"message": "资料信息已更新", "item": dto[0]})
}

// Download generates a short-lived pre-signed download URL (allowed for any logged-in user, including banned users).
func (h *MaterialHandler) Download(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	user := middleware.CurrentUser(c)
	if user != nil && h.limiter != nil {
		if ok, reason := h.limiter.allow(user.ID, id); !ok {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": reason})
			return
		}
	}

	ttl := h.cfg.DownloadURLTTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}

	url, err := h.s3Pool.PresignDownload(c.Request.Context(), mat.BucketID, mat.StorageKey, mat.FileName, ttl)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取下载链接失败，请稍后重试"})
		return
	}

	_ = h.db.Model(&model.Material{}).Where("id = ?", mat.ID).
		Update("download_count", gorm.Expr("download_count + 1")).Error

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"download_url": url,
		"file_name":    mat.FileName,
		"expires_in":   int(ttl.Seconds()),
		"expires_at":   time.Now().Add(ttl).UTC(),
	})
}

func softDeleteMaterial(ctx context.Context, db *gorm.DB, pool *s3util.Pool, mat *model.Material, handledBy uint, reportNote string) error {
	if mat.Status == model.MaterialStatusDeleted {
		return nil
	}

	// Best-effort object removal in S3/R2 bucket; still mark deleted in DB if object already missing.
	if mat.BucketID != "" && mat.StorageKey != "" && pool != nil {
		_ = pool.DeleteObject(ctx, mat.BucketID, mat.StorageKey)
	}

	now := time.Now()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Confirmation may have changed status and file size while the
		// object-store request was in flight. Lock the row before reading
		// its charge and keep the lock until the deletion commits.
		var current model.Material
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("status", "bucket_id", "file_size").First(&current, mat.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if current.Status == model.MaterialStatusDeleted {
			return nil
		}
		wasOccupied := current.Status == model.MaterialStatusActive || current.Status == model.MaterialStatusHidden
		res := tx.Model(&model.Material{}).
			Where("id = ? AND status != ?", mat.ID, model.MaterialStatusDeleted).
			Updates(map[string]any{
				"status":        model.MaterialStatusDeleted,
				"is_featured":   false,
				"featured_at":   nil,
				"featured_by":   nil,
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
		if wasOccupied && current.BucketID != "" && current.FileSize > 0 {
			if err := tx.Model(&model.StorageBucket{}).
				Where("id = ?", current.BucketID).
				Update("used_bytes", gorm.Expr("CASE WHEN used_bytes > ? THEN used_bytes - ? ELSE 0 END", current.FileSize, current.FileSize)).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("material_id = ?", mat.ID).Delete(&model.CollectionItem{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Report{}).
			Where("material_id = ? AND (target_type = ? OR target_type = '') AND status = ?", mat.ID, model.ReportTargetMaterial, model.ReportStatusPending).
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
		if err := tx.Model(&model.Report{}).
			Where("material_id = ? AND target_type = ? AND status = ?", mat.ID, model.ReportTargetComment, model.ReportStatusPending).
			Updates(map[string]any{
				"status":        model.ReportStatusResolvedDeleted,
				"handled_by":    handledBy,
				"handled_at":    &now,
				"admin_note":    "所属资料已被删除，评论举报同步关闭",
				"appeal_status": gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_status END", model.AppealStatusPending, model.AppealStatusRejected),
				"appeal_note":   gorm.Expr("CASE WHEN appeal_status = ? THEN ? ELSE appeal_note END", model.AppealStatusPending, "所属资料已被删除，申诉同步关闭"),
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
		return moderation.RecordModerationLogTx(tx, model.ModerationTargetMaterial, mat.ID, mat.Title, model.ModerationActionDelete, opPtr, opName, model.ModerationSourceAdminManual, reportNote)
	})
}

// DeleteMine allows an uploader (or admin) to remove their own material and reclaim bucket quota.
func (h *MaterialHandler) DeleteMine(c *gin.Context) {
	h.deleteMaterial(c, false)
}

// DeleteAgentUpload allows an agent upload key holder to remove only their own uploaded material.
func (h *MaterialHandler) DeleteAgentUpload(c *gin.Context) {
	h.deleteMaterial(c, true)
}

func (h *MaterialHandler) deleteMaterial(c *gin.Context, agent bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var mat model.Material
	if err := h.db.First(&mat, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询资料失败"})
		return
	}
	if mat.UploaderID != user.ID && (agent || user.Role != model.RoleAdmin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "只能删除自己上传的资料"})
		return
	}
	if mat.Status == model.MaterialStatusDeleted {
		c.JSON(http.StatusOK, gin.H{"message": "资料已删除"})
		return
	}

	if err := softDeleteMaterial(c.Request.Context(), h.db, h.s3Pool, &mat, user.ID, "上传者自行删除资料"); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除资料失败"})
		return
	}
	h.audit.Record(c, audit.Event{
		Category:    "user",
		Action:      "user.material.delete",
		Result:      "success",
		TargetType:  "material",
		TargetID:    mat.ID,
		TargetLabel: mat.Title,
	})
	c.JSON(http.StatusOK, gin.H{"message": "资料已删除"})
}

type reportReq struct {
	ReasonType string `json:"reason_type" binding:"required"`
	Detail     string `json:"detail"`
}

func (h *MaterialHandler) Report(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	var req reportReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择举报原因"})
		return
	}

	reasonType := strings.TrimSpace(req.ReasonType)
	if !allowedReportReasons[reasonType] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的举报原因类型"})
		return
	}

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	user := middleware.CurrentUser(c)
	report := model.Report{
		TargetType:     model.ReportTargetMaterial,
		MaterialID:     mat.ID,
		TargetAuthorID: mat.UploaderID,
		TargetTitle:    mat.Title,
		TargetSnippet:  mat.CourseName,
		ReporterID:     user.ID,
		ReasonType:     reasonType,
		Detail:         strings.TrimSpace(req.Detail),
		Status:         model.ReportStatusPending,
	}
	if err := h.db.Create(&report).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交举报失败"})
		return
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
		TargetLabel: mat.Title,
		Detail: map[string]any{
			"target_type": "material",
			"target_id":   mat.ID,
			"reason_type": reasonType,
		},
	})
	c.JSON(http.StatusCreated, gin.H{"message": "举报已提交，感谢反馈", "report_id": report.ID})
}

type checkDuplicateReq struct {
	FileHash string `json:"file_hash" binding:"required"`
	MajorID  uint   `json:"major_id"`
}

func (h *MaterialHandler) CheckDuplicate(c *gin.Context) {
	var req checkDuplicateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供文件哈希"})
		return
	}
	fileHash := strings.ToLower(strings.TrimSpace(req.FileHash))
	if !isValidSHA256(fileHash) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 SHA-256 哈希"})
		return
	}

	var rows []model.Material
	query := h.db.Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Where("file_hash = ? AND status = ?", fileHash, model.MaterialStatusActive)
	if req.MajorID > 0 {
		query = query.Order(gorm.Expr("CASE WHEN major_id = ? THEN 0 ELSE 1 END, created_at DESC", req.MajorID))
	} else {
		query = query.Order("created_at DESC")
	}
	if err := query.Limit(3).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查重失败"})
		return
	}

	items := h.hydrateMaterials(c, rows)
	c.JSON(http.StatusOK, gin.H{
		"duplicate": len(items) > 0,
		"matches":   items,
	})
}

// Preview generates a short-lived inline pre-signed URL for supported browser-viewable formats.
func (h *MaterialHandler) Preview(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	ext := strings.ToLower(strings.TrimPrefix(mat.FileExt, "."))
	contentType, ok := previewContentTypes[ext]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该文件格式暂不支持在线预览，请直接下载查看"})
		return
	}

	user := middleware.CurrentUser(c)
	if user != nil && h.previewLimiter != nil {
		if ok, reason := h.previewLimiter.allow(user.ID, id); !ok {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": reason})
			return
		}
	}

	ttl := h.cfg.DownloadURLTTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	url, err := h.s3Pool.PresignPreview(c.Request.Context(), mat.BucketID, mat.StorageKey, mat.FileName, contentType, ttl)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取预览链接失败，请稍后重试"})
		return
	}

	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"preview_url":  url,
		"file_name":    mat.FileName,
		"file_ext":     ext,
		"content_type": contentType,
		"expires_in":   int(ttl.Seconds()),
	})
}

func (h *MaterialHandler) ToggleLike(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	var liked bool
	var likeCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.MaterialLike
		err := tx.Where("user_id = ? AND material_id = ?", user.ID, mat.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).
				Update("like_count", gorm.Expr("CASE WHEN like_count > 1 THEN like_count - 1 ELSE 0 END")).Error; err != nil {
				return err
			}
			liked = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.MaterialLike{UserID: user.ID, MaterialID: mat.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).
				Update("like_count", gorm.Expr("like_count + 1")).Error; err != nil {
				return err
			}
			liked = true
		} else {
			return err
		}
		return tx.Model(&model.Material{}).Where("id = ?", mat.ID).Select("like_count").Scan(&likeCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "点赞操作失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"liked": liked, "like_count": likeCount})
}

func (h *MaterialHandler) ToggleFavorite(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}
	user := middleware.CurrentUser(c)

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	var favorited bool
	var favCount int64
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing model.MaterialFavorite
		err := tx.Where("user_id = ? AND material_id = ?", user.ID, mat.ID).First(&existing).Error
		if err == nil {
			if err := tx.Delete(&existing).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).
				Update("favorite_count", gorm.Expr("CASE WHEN favorite_count > 1 THEN favorite_count - 1 ELSE 0 END")).Error; err != nil {
				return err
			}
			favorited = false
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&model.MaterialFavorite{UserID: user.ID, MaterialID: mat.ID}).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Material{}).Where("id = ?", mat.ID).
				Update("favorite_count", gorm.Expr("favorite_count + 1")).Error; err != nil {
				return err
			}
			favorited = true
		} else {
			return err
		}
		return tx.Model(&model.Material{}).Where("id = ?", mat.ID).Select("favorite_count").Scan(&favCount).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "收藏操作失败"})
		return
	}

	if favorited && h.notifSvc != nil {
		h.notifSvc.NotifyMaterialFavorited(c.Request.Context(), *user, mat)
	}

	c.JSON(http.StatusOK, gin.H{"favorited": favorited, "favorite_count": favCount})
}

func (h *MaterialHandler) Share(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料 ID"})
		return
	}

	var mat model.Material
	if err := h.db.Where("id = ? AND status = ?", id, model.MaterialStatusActive).First(&mat).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "资料不存在或已被删除"})
		return
	}

	_ = h.db.Model(&model.Material{}).Where("id = ?", mat.ID).
		Update("share_count", gorm.Expr("share_count + 1")).Error

	var shareCount int64
	_ = h.db.Model(&model.Material{}).Where("id = ?", mat.ID).Select("share_count").Scan(&shareCount).Error

	c.JSON(http.StatusOK, gin.H{
		"share_count": shareCount,
		"material_id": mat.ID,
		"title":       mat.Title,
	})
}

func (h *MaterialHandler) ListFavorites(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.Material
	if err := h.db.Model(&model.Material{}).
		Joins("JOIN material_favorites mf ON mf.material_id = materials.id").
		Where("mf.user_id = ? AND materials.status = ?", user.ID, model.MaterialStatusActive).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order("mf.created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取我的收藏失败"})
		return
	}

	items := h.hydrateMaterials(c, rows)
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *MaterialHandler) ListLikes(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var rows []model.Material
	if err := h.db.Model(&model.Material{}).
		Joins("JOIN material_likes ml ON ml.material_id = materials.id").
		Where("ml.user_id = ? AND materials.status = ?", user.ID, model.MaterialStatusActive).
		Preload("Major").Preload("Uploader").Preload("Uploader.Major").
		Order("ml.created_at DESC").
		Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "获取我的点赞失败"})
		return
	}

	items := h.hydrateMaterials(c, rows)
	c.JSON(http.StatusOK, gin.H{"items": items})
}

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/pkg/s3util"
	"hrbust-nekohub/internal/verification"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestParseListParams(t *testing.T) {
	allowed := map[string]string{
		"created_at": "materials.created_at",
		"title":      "materials.title",
	}

	t.Run("defaults and clamping", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?page=-2&page_size=999", nil)

		p := parseListParams(c, allowed, "created_at")
		if p.Page != 1 || p.PageSize != 20 || p.Sort != "materials.created_at" || p.Order != "DESC" || p.HasSort {
			t.Fatalf("unexpected params: %+v", p)
		}
	})

	t.Run("whitelisted sort and asc order", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?page=3&page_size=50&sort=title&order=asc", nil)

		p := parseListParams(c, allowed, "created_at")
		if p.Page != 3 || p.PageSize != 50 || p.Sort != "materials.title" || p.Order != "ASC" || !p.HasSort {
			t.Fatalf("unexpected params: %+v", p)
		}
	})

	t.Run("sql injection sort key falls back to default", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/?sort=1;DROP+TABLE+users--&order=invalid", nil)

		p := parseListParams(c, allowed, "created_at")
		if p.Sort != "materials.created_at" || p.Order != "DESC" || p.HasSort {
			t.Fatalf("unexpected params: %+v", p)
		}
	})
}

func TestAdminHandlerValidation(t *testing.T) {
	h := NewAdminHandler(nil, nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, &model.User{ID: 1, Role: model.RoleAdmin})
		c.Next()
	})
	r.DELETE("/materials/:id", h.DeleteMaterial)
	r.POST("/reports/:id/resolve", h.ResolveReport)
	r.PATCH("/users/:id/verify", h.SetUserVerified)
	r.PATCH("/users/:id/ban", h.SetUserBanned)
	r.PATCH("/buckets/:id", h.UpdateBucket)
	r.POST("/materials/batch-delete", h.BatchDeleteMaterials)
	r.POST("/reports/batch-resolve", h.BatchResolveReports)

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"delete material invalid id", http.MethodDelete, "/materials/abc", ""},
		{"resolve report invalid id", http.MethodPost, "/reports/abc/resolve", `{"action":"dismiss"}`},
		{"resolve report missing action", http.MethodPost, "/reports/1/resolve", `{}`},
		{"verify user invalid id", http.MethodPatch, "/users/abc/verify", `{"is_verified":true}`},
		{"ban user self-ban blocked", http.MethodPatch, "/users/1/ban", `{"is_banned":true}`},
		{"update bucket empty fields", http.MethodPatch, "/buckets/r2-1", `{}`},
		{"batch delete empty ids", http.MethodPost, "/materials/batch-delete", `{"ids":[]}`},
		{"batch resolve invalid action", http.MethodPost, "/reports/batch-resolve", `{"ids":[1],"action":"nuke"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			if tc.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body=%s)", w.Code, w.Body.String())
			}
		})
	}
}

func TestAdminSetUserVerifiedUnifiedChain(t *testing.T) {
	db := setupHandlerTestDB(t)
	svc := verification.NewService(db, "admin-test-salt", nil)
	h := NewAdminHandler(db, nil, svc)

	u1 := model.User{Email: "s1@qq.com", PasswordHash: "x", Nickname: "学生1", Role: model.RoleUser}
	u2 := model.User{Email: "s2@qq.com", PasswordHash: "x", Nickname: "学生2", Role: model.RoleUser}
	adminUser := model.User{Email: "adm@qq.com", PasswordHash: "x", Nickname: "副管", Role: model.RoleAdmin}
	for _, u := range []*model.User{&u1, &u2, &adminUser} {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("create user failed: %v", err)
		}
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, &model.User{ID: 999, Role: model.RoleAdmin})
		c.Next()
	})
	r.PATCH("/users/:id/verify", h.SetUserVerified)

	doPatch := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Regular user without student_id and without exempt must return 400.
	if w := doPatch("/users/1/verify", `{"is_verified":true}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when student_id missing, got %d (%s)", w.Code, w.Body.String())
	}

	// Manual verify with student_id binds hash and method="manual".
	if w := doPatch("/users/1/verify", `{"is_verified":true,"student_id":"2023010101"}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on manual student verify, got %d (%s)", w.Code, w.Body.String())
	}

	// Duplicate student_id on u2 returns 409.
	if w := doPatch("/users/2/verify", `{"is_verified":true,"student_id":"2023010101"}`); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate student_id, got %d (%s)", w.Code, w.Body.String())
	}

	// Ban u1 -> revoking verification must return 409 and keep student_id_hash locked.
	db.Model(&model.User{}).Where("id = ?", u1.ID).Update("is_banned", true)
	if w := doPatch("/users/1/verify", `{"is_verified":false}`); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 revoking banned user, got %d (%s)", w.Code, w.Body.String())
	}

	// Exempt verify on u2 succeeds without student ID, and admin user can verify without student_id.
	if w := doPatch("/users/2/verify", `{"is_verified":true,"exempt":true}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on exempt verify, got %d (%s)", w.Code, w.Body.String())
	}
	if w := doPatch("/users/3/verify", `{"is_verified":true}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin verify without student_id, got %d (%s)", w.Code, w.Body.String())
	}

	// SetUserFeaturedAuthor validation & revoke cleanup
	r.PATCH("/users/:id/featured-author", h.SetUserFeaturedAuthor)
	r.GET("/users", h.ListUsers)

	uUnverified := model.User{Email: "s4@qq.com", PasswordHash: "x", Nickname: "未认证", Role: model.RoleUser}
	if err := db.Create(&uUnverified).Error; err != nil {
		t.Fatalf("create unverified user failed: %v", err)
	}
	// Unverified user cannot become featured author (400)
	if w := doPatch(fmt.Sprintf("/users/%d/featured-author", uUnverified.ID), `{"is_featured_author":true}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unverified user, got %d (%s)", w.Code, w.Body.String())
	}
	// Banned user cannot become featured author (409)
	if w := doPatch("/users/1/featured-author", `{"is_featured_author":true}`); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for banned user, got %d (%s)", w.Code, w.Body.String())
	}
	// Admin cannot become featured author (400)
	if w := doPatch("/users/3/featured-author", `{"is_featured_author":true}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for admin user, got %d (%s)", w.Code, w.Body.String())
	}
	// Verified user u2 becomes featured_author
	wFeat := doPatch("/users/2/featured-author", `{"is_featured_author":true}`)
	if wFeat.Code != http.StatusOK {
		t.Fatalf("expected 200 setting featured author, got %d (%s)", wFeat.Code, wFeat.Body.String())
	}
	var featResp struct {
		User struct {
			Badge            string `json:"badge"`
			BadgeLabel       string `json:"badge_label"`
			IsFeaturedAuthor bool   `json:"is_featured_author"`
		} `json:"user"`
	}
	if err := json.Unmarshal(wFeat.Body.Bytes(), &featResp); err != nil {
		t.Fatalf("decode featured response failed: %v", err)
	}
	if !featResp.User.IsFeaturedAuthor || featResp.User.Badge != model.BadgeFeaturedAuthor || featResp.User.BadgeLabel != "精选作者" {
		t.Fatalf("unexpected featured author DTO: %+v", featResp.User)
	}

	// Filter featured authors in ListUsers
	reqList := httptest.NewRequest(http.MethodGet, "/users?featured_author=true", nil)
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, reqList)
	var listResp struct {
		Items []struct {
			ID uint `json:"id"`
		} `json:"items"`
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list users failed: %v", err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].ID != 2 {
		t.Fatalf("expected only user 2 in featured_author filter, got %+v", listResp)
	}

	// Revoking verification clears is_featured_author as well
	if w := doPatch("/users/2/verify", `{"is_verified":false}`); w.Code != http.StatusOK {
		t.Fatalf("expected 200 revoking verification, got %d (%s)", w.Code, w.Body.String())
	}
	var reloaded model.User
	if err := db.First(&reloaded, 2).Error; err != nil {
		t.Fatalf("reload u2 failed: %v", err)
	}
	if reloaded.IsFeaturedAuthor || reloaded.BadgeKind() != model.BadgeNone {
		t.Fatalf("expected revoke verification to clear featured author, got is_featured=%v badge=%q", reloaded.IsFeaturedAuthor, reloaded.BadgeKind())
	}
}

func openAdminDashboardTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite db failed: %v", err)
	}
	if err := db.AutoMigrate(
		&model.User{},
		&model.Major{},
		&model.Course{},
		&model.CourseMajor{},
		&model.StorageBucket{},
		&model.Material{},
		&model.Collection{},
		&model.CollectionItem{},
		&model.Comment{},
		&model.Report{},
	); err != nil {
		t.Fatalf("automigrate failed: %v", err)
	}
	return db
}

func TestAdminDashboardFeaturedAndCommentReports(t *testing.T) {
	db := openAdminDashboardTestDB(t)
	h := NewAdminHandler(db, nil, nil)

	major := model.Major{College: "计算机学院", Code: "080901", Name: "计算机科学与技术"}
	if err := db.Create(&major).Error; err != nil {
		t.Fatal(err)
	}
	user := model.User{Email: "stu@qq.com", PasswordHash: "x", Nickname: "同学", Role: model.RoleUser, IsVerified: true}
	adminUser := model.User{Email: "adm2@qq.com", PasswordHash: "x", Nickname: "管理", Role: model.RoleAdmin, IsVerified: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&adminUser).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.StorageBucket{
		ID: "r2-1", Name: "主存储桶", Endpoint: "https://r2.example.com", Bucket: "b1",
		AccessKeyID: "ak", SecretAccessKey: "sk", QuotaBytes: 1000, UsedBytes: 350, Enabled: true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	lowMat := model.Material{
		Title: "普通资料", MajorID: &major.ID, CourseName: "高数", Grade: 1,
		FileName: "a.pdf", FileSize: 100, FileExt: "pdf", BucketID: "r2-1", StorageKey: "k1",
		UploaderID: user.ID, DownloadCount: 1, LikeCount: 0, FavoriteCount: 0, Status: model.MaterialStatusActive,
	}
	hotMat := model.Material{
		Title: "高赞笔记", MajorID: &major.ID, CourseName: "操作系统", Grade: 2,
		FileName: "b.docx", FileSize: 250, FileExt: "docx", BucketID: "r2-1", StorageKey: "k2",
		UploaderID: user.ID, DownloadCount: 20, LikeCount: 15, FavoriteCount: 10, CommentCount: 1, Status: model.MaterialStatusActive,
	}
	pendingMat := model.Material{
		Title: "待确认", MajorID: &major.ID, CourseName: "高数", Grade: 1,
		FileName: "c.pdf", FileSize: 50, FileExt: "pdf", BucketID: "r2-1", StorageKey: "k3",
		UploaderID: user.ID, Status: model.MaterialStatusPending,
	}
	for _, m := range []*model.Material{&lowMat, &hotMat, &pendingMat} {
		if err := db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}

	cmt := model.Comment{
		MaterialID: hotMat.ID, UserID: user.ID, Content: "不当广告评论", Status: model.CommentStatusActive,
	}
	if err := db.Create(&cmt).Error; err != nil {
		t.Fatal(err)
	}
	repMat := model.Report{
		TargetType: model.ReportTargetMaterial, MaterialID: lowMat.ID, ReporterID: user.ID, ReasonType: "spam", Status: model.ReportStatusPending,
	}
	repCmt := model.Report{
		TargetType: model.ReportTargetComment, MaterialID: hotMat.ID, CommentID: &cmt.ID, ReporterID: user.ID, ReasonType: "abuse", Status: model.ReportStatusPending,
	}
	if err := db.Create(&repMat).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&repCmt).Error; err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, &adminUser)
		c.Next()
	})
	r.GET("/dashboard", h.Dashboard)
	r.GET("/materials", h.ListMaterials)
	r.PATCH("/materials/:id/feature", h.SetMaterialFeatured)
	r.POST("/materials/batch-feature", h.BatchSetMaterialsFeatured)
	r.GET("/reports", h.ListReports)
	r.POST("/reports/:id/resolve", h.ResolveReport)
	r.POST("/reports/batch-resolve", h.BatchResolveReports)

	// 1. Recommend sorting places high-engagement material first
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/materials?status=active&featured=false&sort=recommend&order=desc", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list recommend status=%d body=%s", w.Code, w.Body.String())
	}
	var matResp struct {
		Items []struct {
			ID         uint `json:"id"`
			IsFeatured bool `json:"is_featured"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &matResp); err != nil {
		t.Fatal(err)
	}
	if len(matResp.Items) != 2 || matResp.Items[0].ID != hotMat.ID {
		t.Fatalf("expected hotMat(%d) first in recommend order, got %+v", hotMat.ID, matResp.Items)
	}

	// 2. Feature hotMat, reject pendingMat, then un-feature hotMat
	featureBody, _ := json.Marshal(map[string]any{"is_featured": true})
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/materials/2/feature", bytes.NewReader(featureBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("feature hotMat status=%d body=%s", w.Code, w.Body.String())
	}
	var featuredCount int64
	db.Model(&model.Material{}).Where("id = ? AND is_featured = ?", hotMat.ID, true).Count(&featuredCount)
	if featuredCount != 1 {
		t.Fatal("expected hotMat to be marked featured")
	}

	// Pending material cannot be featured
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/materials/3/feature", bytes.NewReader(featureBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("featuring pending material should fail 400, got %d", w.Code)
	}

	// Dashboard reflects capacity, counts, and featured=1
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("dashboard status=%d body=%s", w.Code, w.Body.String())
	}
	var dash struct {
		Storage struct {
			TotalQuotaBytes int64 `json:"total_quota_bytes"`
			TotalUsedBytes  int64 `json:"total_used_bytes"`
		} `json:"storage"`
		Summary struct {
			ActiveMaterials        int64 `json:"active_materials"`
			FeaturedMaterials      int64 `json:"featured_materials"`
			PendingMaterialReports int64 `json:"pending_material_reports"`
			PendingCommentReports  int64 `json:"pending_comment_reports"`
			TotalDownloads         int64 `json:"total_downloads"`
		} `json:"summary"`
		DailyTrend []struct {
			Date string `json:"date"`
		} `json:"daily_trend"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &dash); err != nil {
		t.Fatal(err)
	}
	if dash.Storage.TotalQuotaBytes != 1000 || dash.Storage.TotalUsedBytes != 350 {
		t.Fatalf("unexpected storage totals: %+v", dash.Storage)
	}
	if dash.Summary.ActiveMaterials != 2 || dash.Summary.FeaturedMaterials != 1 ||
		dash.Summary.PendingMaterialReports != 1 || dash.Summary.PendingCommentReports != 1 ||
		dash.Summary.TotalDownloads != 21 || len(dash.DailyTrend) != 7 {
		t.Fatalf("unexpected dashboard summary: %+v trendLen=%d", dash.Summary, len(dash.DailyTrend))
	}

	// Batch un-feature hotMat
	batchUnfeature, _ := json.Marshal(map[string]any{"ids": []uint{hotMat.ID}, "is_featured": false})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/materials/batch-feature", bytes.NewReader(batchUnfeature))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("batch unfeature status=%d body=%s", w.Code, w.Body.String())
	}
	var reloaded model.Material
	db.First(&reloaded, hotMat.ID)
	if reloaded.IsFeatured {
		t.Fatal("expected hotMat to be unfeatured")
	}

	// 3. Resolve comment report via delete_comment, and check comment/report statuses update cleanly
	resolveBody := `{"action":"delete_comment","admin_note":"广告清理"}`
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/reports/2/resolve", bytes.NewBufferString(resolveBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve comment report status=%d body=%s", w.Code, w.Body.String())
	}
	var reloadedCmt model.Comment
	db.First(&reloadedCmt, cmt.ID)
	if reloadedCmt.Status != model.CommentStatusDeleted {
		t.Fatalf("expected comment status deleted, got %s", reloadedCmt.Status)
	}
	db.First(&reloaded, hotMat.ID)
	if reloaded.CommentCount != 0 {
		t.Fatalf("expected hotMat comment_count decremented to 0, got %d", reloaded.CommentCount)
	}
	var reloadedRep model.Report
	db.First(&reloadedRep, repCmt.ID)
	if reloadedRep.Status != model.ReportStatusResolvedDeleted || reloadedRep.CreatedAt.Equal(time.Time{}) {
		t.Fatalf("expected report resolved_deleted, got %+v", reloadedRep)
	}
}

func TestAdminCoursesListUpdateSharingAndImport(t *testing.T) {
	db := openAdminDashboardTestDB(t)
	h := NewAdminHandler(db, nil, nil)

	general := model.Major{College: "公共基础与通识", Code: "GENERAL", Name: "公共基础课 / 通识课程"}
	cs := model.Major{College: "计算机学院", Code: "080901", Name: "计算机科学与技术"}
	se := model.Major{College: "计算机学院", Code: "080902", Name: "软件工程"}
	db.Create(&[]model.Major{general, cs, se})
	db.Where("code = ?", "GENERAL").First(&general)
	db.Where("code = ?", "080901").First(&cs)
	db.Where("code = ?", "080902").First(&se)

	adminUser := model.User{Email: "adm3@qq.com", PasswordHash: "x", Nickname: "超管", Role: model.RoleAdmin, IsVerified: true}
	db.Create(&adminUser)
	db.Create(&model.Material{
		Title: "算法导论笔记", MajorID: &cs.ID, CourseName: "算法设计与分析", Grade: 3,
		FileName: "algo.pdf", FileSize: 120, FileExt: "pdf", BucketID: "r2-1", StorageKey: "k-algo",
		UploaderID: adminUser.ID, Status: model.MaterialStatusActive,
	})

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, &adminUser)
		c.Next()
	})
	r.GET("/admin/courses", h.ListCourses)
	r.PUT("/admin/courses/:id/sharing", h.UpdateCourseSharing)
	r.POST("/admin/courses/import", h.ImportCourses)
	r.DELETE("/admin/courses/:id", h.DeleteCourse)

	// 1) ListCourses backfills material-only course and lists it
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/admin/courses?q=算法", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("admin list courses status=%d body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []courseDTO `json:"items"`
		Total int64       `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].Name != "算法设计与分析" {
		t.Fatalf("expected backfilled course 算法设计与分析, got %+v", listResp)
	}
	cid := listResp.Items[0].ID

	// 2) Admin updates sharing to school-wide, then adjusts back to CS+SE shared
	bodyAll := `{"share_scope":"all"}`
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/admin/courses/%d/sharing", cid), bytes.NewBufferString(bodyAll))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("update sharing all status=%d body=%s", w2.Code, w2.Body.String())
	}

	bodyShared, _ := json.Marshal(map[string]any{
		"share_scope":      "shared",
		"shared_major_ids": []uint{cs.ID, se.ID},
	})
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/admin/courses/%d/sharing", cid), bytes.NewReader(bodyShared))
	req3.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusOK {
		t.Fatalf("update sharing shared status=%d body=%s", w3.Code, w3.Body.String())
	}
	var updResp struct {
		Item courseDTO `json:"item"`
	}
	_ = json.Unmarshal(w3.Body.Bytes(), &updResp)
	if updResp.Item.ShareScope != model.CourseShareShared || len(updResp.Item.SharedMajorIDs) != 2 {
		t.Fatalf("expected shared scope with 2 majors, got %+v", updResp.Item)
	}

	// 3) ImportCourses supports shared_major_codes
	importBody := `[{"major_code":"080901","grade":2,"name":"计算机网络","share_scope":"shared","shared_major_codes":["080902"]}]`
	w4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodPost, "/admin/courses/import", bytes.NewBufferString(importBody))
	req4.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK {
		t.Fatalf("import courses status=%d body=%s", w4.Code, w4.Body.String())
	}
	names := resolveVisibleCourseNamesForMajors(db, []uint{se.ID})
	foundNet := false
	for _, n := range names {
		if n == "计算机网络" {
			foundNet = true
		}
	}
	if !foundNet {
		t.Fatalf("expected imported shared course 计算机网络 to be visible to SE, got %v", names)
	}

	// 4) DeleteCourse cleanly removes course row while keeping material intact
	w5 := httptest.NewRecorder()
	r.ServeHTTP(w5, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/admin/courses/%d", cid), nil))
	if w5.Code != http.StatusOK {
		t.Fatalf("delete course status=%d body=%s", w5.Code, w5.Body.String())
	}
	var matCount int64
	db.Model(&model.Material{}).Where("course_name = ?", "算法设计与分析").Count(&matCount)
	if matCount != 1 {
		t.Fatalf("expected underlying material preserved after course delete, count=%d", matCount)
	}
}

func TestAdminUpdateMyProfileCustomCollegeMajorAndGraduated(t *testing.T) {
	db := openAdminDashboardTestDB(t)
	major := model.Major{College: "计算机学院", Code: "080901", Name: "计算机科学与技术"}
	if err := db.Create(&major).Error; err != nil {
		t.Fatal(err)
	}
	adminUser := model.User{
		Email:      "admin@example.com",
		Nickname:   "原始管理员",
		Role:       model.RoleAdmin,
		IsVerified: true,
	}
	normalUser := model.User{
		Email:      "user@example.com",
		Nickname:   "普通同学",
		Role:       model.RoleUser,
		IsVerified: true,
		MajorID:    &major.ID,
		Grade:      2,
	}
	if err := db.Create(&adminUser).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&normalUser).Error; err != nil {
		t.Fatal(err)
	}

	h := NewAdminHandler(db, nil, nil)
	r := gin.New()
	var current *model.User
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, current)
		c.Next()
	})
	adminGroup := r.Group("/admin", middleware.AdminRequired())
	adminGroup.PATCH("/account/profile", h.UpdateMyProfile)

	// 1) Normal user is forbidden from calling admin account profile endpoint
	current = &normalUser
	wForbidden := httptest.NewRecorder()
	reqForbidden := httptest.NewRequest(http.MethodPatch, "/admin/account/profile", bytes.NewBufferString(`{"nickname":"普通同学","custom_college":"自定义学院","custom_major":"自定义专业","grade":5}`))
	reqForbidden.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wForbidden, reqForbidden)
	if wForbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for normal user, got %d (%s)", wForbidden.Code, wForbidden.Body.String())
	}

	// 2) Admin can set custom college, custom major, and grade=5 (已毕业)
	current = &adminUser
	wAdmin := httptest.NewRecorder()
	reqAdmin := httptest.NewRequest(http.MethodPatch, "/admin/account/profile", bytes.NewBufferString(`{"nickname":"猫猫管理员","custom_college":"猫猫管理学院","custom_major":"平台架构与运维","grade":5}`))
	reqAdmin.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wAdmin, reqAdmin)
	if wAdmin.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin custom profile, got %d (%s)", wAdmin.Code, wAdmin.Body.String())
	}
	var resp struct {
		User struct {
			Nickname      string `json:"nickname"`
			College       string `json:"college"`
			MajorName     string `json:"major_name"`
			CustomCollege string `json:"custom_college"`
			CustomMajor   string `json:"custom_major"`
			Grade         int    `json:"grade"`
		} `json:"user"`
	}
	if err := json.Unmarshal(wAdmin.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if resp.User.Nickname != "猫猫管理员" || resp.User.College != "猫猫管理学院" || resp.User.MajorName != "平台架构与运维" || resp.User.Grade != 5 {
		t.Fatalf("unexpected admin profile DTO: %+v", resp.User)
	}

	// 3) Admin can switch back to preset major and clear custom fields
	wPreset := httptest.NewRecorder()
	reqPreset := httptest.NewRequest(http.MethodPatch, "/admin/account/profile", bytes.NewBufferString(fmt.Sprintf(`{"nickname":"猫猫管理员","major_id":%d,"custom_college":"","custom_major":"","grade":4}`, major.ID)))
	reqPreset.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wPreset, reqPreset)
	if wPreset.Code != http.StatusOK {
		t.Fatalf("expected 200 switching back to preset major, got %d (%s)", wPreset.Code, wPreset.Body.String())
	}
	_ = json.Unmarshal(wPreset.Body.Bytes(), &resp)
	if resp.User.College != "计算机学院" || resp.User.MajorName != "计算机科学与技术" || resp.User.Grade != 4 {
		t.Fatalf("expected preset major after clearing custom fields, got %+v", resp.User)
	}
}

func TestAdminHandlerCheckBuckets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.StorageBucket{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	buckets := []model.StorageBucket{
		{
			ID: "r2-ok", Name: "可用桶", Endpoint: okSrv.URL, Region: "auto",
			Bucket: "ok", AccessKeyID: "ak", SecretAccessKey: "sk", ForcePathStyle: true, Enabled: true,
		},
		{
			ID: "r2-bad", Name: "异常桶", Endpoint: failSrv.URL, Region: "auto",
			Bucket: "bad", AccessKeyID: "ak", SecretAccessKey: "sk", ForcePathStyle: true, Enabled: true,
		},
	}
	for i := range buckets {
		if err := db.Create(&buckets[i]).Error; err != nil {
			t.Fatalf("seed bucket: %v", err)
		}
	}

	h := NewAdminHandler(db, s3util.NewPool(db), nil)
	r := gin.New()
	r.POST("/buckets/check", h.CheckAllBuckets)
	r.POST("/buckets/:id/check", h.CheckBucket)

	// Single missing bucket -> 404
	w404 := httptest.NewRecorder()
	r.ServeHTTP(w404, httptest.NewRequest(http.MethodPost, "/buckets/missing/check", nil))
	if w404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing bucket, got %d", w404.Code)
	}

	// Single existing bucket -> 200
	wOne := httptest.NewRecorder()
	r.ServeHTTP(wOne, httptest.NewRequest(http.MethodPost, "/buckets/r2-ok/check", nil))
	if wOne.Code != http.StatusOK {
		t.Fatalf("expected 200 for single check, got %d (%s)", wOne.Code, wOne.Body.String())
	}

	// One-click check all -> 200 with summary counts
	wAll := httptest.NewRecorder()
	r.ServeHTTP(wAll, httptest.NewRequest(http.MethodPost, "/buckets/check", nil))
	if wAll.Code != http.StatusOK {
		t.Fatalf("expected 200 for check all, got %d (%s)", wAll.Code, wAll.Body.String())
	}
	var allResp struct {
		Total       int                        `json:"total"`
		Available   int                        `json:"available"`
		Unavailable int                        `json:"unavailable"`
		Items       []s3util.BucketCheckResult `json:"items"`
	}
	if err := json.Unmarshal(wAll.Body.Bytes(), &allResp); err != nil {
		t.Fatalf("decode check all response: %v", err)
	}
	if allResp.Total != 2 || allResp.Available != 1 || allResp.Unavailable != 1 || len(allResp.Items) != 2 {
		t.Fatalf("unexpected check all summary: %+v", allResp)
	}
}

func TestAdminHandlerSetUserContributor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Major{}, &model.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	verifiedUser := model.User{
		Email: "v@hrbust.edu.cn", PasswordHash: "x", Nickname: "已认证同学",
		Role: model.RoleUser, IsVerified: true,
	}
	unverifiedUser := model.User{
		Email: "u@hrbust.edu.cn", PasswordHash: "x", Nickname: "未认证同学",
		Role: model.RoleUser, IsVerified: false,
	}
	bannedUser := model.User{
		Email: "b@hrbust.edu.cn", PasswordHash: "x", Nickname: "封禁同学",
		Role: model.RoleUser, IsVerified: true, IsBanned: true,
	}
	adminUser := model.User{
		Email: "admin@hrbust.edu.cn", PasswordHash: "x", Nickname: "管理员",
		Role: model.RoleAdmin, IsVerified: true,
	}
	for _, u := range []*model.User{&verifiedUser, &unverifiedUser, &bannedUser, &adminUser} {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}

	h := NewAdminHandler(db, nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.ContextUserKey, &adminUser)
		c.Next()
	})
	r.GET("/users", h.ListUsers)
	r.PATCH("/users/:id/contributor", h.SetUserContributor)

	// Unverified -> 400
	wUnverified := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/users/%d/contributor", unverifiedUser.ID), bytes.NewBufferString(`{"is_contributor":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wUnverified, req)
	if wUnverified.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unverified user, got %d", wUnverified.Code)
	}

	// Banned -> 409
	wBanned := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/users/%d/contributor", bannedUser.ID), bytes.NewBufferString(`{"is_contributor":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wBanned, req)
	if wBanned.Code != http.StatusConflict {
		t.Fatalf("expected 409 for banned user, got %d", wBanned.Code)
	}

	// Admin -> 400
	wAdmin := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/users/%d/contributor", adminUser.ID), bytes.NewBufferString(`{"is_contributor":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wAdmin, req)
	if wAdmin.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for admin user, got %d", wAdmin.Code)
	}

	// Verified user -> 200 and badge becomes contributor
	wOK := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/users/%d/contributor", verifiedUser.ID), bytes.NewBufferString(`{"is_contributor":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wOK, req)
	if wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 setting contributor, got %d (%s)", wOK.Code, wOK.Body.String())
	}
	var setResp struct {
		User struct {
			IsContributor bool   `json:"is_contributor"`
			Badge         string `json:"badge"`
			BadgeLabel    string `json:"badge_label"`
		} `json:"user"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &setResp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !setResp.User.IsContributor || setResp.User.Badge != model.BadgeContributor || setResp.User.BadgeLabel != "贡献者" {
		t.Fatalf("unexpected contributor user DTO: %+v", setResp.User)
	}

	// Filter by contributor=true -> 1 item
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, "/users?contributor=true", nil))
	if wList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing contributors, got %d", wList.Code)
	}
	var listResp struct {
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listResp.Total != 1 {
		t.Fatalf("expected 1 contributor in filtered list, got %d", listResp.Total)
	}

	// Unset contributor -> 200
	wUnset := httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/users/%d/contributor", verifiedUser.ID), bytes.NewBufferString(`{"is_contributor":false}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wUnset, req)
	if wUnset.Code != http.StatusOK {
		t.Fatalf("expected 200 unsetting contributor, got %d", wUnset.Code)
	}
	if err := json.Unmarshal(wUnset.Body.Bytes(), &setResp); err != nil {
		t.Fatalf("decode unset response: %v", err)
	}
	if setResp.User.IsContributor || setResp.User.Badge != model.BadgeVerified {
		t.Fatalf("expected verified badge after unsetting contributor, got %+v", setResp.User)
	}
}

func TestAdminHandlerUpdateAndDeleteBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.StorageBucket{}, &model.Material{}, &model.User{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Now()
	ok := true
	latency := int64(42)
	b1 := model.StorageBucket{
		ID: "r2-edit", Name: "旧名称", Endpoint: "https://old.r2.cloudflarestorage.com",
		Region: "auto", Bucket: "old-bucket", AccessKeyID: "old-ak", SecretAccessKey: "old-sk",
		ForcePathStyle: false, QuotaBytes: 1000, Enabled: true,
		LastCheckAt: &now, LastCheckOK: &ok, LastCheckLatencyMs: &latency,
	}
	b2 := model.StorageBucket{
		ID: "r2-busy", Name: "占用桶", Endpoint: "https://busy.r2.cloudflarestorage.com",
		Region: "auto", Bucket: "busy-bucket", AccessKeyID: "ak", SecretAccessKey: "sk",
		QuotaBytes: 1000, Enabled: true,
	}
	if err := db.Create(&b1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&b2).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Material{
		Title: "占用资料", FileName: "a.pdf", FileSize: 100, FileExt: "pdf",
		BucketID: "r2-busy", StorageKey: "k1", Status: model.MaterialStatusActive,
	}).Error; err != nil {
		t.Fatal(err)
	}

	h := NewAdminHandler(db, nil, nil)
	r := gin.New()
	r.PATCH("/buckets/:id", h.UpdateBucket)
	r.DELETE("/buckets/:id", h.DeleteBucket)

	// Full edit with blank secret keeps existing secret and resets check state.
	body := `{"name":"新名称","endpoint":"https://new.r2.cloudflarestorage.com","region":"weur","bucket":"new-bucket","access_key_id":"new-ak","secret_access_key":"","force_path_style":true,"quota_bytes":2048,"enabled":false}`
	wEdit := httptest.NewRecorder()
	reqEdit := httptest.NewRequest(http.MethodPatch, "/buckets/r2-edit", bytes.NewBufferString(body))
	reqEdit.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wEdit, reqEdit)
	if wEdit.Code != http.StatusOK {
		t.Fatalf("expected 200 updating bucket, got %d (%s)", wEdit.Code, wEdit.Body.String())
	}

	var updated model.StorageBucket
	if err := db.First(&updated, "id = ?", "r2-edit").Error; err != nil {
		t.Fatal(err)
	}
	if updated.Name != "新名称" || updated.Endpoint != "https://new.r2.cloudflarestorage.com" ||
		updated.Region != "weur" || updated.Bucket != "new-bucket" ||
		updated.AccessKeyID != "new-ak" || updated.SecretAccessKey != "old-sk" ||
		!updated.ForcePathStyle || updated.QuotaBytes != 2048 || updated.Enabled ||
		updated.LastCheckAt != nil || updated.LastCheckOK != nil {
		t.Fatalf("unexpected updated bucket: %+v", updated)
	}

	// Delete busy bucket -> 409 Conflict
	wDelBusy := httptest.NewRecorder()
	r.ServeHTTP(wDelBusy, httptest.NewRequest(http.MethodDelete, "/buckets/r2-busy", nil))
	if wDelBusy.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting busy bucket, got %d (%s)", wDelBusy.Code, wDelBusy.Body.String())
	}

	// Delete unused bucket -> 200 OK
	wDelOK := httptest.NewRecorder()
	r.ServeHTTP(wDelOK, httptest.NewRequest(http.MethodDelete, "/buckets/r2-edit", nil))
	if wDelOK.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting unused bucket, got %d (%s)", wDelOK.Code, wDelOK.Body.String())
	}

	// Delete missing bucket -> 404 Not Found
	wDel404 := httptest.NewRecorder()
	r.ServeHTTP(wDel404, httptest.NewRequest(http.MethodDelete, "/buckets/r2-edit", nil))
	if wDel404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing bucket, got %d", wDel404.Code)
	}
}

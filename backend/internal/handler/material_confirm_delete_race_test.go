package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/pkg/s3util"

	"github.com/gin-gonic/gin"
)

// Reproduce overlapping confirmation/deletion and duplicate confirmation using an S3
// test server to pause one request after it has read the pending material.
// No live bucket or timing-dependent database scheduling is required.
func TestMaterialTransitionInterleavings(t *testing.T) {
	for _, tc := range []struct {
		name, pauseMethod, secondMethod string
		agent                           bool
	}{
		{"confirm_commits_before_delete", http.MethodDelete, http.MethodPost, false},
		{"delete_commits_before_confirm", http.MethodHead, http.MethodDelete, false},
		{"agent_confirm_commits_before_delete", http.MethodDelete, http.MethodPost, true},
		{"agent_delete_commits_before_confirm", http.MethodHead, http.MethodDelete, true},
		{"duplicate_confirmation", http.MethodHead, http.MethodPost, false},
		{"agent_duplicate_confirmation", http.MethodHead, http.MethodPost, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openFullTestDB(t)
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			defer sqlDB.Close()

			const objectSize int64 = 512
			const otherBytes int64 = 250
			declaredSize := objectSize
			if !tc.agent {
				declaredSize = 300 // ordinary uploads can differ from the actual size
			}
			started, resume := make(chan struct{}), make(chan struct{})
			var startOnce, resumeOnce sync.Once
			s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tc.pauseMethod {
					pause := false
					startOnce.Do(func() { pause = true; close(started) })
					if pause {
						select {
						case <-resume:
						case <-r.Context().Done():
							return
						}
					}
				}
				switch r.Method {
				case http.MethodHead:
					w.Header().Set("Content-Length", fmt.Sprint(objectSize))
					w.WriteHeader(http.StatusOK)
				case http.MethodDelete:
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected mock S3 request %s", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			defer s3.Close()
			release := func() { resumeOnce.Do(func() { close(resume) }) }
			defer release()

			bucket := model.StorageBucket{ID: "fixture-race", Name: "mock", Endpoint: s3.URL, Region: "auto", Bucket: "bucket", AccessKeyID: "mock", SecretAccessKey: "mock", ForcePathStyle: true, QuotaBytes: 4096, UsedBytes: otherBytes, Enabled: true}
			user := model.User{Email: "material-race@example.test", PasswordHash: "mock", Nickname: "test", Role: model.RoleUser}
			for _, value := range []any{&bucket, &user} {
				if err := db.Create(value).Error; err != nil {
					t.Fatal(err)
				}
			}
			// The existing active material represents other occupied storage;
			// reclaiming one material must not affect its charge.
			other := model.Material{Title: "other", FileName: "other.pdf", FileExt: "pdf", FileSize: otherBytes, BucketID: bucket.ID, UploaderID: user.ID, Status: model.MaterialStatusActive, Category: model.MaterialCategoryMajor}
			mat := model.Material{Title: "race", FileName: "file.pdf", FileExt: "pdf", FileSize: declaredSize, BucketID: bucket.ID, StorageKey: "fixture/file.pdf", UploaderID: user.ID, Status: model.MaterialStatusPending, Category: model.MaterialCategoryMajor}
			for _, value := range []any{&other, &mat} {
				if err := db.Create(value).Error; err != nil {
					t.Fatal(err)
				}
			}
			h := NewMaterialHandler(db, &config.Config{MaxUploadSizeBytes: 4096}, s3util.NewPool(db))
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set(middleware.ContextUserKey, &user)
				c.Next()
			})
			if tc.agent {
				r.POST("/materials/:id/confirm", h.ConfirmAgentUpload)
				r.DELETE("/materials/:id", h.DeleteAgentUpload)
			} else {
				r.POST("/materials/:id/confirm", h.ConfirmUpload)
				r.DELETE("/materials/:id", h.DeleteMine)
			}
			do := func(method string) *httptest.ResponseRecorder {
				path := fmt.Sprintf("/materials/%d", mat.ID)
				if method == http.MethodPost {
					path += "/confirm"
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, httptest.NewRequest(method, path, nil).WithContext(ctx))
				return rec
			}
			checkUsed := func(want int64) {
				t.Helper()
				var fresh model.StorageBucket
				if err := db.First(&fresh, "id = ?", bucket.ID).Error; err != nil {
					t.Fatal(err)
				}
				if fresh.UsedBytes != want {
					t.Errorf("used_bytes=%d, want %d", fresh.UsedBytes, want)
				}
			}
			want := func(rec *httptest.ResponseRecorder, code int, message string) {
				t.Helper()
				if rec.Code != code || !strings.Contains(rec.Body.String(), message) {
					t.Errorf("response %d %s; want %d containing %q", rec.Code, rec.Body.String(), code, message)
				}
			}
			// Allow one database transition to finish while the other request
			// is paused at its object-store operation.
			first := make(chan *httptest.ResponseRecorder, 1)
			method := http.MethodDelete
			if tc.pauseMethod == http.MethodHead {
				method = http.MethodPost
			}
			go func() { first <- do(method) }()
			select {
			case <-started:
			case <-time.After(6 * time.Second):
				t.Fatal("mock operation never started")
			}
			if tc.secondMethod == http.MethodPost {
				want(do(http.MethodPost), http.StatusOK, "资料已发布")
				checkUsed(otherBytes + objectSize)
			} else {
				want(do(http.MethodDelete), http.StatusOK, "资料已删除")
				checkUsed(otherBytes)
			}
			release()
			select {
			case response := <-first:
				if method == http.MethodDelete {
					want(response, http.StatusOK, "资料已删除")
				} else if tc.secondMethod == http.MethodDelete {
					want(response, http.StatusBadRequest, "资料状态不可确认")
				} else {
					want(response, http.StatusOK, "资料已发布")
				}
			case <-time.After(6 * time.Second):
				t.Fatal("paused request never completed")
			}
			if tc.pauseMethod == http.MethodHead && tc.secondMethod == http.MethodPost {
				checkUsed(otherBytes + objectSize)
				want(do(http.MethodPost), http.StatusOK, "资料已发布")
				checkUsed(otherBytes + objectSize)
				want(do(http.MethodDelete), http.StatusOK, "资料已删除")
			}
			checkUsed(otherBytes)
			var fresh model.Material
			if err := db.First(&fresh, mat.ID).Error; err != nil {
				t.Fatal(err)
			}
			if fresh.Status != model.MaterialStatusDeleted {
				t.Errorf("deleted material status=%q", fresh.Status)
			}
			// Retries must not charge again or repeat reclamation.
			want(do(http.MethodPost), http.StatusBadRequest, "资料状态不可确认")
			want(do(http.MethodDelete), http.StatusOK, "资料已删除")
			checkUsed(otherBytes)
		})
	}
}

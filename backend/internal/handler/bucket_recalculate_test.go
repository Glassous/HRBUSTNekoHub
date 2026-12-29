package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"hrbust-nekohub/internal/model"
)

func TestRecalculateBucketIncludesCurrentAvatars(t *testing.T) {
	db := openFullTestDB(t)
	buckets := []model.StorageBucket{
		{ID: "primary", Name: "mock primary", Endpoint: "http://example.invalid", Region: "auto", Bucket: "primary", AccessKeyID: "mock", SecretAccessKey: "mock", QuotaBytes: 4096, UsedBytes: 2048},
		{ID: "secondary", Name: "mock secondary", Endpoint: "http://example.invalid", Region: "auto", Bucket: "secondary", AccessKeyID: "mock", SecretAccessKey: "mock", QuotaBytes: 4096, UsedBytes: 1234},
		{ID: "empty", Name: "mock empty", Endpoint: "http://example.invalid", Region: "auto", Bucket: "empty", AccessKeyID: "mock", SecretAccessKey: "mock", QuotaBytes: 4096, UsedBytes: 999},
	}
	for i := range buckets {
		if err := db.Create(&buckets[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	users := []model.User{
		{Email: "fixture-1@example.test", Nickname: "one", PasswordHash: "mock", AvatarBucketID: "primary", AvatarKey: "avatars/1/one.png", AvatarSize: 64},
		{Email: "fixture-2@example.test", Nickname: "two", PasswordHash: "mock", AvatarBucketID: "secondary", AvatarKey: "avatars/2/two.png", AvatarSize: 40},
		{Email: "fixture-3@example.test", Nickname: "three", PasswordHash: "mock", AvatarBucketID: "primary", AvatarKey: "", AvatarSize: 80},
		{Email: "fixture-4@example.test", Nickname: "four", PasswordHash: "mock", AvatarBucketID: "primary", AvatarKey: "avatars/4/four.png", AvatarSize: 16},
	}
	for i := range users {
		if err := db.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	materials := []struct {
		bucket, status string
		size           int64
	}{
		{"primary", model.MaterialStatusActive, 500},
		{"primary", model.MaterialStatusHidden, 300},
		{"primary", model.MaterialStatusPending, 200},
		{"primary", model.MaterialStatusDeleted, 100},
		{"secondary", model.MaterialStatusActive, 50},
	}
	for i, m := range materials {
		material := model.Material{Title: fmt.Sprintf("mock %d", i), FileName: "file.pdf", FileExt: "pdf", FileSize: m.size, BucketID: m.bucket, StorageKey: fmt.Sprintf("test/%d.pdf", i), UploaderID: users[0].ID, Status: m.status}
		if err := db.Create(&material).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := NewAdminHandler(db, nil, nil)
	r := gin.New()
	r.POST("/admin/buckets/:id/recalculate", h.RecalculateBucket)
	for _, tc := range []struct {
		id         string
		wantStatus int
		want       int64
	}{
		{"primary", 200, 880}, {"secondary", 200, 90}, {"empty", 200, 0}, {"non-existent", 404, 0},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/admin/buckets/"+tc.id+"/recalculate", nil))
		if w.Code != tc.wantStatus {
			t.Errorf("%s expected %d got %d: %s", tc.id, tc.wantStatus, w.Code, w.Body.String())
			continue
		}
		if tc.wantStatus != 200 {
			continue
		}
		var response struct {
			UsedBytes int64 `json:"used_bytes"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.UsedBytes != tc.want {
			t.Errorf("%s response used=%d want %d", tc.id, response.UsedBytes, tc.want)
		}
		var saved model.StorageBucket
		if err := db.First(&saved, "id = ?", tc.id).Error; err != nil {
			t.Fatal(err)
		}
		if saved.UsedBytes != tc.want {
			t.Errorf("%s persisted used=%d want %d", tc.id, saved.UsedBytes, tc.want)
		}
	}
}

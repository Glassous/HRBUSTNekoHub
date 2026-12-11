package s3util

import (
	"context"
	"errors"
	"hrbust-nekohub/internal/model"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openTestPoolDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.StorageBucket{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestPoolCheckBucketAndAll(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer failSrv.Close()

	db := openTestPoolDB(t)
	buckets := []model.StorageBucket{
		{
			ID:              "b-ok",
			Name:            "正常桶",
			Endpoint:        okSrv.URL,
			Region:          "auto",
			Bucket:          "bucket-ok",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			ForcePathStyle:  true,
			Enabled:         true,
		},
		{
			ID:              "b-fail",
			Name:            "异常桶",
			Endpoint:        failSrv.URL,
			Region:          "auto",
			Bucket:          "bucket-fail",
			AccessKeyID:     "ak",
			SecretAccessKey: "sk",
			ForcePathStyle:  true,
			Enabled:         true,
		},
	}
	for i := range buckets {
		if err := db.Create(&buckets[i]).Error; err != nil {
			t.Fatalf("seed bucket %s: %v", buckets[i].ID, err)
		}
	}

	pool := NewPool(db)
	ctx := context.Background()

	// Missing bucket returns ErrBucketNotFound.
	if _, err := pool.CheckBucket(ctx, "not-exists"); !errors.Is(err, ErrBucketNotFound) {
		t.Fatalf("expected ErrBucketNotFound, got %v", err)
	}

	// Single bucket check (healthy).
	res, err := pool.CheckBucket(ctx, "b-ok")
	if err != nil {
		t.Fatalf("CheckBucket(b-ok): %v", err)
	}
	if !res.Available || res.Error != "" {
		t.Fatalf("expected b-ok available, got %+v", res)
	}

	// CheckAllBuckets probes both and persists results.
	all, err := pool.CheckAllBuckets(ctx)
	if err != nil {
		t.Fatalf("CheckAllBuckets: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("expected 2 results, got %d", len(all))
	}
	if !all[0].Available || all[1].Available || all[1].Error == "" {
		t.Fatalf("unexpected CheckAllBuckets results: %+v", all)
	}

	var persisted []model.StorageBucket
	if err := db.Order("created_at ASC").Find(&persisted).Error; err != nil {
		t.Fatalf("query persisted: %v", err)
	}
	if persisted[0].LastCheckOK == nil || !*persisted[0].LastCheckOK || persisted[0].LastCheckAt == nil {
		t.Fatalf("expected b-ok check state persisted, got %+v", persisted[0])
	}
	if persisted[1].LastCheckOK == nil || *persisted[1].LastCheckOK || persisted[1].LastCheckError == "" {
		t.Fatalf("expected b-fail check state persisted, got %+v", persisted[1])
	}
	if !strings.Contains(persisted[1].LastCheckError, "HTTP 403") {
		t.Fatalf("expected HTTP 403 diagnosis in error, got %q", persisted[1].LastCheckError)
	}

	// Pre-flight validation catches Endpoint with trailing path.
	badEp := CheckBucketConfig(ctx, &model.StorageBucket{
		ID: "bad-ep", Name: "错误端点", Endpoint: "https://acc.r2.cloudflarestorage.com/mybucket",
		Bucket: "mybucket", AccessKeyID: "ak", SecretAccessKey: "sk",
	})
	if badEp.Available || !strings.Contains(badEp.Error, "不应包含路径") {
		t.Fatalf("expected endpoint path error, got %+v", badEp)
	}
}

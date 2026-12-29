package handler

import (
	"database/sql/driver"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/pkg/s3util"

	"github.com/gin-gonic/gin"
	gosqlite "github.com/glebarez/go-sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A confirmation retry (e.g. after a lost HTTP response) must not charge the
// same object again. Simulate stale middleware snapshots as two requests could
// both authenticate before either confirmation commits.
func TestConfirmAvatarStorageAccountingIdempotent(t *testing.T) {
	db := setupHandlerTestDB(t)
	if err := db.AutoMigrate(&model.StorageBucket{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Email: "avatar-retry@example.test", Nickname: "fixture", PasswordHash: "not-a-password", Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var size atomic.Int64
	size.Store(512)
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("unexpected mock operation %s", r.Method)
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size.Load(), 10))
		w.WriteHeader(http.StatusOK)
	}))
	defer s3.Close()
	bucket := model.StorageBucket{ID: "test-avatar", Name: "mock", Endpoint: s3.URL, Region: "auto", Bucket: "test-avatar", AccessKeyID: "mock", SecretAccessKey: "mock", ForcePathStyle: true, Enabled: true, QuotaBytes: 4096, UsedBytes: 100}
	if err := db.Create(&bucket).Error; err != nil {
		t.Fatal(err)
	}

	h := NewAuthHandler(db, nil, nil, s3util.NewPool(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		stale := user
		c.Set(middleware.ContextUserKey, &stale)
		c.Next()
	})
	router.POST("/avatar/confirm", h.ConfirmAvatarUpload)
	key := fmt.Sprintf("avatars/%d/mock.png", user.ID)

	confirm := func(want int64) model.User {
		t.Helper()
		body := fmt.Sprintf(`{"bucket_id":%q,"storage_key":%q}`, bucket.ID, key)
		req := httptest.NewRequest(http.MethodPost, "/avatar/confirm", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("confirm failed: %d %s", w.Code, w.Body.String())
		}
		var got model.StorageBucket
		if err := db.First(&got, "id = ?", bucket.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.UsedBytes != want {
			t.Errorf("used bytes=%d, want %d", got.UsedBytes, want)
		}
		var stored model.User
		if err := db.First(&stored, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.AvatarSize != size.Load() || stored.AvatarKey != key {
			t.Errorf("avatar metadata: size=%d key=%s", stored.AvatarSize, stored.AvatarKey)
		}
		return stored
	}
	confirm(612)
	confirm(612)
	size.Store(768) // prior presigned URL may still permit updating the object
	confirm(868)
	size.Store(256)
	confirm(356)
}

// The production bucket decrement uses PostgreSQL GREATEST(0, used_bytes + ?).
// Emulate only this integer expression on SQLite so the existing cleanup path
// can also be checked without a running database or object storage service.
var avatarGreatestOnce sync.Once
var avatarGreatestErr error

func TestAvatarReplacementAndDeleteAccounting(t *testing.T) {
	avatarGreatestOnce.Do(func() {
		avatarGreatestErr = gosqlite.RegisterDeterministicScalarFunction("GREATEST", 2,
			func(_ *gosqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
				a, aOK := args[0].(int64)
				b, bOK := args[1].(int64)
				if !aOK || !bOK {
					return nil, fmt.Errorf("expected integer accounting arguments")
				}
				if a > b {
					return a, nil
				}
				return b, nil
			})
	})
	if avatarGreatestErr != nil {
		t.Fatal(avatarGreatestErr)
	}

	db := setupHandlerTestDB(t)
	if err := db.AutoMigrate(&model.StorageBucket{}); err != nil {
		t.Fatal(err)
	}
	user := model.User{Email: "avatar-change@example.test", Nickname: "fixture", PasswordHash: "mock", Role: model.RoleUser}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	var deletesMu sync.Mutex
	var deletes []string
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			if strings.HasSuffix(r.URL.Path, "/first.png") {
				w.Header().Set("Content-Length", "512")
			} else if strings.HasSuffix(r.URL.Path, "/second.png") {
				w.Header().Set("Content-Length", "700")
			} else {
				w.WriteHeader(404)
				return
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			deletesMu.Lock()
			deletes = append(deletes, r.URL.Path)
			deletesMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected mock operation %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	defer s3.Close()
	for _, fixture := range []struct {
		id   string
		used int64
	}{{"one", 100}, {"two", 200}} {
		bucket := model.StorageBucket{ID: fixture.id, Name: fixture.id, Endpoint: s3.URL, Region: "auto", Bucket: fixture.id, AccessKeyID: "mock", SecretAccessKey: "mock", ForcePathStyle: true, QuotaBytes: 4096, UsedBytes: fixture.used}
		if err := db.Create(&bucket).Error; err != nil {
			t.Fatal(err)
		}
	}
	h := NewAuthHandler(db, nil, nil, s3util.NewPool(db))
	r := gin.New()
	r.Use(func(c *gin.Context) {
		current := user
		// Confirm requests deliberately use a stale auth snapshot; ordinary
		// deletion gets the current version, as after a completed replacement.
		if c.Request.Method == http.MethodDelete {
			if err := db.First(&current, user.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		c.Set(middleware.ContextUserKey, &current)
		c.Next()
	})
	r.POST("/avatar", h.ConfirmAvatarUpload)
	r.DELETE("/avatar", h.DeleteAvatar)
	confirm := func(bucket, key string) {
		t.Helper()
		w := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/avatar", strings.NewReader(fmt.Sprintf(`{"bucket_id":%q,"storage_key":%q}`, bucket, key)))
		request.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, request)
		if w.Code != http.StatusOK {
			t.Fatalf("confirm status %d: %s", w.Code, w.Body.String())
		}
	}
	check := func(id string, want int64) {
		t.Helper()
		var bucket model.StorageBucket
		if err := db.First(&bucket, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		if bucket.UsedBytes != want {
			t.Errorf("bucket %s used=%d want %d", id, bucket.UsedBytes, want)
		}
	}
	first := fmt.Sprintf("avatars/%d/first.png", user.ID)
	second := fmt.Sprintf("avatars/%d/second.png", user.ID)
	confirm("one", first)
	check("one", 612)
	check("two", 200)
	confirm("two", second)
	check("one", 100)
	check("two", 900)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/avatar", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("delete status %d: %s", w.Code, w.Body.String())
	}
	check("one", 100)
	check("two", 200)
	var stored model.User
	if err := db.First(&stored, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.AvatarKey != "" || stored.AvatarBucketID != "" || stored.AvatarSize != 0 {
		t.Error("deleted avatar reference not cleared")
	}
	deletesMu.Lock()
	defer deletesMu.Unlock()
	if len(deletes) != 2 || !strings.HasSuffix(deletes[0], "/one/"+first) || !strings.HasSuffix(deletes[1], "/two/"+second) {
		t.Errorf("cleanup must delete only the replaced and removed objects: %v", deletes)
	}
}

// Confirm the production PostgreSQL dialect actually renders the requested row
// locks. DryRun and DisableAutomaticPing mean there is no database connection.
func TestStorageAccountingPostgresLockClause(t *testing.T) {
	db, err := gorm.Open(postgres.Open("host=127.0.0.1 port=1 user=fixture dbname=fixture sslmode=disable"), &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	var user model.User
	var bucket model.StorageBucket
	queries := []*gorm.DB{
		db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "avatar_bucket_id", "avatar_key", "avatar_size").First(&user, 1),
		db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", "fixture").First(&bucket),
	}
	for _, query := range queries {
		if query.Error != nil {
			t.Fatal(query.Error)
		}
		if !strings.HasSuffix(query.Statement.SQL.String(), "FOR UPDATE") {
			t.Errorf("expected PostgreSQL row locking, SQL=%s", query.Statement.SQL.String())
		}
	}
}

package router

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/pkg/jwtutil"
	"hrbust-nekohub/internal/pkg/s3util"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupMCPTestRouter(t *testing.T, mcpEnabled bool) (*gorm.DB, *config.Config, http.Handler, *httptest.Server) {
	t.Helper()
	s3Stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Length", "512")
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s3Stub.Close)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&model.User{},
		&model.AgentUploadKey{},
		&model.Major{},
		&model.Course{},
		&model.CourseMajor{},
		&model.StorageBucket{},
		&model.Material{},
		&model.MaterialLike{},
		&model.MaterialFavorite{},
		&model.MaterialOutdatedFeedback{},
		&model.Comment{},
		&model.CommentLike{},
		&model.CommentFavorite{},
		&model.Collection{},
		&model.CollectionItem{},
		&model.DynamicPost{},
		&model.DynamicLike{},
		&model.Report{},
		&model.ModerationLog{},
	); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		JWTSecret:          "test-mcp-secret",
		MaxUploadSizeBytes: 4096,
		DownloadURLTTL:     60 * time.Second,
		MCPEnabled:         mcpEnabled,
	}
	r := New(db, cfg, nil, s3util.NewPool(db), slog.Default())
	return db, cfg, r, s3Stub
}

type rpcTestResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]any  `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func doMCPPost(t *testing.T, r http.Handler, sid, bearer, body string, wantCode int) (*httptest.ResponseRecorder, rpcTestResp) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != wantCode {
		t.Fatalf("POST /api/mcp status = %d, want %d; body = %s", w.Code, wantCode, w.Body.String())
	}
	var resp rpcTestResp
	if len(strings.TrimSpace(w.Body.String())) > 0 && w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal rpc response failed: %v (body=%s)", err, w.Body.String())
		}
	}
	return w, resp
}

func callMCPTool(t *testing.T, r http.Handler, sid, bearer string, id int, tool string, args any) (bool, map[string]any, string) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, resp := doMCPPost(t, r, sid, bearer, string(payload), http.StatusOK)
	if resp.Error != nil {
		t.Fatalf("tool %s returned RPC error: %+v", tool, resp.Error)
	}
	isErr, _ := resp.Result["isError"].(bool)
	sc, _ := resp.Result["structuredContent"].(map[string]any)
	var text string
	if contents, ok := resp.Result["content"].([]any); ok && len(contents) > 0 {
		if first, ok := contents[0].(map[string]any); ok {
			text, _ = first["text"].(string)
		}
	}
	return isErr, sc, text
}

func TestMCPProtocolSearchLoginAndUploadClosedLoop(t *testing.T) {
	db, cfg, r, s3Stub := setupMCPTestRouter(t, true)
	save := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	issueJWT := func(u model.User) string {
		tok, err := jwtutil.Generate(cfg.JWTSecret, u.ID, u.Role, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	issueAgentKey := func(jwtTok string, path string, wantCode int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Authorization", "Bearer "+jwtTok)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != wantCode {
			t.Fatalf("POST %s status = %d, want %d; body=%s", path, w.Code, wantCode, w.Body.String())
		}
		if wantCode != http.StatusCreated {
			return ""
		}
		var out struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Token
	}

	// Seed users, majors, courses, bucket, existing material, comment, collection, dynamic
	cs := model.Major{College: "计算机学院", Code: "080901", Name: "计算机科学与技术"}
	se := model.Major{College: "计算机学院", Code: "080902", Name: "软件工程"}
	save(&cs)
	save(&se)

	course := model.Course{MajorID: &cs.ID, Grade: 2, Name: "数据结构"}
	save(&course)

	bucket := model.StorageBucket{
		ID: "b-mcp", Name: "MCP桶", Endpoint: s3Stub.URL, Region: "auto", Bucket: "bkt",
		AccessKeyID: "ak", SecretAccessKey: "sk", ForcePathStyle: true, QuotaBytes: 8192,
	}
	save(&bucket)

	verifiedUser := model.User{Email: "verified@example.com", Nickname: "学姐", MajorID: &cs.ID, Grade: 3, Role: model.RoleUser, IsVerified: true}
	unverifiedUser := model.User{Email: "freshman@example.com", Nickname: "新生", MajorID: &cs.ID, Grade: 1, Role: model.RoleUser, IsVerified: false}
	adminUser := model.User{Email: "admin@example.com", Nickname: "管理员", Role: model.RoleAdmin, IsVerified: true}
	save(&verifiedUser)
	save(&unverifiedUser)
	save(&adminUser)

	existingMat := model.Material{
		Category: model.MaterialCategoryCourse, Title: "数据结构期末笔记", Description: "树与图重点",
		MajorID: &cs.ID, CourseID: &course.ID, CourseName: "数据结构", Grade: 2,
		FileName: "ds-notes.pdf", FileSize: 512, FileExt: "pdf", FileHash: strings.Repeat("a", 64),
		Tags: "学长笔记,期末", BucketID: bucket.ID, StorageKey: "seed/ds.pdf", UploaderID: verifiedUser.ID,
		Status: model.MaterialStatusActive,
	}
	save(&existingMat)
	save(&model.Comment{MaterialID: existingMat.ID, UserID: verifiedUser.ID, Content: "非常实用", Status: model.CommentStatusActive})
	pubCol := model.Collection{UserID: verifiedUser.ID, Scope: model.CollectionScopePublic, Title: "408 专题", Description: "考研资料", Status: model.CollectionStatusActive}
	save(&pubCol)
	save(&model.CollectionItem{CollectionID: pubCol.ID, MaterialID: existingMat.ID})
	save(&model.DynamicPost{UserID: verifiedUser.ID, MajorID: &cs.ID, CourseName: "数据结构", Content: "刚整理完数据结构复习资料", Status: model.DynamicStatusActive})

	// 1. MCP Protocol lifecycle
	wInit, initResp := doMCPPost(t, r, "", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test","version":"1.0"}}}`, http.StatusOK)
	sid := wInit.Header().Get("Mcp-Session-Id")
	if sid == "" {
		t.Fatal("expected Mcp-Session-Id header from initialize")
	}
	if initResp.Result["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected protocolVersion: %v", initResp.Result["protocolVersion"])
	}

	// Notification returns 202
	doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, http.StatusAccepted)

	// Ping
	_, pingResp := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":2,"method":"ping"}`, http.StatusOK)
	if pingResp.Error != nil {
		t.Fatalf("ping failed: %+v", pingResp.Error)
	}

	// tools/list includes the full catalog
	_, listResp := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, http.StatusOK)
	toolsRaw, _ := listResp.Result["tools"].([]any)
	if len(toolsRaw) != 26 {
		t.Fatalf("tools count = %d, want 26", len(toolsRaw))
	}
	var toolNames []string
	for _, it := range toolsRaw {
		m, _ := it.(map[string]any)
		toolNames = append(toolNames, fmt.Sprint(m["name"]))
	}
	for _, want := range []string{"auth_status", "auth_login", "auth_logout", "search_materials", "download_material", "presign_upload", "confirm_upload", "update_my_material", "delete_my_material", "list_my_collections", "create_personal_collection", "add_personal_collection_items", "move_personal_collection", "delete_empty_personal_collection"} {
		if !slices.Contains(toolNames, want) {
			t.Fatalf("missing expected tool %q in %v", want, toolNames)
		}
	}

	// resources/list & resources/read
	_, resList := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":4,"method":"resources/list"}`, http.StatusOK)
	if items, _ := resList.Result["resources"].([]any); len(items) != 4 {
		t.Fatalf("resources count = %d, want 4", len(items))
	}
	_, resRead := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"nekohub://guides/agent"}}`, http.StatusOK)
	if contents, _ := resRead.Result["contents"].([]any); len(contents) != 1 {
		t.Fatalf("expected 1 resource content, got %v", resRead.Result)
	}

	// prompts/list & prompts/get
	_, prList := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":6,"method":"prompts/list"}`, http.StatusOK)
	if items, _ := prList.Result["prompts"].([]any); len(items) != 2 {
		t.Fatalf("prompts count = %d, want 2", len(items))
	}
	_, prGet := doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":7,"method":"prompts/get","params":{"name":"nekohub-search-and-download","arguments":{"query":"数据结构"}}}`, http.StatusOK)
	if msgs, _ := prGet.Result["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("expected 1 prompt message, got %v", prGet.Result)
	}

	// 2. Search & Browse (Guest)
	isErr, sc, _ := callMCPTool(t, r, sid, "", 10, "list_majors", map[string]any{"q": "计算机"})
	if isErr || len(sc["items"].([]any)) != 2 {
		t.Fatalf("list_majors failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 11, "list_courses", map[string]any{"major_id": cs.ID, "q": "数据"})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("list_courses failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 12, "list_major_collections", map[string]any{"q": "408"})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("list_major_collections failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 13, "search_materials", map[string]any{"q": "数据结构"})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("search_materials failed: isErr=%v sc=%v", isErr, sc)
	}
	firstItem := sc["items"].([]any)[0].(map[string]any)
	if firstItem["web_path"] != fmt.Sprintf("/#/?material=%d", existingMat.ID) {
		t.Fatalf("unexpected web_path: %v", firstItem["web_path"])
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 14, "get_material", map[string]any{"material_id": existingMat.ID})
	if isErr || sc["web_path"] == nil {
		t.Fatalf("get_material failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 15, "get_material_comments", map[string]any{"material_id": existingMat.ID})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("get_material_comments failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 16, "get_collection", map[string]any{"collection_id": pubCol.ID})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("get_collection failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 17, "search_dynamics", map[string]any{"q": "数据结构"})
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("search_dynamics failed: isErr=%v sc=%v", isErr, sc)
	}

	// 3. Login & Permission Isolation
	isErr, sc, _ = callMCPTool(t, r, sid, "", 20, "auth_status", nil)
	if isErr || sc["authenticated"] != false {
		t.Fatalf("expected unauthenticated status, got isErr=%v sc=%v", isErr, sc)
	}
	isErr, _, _ = callMCPTool(t, r, sid, "", 21, "download_material", map[string]any{"material_id": existingMat.ID})
	if !isErr {
		t.Fatal("expected unauthenticated download_material to fail")
	}

	// Unverified user can issue unified /api/auth/agent-key, but not legacy /api/auth/agent-upload-key
	unverifiedJWT := issueJWT(unverifiedUser)
	issueAgentKey(unverifiedJWT, "/api/auth/agent-upload-key", http.StatusForbidden)
	unverifiedKey := issueAgentKey(unverifiedJWT, "/api/auth/agent-key", http.StatusCreated)

	isErr, sc, text := callMCPTool(t, r, sid, "", 22, "auth_login", map[string]any{"agent_key": unverifiedKey})
	if isErr || sc["authenticated"] != true || sc["can_download"] != true || sc["can_upload"] != false {
		t.Fatalf("auth_login for unverified user unexpected: isErr=%v sc=%v", isErr, sc)
	}
	if strings.Contains(text, unverifiedKey) {
		t.Fatal("auth_login output must never echo raw agent key")
	}

	// Unverified user CAN download & preview, CANNOT upload
	isErr, sc, _ = callMCPTool(t, r, sid, "", 23, "download_material", map[string]any{"material_id": existingMat.ID})
	if isErr || sc["download_url"] == "" {
		t.Fatalf("unverified user download_material failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 24, "preview_material", map[string]any{"material_id": existingMat.ID})
	if isErr || sc["preview_url"] == "" {
		t.Fatalf("unverified user preview_material failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, _, msg := callMCPTool(t, r, sid, "", 25, "presign_upload", map[string]any{
		"major_id": cs.ID, "course_name": "数据结构", "grade": 2, "file_name": "a.pdf", "file_size": 512,
	})
	if !isErr || !strings.Contains(msg, "校园身份认证") {
		t.Fatalf("expected unverified presign_upload 403 error, got isErr=%v msg=%s", isErr, msg)
	}

	// Revoking key immediately invalidates session on next call
	delReq := httptest.NewRequest(http.MethodDelete, "/api/auth/agent-key", nil)
	delReq.Header.Set("Authorization", "Bearer "+unverifiedJWT)
	delW := httptest.NewRecorder()
	r.ServeHTTP(delW, delReq)
	if delW.Code != http.StatusNoContent {
		t.Fatalf("revoke agent-key status = %d", delW.Code)
	}
	isErr, _, _ = callMCPTool(t, r, sid, "", 26, "download_material", map[string]any{"material_id": existingMat.ID})
	if !isErr {
		t.Fatal("expected revoked key to invalidate MCP session immediately")
	}

	// 4. Full AI Upload Closed Loop via MCP (verified user)
	verifiedJWT := issueJWT(verifiedUser)
	verifiedKey := issueAgentKey(verifiedJWT, "/api/auth/agent-key", http.StatusCreated)
	isErr, sc, _ = callMCPTool(t, r, sid, "", 30, "auth_login", map[string]any{"agent_key": verifiedKey})
	if isErr || sc["can_upload"] != true {
		t.Fatalf("verified auth_login failed: isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 31, "get_upload_limits", nil)
	if isErr || sc["max_file_size_bytes"] != float64(4096) {
		t.Fatalf("get_upload_limits failed: isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 32, "create_major_collection", map[string]any{"title": "AI 专题合集", "description": "MCP 创建"})
	if isErr {
		t.Fatalf("create_major_collection failed: %v", sc)
	}
	newColID := uint(sc["item"].(map[string]any)["id"].(float64))

	isErr, sc, _ = callMCPTool(t, r, "", "", 101, "list_my_collections", nil)
	if !isErr {
		t.Fatalf("list_my_collections accepted anonymous caller: %v", sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 102, "create_personal_collection", map[string]any{"title": "线代练习合集"})
	if isErr {
		t.Fatalf("create_personal_collection failed: %v", sc)
	}
	personalID := uint(sc["item"].(map[string]any)["id"].(float64))
	isErr, sc, _ = callMCPTool(t, r, sid, "", 103, "list_my_collections", nil)
	if isErr || len(sc["items"].([]any)) != 1 {
		t.Fatalf("list_my_collections should list personal, not major collections: %v", sc)
	}

	hash := sha256.Sum256([]byte("unique-mcp-upload"))
	hexHash := hex.EncodeToString(hash[:])
	isErr, sc, _ = callMCPTool(t, r, sid, "", 33, "check_duplicate_material", map[string]any{"file_hash": strings.Repeat("a", 64)})
	if isErr || sc["duplicate"] != true {
		t.Fatalf("expected duplicate=true for seeded hash, got isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 34, "check_duplicate_material", map[string]any{"file_hash": hexHash})
	if isErr || sc["duplicate"] != false {
		t.Fatalf("expected duplicate=false for new hash, got isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 35, "presign_upload", map[string]any{
		"category": "course", "major_id": cs.ID, "course_id": course.ID, "course_name": "数据结构", "grade": 2,
		"title": "MCP 上传测试", "file_name": "mcp.pdf", "file_size": 512, "content_type": "application/pdf", "file_hash": hexHash,
		"tags": []string{"学长笔记", "MCP"},
	})
	if isErr || sc["upload_url"] == "" || sc["upload_headers"] == nil {
		t.Fatalf("presign_upload failed: isErr=%v sc=%v", isErr, sc)
	}
	newMatID := uint(sc["material_id"].(float64))

	isErr, sc, _ = callMCPTool(t, r, sid, "", 36, "confirm_upload", map[string]any{"material_id": newMatID})
	if isErr || sc["web_path"] != fmt.Sprintf("/#/?material=%d", newMatID) {
		t.Fatalf("confirm_upload failed: isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 37, "list_my_materials", nil)
	if isErr || len(sc["items"].([]any)) != 2 {
		t.Fatalf("list_my_materials expected 2 items, got isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 38, "update_my_material", map[string]any{
		"material_id": newMatID, "category": "major", "collection_id": newColID, "title": "MCP 转为专题资料",
	})
	if isErr || sc["item"].(map[string]any)["title"] != "MCP 转为专题资料" {
		t.Fatalf("update_my_material failed: isErr=%v sc=%v", isErr, sc)
	}

	isErr, sc, _ = callMCPTool(t, r, sid, "", 104, "add_personal_collection_items",
		map[string]any{"collection_id": personalID, "material_ids": []uint{newMatID}})
	if isErr || sc["added"] != float64(1) {
		t.Fatalf("add_personal_collection_items failed: %v", sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 105, "add_personal_collection_items",
		map[string]any{"collection_id": newColID, "material_ids": []uint{newMatID}})
	if !isErr {
		t.Fatalf("personal collection tool accepted a major collection: %v", sc)
	}

	createCollection := func(rid int, title string, parentID uint, materialIDs ...uint) uint {
		t.Helper()
		b := map[string]any{"title": title, "parent_id": parentID, "material_ids": materialIDs}
		isErr, sc, _ := callMCPTool(t, r, "", verifiedKey, rid, "create_personal_collection", b)
		if isErr {
			t.Fatalf("create %s: %v", title, sc)
		}
		return uint(sc["item"].(map[string]any)["id"].(float64))
	}
	deleteCollection := func(rid int, key string, id uint) (bool, map[string]any) {
		t.Helper()
		isErr, sc, _ := callMCPTool(t, r, "", key, rid, "delete_empty_personal_collection", map[string]any{"collection_id": id})
		return isErr, sc
	}
	parentID := createCollection(120, "学期目录", 0)
	childID := createCollection(121, "课程目录", parentID)
	isErr, sc, _ = callMCPTool(t, r, "", verifiedKey, 122, "list_my_collections", map[string]any{"parent_id": parentID})
	if isErr || len(sc["items"].([]any)) != 1 ||
		sc["items"].([]any)[0].(map[string]any)["parent_id"] != float64(parentID) {
		t.Fatalf("filtered parent-child relation missing: %v", sc)
	}
	isErr, sc, _ = callMCPTool(t, r, "", verifiedKey, 123, "list_my_collections", map[string]any{"parent_id": 0})
	if isErr || len(sc["items"].([]any)) != 2 {
		t.Fatalf("root filter should exclude child: %v", sc)
	}
	isErr, _, _ = callMCPTool(t, r, "", verifiedKey, 124, "move_personal_collection", map[string]any{"collection_id": parentID, "parent_id": childID})
	if !isErr {
		t.Fatal("parent cannot be moved into its descendant")
	}
	isErr, _, _ = callMCPTool(t, r, "", verifiedKey, 125, "create_personal_collection", map[string]any{"title": "非法子合集", "parent_id": newColID})
	if !isErr {
		t.Fatal("cannot nest under a public topic")
	}
	if err, _ := deleteCollection(126, verifiedKey, parentID); !err {
		t.Fatal("cannot delete parent with a child")
	}
	if err, _ := deleteCollection(127, verifiedKey, personalID); !err {
		t.Fatal("cannot delete folder with published material")
	}
	if err, _ := deleteCollection(128, verifiedKey, newColID); !err {
		t.Fatal("cannot delete public topic")
	}
	if err, _ := deleteCollection(129, "", childID); !err {
		t.Fatal("anonymous deletion allowed")
	}
	isErr, sc, _ = callMCPTool(t, r, "", verifiedKey, 130, "move_personal_collection", map[string]any{"collection_id": childID, "parent_id": 0})
	if isErr || sc["parent_id"] != nil {
		t.Fatalf("move child to root failed: %v", sc)
	}
	if err, sc := deleteCollection(131, verifiedKey, parentID); err || sc["deleted"] != true {
		t.Fatalf("owner empty delete failed: %v", sc)
	}
	currentDepth := childID
	for depth := 2; depth <= 8; depth++ {
		currentDepth = createCollection(140+depth, fmt.Sprintf("第 %d 层目录", depth), currentDepth)
	}
	isErr, _, _ = callMCPTool(t, r, "", verifiedKey, 155, "create_personal_collection", map[string]any{"title": "太深", "parent_id": currentDepth})
	if !isErr {
		t.Fatal("expected depth limit")
	}
	// A pending material link must count even though publicly invisible.
	isErr, sc, _ = callMCPTool(t, r, "", verifiedKey, 156, "presign_upload", map[string]any{
		"category": "course", "major_id": cs.ID, "course_id": course.ID, "course_name": "数据结构", "grade": 2,
		"title": "未确认", "file_name": "pending.pdf", "file_size": 512,
	})
	if isErr {
		t.Fatalf("presign pending material: %v", sc)
	}
	pendingID := uint(sc["material_id"].(float64))
	withPending := createCollection(157, "待审资料目录", 0, pendingID)
	if err, _ := deleteCollection(158, verifiedKey, withPending); !err {
		t.Fatal("cannot delete folder linked to a pending material")
	}
	isErr, sc, _ = callMCPTool(t, r, "", verifiedKey, 159, "list_my_collections", map[string]any{"parent_id": 0})
	if isErr {
		t.Fatalf("cannot check material links: %v", sc)
	}
	foundPending := false
	for _, item := range sc["items"].([]any) {
		col := item.(map[string]any)
		if col["id"] == float64(withPending) && slices.Contains(col["material_ids"].([]any), any(float64(pendingID))) {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatal("refused deletion must not remove pending link")
	}
	if err := db.Model(&model.Material{}).Where("id = ?", pendingID).Update("status", model.MaterialStatusHidden).Error; err != nil {
		t.Fatal(err)
	}
	if err, _ := deleteCollection(162, verifiedKey, withPending); !err {
		t.Fatal("cannot delete folder linked to a hidden material")
	}
	if !db.Migrator().HasConstraint(&model.Collection{}, "Parent") ||
		!db.Migrator().HasConstraint(&model.CollectionItem{}, "Collection") {
		t.Fatal("missing collection-tree FKs that protect concurrent deletion")
	}

	// Admin's Agent key cannot mutate/delete someone else's material
	adminKey := issueAgentKey(issueJWT(adminUser), "/api/auth/agent-key", http.StatusCreated)
	if err, _ := deleteCollection(160, adminKey, currentDepth); !err {
		t.Fatal("another user cannot delete even an empty folder")
	}
	isErr, _, _ = callMCPTool(t, r, "", adminKey, 161, "create_personal_collection", map[string]any{"title": "非本人目录", "parent_id": currentDepth})
	if !isErr {
		t.Fatal("another user cannot create a child under someone's personal folder")
	}

	isErr, sc, _ = callMCPTool(t, r, "", adminKey, 106, "add_personal_collection_items",
		map[string]any{"collection_id": personalID, "material_ids": []uint{newMatID}})
	if !isErr {
		t.Fatalf("personal collection tool accepted an administrator's Agent key for another user's collection: %v", sc)
	}

	isErr, _, _ = callMCPTool(t, r, "", adminKey, 39, "delete_my_material", map[string]any{"material_id": newMatID})
	if !isErr {
		t.Fatal("expected foreign delete_my_material via admin key to fail")
	}

	isErr, _, _ = callMCPTool(t, r, sid, "", 40, "delete_my_material", map[string]any{"material_id": newMatID})
	if isErr {
		t.Fatal("expected owner delete_my_material to succeed")
	}
	var bucketAfter model.StorageBucket
	db.First(&bucketAfter, "id = ?", bucket.ID)
	if bucketAfter.UsedBytes != 0 {
		t.Fatalf("expected bucket used_bytes reclaimed to 0, got %d", bucketAfter.UsedBytes)
	}

	// auth_logout clears session
	isErr, sc, _ = callMCPTool(t, r, sid, "", 41, "auth_logout", nil)
	if isErr || sc["authenticated"] != false {
		t.Fatalf("auth_logout failed: isErr=%v sc=%v", isErr, sc)
	}
	isErr, sc, _ = callMCPTool(t, r, sid, "", 42, "auth_status", nil)
	if isErr || sc["authenticated"] != false {
		t.Fatalf("expected logged out after auth_logout, got %v", sc)
	}

	// DELETE /api/mcp terminates session
	termReq := httptest.NewRequest(http.MethodDelete, "/api/mcp", nil)
	termReq.Header.Set("Mcp-Session-Id", sid)
	termW := httptest.NewRecorder()
	r.ServeHTTP(termW, termReq)
	if termW.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/mcp status = %d, want 204", termW.Code)
	}
	doMCPPost(t, r, sid, "", `{"jsonrpc":"2.0","id":43,"method":"ping"}`, http.StatusNotFound)
}

func TestMCPFallbackWhenDisabledAndGetDiscovery(t *testing.T) {
	t.Run("GET /api/mcp discovery and SSE 405 when enabled", func(t *testing.T) {
		_, _, r, _ := setupMCPTestRouter(t, true)

		// Plain GET -> 200 JSON discovery + fallback_api
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mcp", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/mcp status = %d, want 200", w.Code)
		}
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if body["mcp_available"] != true || body["fallback_api"] == nil {
			t.Fatalf("unexpected discovery body: %v", body)
		}

		// Markdown GET -> 200 markdown
		reqMD := httptest.NewRequest(http.MethodGet, "/api/mcp", nil)
		reqMD.Header.Set("Accept", "text/markdown")
		wMD := httptest.NewRecorder()
		r.ServeHTTP(wMD, reqMD)
		if wMD.Code != http.StatusOK || !strings.Contains(wMD.Body.String(), "/api/agent/me") {
			t.Fatalf("GET /api/mcp markdown unexpected: %d", wMD.Code)
		}

		// SSE GET -> 405 Method Not Allowed
		reqSSE := httptest.NewRequest(http.MethodGet, "/api/mcp", nil)
		reqSSE.Header.Set("Accept", "text/event-stream")
		wSSE := httptest.NewRecorder()
		r.ServeHTTP(wSSE, reqSSE)
		if wSSE.Code != http.StatusMethodNotAllowed || wSSE.Header().Get("Allow") != "POST, DELETE" {
			t.Fatalf("GET /api/mcp SSE status=%d allow=%q", wSSE.Code, wSSE.Header().Get("Allow"))
		}
	})

	t.Run("MCP disabled returns 503 with fallback_api while Web REST API keeps working", func(t *testing.T) {
		db, cfg, r, s3Stub := setupMCPTestRouter(t, false)
		major := model.Major{College: "计算机学院", Code: "CS", Name: "计算机"}
		db.Create(&major)
		user := model.User{Email: "u@example.com", Nickname: "测试同学", MajorID: &major.ID, Grade: 2, IsVerified: false}
		db.Create(&user)
		mat := model.Material{
			Category: model.MaterialCategoryCourse, Title: "线性代数真题", MajorID: &major.ID, CourseName: "线性代数", Grade: 1,
			FileName: "la.pdf", FileSize: 256, FileExt: "pdf", BucketID: "b1", StorageKey: "la.pdf",
			UploaderID: user.ID, Status: model.MaterialStatusActive,
		}
		db.Create(&mat)
		db.Create(&model.StorageBucket{
			ID: "b1", Name: "b1", Endpoint: s3Stub.URL, Region: "auto", Bucket: "b",
			AccessKeyID: "ak", SecretAccessKey: "sk", ForcePathStyle: true, QuotaBytes: 4096,
		})

		// /api/health reports mcp_enabled: false
		wHealth := httptest.NewRecorder()
		r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/api/health", nil))
		if !strings.Contains(wHealth.Body.String(), `"mcp_enabled":false`) {
			t.Fatalf("expected mcp_enabled:false in /api/health, got %s", wHealth.Body.String())
		}

		// POST /api/mcp and GET /api/mcp return 503 with fallback_api
		wPost, _ := doMCPPost(t, r, "", "", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, http.StatusServiceUnavailable)
		if !strings.Contains(wPost.Body.String(), `"mcp_available":false`) || !strings.Contains(wPost.Body.String(), "/api/agent/me") {
			t.Fatalf("expected fallback descriptor on 503 POST /api/mcp, got %s", wPost.Body.String())
		}
		wGet := httptest.NewRecorder()
		r.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/api/mcp", nil))
		if wGet.Code != http.StatusServiceUnavailable {
			t.Fatalf("GET /api/mcp when disabled status = %d, want 503", wGet.Code)
		}

		// Fallback Web REST endpoints still work with nh_up_... key
		jwtTok, _ := jwtutil.Generate(cfg.JWTSecret, user.ID, user.Role, time.Hour)
		reqIssue := httptest.NewRequest(http.MethodPost, "/api/auth/agent-key", nil)
		reqIssue.Header.Set("Authorization", "Bearer "+jwtTok)
		wIssue := httptest.NewRecorder()
		r.ServeHTTP(wIssue, reqIssue)
		if wIssue.Code != http.StatusCreated {
			t.Fatalf("issue agent-key status = %d", wIssue.Code)
		}
		var keyRes struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(wIssue.Body.Bytes(), &keyRes)

		// GET /api/agent/me works and does NOT leak email
		reqMe := httptest.NewRequest(http.MethodGet, "/api/agent/me", nil)
		reqMe.Header.Set("Authorization", "Bearer "+keyRes.Token)
		wMe := httptest.NewRecorder()
		r.ServeHTTP(wMe, reqMe)
		if wMe.Code != http.StatusOK || strings.Contains(wMe.Body.String(), "u@example.com") {
			t.Fatalf("GET /api/agent/me unexpected: status=%d body=%s", wMe.Code, wMe.Body.String())
		}

		// POST /api/agent/materials/:id/download works for unverified user
		reqDL := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/agent/materials/%d/download", mat.ID), nil)
		reqDL.Header.Set("Authorization", "Bearer "+keyRes.Token)
		wDL := httptest.NewRecorder()
		r.ServeHTTP(wDL, reqDL)
		if wDL.Code != http.StatusOK || !strings.Contains(wDL.Body.String(), "download_url") {
			t.Fatalf("fallback download failed: status=%d body=%s", wDL.Code, wDL.Body.String())
		}

		// GET /api/materials search works
		wSearch := httptest.NewRecorder()
		r.ServeHTTP(wSearch, httptest.NewRequest(http.MethodGet, "/api/materials?q=%E7%BA%BF%E6%80%A7", nil))
		if wSearch.Code != http.StatusOK || !strings.Contains(wSearch.Body.String(), "线性代数真题") {
			t.Fatalf("fallback search failed: status=%d body=%s", wSearch.Code, wSearch.Body.String())
		}
	})
}

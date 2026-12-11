package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	defaultProtocolVersion = "2025-03-26"
	maxRPCBodyBytes        = 1 << 20 // 1 MiB
)

var supportedProtocolVersions = map[string]bool{
	"2025-06-18": true,
	"2025-03-26": true,
	"2024-11-05": true,
}

// Server exposes HRBUSTNekoHub capabilities over Streamable HTTP MCP and provides Web API fallback metadata.
type Server struct {
	db         *gorm.DB
	cfg        *config.Config
	dispatcher http.Handler
	sessions   *SessionStore
}

func NewServer(db *gorm.DB, cfg *config.Config, dispatcher http.Handler) *Server {
	return &Server{
		db:         db,
		cfg:        cfg,
		dispatcher: dispatcher,
		sessions:   NewSessionStore(nil),
	}
}

// FallbackDescriptor returns discovery metadata and the equivalent plain Web REST API endpoints
// so Agents or clients without MCP support can degrade gracefully.
func FallbackDescriptor(mcpEnabled bool) map[string]any {
	return map[string]any{
		"service":       "hrbust-nekohub",
		"mcp_available": mcpEnabled,
		"mcp_endpoint":  "/api/mcp",
		"transport":     "streamable-http",
		"guides": map[string]string{
			"agent":  "/agent.txt",
			"upload": "/upload.txt",
		},
		"web_pages": map[string]string{
			"home":              "/#/",
			"profile_agent_key": "/#/profile/overview",
			"material":          "/#/?material={id}",
			"dynamics":          "/#/dynamics",
		},
		"fallback_api": map[string]any{
			"public_search": []map[string]string{
				{"method": "GET", "path": "/api/majors", "purpose": "列出学院与专业目录"},
				{"method": "GET", "path": "/api/courses", "purpose": "按专业/年级/关键词查询课程"},
				{"method": "GET", "path": "/api/major-collections", "purpose": "列出公开专业专题合集"},
				{"method": "GET", "path": "/api/materials", "purpose": "搜索公开学习资料"},
				{"method": "GET", "path": "/api/materials/:id", "purpose": "查看资料详情"},
				{"method": "GET", "path": "/api/materials/:id/comments", "purpose": "查看资料评论"},
				{"method": "GET", "path": "/api/collections/:id", "purpose": "查看合集或专题详情"},
				{"method": "GET", "path": "/api/dynamics", "purpose": "搜索校园动态"},
			},
			"agent_auth_and_download": []map[string]string{
				{"method": "GET", "path": "/api/agent/me", "purpose": "校验 nh_up_... 密钥并查看账号与权限"},
				{"method": "POST", "path": "/api/agent/materials/:id/download", "purpose": "获取限时预签名下载链接"},
				{"method": "POST", "path": "/api/agent/materials/:id/preview", "purpose": "获取限时在线预览链接"},
			},
			"agent_upload_and_manage": []map[string]string{
				{"method": "GET", "path": "/api/agent/uploads/limits", "purpose": "查询单文件大小限制"},
				{"method": "GET", "path": "/api/agent/uploads/collections", "purpose": "查询公开专业专题"},
				{"method": "POST", "path": "/api/agent/uploads/collections", "purpose": "创建公开专业专题"},
				{"method": "GET", "path": "/api/agent/uploads/personal-collections", "purpose": "列出自己的个人合集"},
				{"method": "POST", "path": "/api/agent/uploads/personal-collections", "purpose": "创建个人合集"},
				{"method": "POST", "path": "/api/agent/uploads/personal-collections/:id/items", "purpose": "将自己的资料加入自己的个人合集"},
				{"method": "PATCH", "path": "/api/agent/uploads/personal-collections/:id/parent", "purpose": "移动自己的个人合集"},
				{"method": "DELETE", "path": "/api/agent/uploads/personal-collections/:id", "purpose": "删除自己的空个人合集（不级联）"},
				{"method": "POST", "path": "/api/agent/uploads/check-duplicate", "purpose": "按 SHA-256 查重"},
				{"method": "POST", "path": "/api/agent/uploads/presign", "purpose": "申请直传预签名 URL"},
				{"method": "POST", "path": "/api/agent/uploads/:id/confirm", "purpose": "确认文件直传并发布"},
				{"method": "GET", "path": "/api/agent/uploads/mine", "purpose": "列出我上传的资料"},
				{"method": "PATCH", "path": "/api/agent/uploads/:id", "purpose": "就地修改已发布资料元数据"},
				{"method": "DELETE", "path": "/api/agent/uploads/:id", "purpose": "撤回并删除自己的资料"},
			},
		},
	}
}

func (s *Server) HandleGet(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	accept := strings.ToLower(c.GetHeader("Accept"))
	mcpEnabled := s.cfg != nil && s.cfg.MCPEnabled

	if strings.Contains(accept, "text/event-stream") {
		if !mcpEnabled {
			resp := FallbackDescriptor(false)
			resp["error"] = "MCP 服务当前未启用，请降级使用普通网页 REST 接口（详见 /agent.txt）"
			c.JSON(http.StatusServiceUnavailable, resp)
			return
		}
		if sid := strings.TrimSpace(c.GetHeader("Mcp-Session-Id")); sid != "" {
			if _, ok := s.sessions.Get(sid); !ok {
				c.JSON(http.StatusNotFound, gin.H{"error": "MCP 会话不存在或已过期"})
				return
			}
		}
		c.Header("Allow", "POST, DELETE")
		c.JSON(http.StatusMethodNotAllowed, gin.H{
			"error": "此 MCP 端点使用 Streamable HTTP 请求-响应模式，请向 /api/mcp 发送 POST JSON-RPC 请求",
		})
		return
	}

	if strings.Contains(accept, "text/markdown") || strings.Contains(accept, "text/plain") {
		status := http.StatusOK
		if !mcpEnabled {
			status = http.StatusServiceUnavailable
		}
		c.Data(status, "text/markdown; charset=utf-8", []byte(AgentGuideMarkdown()))
		return
	}

	status := http.StatusOK
	if !mcpEnabled {
		status = http.StatusServiceUnavailable
	}
	c.JSON(status, FallbackDescriptor(mcpEnabled))
}

func (s *Server) HandleDelete(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	sid := strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	if sid == "" || !s.sessions.Delete(sid) {
		c.JSON(http.StatusNotFound, gin.H{"error": "MCP 会话不存在或已过期"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) HandlePost(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if s.cfg == nil || !s.cfg.MCPEnabled {
		resp := FallbackDescriptor(false)
		resp["error"] = "MCP 服务当前未启用，请降级使用普通网页 REST 接口（详见 /agent.txt）"
		c.JSON(http.StatusServiceUnavailable, resp)
		return
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRPCBodyBytes+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, rpcErrorResp(nil, -32700, "读取请求体失败"))
		return
	}
	if len(body) > maxRPCBodyBytes {
		c.JSON(http.StatusRequestEntityTooLarge, rpcErrorResp(nil, -32600, "请求体过大"))
		return
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		c.JSON(http.StatusBadRequest, rpcErrorResp(nil, -32600, "空请求体"))
		return
	}

	isBatch := trimmed[0] == '['
	var reqs []rpcRequest
	if isBatch {
		if err := json.Unmarshal(trimmed, &reqs); err != nil || len(reqs) == 0 {
			c.JSON(http.StatusBadRequest, rpcErrorResp(nil, -32700, "无效的 JSON-RPC 批量请求"))
			return
		}
	} else {
		var single rpcRequest
		if err := json.Unmarshal(trimmed, &single); err != nil {
			c.JSON(http.StatusBadRequest, rpcErrorResp(nil, -32700, "无效的 JSON-RPC 请求"))
			return
		}
		reqs = []rpcRequest{single}
	}

	sid := strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	var sess *Session
	hasNonInit := false
	for _, r := range reqs {
		if r.Method != "initialize" {
			hasNonInit = true
			break
		}
	}
	if sid != "" && hasNonInit {
		var ok bool
		sess, ok = s.sessions.Get(sid)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "MCP 会话不存在或已过期，请重新 initialize"})
			return
		}
	}

	responses := make([]rpcResponse, 0, len(reqs))
	for _, req := range reqs {
		if req.Method == "initialize" {
			resp, newSess := s.handleInitialize(c, req)
			if newSess != nil {
				sess = newSess
				sid = newSess.ID
				c.Header("Mcp-Session-Id", newSess.ID)
				c.Header("MCP-Protocol-Version", newSess.ProtocolVersion)
			}
			if resp != nil {
				responses = append(responses, *resp)
			}
			continue
		}

		// JSON-RPC notification (no id or null id) -> no response object emitted.
		if isNotification(req) {
			continue
		}

		resp := s.dispatchRPC(c.Request.Context(), c.GetHeader("Authorization"), sess, req)
		responses = append(responses, resp)
	}

	if len(responses) == 0 {
		c.Status(http.StatusAccepted)
		return
	}
	if isBatch {
		c.JSON(http.StatusOK, responses)
		return
	}
	c.JSON(http.StatusOK, responses[0])
}

func isNotification(req rpcRequest) bool {
	if len(req.ID) == 0 || bytes.Equal(bytes.TrimSpace(req.ID), []byte("null")) {
		return true
	}
	return strings.HasPrefix(req.Method, "notifications/")
}

func rpcErrorResp(id json.RawMessage, code int, msg string) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: msg},
	}
}

func rpcOKResp(id json.RawMessage, result any) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func (s *Server) handleInitialize(c *gin.Context, req rpcRequest) (*rpcResponse, *Session) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	version := defaultProtocolVersion
	if supportedProtocolVersions[params.ProtocolVersion] {
		version = params.ProtocolVersion
	}

	var tokenHash string
	if bearer, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer "); ok {
		if _, hash, _, status, _ := middleware.ResolveAgentKeyUser(c.Request.Context(), s.db, bearer); status == 0 {
			tokenHash = hash
		}
	}

	sess := s.sessions.Create(version, tokenHash)
	result := map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": false, "listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    "hrbust-nekohub",
			"version": "1.0.0",
		},
		"instructions": "理工猫咖（HRBUSTNekoHub）MCP Server：支持公开检索学院/专业/课程/专题/资料/动态；" +
			"通过 Authorization: Bearer nh_up_... 或 auth_login 登录后可下载、预览、上传并管理自己的资料；" +
			"无法使用 MCP 时可降级使用 /agent.txt 中的普通网页 REST 接口。",
	}
	resp := rpcOKResp(req.ID, result)
	return &resp, sess
}

func (s *Server) dispatchRPC(ctx context.Context, authHeader string, sess *Session, req rpcRequest) rpcResponse {
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		return rpcErrorResp(req.ID, -32600, "仅支持 JSON-RPC 2.0")
	}
	switch req.Method {
	case "ping":
		return rpcOKResp(req.ID, map[string]any{})
	case "tools/list":
		return rpcOKResp(req.ID, map[string]any{"tools": allTools()})
	case "tools/call":
		return s.handleToolCall(ctx, authHeader, sess, req)
	case "resources/list":
		return rpcOKResp(req.ID, map[string]any{"resources": allResources()})
	case "resources/read":
		return s.handleResourceRead(ctx, authHeader, sess, req)
	case "prompts/list":
		return rpcOKResp(req.ID, map[string]any{"prompts": allPrompts()})
	case "prompts/get":
		return s.handlePromptGet(req)
	default:
		return rpcErrorResp(req.ID, -32601, "未实现的方法: "+req.Method)
	}
}

// resolveAuth resolves the live user from Authorization header first, falling back to session TokenHash.
func (s *Server) resolveAuth(ctx context.Context, authHeader string, sess *Session) (*model.User, string, string) {
	if bearer, ok := strings.CutPrefix(authHeader, "Bearer "); ok && strings.TrimSpace(bearer) != "" {
		user, _, _, status, errMsg := middleware.ResolveAgentKeyUser(ctx, s.db, bearer)
		if status != 0 {
			return nil, "header", errMsg
		}
		return user, "header", ""
	}
	if sess != nil && sess.TokenHash != "" {
		user, _, status, errMsg := middleware.ResolveAgentKeyUserByHash(ctx, s.db, sess.TokenHash)
		if status != 0 {
			// Clear stale hash if revoked/expired so auth_status reflects logged-out state cleanly.
			s.sessions.SetTokenHash(sess.ID, "")
			return nil, "session", errMsg
		}
		return user, "session", ""
	}
	return nil, "", ""
}

func (s *Server) handleToolCall(ctx context.Context, authHeader string, sess *Session, req rpcRequest) rpcResponse {
	var params struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return rpcErrorResp(req.ID, -32602, "缺少有效的工具名称")
	}
	if params.Arguments == nil {
		params.Arguments = map[string]any{}
	}

	switch params.Name {
	case "auth_status":
		user, source, authErr := s.resolveAuth(ctx, authHeader, sess)
		if user == nil {
			msg := "当前未登录 Agent 密钥。请让用户在个人中心「Agent 与 MCP 接入」生成 nh_up_... 临时密钥（30 分钟有效），然后通过 Authorization: Bearer 或调用 auth_login 工具登录。"
			if authErr != "" {
				msg = authErr + "。请让用户在个人中心重新生成 nh_up_... 密钥后重试。"
			}
			payload := map[string]any{
				"authenticated": false,
				"can_download":  false,
				"can_upload":    false,
				"key_page":      "/#/profile/overview",
				"message":       msg,
			}
			return rpcOKResp(req.ID, okToolResult(msg, payload))
		}
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/agent/me", nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "查询登录状态失败"), data))
		}
		data["authenticated"] = true
		data["auth_source"] = source
		return rpcOKResp(req.ID, okToolResult("已登录理工猫咖 Agent 账号", data))

	case "auth_login":
		rawKey := strArg(params.Arguments, "agent_key")
		if rawKey == "" {
			return rpcOKResp(req.ID, errToolResult("请提供 agent_key（格式 nh_up_...）", nil))
		}
		user, hash, _, status, errMsg := middleware.ResolveAgentKeyUser(ctx, s.db, rawKey)
		if status != 0 {
			return rpcOKResp(req.ID, errToolResult(errMsg, nil))
		}
		boundToSession := false
		if sess != nil {
			boundToSession = s.sessions.SetTokenHash(sess.ID, hash)
		}
		st, data := s.callInternal(ctx, user, http.MethodGet, "/api/agent/me", nil)
		if st >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取账号信息失败"), data))
		}
		data["authenticated"] = true
		data["session_bound"] = boundToSession
		msg := "登录成功"
		if !boundToSession {
			msg = "密钥验证通过（无活动 Mcp-Session-Id，后续调用请继续在 Authorization 请求头携带 Bearer 密钥，或先执行 initialize 建立会话）"
		}
		return rpcOKResp(req.ID, okToolResult(msg, data))

	case "auth_logout":
		if sess != nil {
			s.sessions.SetTokenHash(sess.ID, "")
		}
		return rpcOKResp(req.ID, okToolResult("已清除当前 MCP 会话登录状态", map[string]any{"authenticated": false}))
	}

	user, _, authErr := s.resolveAuth(ctx, authHeader, sess)

	switch params.Name {
	case "list_majors":
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/majors", nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取专业列表失败"), data))
		}
		collegeFilter := strings.ToLower(strArg(params.Arguments, "college"))
		qFilter := strings.ToLower(strArg(params.Arguments, "q"))
		if (collegeFilter != "" || qFilter != "") && data["items"] != nil {
			if rawItems, ok := data["items"].([]any); ok {
				filtered := make([]any, 0, len(rawItems))
				for _, it := range rawItems {
					m, _ := it.(map[string]any)
					if m == nil {
						continue
					}
					cName := strings.ToLower(fmt.Sprint(m["college"]))
					mName := strings.ToLower(fmt.Sprint(m["name"]))
					mCode := strings.ToLower(fmt.Sprint(m["code"]))
					if collegeFilter != "" && !strings.Contains(cName, collegeFilter) {
						continue
					}
					if qFilter != "" && !strings.Contains(cName, qFilter) && !strings.Contains(mName, qFilter) && !strings.Contains(mCode, qFilter) {
						continue
					}
					filtered = append(filtered, m)
				}
				data["items"] = filtered
			}
		}
		return rpcOKResp(req.ID, okToolResult("", data))

	case "list_courses":
		q := url.Values{}
		setQueryInt(q, params.Arguments, "major_id")
		setQueryInt(q, params.Arguments, "grade")
		setQueryStr(q, params.Arguments, "q")
		setQueryStr(q, params.Arguments, "scope")
		if b, ok := boolArg(params.Arguments, "only_materials"); ok && b {
			q.Set("only_materials", "1")
		}
		return s.dispatchTool(ctx, user, http.MethodGet, withQuery("/api/courses", q), nil, req.ID, "")

	case "list_major_collections":
		q := url.Values{}
		setQueryStr(q, params.Arguments, "q")
		return s.dispatchTool(ctx, user, http.MethodGet, withQuery("/api/major-collections", q), nil, req.ID, "")

	case "search_materials":
		q := url.Values{}
		setQueryStr(q, params.Arguments, "q")
		setQueryStr(q, params.Arguments, "category")
		setQueryStr(q, params.Arguments, "college")
		setQueryInt(q, params.Arguments, "major_id")
		setQueryStr(q, params.Arguments, "course")
		setQueryInt(q, params.Arguments, "collection_id")
		setQueryInt(q, params.Arguments, "grade")
		setQueryStr(q, params.Arguments, "tag")
		setQueryStr(q, params.Arguments, "semester")
		if b, ok := boolArg(params.Arguments, "featured"); ok && b {
			q.Set("featured", "1")
		}
		if b, ok := boolArg(params.Arguments, "featured_author"); ok && b {
			q.Set("featured_author", "1")
		}
		if o := strArg(params.Arguments, "outdated"); o != "" && o != "all" {
			q.Set("outdated", o)
		}
		setQueryStr(q, params.Arguments, "sort")
		setQueryInt(q, params.Arguments, "page")
		setQueryInt(q, params.Arguments, "page_size")

		status, data := s.callInternal(ctx, user, http.MethodGet, withQuery("/api/materials", q), nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "搜索资料失败"), data))
		}
		enrichItemsWithWebPath(data)
		return rpcOKResp(req.ID, okToolResult("", data))

	case "get_material":
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		status, data := s.callInternal(ctx, user, http.MethodGet, fmt.Sprintf("/api/materials/%d", id), nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取资料详情失败"), data))
		}
		data["web_path"] = fmt.Sprintf("/#/?material=%d", id)
		return rpcOKResp(req.ID, okToolResult("", data))

	case "get_material_comments":
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		q := url.Values{}
		setQueryStr(q, params.Arguments, "sort")
		setQueryInt(q, params.Arguments, "page")
		setQueryInt(q, params.Arguments, "page_size")
		return s.dispatchTool(ctx, user, http.MethodGet, withQuery(fmt.Sprintf("/api/materials/%d/comments", id), q), nil, req.ID, "")

	case "get_collection":
		id, ok := uintArg(params.Arguments, "collection_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 collection_id", nil))
		}
		status, data := s.callInternal(ctx, user, http.MethodGet, fmt.Sprintf("/api/collections/%d", id), nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取合集失败"), data))
		}
		enrichItemsWithWebPath(data)
		return rpcOKResp(req.ID, okToolResult("", data))

	case "search_dynamics":
		q := url.Values{}
		setQueryStr(q, params.Arguments, "q")
		setQueryInt(q, params.Arguments, "major_id")
		setQueryStr(q, params.Arguments, "course")
		setQueryStr(q, params.Arguments, "tag")
		setQueryStr(q, params.Arguments, "sort")
		setQueryInt(q, params.Arguments, "page")
		setQueryInt(q, params.Arguments, "page_size")
		return s.dispatchTool(ctx, user, http.MethodGet, withQuery("/api/dynamics", q), nil, req.ID, "")

	case "download_material":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		return s.dispatchTool(ctx, user, http.MethodPost, fmt.Sprintf("/api/agent/materials/%d/download", id), nil, req.ID,
			"已生成限时预签名下载链接。请使用 HTTP GET 请求 download_url 下载文件，禁止携带站点 Authorization 或 Cookie。")

	case "preview_material":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		return s.dispatchTool(ctx, user, http.MethodPost, fmt.Sprintf("/api/agent/materials/%d/preview", id), nil, req.ID,
			"已生成限时在线预览链接。")

	case "get_upload_limits":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/agent/uploads/limits", nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取上传限制失败"), data))
		}
		data["supported_extensions"] = []string{".pdf", ".doc", ".docx", ".ppt", ".pptx", ".xls", ".xlsx", ".zip", ".rar", ".7z", ".md", ".txt", ".png", ".jpg", ".jpeg"}
		data["max_tags"] = 5
		data["max_tag_length"] = 16
		return rpcOKResp(req.ID, okToolResult("", data))

	case "create_major_collection":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		return s.dispatchTool(ctx, user, http.MethodPost, "/api/agent/uploads/collections", params.Arguments, req.ID, "")

	case "list_my_collections", "create_personal_collection", "add_personal_collection_items", "move_personal_collection", "delete_empty_personal_collection":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		const target = "/api/agent/uploads/personal-collections"
		switch params.Name {
		case "list_my_collections":
			path := target
			if raw, exists := params.Arguments["parent_id"]; exists {
				if raw == float64(0) {
					path += "?parent_id=0"
				} else if id, ok := uintArg(params.Arguments, "parent_id"); ok {
					path += fmt.Sprintf("?parent_id=%d", id)
				} else {
					return rpcOKResp(req.ID, errToolResult("请提供非负整数 parent_id", nil))
				}
			}
			return s.dispatchTool(ctx, user, http.MethodGet, path, nil, req.ID, "")
		case "create_personal_collection":
			return s.dispatchTool(ctx, user, http.MethodPost, target, params.Arguments, req.ID, "")
		default:
			id, ok := uintArg(params.Arguments, "collection_id")
			if !ok {
				return rpcOKResp(req.ID, errToolResult("请提供有效的 collection_id", nil))
			}
			switch params.Name {
			case "move_personal_collection":
				return s.dispatchTool(ctx, user, http.MethodPatch, fmt.Sprintf("%s/%d/parent", target, id), params.Arguments, req.ID, "")
			case "delete_empty_personal_collection":
				return s.dispatchTool(ctx, user, http.MethodDelete, fmt.Sprintf("%s/%d", target, id), nil, req.ID, "")
			default:
				return s.dispatchTool(ctx, user, http.MethodPost, fmt.Sprintf("%s/%d/items", target, id), params.Arguments, req.ID, "")
			}
		}

	case "check_duplicate_material":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		return s.dispatchTool(ctx, user, http.MethodPost, "/api/agent/uploads/check-duplicate", params.Arguments, req.ID, "")

	case "presign_upload":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		return s.dispatchTool(ctx, user, http.MethodPost, "/api/agent/uploads/presign", params.Arguments, req.ID,
			"预签名上传地址已生成（15 分钟有效）。请向 upload_url 发起 HTTPS PUT 上传文件原始字节，仅附带 upload_headers（如 Content-Length、If-None-Match、Content-Type），禁止附带站点密钥或重定向；PUT 成功后请调用 confirm_upload。")

	case "confirm_upload":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		status, data := s.callInternal(ctx, user, http.MethodPost, fmt.Sprintf("/api/agent/uploads/%d/confirm", id), nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "确认发布失败"), data))
		}
		data["web_path"] = fmt.Sprintf("/#/?material=%d", id)
		return rpcOKResp(req.ID, okToolResult("资料确认发布成功", data))

	case "list_my_materials":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/agent/uploads/mine", nil)
		if status >= 400 {
			return rpcOKResp(req.ID, errToolResult(extractErr(data, "获取我的上传列表失败"), data))
		}
		enrichItemsWithWebPath(data)
		return rpcOKResp(req.ID, okToolResult("", data))

	case "update_my_material":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		patchBody := make(map[string]any, len(params.Arguments))
		for k, v := range params.Arguments {
			if k == "material_id" {
				continue
			}
			patchBody[k] = v
		}
		return s.dispatchTool(ctx, user, http.MethodPatch, fmt.Sprintf("/api/agent/uploads/%d", id), patchBody, req.ID, "")

	case "delete_my_material":
		if user == nil {
			return rpcOKResp(req.ID, errToolResult(requireAuthMessage(authErr), nil))
		}
		id, ok := uintArg(params.Arguments, "material_id")
		if !ok {
			return rpcOKResp(req.ID, errToolResult("请提供有效的 material_id", nil))
		}
		return s.dispatchTool(ctx, user, http.MethodDelete, fmt.Sprintf("/api/agent/uploads/%d", id), nil, req.ID, "")

	default:
		return rpcErrorResp(req.ID, -32602, "未知工具: "+params.Name)
	}
}

func (s *Server) handleResourceRead(ctx context.Context, authHeader string, sess *Session, req rpcRequest) rpcResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return rpcErrorResp(req.ID, -32602, "缺少有效的资源 URI")
	}
	user, _, _ := s.resolveAuth(ctx, authHeader, sess)

	switch params.URI {
	case "nekohub://guides/agent":
		return rpcOKResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      params.URI,
				"mimeType": "text/markdown",
				"text":     AgentGuideMarkdown(),
			}},
		})
	case "nekohub://guides/upload":
		return rpcOKResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      params.URI,
				"mimeType": "text/markdown",
				"text":     UploadGuideMarkdown(),
			}},
		})
	case "nekohub://catalog/majors":
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/majors", nil)
		if status >= 400 {
			return rpcErrorResp(req.ID, -32603, extractErr(data, "读取专业目录失败"))
		}
		raw, _ := json.MarshalIndent(data, "", "  ")
		return rpcOKResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      params.URI,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})
	case "nekohub://catalog/major-collections":
		status, data := s.callInternal(ctx, user, http.MethodGet, "/api/major-collections", nil)
		if status >= 400 {
			return rpcErrorResp(req.ID, -32603, extractErr(data, "读取专业专题失败"))
		}
		raw, _ := json.MarshalIndent(data, "", "  ")
		return rpcOKResp(req.ID, map[string]any{
			"contents": []map[string]any{{
				"uri":      params.URI,
				"mimeType": "application/json",
				"text":     string(raw),
			}},
		})
	default:
		return rpcErrorResp(req.ID, -32602, "未知资源 URI: "+params.URI)
	}
}

func (s *Server) handlePromptGet(req rpcRequest) rpcResponse {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return rpcErrorResp(req.ID, -32602, "缺少有效的 Prompt 名称")
	}

	switch params.Name {
	case "nekohub-upload-materials":
		text := buildUploadMaterialsPrompt(
			strings.TrimSpace(params.Arguments["target_path"]),
			strings.TrimSpace(params.Arguments["category"]),
		)
		return rpcOKResp(req.ID, map[string]any{
			"description": "在理工猫咖（HRBUSTNekoHub）脱敏并上传学习资料",
			"messages": []map[string]any{{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": text},
			}},
		})
	case "nekohub-search-and-download":
		query := strings.TrimSpace(params.Arguments["query"])
		if query == "" {
			query = "学习资料"
		}
		text := buildSearchAndDownloadPrompt(query, strings.TrimSpace(params.Arguments["download_dir"]))
		return rpcOKResp(req.ID, map[string]any{
			"description": "在理工猫咖（HRBUSTNekoHub）搜索并下载学习资料",
			"messages": []map[string]any{{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": text},
			}},
		})
	default:
		return rpcErrorResp(req.ID, -32602, "未知 Prompt: "+params.Name)
	}
}

func (s *Server) dispatchTool(ctx context.Context, user *model.User, method, target string, body any, id json.RawMessage, note string) rpcResponse {
	status, data := s.callInternal(ctx, user, method, target, body)
	if status >= 400 {
		return rpcOKResp(id, errToolResult(extractErr(data, fmt.Sprintf("请求失败 (%d)", status)), data))
	}
	return rpcOKResp(id, okToolResult(note, data))
}

func (s *Server) callInternal(ctx context.Context, user *model.User, method, target string, body any) (int, map[string]any) {
	if user != nil {
		ctx = middleware.WithPreAuthenticatedAgentUser(ctx, user)
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return http.StatusBadRequest, map[string]any{"error": "请求参数序列化失败"}
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader).WithContext(ctx)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.dispatcher.ServeHTTP(w, req)

	out := map[string]any{}
	if len(bytes.TrimSpace(w.Body.Bytes())) > 0 {
		_ = json.Unmarshal(w.Body.Bytes(), &out)
	}
	return w.Code, out
}

func okToolResult(note string, data map[string]any) toolResult {
	var text string
	if raw, err := json.MarshalIndent(data, "", "  "); err == nil {
		text = string(raw)
	}
	if note != "" {
		text = note + "\n\n" + text
	}
	return toolResult{
		Content:           []contentItem{{Type: "text", Text: text}},
		StructuredContent: data,
		IsError:           false,
	}
}

func errToolResult(msg string, data map[string]any) toolResult {
	res := toolResult{
		Content: []contentItem{{Type: "text", Text: msg}},
		IsError: true,
	}
	if len(data) > 0 {
		res.StructuredContent = data
	}
	return res
}

func requireAuthMessage(authErr string) string {
	if authErr != "" {
		return authErr + "。请让用户在个人中心「Agent 与 MCP 接入」重新生成 nh_up_... 临时密钥后再试。"
	}
	return "此操作需要登录。请让用户在个人中心「Agent 与 MCP 接入」生成 nh_up_... 临时密钥，并通过 Authorization: Bearer 或 auth_login 工具登录。"
}

func extractErr(data map[string]any, fallback string) string {
	if data != nil {
		if msg, ok := data["error"].(string); ok && strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	return fallback
}

func enrichItemsWithWebPath(data map[string]any) {
	items, ok := data["items"].([]any)
	if !ok {
		return
	}
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if idVal, hasID := m["id"]; hasID {
			m["web_path"] = fmt.Sprintf("/#/?material=%v", idVal)
		}
	}
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func boolArg(args map[string]any, key string) (bool, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func uintArg(args map[string]any, key string) (uint64, bool) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		if n <= 0 || n != float64(uint64(n)) {
			return 0, false
		}
		return uint64(n), true
	case int:
		if n <= 0 {
			return 0, false
		}
		return uint64(n), true
	case int64:
		if n <= 0 {
			return 0, false
		}
		return uint64(n), true
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(n), 10, 64)
		return parsed, err == nil && parsed > 0
	default:
		return 0, false
	}
}

func setQueryStr(q url.Values, args map[string]any, key string) {
	if s := strArg(args, key); s != "" {
		q.Set(key, s)
	}
}

func setQueryInt(q url.Values, args map[string]any, key string) {
	v, ok := args[key]
	if !ok || v == nil {
		return
	}
	switch n := v.(type) {
	case float64:
		q.Set(key, strconv.FormatInt(int64(n), 10))
	case int:
		q.Set(key, strconv.Itoa(n))
	case int64:
		q.Set(key, strconv.FormatInt(n, 10))
	case string:
		if s := strings.TrimSpace(n); s != "" {
			q.Set(key, s)
		}
	}
}

func withQuery(path string, q url.Values) string {
	encoded := q.Encode()
	if encoded == "" {
		return path
	}
	return path + "?" + encoded
}

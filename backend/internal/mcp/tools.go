package mcp

import "encoding/json"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type toolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint,omitempty"`
	DestructiveHint bool   `json:"destructiveHint,omitempty"`
	IdempotentHint  bool   `json:"idempotentHint,omitempty"`
	OpenWorldHint   bool   `json:"openWorldHint,omitempty"`
}

type toolDef struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type toolResult struct {
	Content           []contentItem `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError,omitempty"`
}

type resourceDef struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type promptArg struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type promptDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Arguments   []promptArg `json:"arguments,omitempty"`
}

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

func propEnum(typ, desc string, values ...string) map[string]any {
	return map[string]any{"type": typ, "description": desc, "enum": values}
}

func propIntArray(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "integer"},
	}
}

func propStrArray(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "string"},
	}
}

func allTools() []toolDef {
	ro := &toolAnnotations{ReadOnlyHint: true}
	idemp := &toolAnnotations{IdempotentHint: true}
	destruct := &toolAnnotations{DestructiveHint: true}

	return []toolDef{
		// Auth (3)
		{
			Name:        "auth_status",
			Description: "查询当前 MCP 会话或请求头中的 Agent 登录状态与权限（can_download、can_upload）",
			InputSchema: objSchema(map[string]any{}),
			Annotations: ro,
		},
		{
			Name:        "auth_login",
			Description: "使用个人中心「Agent 与 MCP 接入」生成的临时密钥（nh_up_...）登录并绑定当前 MCP 会话",
			InputSchema: objSchema(map[string]any{
				"agent_key": prop("string", "在个人中心生成的 nh_up_... 临时密钥"),
			}, "agent_key"),
			Annotations: idemp,
		},
		{
			Name:        "auth_logout",
			Description: "清除当前 MCP 会话中已绑定的登录密钥状态",
			InputSchema: objSchema(map[string]any{}),
			Annotations: idemp,
		},
		// Search & Browse (8)
		{
			Name:        "list_majors",
			Description: "列出平台所有学院与专业目录（含公共基础 GENERAL），支持按学院或关键词过滤",
			InputSchema: objSchema(map[string]any{
				"college": prop("string", "按学院名称精确或包含过滤（可选）"),
				"q":       prop("string", "按专业名、学院名或专业代码关键词过滤（可选）"),
			}),
			Annotations: ro,
		},
		{
			Name:        "list_courses",
			Description: "按专业、年级或关键词查询课程列表（传入 major_id 时优先返回该专业的覆盖年级）",
			InputSchema: objSchema(map[string]any{
				"major_id":       prop("integer", "专业 ID（可选）"),
				"grade":          prop("integer", "年级 0=通用, 1=大一..4=大四（可选）"),
				"q":              prop("string", "课程名称关键词（可选）"),
				"scope":          propEnum("string", "传 all 时忽略专业过滤返回全校课程（可选）", "all"),
				"only_materials": prop("boolean", "仅返回已有资料的课程（可选）"),
			}),
			Annotations: ro,
		},
		{
			Name:        "list_major_collections",
			Description: "查询站点公开的「专业资料」专题合集（如考研 408、竞赛培训等）",
			InputSchema: objSchema(map[string]any{
				"q": prop("string", "按专题名称或简介搜索关键词（可选）"),
			}),
			Annotations: ro,
		},
		{
			Name:        "search_materials",
			Description: "按关键词、分类、学院、专业、课程、专题、年级、标签、学期等条件搜索学习资料",
			InputSchema: objSchema(map[string]any{
				"q":               prop("string", "搜索标题、课程名或简介关键词"),
				"category":        propEnum("string", "资料大类：course（课程资料）或 major（专业资料）", "course", "major"),
				"college":         prop("string", "学院名称"),
				"major_id":        prop("integer", "专业 ID"),
				"course":          prop("string", "课程精确名称"),
				"collection_id":   prop("integer", "专题或合集 ID"),
				"grade":           prop("integer", "年级：0=通用, 1..4=大一..大四"),
				"tag":             prop("string", "标签名称"),
				"semester":        prop("string", "学期"),
				"featured":        prop("boolean", "仅看精选资料"),
				"featured_author": prop("boolean", "仅看精选作者发布的资料"),
				"outdated":        propEnum("string", "过时筛选：only/exclude/all", "only", "exclude", "all"),
				"sort":            propEnum("string", "排序方式：latest（最新）、hot（下载最多）、likes（点赞最多）", "latest", "hot", "likes"),
				"page":            prop("integer", "页码，从 1 开始，默认 1"),
				"page_size":       prop("integer", "每页条数，1~50，默认 20"),
			}),
			Annotations: ro,
		},
		{
			Name:        "get_material",
			Description: "获取指定资料的完整详情（含简介、所属课程/专题、文件格式大小、统计与合集信息）",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "资料 ID"),
			}, "material_id"),
			Annotations: ro,
		},
		{
			Name:        "get_material_comments",
			Description: "获取指定资料下的公开评论列表与热门回复预览",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "资料 ID"),
				"sort":        propEnum("string", "排序方式：hot（默认）或 latest", "hot", "latest"),
				"page":        prop("integer", "页码，默认 1"),
				"page_size":   prop("integer", "每页条数，1~50，默认 20"),
			}, "material_id"),
			Annotations: ro,
		},
		{
			Name:        "get_collection",
			Description: "获取指定公开专题或用户合集的详情及其包含的资料列表",
			InputSchema: objSchema(map[string]any{
				"collection_id": prop("integer", "合集或专题 ID"),
			}, "collection_id"),
			Annotations: ro,
		},
		{
			Name:        "search_dynamics",
			Description: "搜索校园动态与学习交流帖",
			InputSchema: objSchema(map[string]any{
				"q":         prop("string", "关键词"),
				"major_id":  prop("integer", "专业 ID"),
				"course":    prop("string", "关联课程名称"),
				"tag":       prop("string", "标签"),
				"sort":      propEnum("string", "排序：latest（最新）或 hot（热门）", "latest", "hot"),
				"page":      prop("integer", "页码，默认 1"),
				"page_size": prop("integer", "每页条数，1~50，默认 20"),
			}),
			Annotations: ro,
		},
		// Download & Preview (2)
		{
			Name:        "download_material",
			Description: "获取指定资料的限时预签名下载链接（需已登录 Agent 密钥，包含 download_url、file_name 与过期时间）",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "资料 ID"),
			}, "material_id"),
			Annotations: ro,
		},
		{
			Name:        "preview_material",
			Description: "获取支持在线预览格式（PDF/图片/MD/TXT/Office）的限时预签名预览链接",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "资料 ID"),
			}, "material_id"),
			Annotations: ro,
		},
		// Upload & Manage (8)
		{
			Name:        "get_upload_limits",
			Description: "获取当前站点允许的单文件最大字节数（max_file_size_bytes）及格式/标签限制（需已认证且未禁言密钥）",
			InputSchema: objSchema(map[string]any{}),
			Annotations: ro,
		},
		{
			Name:        "create_major_collection",
			Description: "创建新的公开「专业资料」专题合集；若已存在同名专题则直接返回已有项",
			InputSchema: objSchema(map[string]any{
				"title":       prop("string", "专业专题名称，2~80 字符"),
				"description": prop("string", "专题简介，不超过 500 字符（可选）"),
			}, "title"),
			Annotations: idemp,
		},
		{
			Name:        "list_my_collections",
			Description: "列出自己的个人合集，含 parent_id 和资料 ID。可按上级筛选",
			InputSchema: objSchema(map[string]any{
				"parent_id": prop("integer", "省略列出所有，0 列出顶层，其他编号列出指定合集的直接子合集"),
			}),
			Annotations: ro,
		},
		{
			Name:        "create_personal_collection",
			Description: "创建个人合集，可同时加入自己上传的资料；不同于创建公开专业专题",
			InputSchema: objSchema(map[string]any{
				"title":        prop("string", "合集名称"),
				"description":  prop("string", "合集简介（可选）"),
				"material_ids": propIntArray("待加入的自有资料 ID 列表（可选）"),
				"parent_id":    prop("integer", "上级个人合集 ID（可选）；省略或 0 为顶层"),
			}, "title"),
		},
		{
			Name:        "add_personal_collection_items",
			Description: "批量加入自己上传的资料到指定个人合集，已有的关联不会重复加入",
			InputSchema: objSchema(map[string]any{
				"collection_id": prop("integer", "个人合集 ID"),
				"material_ids":  propIntArray("待加入的自有资料 ID 列表"),
			}, "collection_id", "material_ids"),
			Annotations: idemp,
		},
		{
			Name:        "move_personal_collection",
			Description: "移动自己的个人合集及其下级合集，不修改材料 ID 或公开范围",
			InputSchema: objSchema(map[string]any{
				"collection_id": prop("integer", "待移动的个人合集 ID"),
				"parent_id":     prop("integer", "目标上级个人合集 ID，0 为顶层"),
			}, "collection_id", "parent_id"),
			Annotations: idemp,
		},
		{
			Name:        "delete_empty_personal_collection",
			Description: "只删除自己的空个人合集，有任何资料关联或子合集时拒绝，不级联",
			InputSchema: objSchema(map[string]any{
				"collection_id": prop("integer", "自己的空个人合集 ID"),
			}, "collection_id"),
			Annotations: &toolAnnotations{DestructiveHint: true, IdempotentHint: true},
		},
		{
			Name:        "check_duplicate_material",
			Description: "根据文件 SHA-256 十六进制摘要查重，避免重复上传已有资料",
			InputSchema: objSchema(map[string]any{
				"file_hash": prop("string", "64 位小写十六进制 SHA-256 摘要"),
				"major_id":  prop("integer", "优先比对的专业 ID（可选，专业资料可省略）"),
			}, "file_hash"),
			Annotations: ro,
		},
		{
			Name:        "presign_upload",
			Description: "申请上传预签名 URL 并创建待确认资料记录；返回 material_id、upload_url 和 upload_headers",
			InputSchema: objSchema(map[string]any{
				"category":               propEnum("string", "资料分类：course（课程资料，默认）或 major（专业资料）", "course", "major"),
				"major_id":               prop("integer", "所属专业 ID（category=course 时必填）"),
				"course_id":              prop("integer", "匹配到的课程 ID（可选）"),
				"course_name":            prop("string", "课程名称（category=course 时必填）"),
				"grade":                  prop("integer", "年级 0=通用, 1..4=大一..大四（category=course 时必填）"),
				"share_scope":            propEnum("string", "课程共享范围：major / shared / all（可选）", "major", "shared", "all"),
				"shared_major_ids":       propIntArray("共享专业 ID 列表（share_scope=shared 时可选）"),
				"title":                  prop("string", "资料标题（可选，默认取文件名去扩展名）"),
				"description":            prop("string", "资料简介（可选）"),
				"file_name":              prop("string", "文件名（含合法扩展名，如 notes.pdf）"),
				"file_size":              prop("integer", "脱敏后文件精确字节数"),
				"content_type":           prop("string", "MIME 类型，如 application/pdf"),
				"file_hash":              prop("string", "64 位小写十六进制 SHA-256（推荐提供）"),
				"semester":               prop("string", "学期，如 2025-2026-1（可选）"),
				"tags":                   propStrArray("标签数组，最多 5 个，单个不超过 16 字符且不含英文逗号"),
				"collection_id":          prop("integer", "category=major 时为必填的公开专业专题 ID；category=course 时为可选个人合集 ID"),
				"personal_collection_id": prop("integer", "category=major 时可选加入的个人合集 ID"),
			}, "file_name", "file_size"),
		},
		{
			Name:        "confirm_upload",
			Description: "在完成 upload_url PUT 上传后调用，校验对象存在与字节大小并正式发布资料",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "presign_upload 返回的 material_id"),
			}, "material_id"),
			Annotations: idemp,
		},
		{
			Name:        "list_my_materials",
			Description: "列出当前登录账号上传的非删除状态资料（含 pending、active、hidden），用于核对与管理",
			InputSchema: objSchema(map[string]any{}),
			Annotations: ro,
		},
		{
			Name:        "update_my_material",
			Description: "就地局部修改自己已发布（active）资料的元数据或分类/课程/专题，无需重传文件",
			InputSchema: objSchema(map[string]any{
				"material_id":            prop("integer", "要修改的资料 ID"),
				"category":               propEnum("string", "资料分类：course 或 major（支持互转）", "course", "major"),
				"title":                  prop("string", "新标题（1~200 字符）"),
				"description":            prop("string", "新简介"),
				"semester":               prop("string", "新学期（不超过 32 字符）"),
				"tags":                   propStrArray("新标签数组（最多 5 个）"),
				"major_id":               prop("integer", "所属专业 ID（课程资料）"),
				"course_id":              prop("integer", "课程 ID（传 0 可解除绑定）"),
				"course_name":            prop("string", "课程名称"),
				"grade":                  prop("integer", "年级 0~4"),
				"share_scope":            propEnum("string", "课程共享范围：major / shared / all", "major", "shared", "all"),
				"shared_major_ids":       propIntArray("共享专业 ID 列表"),
				"collection_id":          prop("integer", "课程资料时为个人合集 ID（0 移出）；专业资料时为公开专业专题 ID"),
				"personal_collection_id": prop("integer", "专业资料时的个人合集 ID（0 移出）"),
			}, "material_id"),
			Annotations: idemp,
		},
		{
			Name:        "delete_my_material",
			Description: "撤回并删除自己上传的资料，同步清理对象存储文件并释放存储桶配额",
			InputSchema: objSchema(map[string]any{
				"material_id": prop("integer", "要删除的资料 ID"),
			}, "material_id"),
			Annotations: destruct,
		},
	}
}

func allResources() []resourceDef {
	return []resourceDef{
		{
			URI:         "nekohub://guides/agent",
			Name:        "理工猫咖 Agent 接入与降级指南",
			Description: "涵盖 MCP 工具说明与不可用时的普通网页 REST 接口降级指南",
			MimeType:    "text/markdown",
		},
		{
			URI:         "nekohub://guides/upload",
			Name:        "理工猫咖 学习资料脱敏与上传规范",
			Description: "本地隐私脱敏、课程/专业分类规则、预签名直传闭环与重试规范",
			MimeType:    "text/markdown",
		},
		{
			URI:         "nekohub://catalog/majors",
			Name:        "学院与专业目录",
			Description: "实时返回站点全部学院与专业 JSON 列表",
			MimeType:    "application/json",
		},
		{
			URI:         "nekohub://catalog/major-collections",
			Name:        "公开专业专题目录",
			Description: "实时返回站点全部公开「专业资料」专题 JSON 列表",
			MimeType:    "application/json",
		},
	}
}

func allPrompts() []promptDef {
	return []promptDef{
		{
			Name:        "nekohub-upload-materials",
			Description: "扫描本地学习资料、执行隐私脱敏并按课程/专业分类上传到理工猫咖（HRBUSTNekoHub）",
			Arguments: []promptArg{
				{Name: "target_path", Description: "待整理的本地目录或文件路径（可选）"},
				{Name: "category", Description: "偏好资料分类：course 或 major（可选）"},
			},
		},
		{
			Name:        "nekohub-search-and-download",
			Description: "在理工猫咖（HRBUSTNekoHub）检索课程/专业学习资料并下载指定文件",
			Arguments: []promptArg{
				{Name: "query", Description: "课程名、专业名或资料关键词", Required: true},
				{Name: "download_dir", Description: "本地保存目录（可选）"},
			},
		},
	}
}

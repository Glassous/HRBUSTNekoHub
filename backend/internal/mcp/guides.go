package mcp

import "fmt"

// AgentGuideMarkdown returns the unified MCP + REST fallback guide for Agents.
func AgentGuideMarkdown() string {
	return `# 理工猫咖（HRBUSTNekoHub）Agent 接入与降级指南

## 1. 优先通过 MCP 接入
- 端点：/api/mcp（Streamable HTTP，JSON-RPC 2.0）
- 认证方式：
  - 请求头传入 Authorization: Bearer nh_up_...（推荐，可在个人中心「Agent 与 MCP 接入」生成，有效期 30 分钟）；或
  - 在已建立会话中调用 auth_login 工具传入 agent_key。
- 常用工具：
  - 登录与状态：auth_status、auth_login、auth_logout
  - 搜索与浏览：list_majors、list_courses、list_major_collections、search_materials、get_material、get_material_comments、get_collection、search_dynamics
  - 下载与预览（需登录密钥）：download_material、preview_material
  - 上传与管理（需已认证且未禁言账号的密钥）：get_upload_limits、create_major_collection、list_my_collections、create_personal_collection、add_personal_collection_items、move_personal_collection、delete_empty_personal_collection、check_duplicate_material、presign_upload、confirm_upload、list_my_materials、update_my_material、delete_my_material

## 2. 无法使用 MCP 时的普通网页 REST 接口降级
- 公开检索（无需认证）：
  - GET /api/majors
  - GET /api/courses?major_id=<ID>&grade=<0..4>&q=<关键词>
  - GET /api/major-collections?q=<关键词>
  - GET /api/materials?q=<关键词>&category=course|major&major_id=<ID>&course=<课程名>&collection_id=<ID>&grade=<0..4>&tag=<标签>&sort=latest|hot|likes&page=1&page_size=20
  - GET /api/materials/<id>
  - GET /api/materials/<id>/comments?sort=hot|latest&page=1&page_size=20
  - GET /api/collections/<id>
  - GET /api/dynamics?q=<关键词>&major_id=<ID>&course=<课程名>&tag=<标签>&sort=latest|hot
- 登录态与下载（需 Header: Authorization: Bearer <nh_up_...>）：
  - GET /api/agent/me
  - POST /api/agent/materials/<id>/download
  - POST /api/agent/materials/<id>/preview
- 上传与管理闭环（需已认证且未禁言账号的密钥）：
  - GET /api/agent/uploads/limits
  - GET /api/agent/uploads/collections?q=<关键词>
  - POST /api/agent/uploads/collections
  - GET/POST /api/agent/uploads/personal-collections
  - POST /api/agent/uploads/personal-collections/<id>/items
  - PATCH /api/agent/uploads/personal-collections/<id>/parent (parent_id=0 为顶层，最多 8 层)
  - DELETE /api/agent/uploads/personal-collections/<id> (仅自己的空合集，不级联)
  - POST /api/agent/uploads/check-duplicate
  - POST /api/agent/uploads/presign
  - PUT <upload_url>（仅发送 upload_headers，禁止附带站点密钥或 Cookie，禁止重定向）
  - POST /api/agent/uploads/<material_id>/confirm
  - GET /api/agent/uploads/mine
  - PATCH /api/agent/uploads/<material_id>
  - DELETE /api/agent/uploads/<material_id>
- 网页访问链接：/#/?material=<id>、/#/dynamics/<id>、/#/profile/overview
`
}

// UploadGuideMarkdown returns the local redaction, classification, and upload workflow guide.
func UploadGuideMarkdown() string {
	return `# 理工猫咖（HRBUSTNekoHub）学习资料脱敏与上传指南

## 1. 隐私与安全红线
1. 仅处理用户明确授权分享的学习资料；跳过系统目录、隐藏目录、账号配置、密钥、成绩单与个人证件。
2. 在私有临时目录中制作副本，全面检查并脱敏姓名、学号、邮箱、电话、内部链接、密码、令牌与文档属性/批注/修订记录/隐藏文字层/EXIF。
3. 每份资料保留一个独立脱敏文件，优先使用 PDF、PNG、JPG/JPEG、Markdown、TXT；Office 文件可独立上传下载。不合并压缩包。计算实际字节数和 SHA-256 十六进制摘要。

## 2. 分类规则
- 课程资料（category: "course"）：绑定校内具体课程，需提供 major_id、course_name（尽量匹配 course_id）和 grade（1~4 或通用 0）。公共基础课可匹配 code=GENERAL。
- 专业资料（category: "major"）：考研/竞赛/考证/跨课程专题等，必须关联公开专业专题 collection_id（先用 list_major_collections 查询，缺失时用 create_major_collection 创建），请勿传 major_id/course_id/course_name/grade。
- 标签最多 5 个，单个不超过 16 字符且不含英文逗号。

## 3. MCP 上传闭环（无法使用 MCP 时降级调用 /api/agent/uploads/*）
1. get_upload_limits 检查 max_file_size_bytes。
2. check_duplicate_material 按 SHA-256 查重。
3. list_majors / list_courses 或 list_major_collections / create_major_collection 匹配归属。
4. presign_upload 获取 material_id、upload_url 与 upload_headers。
5. 直接向 upload_url 发起 HTTPS PUT，请求体为脱敏后文件原始字节，只附带 upload_headers（如 Content-Length、If-None-Match、Content-Type），禁止附带站点密钥、禁止重定向。
6. confirm_upload 确认发布，返回 /#/?material=<id> 链接。
7. list_my_materials / update_my_material / delete_my_material 用于核查、就地修改元数据或撤回删除。
`
}

func buildUploadMaterialsPrompt(targetPath, category string) string {
	scopeHint := "未指定目录时，请在用户明确授权的当前项目或学习资料目录中定位候选文件。"
	if targetPath != "" {
		scopeHint = fmt.Sprintf("目标本地路径/目录：%s。", targetPath)
	}
	catHint := "请根据文件内容自动判断归属课程资料（course）还是专业资料（major）。"
	if category == "course" || category == "major" {
		catHint = fmt.Sprintf("用户偏好分类：%s。", category)
	}
	return fmt.Sprintf(`请按理工猫咖（HRBUSTNekoHub）规范整理并上传学习资料：
1. %s %s
2. 先检查 auth_status 确认已登录且 can_upload=true；若未登录请提示用户在个人中心「Agent 与 MCP 接入」生成 nh_up_... 临时密钥并调用 auth_login。
3. 对每份资料制作脱敏副本（去除姓名、学号、邮箱、批注、隐藏层、EXIF 等敏感信息），计算字节大小与 SHA-256。
4. 调用 get_upload_limits、check_duplicate_material、list_majors/list_courses（或 list_major_collections/create_major_collection）完成匹配与查重。
5. 调用 presign_upload 获取预签名 PUT URL，使用 HTTP PUT 上传原始字节（仅附带 upload_headers，不附带站点密钥），再调用 confirm_upload 发布。
6. 若 MCP 不可用，降级遵循 /upload.txt 或 /agent.txt 中的 /api/agent/uploads/* 接口完成同样流程。`, scopeHint, catHint)
}

func buildSearchAndDownloadPrompt(query, downloadDir string) string {
	dirHint := "下载后保存到用户指定目录或当前工作目录的安全位置。"
	if downloadDir != "" {
		dirHint = fmt.Sprintf("下载保存目标目录：%s。", downloadDir)
	}
	return fmt.Sprintf(`请在理工猫咖（HRBUSTNekoHub）检索并下载资料：
1. 检索关键词/需求：%s。
2. 调用 list_majors、list_courses、list_major_collections 与 search_materials（必要时查看 get_material、get_material_comments 或 search_dynamics）定位最匹配的资料。
3. 向用户展示候选资料的标题、课程/专题、文件格式大小、点赞/下载/过时状态及网页链接 /#/?material=<id>。
4. 需要下载时先确认 auth_status 已登录，调用 download_material 获取限时预签名 download_url，再用纯 HTTP GET 下载（禁止携带站点密钥或 Cookie）。%s
5. 若 MCP 不可用，降级调用 GET /api/materials 与 POST /api/agent/materials/<id>/download。`, query, dirHint)
}

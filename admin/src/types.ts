export type BadgeKind =
  | 'verified'
  | 'featured_author'
  | 'contributor'
  | 'verified_banned'
  | 'banned'
  | 'none'
export type VerificationMethod = 'edu_email' | 'sso' | 'manual' | ''

export interface User {
  id: number
  email: string
  nickname: string
  major_id?: number | null
  college?: string
  major_name?: string
  custom_college?: string
  custom_major?: string
  grade?: number
  avatar_url?: string
  role: 'user' | 'admin'
  is_verified: boolean
  is_featured_author?: boolean
  is_contributor?: boolean
  verification_method?: VerificationMethod
  verified_at?: string | null
  student_id_bound?: boolean
  is_banned: boolean
  /** 后端新增的徽章枚举；缺失时前端按 badge_label 兜底 */
  badge?: BadgeKind
  badge_label: string
  created_at: string
}

export interface Major {
  id: number
  college: string
  code: string
  name: string
  is_custom: boolean
  sort_order: number
}

export interface Material {
  id: number
  category?: 'course' | 'major'
  title: string
  description: string
  major_id: number
  college: string
  major_name: string
  course_name: string
  grade: number
  file_name: string
  file_size: number
  file_ext: string
  bucket_id?: string
  status?: string
  uploader_id: number
  uploader_nickname: string
  uploader_badge: string
  uploader_badge_kind?: BadgeKind
  uploader_role?: 'user' | 'admin'
  download_count: number
  like_count?: number
  favorite_count?: number
  comment_count?: number
  share_count?: number
  is_featured?: boolean
  featured_at?: string | null
  is_outdated?: boolean
  outdated_reason?: string
  outdated_at?: string | null
  outdated_feedback_count?: number
  hidden_reason?: string
  hidden_at?: string | null
  created_at: string
}

export interface ReportItem {
  id: number
  target_type?: 'material' | 'comment' | 'dynamic'
  material_id: number
  material_title: string
  material_status: string
  material_course: string
  material_major: string
  comment_id?: number | null
  comment_content?: string
  comment_status?: string
  comment_auto_hide_immune?: boolean
  comment_moderation_source?: string
  comment_moderation_reason?: string
  comment_author_name?: string
  comment_author_badge?: string
  comment_author_badge_kind?: BadgeKind
  comment_author_role?: 'user' | 'admin'
  dynamic_id?: number | null
  dynamic_content?: string
  dynamic_status?: string
  dynamic_author_name?: string
  dynamic_author_badge?: string
  dynamic_author_badge_kind?: BadgeKind
  dynamic_author_role?: 'user' | 'admin'
  uploader_name: string
  uploader_badge: string
  uploader_badge_kind?: BadgeKind
  uploader_role?: 'user' | 'admin'
  reporter_name: string
  reporter_email: string
  reason_type: string
  detail: string
  status: 'pending' | 'resolved_deleted' | 'resolved_hidden' | 'dismissed'
  admin_note: string
  handled_at?: string
  appeal_status?: '' | 'pending' | 'approved' | 'rejected'
  appeal_tag?: string
  appeal_detail?: string
  appealed_at?: string | null
  appeal_note?: string
  ai_review_status?: '' | 'violation' | 'safe' | 'uncertain'
  ai_review_reason?: string
  ai_reviewed_at?: string | null
  created_at: string
}

export interface AIUsageSceneStats {
  call_count: number
  failed_count: number
  prompt_tokens: number
  cached_tokens: number
  uncached_input_tokens: number
  completion_tokens: number
  total_tokens: number
}

export interface AIUsageData {
  summary: AIUsageSceneStats
  by_scene: Record<string, AIUsageSceneStats>
  pricing: {
    input_price_per_million: number
    cached_input_price_per_million: number
    output_price_per_million: number
    updated_at?: string
  }
  cost_rmb: {
    input: number
    cached_input: number
    output: number
    total: number
  }
}

export interface HiddenCommentItem {
  id: number
  material_id: number
  material_title: string
  user_id: number
  user_nickname: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_role?: 'user' | 'admin'
  content: string
  moderation_source: string
  moderation_reason: string
  auto_hidden_at?: string | null
  auto_hide_immune: boolean
  created_at: string
}

export interface StorageBucket {
  id: string
  name: string
  endpoint: string
  region: string
  bucket: string
  access_key_id: string
  force_path_style: boolean
  quota_bytes: number
  used_bytes: number
  enabled: boolean
  last_check_at?: string | null
  last_check_ok?: boolean | null
  last_check_latency_ms?: number | null
  last_check_error?: string
  created_at: string
}

export interface BucketCheckResult {
  bucket_id: string
  name: string
  available: boolean
  latency_ms: number
  error?: string
  checked_at: string
}

export interface BucketCheckAllResponse {
  items: BucketCheckResult[]
  total: number
  available: number
  unavailable: number
}

export interface Paged<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface BatchResult {
  succeeded: number[]
  failed: { id: number; error: string }[]
  total: number
}

export type CourseShareScope = 'major' | 'shared' | 'all'

export interface CourseMajorBrief {
  id: number
  name: string
  college: string
  grade?: number
}

export interface AdminCourse {
  id: number
  major_id: number | null
  major_name?: string
  college?: string
  grade: number
  name: string
  share_scope: CourseShareScope
  shared_major_ids?: number[]
  shared_majors?: CourseMajorBrief[]
  major_grades?: Record<number, number>
  material_count: number
  is_custom: boolean
  created_at: string
}

export interface CourseImportItem {
  major_code?: string
  grade: number
  name: string
  share_scope?: CourseShareScope
  shared_major_codes?: string[]
  major_grades?: Record<string, number>
}

export interface DashboardBucketStat {
  id: string
  name: string
  enabled: boolean
  used_bytes: number
  quota_bytes: number
  available_bytes: number
  usage_percent: number
  material_count: number
}

export interface DashboardDailyPoint {
  date: string
  label: string
  materials: number
  users: number
  comments: number
}

export interface DashboardFileExtStat {
  file_ext: string
  count: number
  total_bytes: number
}

export interface DashboardTopMajor {
  major_id: number
  major_name: string
  college: string
  material_count: number
  download_count: number
}

export interface DashboardTopMaterial {
  id: number
  title: string
  course_name: string
  major_name: string
  file_ext: string
  file_size: number
  download_count: number
  like_count: number
  favorite_count: number
  comment_count: number
  is_featured: boolean
}

export interface DashboardOps {
  since: string
  uptime_seconds: number
  requests_total: number
  status_2xx: number
  status_3xx: number
  status_4xx: number
  status_5xx: number
  error_rate_percent: number
  latency_p50_ms: number
  latency_p95_ms: number
  latency_p99_ms: number
  rate_limited_total: number
  upload_presign_success: number
  upload_presign_failed: number
  upload_confirm_success: number
  upload_confirm_failed: number
  download_total: number
  preview_total: number
  top_error_routes: { route: string; count: number; server_errors: number }[]
}

export type AuditCategory = 'admin' | 'auth' | 'user' | 'system'

export interface AuditLogItem {
  id: number
  category: string
  action: string
  result: 'success' | 'failure' | 'denied' | string
  actor_id?: number | null
  actor_name: string
  actor_role: string
  target_type: string
  target_id: number
  target_label: string
  reason: string
  detail: string
  ip: string
  ip_location?: string
  user_agent: string
  request_id: string
  created_at: string
}

export interface DashboardAudit {
  today_by_category: { category: string; count: number }[]
  recent: AuditLogItem[]
}

export interface DashboardData {
  generated_at: string
  range_days?: number
  ops?: DashboardOps
  audit?: DashboardAudit
  storage: {
    total_quota_bytes: number
    total_used_bytes: number
    total_available_bytes: number
    usage_percent: number
    bucket_count: number
    enabled_bucket_count: number
    buckets: DashboardBucketStat[]
  }
  summary: {
    active_materials: number
    pending_materials: number
    hidden_materials?: number
    deleted_materials: number
    featured_materials: number
    outdated_materials?: number
    outdated_feedback_materials?: number
    total_downloads: number
    total_likes: number
    total_favorites: number
    total_shares: number
    total_users: number
    verified_users: number
    featured_authors?: number
    banned_users: number
    admin_users: number
    total_comments: number
    hidden_comments?: number
    total_collections: number
    hidden_collections?: number
    total_dynamics?: number
    hidden_dynamics?: number
    hidden_dynamic_comments?: number
    total_hidden_contents?: number
    pending_reports: number
    pending_material_reports: number
    pending_comment_reports: number
    pending_dynamic_reports?: number
    resolved_reports: number
    pending_appeals?: number
    new_materials_7d: number
    new_users_7d: number
    new_comments_7d: number
    new_reports_7d: number
    new_dynamics_7d?: number
    uploads_24h?: number
    active_uploaders_7d?: number
    stale_pending_materials?: number
    auth_failures_24h?: number
    rate_limited_total?: number
  }
  daily_trend: DashboardDailyPoint[]
  file_ext_breakdown: DashboardFileExtStat[]
  top_majors: DashboardTopMajor[]
  top_materials: DashboardTopMaterial[]
}

export type ModerationTargetType =
  | 'material'
  | 'comment'
  | 'dynamic'
  | 'dynamic_comment'
  | 'collection'

export interface HiddenContentItem {
  target_type: ModerationTargetType
  target_id: number
  title: string
  snippet: string
  parent_title?: string
  author_id: number
  author_nickname: string
  author_badge: string
  author_badge_kind?: BadgeKind
  author_role?: 'user' | 'admin'
  source: string
  reason: string
  hidden_at?: string | null
  created_at: string
}

export interface HiddenContentListResponse {
  items: HiddenContentItem[]
  total: number
  page: number
  page_size: number
  counts: Record<ModerationTargetType, number>
}

export interface ModerationLogItem {
  id: number
  target_type: ModerationTargetType
  target_id: number
  target_snapshot: string
  action: string
  operator_id?: number | null
  operator_name: string
  source: string
  reason: string
  created_at: string
}

export type AnnouncementLevel = 'info' | 'important' | 'feature'

export interface AnnouncementItem {
  id: number
  title: string
  content: string
  level: AnnouncementLevel
  is_pinned: boolean
  is_published: boolean
  published_at?: string | null
  created_by: number
  created_at: string
  updated_at: string
}

export interface AdminSentNotificationItem {
  id: number
  recipient_id: number
  recipient_nickname: string
  recipient_email: string
  title: string
  content: string
  is_read: boolean
  created_by_admin_id?: number | null
  created_at: string
}

export type BadgeKind =
  | 'verified'
  | 'featured_author'
  | 'contributor'
  | 'verified_banned'
  | 'banned'
  | 'none'
export type VerificationMethod = 'edu_email' | 'sso' | 'manual' | ''

export interface VerificationMethodInfo {
  method: VerificationMethod
  name: string
  description: string
  available: boolean
  status_hint?: string
}

export interface User {
  id: number
  email: string
  nickname: string
  major_id?: number | null
  college?: string
  major_name?: string
  grade?: number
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
  avatar_url?: string
  privacy_policy_version?: string
  privacy_agreed_at?: string | null
  privacy_policy_required_version?: string
  needs_privacy_consent?: boolean
  allow_space_view?: boolean
  show_uploads?: boolean
  show_collections?: boolean
  show_likes?: boolean
  show_favorites?: boolean
  show_dynamics?: boolean
  show_following?: boolean
  show_followers?: boolean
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

export type CourseShareScope = 'major' | 'shared' | 'all'

export interface CourseMajorBrief {
  id: number
  name: string
  college: string
  grade?: number
}

export interface Course {
  id: number
  major_id: number | null
  major_name?: string
  college?: string
  grade: number
  name: string
  share_scope?: CourseShareScope
  shared_major_ids?: number[]
  shared_majors?: CourseMajorBrief[]
  major_grades?: Record<number, number>
  material_count?: number
  is_custom: boolean
}

export type MaterialCategory = 'course' | 'major'

export interface CollectionRef {
  id: number
  title: string
  scope?: 'personal' | 'public'
}

export interface CollectionSummary {
  id: number
  parent_id?: number | null
  user_id: number
  scope?: 'personal' | 'public'
  title: string
  description: string
  status?: 'active' | 'hidden'
  hidden_reason?: string
  hidden_at?: string | null
  item_count: number
  total_item_count: number
  total_downloads: number
  material_ids: number[]
  created_at: string
  updated_at: string
}

export interface CollectionPublic {
  id: number
  user_id: number
  scope?: 'personal' | 'public'
  title: string
  description: string
  creator_nickname: string
  creator_avatar_url?: string
  creator_badge: string
  creator_badge_kind?: BadgeKind
  creator_major_name?: string
  item_count: number
  created_at: string
  updated_at: string
}

export interface Material {
  id: number
  category?: MaterialCategory
  title: string
  description: string
  major_id: number | null
  college: string
  major_name: string
  course_id?: number
  course_name: string
  grade: number
  file_name: string
  file_size: number
  file_ext: string
  semester?: string
  tags?: string[]
  uploader_id: number
  uploader_nickname: string
  uploader_avatar_url?: string
  uploader_major_id?: number | null
  uploader_major_name?: string
  uploader_college?: string
  uploader_verified: boolean
  uploader_banned: boolean
  uploader_badge: string
  uploader_badge_kind?: BadgeKind
  uploader_role?: 'user' | 'admin'
  uploader_is_featured_author?: boolean
  uploader_is_contributor?: boolean
  collections?: CollectionRef[]
  download_count: number
  like_count: number
  favorite_count: number
  comment_count: number
  share_count: number
  is_featured?: boolean
  featured_at?: string
  is_outdated?: boolean
  outdated_reason?: string
  outdated_at?: string | null
  outdated_by?: number | null
  outdated_feedback_count?: number
  outdated_feedback_by_me?: boolean
  hidden_reason?: string
  hidden_at?: string | null
  liked_by_me?: boolean
  favorited_by_me?: boolean
  created_at: string
  status?: string
  bucket_id?: string
}

export interface OutdatedFeedbackItem {
  id: number
  material_id: number
  user_id: number
  user_nickname: string
  user_avatar_url?: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_is_contributor?: boolean
  user_role?: 'user' | 'admin'
  reason: string
  status: 'pending' | 'accepted' | 'dismissed'
  created_at: string
  updated_at: string
}

export interface MaterialPage {
  items: Material[]
  total: number
  page: number
  page_size: number
}

export interface CommentItem {
  id: number
  material_id: number
  user_id: number
  user_nickname: string
  user_avatar_url?: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_is_contributor?: boolean
  user_role?: 'user' | 'admin'
  is_uploader: boolean
  root_id?: number
  parent_id?: number
  reply_to_user_id?: number
  reply_to_nickname?: string
  content: string
  status?: 'active' | 'hidden' | 'deleted'
  moderation_source?: string
  moderation_reason?: string
  hidden_by?: number | null
  like_count: number
  reply_count: number
  favorite_count: number
  share_count: number
  liked_by_me: boolean
  favorited_by_me: boolean
  created_at: string
  preview_replies?: CommentItem[]
}

export interface FavoriteCommentItem {
  id: number
  material_id: number
  material_title: string
  user_id?: number
  user_nickname: string
  user_avatar_url?: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_is_contributor?: boolean
  user_role?: 'user' | 'admin'
  content: string
  status?: 'active' | 'hidden' | 'deleted'
  moderation_source?: string
  moderation_reason?: string
  hidden_by?: number | null
  like_count: number
  favorite_count: number
  created_at: string
}

export type AppealStatus = '' | 'pending' | 'approved' | 'rejected'

export interface MyReportItem {
  id: number
  target_type: 'material' | 'comment' | 'dynamic'
  material_id: number
  material_title: string
  material_course: string
  material_major: string
  material_status: string
  comment_id?: number | null
  comment_content?: string
  comment_status?: string
  dynamic_id?: number | null
  dynamic_content?: string
  dynamic_status?: string
  reason_type: string
  detail: string
  status: 'pending' | 'resolved_deleted' | 'resolved_hidden' | 'dismissed'
  admin_note: string
  handled_at?: string
  created_at: string
  appeal_status: AppealStatus
  appeal_tag: string
  appeal_detail: string
  appealed_at?: string
  appeal_note: string
  can_appeal: boolean
}

export interface UserStats {
  upload_count: number
  total_downloads: number
  total_likes: number
  total_favorites: number
  comment_count: number
  badge: {
    level: string
    label: string
    hint: string
  }
}

export interface PublicUserProfile {
  id: number
  nickname: string
  major_id?: number | null
  college?: string
  major_name?: string
  grade?: number
  role: 'user' | 'admin'
  is_verified: boolean
  is_featured_author?: boolean
  is_contributor?: boolean
  is_banned: boolean
  badge?: BadgeKind
  badge_label: string
  avatar_url?: string
  created_at: string
}

export interface SpacePrivacySettings {
  allow_space_view: boolean
  show_uploads: boolean
  show_collections: boolean
  show_likes: boolean
  show_favorites: boolean
  show_dynamics: boolean
  show_following: boolean
  show_followers: boolean
}

export interface PublicUserSpaceData {
  user: PublicUserProfile
  stats: {
    upload_count: number
    collection_count: number
    dynamic_count?: number
    follower_count: number
    following_count: number
    total_downloads: number
    total_likes: number
    badge: {
      level: string
      label: string
      hint: string
    }
  }
  privacy: SpacePrivacySettings
  is_self: boolean
  is_following: boolean
}

export interface UserFollowItem extends PublicUserProfile {
  followed_at: string
  is_following: boolean
  is_self?: boolean
}

export interface DynamicMaterialRef {
  id: number
  title: string
  course_name: string
  major_name: string
  file_ext: string
  file_size: number
  is_outdated?: boolean
  available: boolean
}

export interface DynamicPostItem {
  id: number
  user_id: number
  user_nickname: string
  user_avatar_url?: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_is_contributor?: boolean
  user_role?: 'user' | 'admin'
  major_id?: number | null
  major_name?: string
  college?: string
  course_name?: string
  material_id?: number | null
  material?: DynamicMaterialRef | null
  material_unavailable?: boolean
  content: string
  tags?: string[]
  like_count: number
  comment_count: number
  share_count: number
  liked_by_me?: boolean
  status: 'active' | 'hidden' | 'deleted'
  moderation_source?: string
  hidden_reason?: string
  hidden_at?: string | null
  created_at: string
  updated_at: string
}

export interface DynamicCommentItem {
  id: number
  dynamic_id: number
  user_id: number
  user_nickname: string
  user_avatar_url?: string
  user_badge: string
  user_badge_kind?: BadgeKind
  user_is_contributor?: boolean
  user_role?: 'user' | 'admin'
  is_author: boolean
  is_uploader?: boolean
  root_id?: number | null
  parent_id?: number | null
  reply_to_user_id?: number | null
  reply_to_nickname?: string
  content: string
  status: 'active' | 'hidden' | 'deleted'
  moderation_source?: string
  moderation_reason?: string
  hidden_by?: number | null
  like_count: number
  reply_count: number
  share_count: number
  liked_by_me?: boolean
  created_at: string
  preview_replies?: DynamicCommentItem[]
}

export interface DynamicPage {
  items: DynamicPostItem[]
  total: number
  page: number
  page_size: number
}

export type AnnouncementLevel = 'info' | 'important' | 'feature'

export interface Announcement {
  id: number
  title: string
  content: string
  level: AnnouncementLevel
  is_pinned: boolean
  is_published: boolean
  published_at?: string | null
  is_read: boolean
  created_by: number
  created_at: string
  updated_at: string
}

export type NotificationCategory = 'interaction' | 'featured' | 'moderation' | 'system'

export interface NotificationItem {
  id: number
  actor_id?: number | null
  actor_name: string
  type: string
  category: NotificationCategory
  title: string
  content: string
  target_type: string
  target_id: number
  extra?: Record<string, any>
  is_read: boolean
  read_at?: string | null
  created_at: string
}

export interface NotificationSummary {
  unread_notifications: number
  unread_announcements: number
  total_unread: number
}

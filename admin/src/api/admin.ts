/**
 * 管理端 API 封装：把散落在视图里的接口路径集中到一处。
 * 列表接口统一支持 page / page_size / sort / order / q / status（后端已支持）。
 */
import { apiRequest } from './client'
import type {
  AdminCourse,
  AdminSentNotificationItem,
  AIUsageData,
  AnnouncementItem,
  AnnouncementLevel,
  AuditLogItem,
  BatchResult,
  BucketCheckAllResponse,
  BucketCheckResult,
  CourseImportItem,
  CourseShareScope,
  DashboardData,
  HiddenCommentItem,
  HiddenContentListResponse,
  Major,
  Material,
  ModerationLogItem,
  ModerationTargetType,
  Paged,
  ReportItem,
  StorageBucket,
  User,
} from '../types'

export interface ListParams {
  page?: number
  pageSize?: number
  sort?: string
  order?: 'asc' | 'desc'
  q?: string
  status?: string
  featured?: string
  featured_author?: string
  target_type?: string
  appeal_status?: string
  share_scope?: string
  outdated?: string
  source?: string
  action?: string
  category?: string
  result?: string
  actor_id?: string
  target_id?: string
  from?: string
  to?: string
  signal?: AbortSignal
}

function toQuery(params: ListParams): string {
  const search = new URLSearchParams()
  if (params.page) search.set('page', String(params.page))
  if (params.pageSize) search.set('page_size', String(params.pageSize))
  if (params.sort) search.set('sort', params.sort)
  if (params.order) search.set('order', params.order)
  if (params.q?.trim()) search.set('q', params.q.trim())
  if (params.status) search.set('status', params.status)
  if (params.featured !== undefined && params.featured !== '') search.set('featured', params.featured)
  if (params.featured_author !== undefined && params.featured_author !== '') {
    search.set('featured_author', params.featured_author)
  }
  if (params.target_type) search.set('target_type', params.target_type)
  if (params.appeal_status) search.set('appeal_status', params.appeal_status)
  if (params.share_scope) search.set('share_scope', params.share_scope)
  if (params.outdated) search.set('outdated', params.outdated)
  if (params.source) search.set('source', params.source)
  if (params.action) search.set('action', params.action)
  if (params.category) search.set('category', params.category)
  if (params.result) search.set('result', params.result)
  if (params.actor_id) search.set('actor_id', params.actor_id)
  if (params.target_id) search.set('target_id', params.target_id)
  if (params.from) search.set('from', params.from)
  if (params.to) search.set('to', params.to)
  const query = search.toString()
  return query ? `?${query}` : ''
}

export type ResolveAction =
  | 'delete_material'
  | 'delete_comment'
  | 'delete_target'
  | 'hide_target'
  | 'dismiss'

/* ------------------------------------------------------------------ 概览看板 */
export function getDashboard(days = 7) {
  return apiRequest<DashboardData>(`/api/admin/dashboard?days=${days}`)
}

export function getAIUsage() {
  return apiRequest<AIUsageData>('/api/admin/ai-usage')
}

export function updateAIPricing(pricing: {
  input_price_per_million: number
  cached_input_price_per_million: number
  output_price_per_million: number
}) {
  return apiRequest<{ message: string }>('/api/admin/ai-usage/pricing', {
    method: 'PUT',
    body: JSON.stringify(pricing),
  })
}

/* ------------------------------------------------------------------ 举报 */
export function listReports(params: ListParams = {}) {
  return apiRequest<Paged<ReportItem>>(`/api/admin/reports${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function resolveReport(id: number, action: ResolveAction, adminNote = '') {
  return apiRequest<{ message: string }>(`/api/admin/reports/${id}/resolve`, {
    method: 'POST',
    body: JSON.stringify({ action, admin_note: adminNote }),
  })
}

export function batchResolveReports(ids: number[], action: ResolveAction, adminNote = '') {
  return apiRequest<BatchResult>('/api/admin/reports/batch-resolve', {
    method: 'POST',
    body: JSON.stringify({ ids, action, admin_note: adminNote }),
  })
}

export function resolveReportAppeal(id: number, action: 'approve' | 'reject', adminNote = '') {
  return apiRequest<{ message: string; restored?: boolean }>(`/api/admin/reports/${id}/appeal`, {
    method: 'POST',
    body: JSON.stringify({ action, admin_note: adminNote }),
  })
}

export function listHiddenComments(params: ListParams = {}) {
  return apiRequest<Paged<HiddenCommentItem>>(`/api/admin/comments/moderation${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function approveHiddenComment(id: number) {
  return apiRequest<{ message: string }>(`/api/admin/comments/${id}/approve`, {
    method: 'POST',
  })
}

export function deleteComment(id: number) {
  return apiRequest<{ message: string }>(`/api/comments/${id}`, {
    method: 'DELETE',
  })
}

/* ------------------------------------------------------------------ 资料 */
export function listMaterials(params: ListParams = {}) {
  return apiRequest<Paged<Material>>(`/api/admin/materials${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function deleteMaterial(id: number) {
  return apiRequest<{ message: string }>(`/api/admin/materials/${id}`, { method: 'DELETE' })
}

export function batchDeleteMaterials(ids: number[]) {
  return apiRequest<BatchResult>('/api/admin/materials/batch-delete', {
    method: 'POST',
    body: JSON.stringify({ ids }),
  })
}

export function setMaterialFeatured(id: number, isFeatured: boolean) {
  return apiRequest<{ message: string; is_featured: boolean }>(`/api/admin/materials/${id}/feature`, {
    method: 'PATCH',
    body: JSON.stringify({ is_featured: isFeatured }),
  })
}

export function batchSetMaterialsFeatured(ids: number[], isFeatured: boolean) {
  return apiRequest<BatchResult>('/api/admin/materials/batch-feature', {
    method: 'POST',
    body: JSON.stringify({ ids, is_featured: isFeatured }),
  })
}

export function setMaterialOutdated(id: number, isOutdated: boolean, reason = '') {
  return apiRequest<{ message: string; is_outdated: boolean }>(`/api/admin/materials/${id}/outdated`, {
    method: 'PATCH',
    body: JSON.stringify({ is_outdated: isOutdated, reason }),
  })
}

export function batchSetMaterialsOutdated(ids: number[], isOutdated: boolean, reason = '') {
  return apiRequest<BatchResult>('/api/admin/materials/batch-outdated', {
    method: 'POST',
    body: JSON.stringify({ ids, is_outdated: isOutdated, reason }),
  })
}

/* ------------------------------------------------------------------ 临时隐藏与审计日志 */
export function listHiddenContents(params: ListParams = {}) {
  return apiRequest<HiddenContentListResponse>(`/api/admin/moderation/hidden${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function hideContent(targetType: ModerationTargetType, targetId: number, reason: string) {
  return apiRequest<{ message: string }>('/api/admin/moderation/hide', {
    method: 'POST',
    body: JSON.stringify({ target_type: targetType, target_id: targetId, reason }),
  })
}

export function restoreContent(
  targetType: ModerationTargetType,
  targetId: number,
  note = '',
  grantImmune = true,
) {
  return apiRequest<{ message: string }>('/api/admin/moderation/restore', {
    method: 'POST',
    body: JSON.stringify({
      target_type: targetType,
      target_id: targetId,
      note,
      grant_immune: grantImmune,
    }),
  })
}

export function batchRestoreContents(
  items: Array<{ target_type: ModerationTargetType; target_id: number }>,
  note = '',
) {
  return apiRequest<BatchResult>('/api/admin/moderation/batch-restore', {
    method: 'POST',
    body: JSON.stringify({ items, note }),
  })
}

export function deleteHiddenContent(targetType: ModerationTargetType, targetId: number, note = '') {
  return apiRequest<{ message: string }>('/api/admin/moderation/delete', {
    method: 'POST',
    body: JSON.stringify({ target_type: targetType, target_id: targetId, note }),
  })
}

export function listModerationLogs(params: ListParams = {}) {
  return apiRequest<Paged<ModerationLogItem>>(`/api/admin/moderation/logs${toQuery(params)}`, {
    signal: params.signal,
  })
}

/* ------------------------------------------------------------------ 审计 */
export function listAuditLogs(params: ListParams = {}) {
  return apiRequest<Paged<AuditLogItem>>(`/api/admin/audit-logs${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function getAuditStats() {
  return apiRequest<{
    by_category: { key: string; count: number }[]
    by_result: { key: string; count: number }[]
    by_action: { key: string; count: number }[]
  }>('/api/admin/audit-logs/stats')
}

/* ------------------------------------------------------------------ 用户 */
export function listUsers(params: ListParams = {}) {
  return apiRequest<Paged<User>>(`/api/admin/users${toQuery(params)}`, { signal: params.signal })
}

export interface VerifyUserPayload {
  is_verified: boolean
  student_id?: string
  exempt?: boolean
}

export function setUserVerified(id: number, payload: VerifyUserPayload) {
  return apiRequest<{ message: string; user?: User }>(`/api/admin/users/${id}/verify`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function setUserBanned(id: number, isBanned: boolean) {
  return apiRequest<{ message: string }>(`/api/admin/users/${id}/ban`, {
    method: 'PATCH',
    body: JSON.stringify({ is_banned: isBanned }),
  })
}

export function setUserFeaturedAuthor(id: number, isFeaturedAuthor: boolean) {
  return apiRequest<{ message: string; user?: User }>(`/api/admin/users/${id}/featured-author`, {
    method: 'PATCH',
    body: JSON.stringify({ is_featured_author: isFeaturedAuthor }),
  })
}

export function setUserContributor(id: number, isContributor: boolean) {
  return apiRequest<{ message: string; user?: User }>(`/api/admin/users/${id}/contributor`, {
    method: 'PATCH',
    body: JSON.stringify({ is_contributor: isContributor }),
  })
}

/* ------------------------------------------------------------------ 存储桶 */
export function listBuckets() {
  return apiRequest<{ items: StorageBucket[] }>('/api/admin/buckets')
}

export interface CreateBucketPayload {
  id: string
  name: string
  endpoint: string
  region?: string
  bucket: string
  access_key_id: string
  secret_access_key: string
  force_path_style?: boolean
  quota_bytes: number
}

export function createBucket(payload: CreateBucketPayload) {
  return apiRequest<{ item: StorageBucket }>('/api/admin/buckets', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export interface UpdateBucketPayload {
  enabled?: boolean
  quota_bytes?: number
  name?: string
  endpoint?: string
  region?: string
  bucket?: string
  access_key_id?: string
  secret_access_key?: string
  force_path_style?: boolean
}

export function updateBucket(id: string, payload: UpdateBucketPayload) {
  return apiRequest<{ message: string; item?: StorageBucket }>(`/api/admin/buckets/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function deleteBucket(id: string) {
  return apiRequest<{ message: string }>(`/api/admin/buckets/${id}`, {
    method: 'DELETE',
  })
}

export function recalculateBucket(id: string) {
  return apiRequest<{ used_bytes: number }>(`/api/admin/buckets/${id}/recalculate`, {
    method: 'POST',
  })
}

export function checkBucket(id: string) {
  return apiRequest<{ item: BucketCheckResult }>(`/api/admin/buckets/${id}/check`, {
    method: 'POST',
  })
}

export function checkAllBuckets() {
  return apiRequest<BucketCheckAllResponse>('/api/admin/buckets/check', {
    method: 'POST',
  })
}

/* ------------------------------------------------------------------ 课程 */
export function listAdminCourses(params: ListParams = {}) {
  return apiRequest<Paged<AdminCourse>>(`/api/admin/courses${toQuery(params)}`, {
    signal: params.signal,
  })
}

export function updateCourseSharing(
  id: number,
  payload: {
    share_scope: CourseShareScope
    shared_major_ids: number[]
    grade?: number
    major_grades?: Record<number, number>
  },
) {
  return apiRequest<{ message: string; item: AdminCourse }>(`/api/admin/courses/${id}/sharing`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteAdminCourse(id: number) {
  return apiRequest<{ message: string }>(`/api/admin/courses/${id}`, {
    method: 'DELETE',
  })
}

export function importCourses(items: CourseImportItem[]) {
  return apiRequest<{ inserted: number }>('/api/admin/courses/import', {
    method: 'POST',
    body: JSON.stringify(items),
  })
}

export function listMajors() {
  return apiRequest<{ items: Major[] }>('/api/majors')
}

/* ------------------------------------------------------------------ 公告与站内信 */
export function listAdminAnnouncements(params: ListParams & { is_published?: string } = {}) {
  const search = new URLSearchParams()
  if (params.page) search.set('page', String(params.page))
  if (params.pageSize) search.set('page_size', String(params.pageSize))
  if (params.q?.trim()) search.set('q', params.q.trim())
  if (params.is_published) search.set('is_published', params.is_published)
  const qs = search.toString()
  return apiRequest<Paged<AnnouncementItem>>(`/api/admin/announcements${qs ? `?${qs}` : ''}`, {
    signal: params.signal,
  })
}

export function createAdminAnnouncement(payload: {
  title: string
  content: string
  level: AnnouncementLevel
  is_pinned: boolean
  is_published: boolean
}) {
  return apiRequest<{ announcement: AnnouncementItem }>('/api/admin/announcements', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateAdminAnnouncement(
  id: number,
  payload: Partial<{
    title: string
    content: string
    level: AnnouncementLevel
    is_pinned: boolean
    is_published: boolean
  }>,
) {
  return apiRequest<{ announcement: AnnouncementItem }>(`/api/admin/announcements/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function deleteAdminAnnouncement(id: number) {
  return apiRequest<{ ok: boolean }>(`/api/admin/announcements/${id}`, {
    method: 'DELETE',
  })
}

export function sendAdminNotification(payload: {
  recipient_ids: number[]
  title: string
  content: string
}) {
  return apiRequest<{ sent_count: number; skipped_ids: number[] }>('/api/admin/notifications/send', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function listAdminSentNotifications(params: ListParams = {}) {
  return apiRequest<Paged<AdminSentNotificationItem>>(`/api/admin/notifications/sent${toQuery(params)}`, {
    signal: params.signal,
  })
}

/* ------------------------------------------------------------------ 管理员账户设置 */
export function updateMyAdminProfile(payload: {
  nickname: string
  major_id?: number | null
  custom_college?: string
  custom_major?: string
  grade: number
}) {
  return apiRequest<{ message: string; user: User }>('/api/admin/account/profile', {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function changeMyPassword(payload: {
  current_password: string
  new_password: string
  confirm_password: string
}) {
  return apiRequest<{ message: string }>('/api/auth/password/change', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function presignMyAvatar(payload: {
  file_name: string
  file_size: number
  content_type: string
}) {
  return apiRequest<{ upload_url: string; bucket_id: string; storage_key: string }>(
    '/api/auth/avatar/presign',
    {
      method: 'POST',
      body: JSON.stringify(payload),
    },
  )
}

export function confirmMyAvatar(payload: { bucket_id: string; storage_key: string }) {
  return apiRequest<{ message: string; user: User }>('/api/auth/avatar/confirm', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function deleteMyAvatar() {
  return apiRequest<{ message: string; user: User }>('/api/auth/avatar', {
    method: 'DELETE',
  })
}

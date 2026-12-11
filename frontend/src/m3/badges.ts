/**
 * 徽章与状态映射。
 *
 * 后端新增了 badge 枚举字段（verified / featured_author / contributor / verified_banned / banned / none），
 * 前端按枚举决定图标与色调，文案仍用后端返回的 badge_label。
 * 为兼容旧响应，badge 缺失时按 badge_label 文案兜底推断。
 */
import type { IconName } from './icons'
import type { Tone } from './tones'

export type BadgeKind =
  | 'verified'
  | 'featured_author'
  | 'contributor'
  | 'verified_banned'
  | 'banned'
  | 'none'

export interface BadgeMeta {
  kind: BadgeKind
  label: string
  icon: IconName
  tone: Tone
}

const BADGE_META: Record<BadgeKind, { icon: IconName; tone: Tone; fallbackLabel: string }> = {
  verified: { icon: 'verified', tone: 'success', fallbackLabel: '已认证' },
  featured_author: { icon: 'verified', tone: 'primary', fallbackLabel: '精选作者' },
  contributor: { icon: 'workspace_premium', tone: 'tertiary', fallbackLabel: '贡献者' },
  verified_banned: { icon: 'warning', tone: 'warning', fallbackLabel: '已认证 · 禁言' },
  banned: { icon: 'block', tone: 'error', fallbackLabel: '已禁言' },
  none: { icon: 'person', tone: 'neutral', fallbackLabel: '未认证' },
}

const LABEL_TO_KIND: Record<string, BadgeKind> = {
  已认证: 'verified',
  精选作者: 'featured_author',
  贡献者: 'contributor',
  '已认证 · 禁言': 'verified_banned',
  已禁言: 'banned',
  未认证: 'none',
}

export function resolveBadge(badge?: string | null, label?: string | null): BadgeMeta {
  const kind: BadgeKind =
    (badge && badge in BADGE_META ? (badge as BadgeKind) : undefined) ??
    (label ? LABEL_TO_KIND[label.trim()] : undefined) ??
    'none'
  const meta = BADGE_META[kind]
  return { kind, icon: meta.icon, tone: meta.tone, label: label?.trim() || meta.fallbackLabel }
}

/* ------------------------------------------------------------------ 举报状态 */

export type ReportStatus = 'pending' | 'resolved_deleted' | 'resolved_hidden' | 'dismissed'

export interface StatusMeta {
  label: string
  icon: IconName
  tone: Tone
}

export const REPORT_STATUS_META: Record<ReportStatus, StatusMeta> = {
  pending: { label: '待处理', icon: 'schedule', tone: 'warning' },
  resolved_deleted: { label: '已删内容', icon: 'delete', tone: 'error' },
  resolved_hidden: { label: '已临时隐藏', icon: 'visibility_off', tone: 'warning' },
  dismissed: { label: '已驳回', icon: 'check', tone: 'neutral' },
}

export function resolveReportStatus(status?: string | null): StatusMeta {
  return REPORT_STATUS_META[(status as ReportStatus) ?? 'pending'] ?? REPORT_STATUS_META.pending
}

/* ------------------------------------------------------------------ 资料状态 */

export type MaterialStatus = 'pending' | 'active' | 'hidden' | 'deleted'

export const MATERIAL_STATUS_META: Record<MaterialStatus, StatusMeta> = {
  pending: { label: '待确认', icon: 'schedule', tone: 'warning' },
  active: { label: '已发布', icon: 'check_circle', tone: 'success' },
  hidden: { label: '已隐藏', icon: 'visibility_off', tone: 'warning' },
  deleted: { label: '已删除', icon: 'delete', tone: 'error' },
}

export function resolveMaterialStatus(status?: string | null): StatusMeta {
  return MATERIAL_STATUS_META[(status as MaterialStatus) ?? 'active'] ?? MATERIAL_STATUS_META.active
}

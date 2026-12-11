<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import DeleteMaterialDialog from '../components/DeleteMaterialDialog.vue'
import EditMaterialDialog from '../components/EditMaterialDialog.vue'
import FilePreviewPane from '../components/FilePreviewPane.vue'
import InfiniteScrollFooter from '../components/InfiniteScrollFooter.vue'
import OutdatedDialog from '../components/OutdatedDialog.vue'
import ReportDialog from '../components/ReportDialog.vue'
import ShareDialog from '../components/ShareDialog.vue'
import { useInfiniteScroll } from '../composables/useInfiniteScroll'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MIcon,
  MIconButton,
  MLoadingIndicator,
  MProgressCircular,
  MSegmentedButton,
  MStatusPill,
  MTag,
  MTooltip,
  isAbortError,
  useSnackbar,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import { useCatalogStore } from '../stores/catalog'
import type { CommentItem, Material } from '../types'
import { downloadMaterialDirect } from '../utils/download'
import { canPreviewExt, formatBytes, formatDateTime, gradeLabel } from '../utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

const materialId = computed<number | null>(() => {
  const n = Number(route.params.id)
  return Number.isInteger(n) && n > 0 ? n : null
})

const highlightCommentId = computed<number | null>(() => {
  const n = Number(route.query.comment)
  return Number.isInteger(n) && n > 0 ? n : null
})

/* ------------------------------------------------------------------ 资料 */
const material = ref<Material | null>(null)
const loading = ref(true)
const loadError = ref('')

const likeBusy = ref(false)
const favoriteBusy = ref(false)
const downloading = ref(false)
const reportingMaterial = ref(false)
const editing = ref(false)
const deleting = ref(false)
const outdatedTarget = ref<Material | null>(null)
const outdatedMode = ref<'manage' | 'feedback'>('feedback')
const shareTarget = ref<{
  title: string
  subtitle?: string
  url: string
  shareApiPath: string
  onShared: (count: number) => void
} | null>(null)

const isOwner = computed(
  () => Boolean(auth.user && material.value && auth.user.id === material.value.uploader_id),
)
const canManageOutdated = computed(() => isOwner.value || auth.isAdmin)
const canReportMaterial = computed(() => !isOwner.value)
const extLabel = computed(() =>
  (material.value?.file_ext || 'file').toUpperCase().replace(/^\./, ''),
)
const previewable = computed(() => canPreviewExt(material.value?.file_ext))

let materialGen = 0

async function loadMaterial() {
  const id = materialId.value
  if (!id) {
    material.value = null
    loading.value = false
    loadError.value = '无效的文件 ID'
    return
  }
  const gen = ++materialGen
  loading.value = true
  loadError.value = ''
  try {
    const res = await apiRequest<{ item: Material }>(`/api/materials/${id}`)
    if (gen !== materialGen) return
    material.value = res.item
  } catch (e) {
    if (gen !== materialGen) return
    material.value = null
    loadError.value = (e as Error).message || '加载文件详情失败'
  } finally {
    if (gen === materialGen) {
      loading.value = false
    }
  }
}

function openAuthorProfile(userId?: number) {
  if (!userId) return
  router.push(`/users/${userId}`)
}

function requireLogin(message = '登录后即可继续操作'): boolean {
  if (auth.isLoggedIn) return true
  snackbar.show(message)
  router.push({ path: '/auth', query: { redirect: route.fullPath } })
  return false
}

async function handleToggleLike() {
  const item = material.value
  if (!item || likeBusy.value) return
  if (!requireLogin('登录后即可点赞资料')) return
  likeBusy.value = true
  try {
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      `/api/materials/${item.id}/like`,
      { method: 'POST' },
    )
    item.liked_by_me = res.liked
    item.like_count = res.like_count
  } catch (e) {
    snackbar.error((e as Error).message || '点赞失败')
  } finally {
    likeBusy.value = false
  }
}

async function handleToggleFavorite() {
  const item = material.value
  if (!item || favoriteBusy.value) return
  if (!requireLogin('登录后即可收藏资料')) return
  favoriteBusy.value = true
  try {
    const res = await apiRequest<{ favorited: boolean; favorite_count: number }>(
      `/api/materials/${item.id}/favorite`,
      { method: 'POST' },
    )
    item.favorited_by_me = res.favorited
    item.favorite_count = res.favorite_count
    snackbar.show(res.favorited ? '已加入我的收藏' : '已取消收藏')
  } catch (e) {
    snackbar.error((e as Error).message || '收藏失败')
  } finally {
    favoriteBusy.value = false
  }
}

async function handleDownload() {
  const item = material.value
  if (!item || downloading.value) return
  if (!requireLogin('游客可浏览详情，登录后即可免费下载资料')) return
  downloading.value = true
  try {
    await downloadMaterialDirect(item.id)
    item.download_count += 1
  } catch (e) {
    snackbar.error((e as Error).message || '获取下载链接失败')
  } finally {
    downloading.value = false
  }
}

function openMaterialShare() {
  const item = material.value
  if (!item) return
  shareTarget.value = {
    title: item.title,
    subtitle: `${item.major_name} · ${item.course_name}`,
    url: `${window.location.origin}${window.location.pathname}#/materials/${item.id}`,
    shareApiPath: `/api/materials/${item.id}/share`,
    onShared: (count) => {
      item.share_count = count
    },
  }
}

function openCommentShare(comment: CommentItem) {
  shareTarget.value = {
    title: `来自 ${comment.user_nickname} 的评论`,
    subtitle: comment.content.slice(0, 80),
    url: `${window.location.origin}${window.location.pathname}#/materials/${comment.material_id}?comment=${comment.id}`,
    shareApiPath: `/api/comments/${comment.id}/share`,
    onShared: (count) => {
      comment.share_count = count
    },
  }
}

function handleReportMaterial() {
  if (!requireLogin('请先登录后再提交举报')) return
  reportingMaterial.value = true
}

function openOutdatedDialog() {
  const item = material.value
  if (!item) return
  outdatedTarget.value = item
  outdatedMode.value = canManageOutdated.value ? 'manage' : 'feedback'
}

function handleOutdatedUpdated(payload: Partial<Material> & { id: number }) {
  if (material.value?.id === payload.id) {
    material.value = { ...material.value, ...payload }
  }
}

function handleMaterialEdited(updated: Material) {
  material.value = updated
}

function handleMaterialDeleted() {
  router.replace('/')
}

/* ------------------------------------------------------------------ 评论区 */
const commentPageSize = 30
const sort = ref<'hot' | 'latest'>('hot')
const comments = ref<CommentItem[]>([])
const total = ref(0)
const currentPage = ref(1)
const hasMore = ref(true)
const commentsLoading = ref(false)
const loadingMore = ref(false)
const commentsError = ref('')
const loadMoreError = ref('')
const footerRef = ref<InstanceType<typeof InfiniteScrollFooter> | null>(null)
const sentinelEl = computed(() => footerRef.value?.sentinelRef ?? null)
const expandedReplies = ref<Record<number, CommentItem[]>>({})
const loadingReplies = ref<Record<number, boolean>>({})
const replyTarget = ref<{ rootId: number; parentId: number; nickname: string } | null>(null)
const draft = ref('')
const submitting = ref(false)
const reportingComment = ref<CommentItem | null>(null)

const composerRef = ref<HTMLElement | null>(null)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const sendWrapRef = ref<HTMLElement | null>(null)
const isMultiline = ref(false)
let measureCanvas: CanvasRenderingContext2D | null = null

async function syncComposerLayout() {
  const val = draft.value
  if (!val) {
    isMultiline.value = false
    await nextTick()
    if (textareaRef.value) textareaRef.value.style.height = '32px'
    return
  }

  if (val.includes('\n')) {
    isMultiline.value = true
  } else if (composerRef.value && textareaRef.value) {
    const style = getComputedStyle(textareaRef.value)
    const ctx = (measureCanvas ??= document.createElement('canvas').getContext('2d'))
    if (ctx) {
      ctx.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`
      const textWidth = ctx.measureText(val).width
      const sendWidth = sendWrapRef.value?.offsetWidth ?? 76
      const singleLineMax = Math.max(80, composerRef.value.clientWidth - sendWidth - 36)
      isMultiline.value = textWidth > singleLineMax
    }
  }

  await nextTick()
  const el = textareaRef.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(Math.max(el.scrollHeight, 32), 160)}px`
}

watch(draft, () => {
  syncComposerLayout()
})

let commentGen = 0
let commentController: AbortController | null = null

async function loadComments() {
  const id = materialId.value
  commentGen += 1
  commentController?.abort()
  commentController = null
  currentPage.value = 1
  hasMore.value = true
  loadingMore.value = false
  loadMoreError.value = ''

  if (!id) {
    comments.value = []
    total.value = 0
    hasMore.value = false
    commentsLoading.value = false
    return
  }

  const gen = commentGen
  const controller = new AbortController()
  commentController = controller
  commentsLoading.value = true
  commentsError.value = ''
  try {
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(
      `/api/materials/${id}/comments?sort=${sort.value}&page=1&page_size=${commentPageSize}`,
      { signal: controller.signal },
    )
    if (gen !== commentGen) return
    comments.value = res.items
    total.value = res.total
    hasMore.value = res.items.length >= commentPageSize && comments.value.length < res.total
    expandedReplies.value = {}
    if (highlightCommentId.value) {
      const visible = comments.value.some(
        (c) =>
          c.id === highlightCommentId.value ||
          c.preview_replies?.some((r) => r.id === highlightCommentId.value),
      )
      if (!visible) {
        const candidates = comments.value.filter(
          (c) => c.reply_count > (c.preview_replies?.length ?? 0),
        )
        await Promise.all(candidates.map((c) => loadAllReplies(c)))
      }
    }
  } catch (e) {
    if (isAbortError(e) || gen !== commentGen) return
    commentsError.value = (e as Error).message || '加载评论失败'
  } finally {
    if (gen === commentGen) {
      commentsLoading.value = false
      commentController = null
    }
  }
}

async function loadMoreComments() {
  const id = materialId.value
  if (!id || commentsLoading.value || loadingMore.value || !hasMore.value) return
  const gen = commentGen
  const nextPage = currentPage.value + 1
  loadingMore.value = true
  loadMoreError.value = ''
  commentController?.abort()
  const controller = new AbortController()
  commentController = controller

  try {
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(
      `/api/materials/${id}/comments?sort=${sort.value}&page=${nextPage}&page_size=${commentPageSize}`,
      { signal: controller.signal },
    )
    if (gen !== commentGen) return
    const existingIds = new Set(comments.value.map((c) => c.id))
    const appended = res.items.filter((c) => !existingIds.has(c.id))
    if (appended.length > 0) {
      comments.value = [...comments.value, ...appended]
    }
    currentPage.value = nextPage
    total.value = res.total
    hasMore.value = res.items.length >= commentPageSize && comments.value.length < res.total
  } catch (e) {
    if (isAbortError(e) || gen !== commentGen) return
    loadMoreError.value = (e as Error).message || '加载更多评论失败'
  } finally {
    if (gen === commentGen) {
      loadingMore.value = false
      commentController = null
    }
  }
}

useInfiniteScroll({
  sentinelRef: sentinelEl,
  onLoadMore: loadMoreComments,
  enabled: computed(
    () =>
      Boolean(material.value) &&
      !commentsLoading.value &&
      !loadingMore.value &&
      hasMore.value &&
      !loadMoreError.value,
  ),
})

function requireVerifiedForComment(): boolean {
  if (!requireLogin('登录后即可参与评论互动')) return false
  if (auth.user?.is_banned) {
    snackbar.error('你的账号已被禁言，暂时无法发表评论')
    return false
  }
  if (!auth.user?.is_verified) {
    snackbar.show('发表评论需要先完成校园身份认证，点赞、收藏与举报可正常使用')
    return false
  }
  return true
}

function startReply(rootId: number, target: CommentItem) {
  if (!requireVerifiedForComment()) return
  replyTarget.value = {
    rootId,
    parentId: target.id,
    nickname: target.user_nickname,
  }
  nextTick(() => textareaRef.value?.focus())
}

async function submitComment() {
  const item = material.value
  if (!item || !requireVerifiedForComment()) return
  const content = draft.value.trim()
  if (!content) return
  submitting.value = true
  try {
    const res = await apiRequest<{ item: CommentItem }>(`/api/materials/${item.id}/comments`, {
      method: 'POST',
      body: JSON.stringify({
        content,
        parent_id: replyTarget.value?.parentId,
      }),
    })
    const created = res.item
    const isHidden = created.status === 'hidden'
    if (!replyTarget.value) {
      comments.value.unshift(created)
      total.value += 1
    } else {
      const root = comments.value.find((c) => c.id === replyTarget.value!.rootId)
      if (root) {
        if (!isHidden) {
          root.reply_count += 1
        }
        if (expandedReplies.value[root.id]) {
          expandedReplies.value[root.id]!.push(created)
        } else if ((root.preview_replies?.length ?? 0) < 2) {
          root.preview_replies = [...(root.preview_replies || []), created]
        } else {
          await loadAllReplies(root)
        }
      }
    }
    if (!isHidden) {
      item.comment_count = (item.comment_count || 0) + 1
    }
    draft.value = ''
    replyTarget.value = null
    snackbar.show(isHidden ? '评论已提交，触发审核暂仅自己可见' : '评论已发布')
  } catch (e) {
    snackbar.error((e as Error).message || '发表评论失败')
  } finally {
    submitting.value = false
  }
}

async function loadAllReplies(root: CommentItem) {
  loadingReplies.value[root.id] = true
  try {
    const res = await apiRequest<{ items: CommentItem[] }>(
      `/api/comments/${root.id}/replies?page=1&page_size=50`,
    )
    expandedReplies.value[root.id] = res.items
  } catch (e) {
    snackbar.error((e as Error).message || '加载回复失败')
  } finally {
    loadingReplies.value[root.id] = false
  }
}

async function toggleCommentLike(item: CommentItem) {
  if (!requireLogin('登录后即可点赞评论')) return
  try {
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      `/api/comments/${item.id}/like`,
      { method: 'POST' },
    )
    item.liked_by_me = res.liked
    item.like_count = res.like_count
  } catch (e) {
    snackbar.error((e as Error).message || '点赞失败')
  }
}

async function toggleCommentFavorite(item: CommentItem) {
  if (!requireLogin('登录后即可收藏评论')) return
  try {
    const res = await apiRequest<{ favorited: boolean; favorite_count: number }>(
      `/api/comments/${item.id}/favorite`,
      { method: 'POST' },
    )
    item.favorited_by_me = res.favorited
    item.favorite_count = res.favorite_count
    snackbar.show(res.favorited ? '已收藏该评论' : '已取消收藏')
  } catch (e) {
    snackbar.error((e as Error).message || '收藏评论失败')
  }
}

function hasVerificationBadge(
  userRole?: string,
  badgeKind?: string,
  badgeLabel?: string,
): boolean {
  return (
    userRole === 'admin' ||
    (Boolean(badgeKind) && badgeKind !== 'none') ||
    badgeLabel === '已认证' ||
    badgeLabel === '精选作者' ||
    badgeLabel === '贡献者' ||
    badgeLabel === '已禁言' ||
    badgeLabel === '已认证 · 禁言'
  )
}

function canDelete(item: CommentItem): boolean {
  return !!auth.user && (auth.user.id === item.user_id || auth.isAdmin)
}

function canReport(item: CommentItem): boolean {
  return !auth.user || auth.user.id !== item.user_id
}

function openReportComment(item: CommentItem) {
  if (!requireLogin('请先登录后再提交举报')) return
  reportingComment.value = item
}

async function deleteComment(item: CommentItem, root?: CommentItem) {
  const materialItem = material.value
  try {
    await apiRequest(`/api/comments/${item.id}`, { method: 'DELETE' })
    if (!root) {
      const removedCount = 1 + item.reply_count
      comments.value = comments.value.filter((c) => c.id !== item.id)
      total.value = Math.max(0, total.value - 1)
      if (materialItem) {
        materialItem.comment_count = Math.max(0, (materialItem.comment_count || 0) - removedCount)
      }
    } else {
      root.reply_count = Math.max(0, root.reply_count - 1)
      if (expandedReplies.value[root.id]) {
        expandedReplies.value[root.id] = expandedReplies.value[root.id]!.filter(
          (r) => r.id !== item.id,
        )
      }
      if (root.preview_replies) {
        root.preview_replies = root.preview_replies.filter((r) => r.id !== item.id)
      }
      if (materialItem) {
        materialItem.comment_count = Math.max(0, (materialItem.comment_count || 0) - 1)
      }
    }
    snackbar.show('评论已删除')
  } catch (e) {
    snackbar.error((e as Error).message || '删除失败')
  }
}

function visibleReplies(root: CommentItem): CommentItem[] {
  return expandedReplies.value[root.id] ?? root.preview_replies ?? []
}

watch(
  () => [materialId.value, sort.value] as const,
  () => {
    replyTarget.value = null
    reportingComment.value = null
    void loadComments()
  },
  { immediate: true },
)

watch(
  materialId,
  () => {
    document.getElementById('main-content')?.scrollTo({ top: 0 })
    void loadMaterial()
  },
  { immediate: true },
)

onUnmounted(() => {
  commentController?.abort()
  commentController = null
})
</script>

<template>
  <div class="mx-auto w-full max-w-5xl space-y-4 px-4 py-4 sm:px-6 lg:px-8">
    <div v-if="loading" class="flex justify-center py-20">
      <MLoadingIndicator :size="36" />
    </div>

    <MBanner v-else-if="loadError" tone="error" title="无法打开文件详情">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <span>{{ loadError }}</span>
        <div class="flex items-center gap-2">
          <MButton variant="tonal" size="xs" @click="loadMaterial">重试</MButton>
          <MButton variant="text" size="xs" @click="router.push('/')">返回资料目录</MButton>
        </div>
      </div>
    </MBanner>

    <template v-else-if="material">
      <!-- 文件信息 -->
      <MCard variant="outlined" padding="lg" bare-mobile class="flex flex-col space-y-4">
        <div class="flex items-start gap-2.5">
          <div class="mt-0.5 flex shrink-0 items-center gap-1.5">
            <MTag v-if="material.is_featured" label="精选" tone="warning" icon="workspace_premium" />
            <MTag v-if="material.is_outdated" label="已过时" tone="warning" icon="history" />
            <MTag :label="extLabel" tone="primary" />
          </div>
          <h1 class="min-w-0 flex-1 typescale-headline-sm text-on-surface">
            {{ material.title }}
          </h1>
        </div>

        <!-- 上传者 -->
        <div class="flex min-w-0 items-center gap-3">
          <button
            type="button"
            class="shrink-0 cursor-pointer rounded-full transition-opacity hover:opacity-85"
            title="查看该用户的个人主页"
            @click="openAuthorProfile(material.uploader_id)"
          >
            <MAvatar
              :src="resolveApiUrl(material.uploader_avatar_url)"
              :name="material.uploader_nickname"
              size="m"
            />
          </button>
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                class="cursor-pointer truncate typescale-title-md font-semibold text-on-surface hover:text-primary hover:underline"
                @click="openAuthorProfile(material.uploader_id)"
              >
                {{ material.uploader_nickname }}
              </button>
              <MStatusPill
                icon-only
                :badge="material.uploader_badge_kind"
                :label="material.uploader_badge"
                :role="material.uploader_role"
              />
              <span
                v-if="(material.uploader_is_featured_author || material.uploader_badge_kind === 'featured_author') && material.uploader_role !== 'admin'"
                class="featured-author-detail-label inline-flex items-center rounded-full px-1.5 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
              >
                精选作者
              </span>
              <span
                v-if="(material.uploader_is_contributor || material.uploader_badge_kind === 'contributor') && material.uploader_role !== 'admin'"
                class="contributor-badge-pill inline-flex items-center gap-0.5 rounded-full px-1.5 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
              >
                <MIcon name="workspace_premium" :size="12" class="text-[#059669] dark:text-[#34d399]" />
                <span>贡献者</span>
              </span>
            </div>
            <p class="typescale-label-sm text-on-surface-variant">
              发布于 {{ formatDateTime(material.created_at) }}
            </p>
          </div>
        </div>

        <MBanner
          v-if="material.is_outdated"
          tone="warning"
          icon="history"
          title="该资料已标记为「过时」"
        >
          该文件仍保留完整在线预览与下载功能，供参考对比使用。
          <template v-if="material.outdated_reason">过时说明：{{ material.outdated_reason }}</template>
        </MBanner>

        <p
          v-if="material.description"
          class="whitespace-pre-wrap break-words typescale-body-lg leading-relaxed text-on-surface"
        >
          {{ material.description }}
        </p>

        <!-- 归属与文件信息 -->
        <div class="flex flex-wrap items-center gap-x-1.5 gap-y-1 typescale-body-sm text-on-surface-variant">
          <MTag
            v-if="material.category === 'major'"
            label="专业资料"
            tone="secondary"
            icon="folder_open"
            class="shrink-0"
          />
          <template v-else>
            <MTag :label="material.major_name" tone="secondary" icon="school" class="max-w-44 truncate" />
            <span aria-hidden="true">·</span>
            <span>{{ gradeLabel(material.grade) }}</span>
            <span aria-hidden="true">·</span>
            <span class="font-medium text-on-surface">{{ material.course_name }}</span>
          </template>
          <span aria-hidden="true">·</span>
          <span>{{ material.file_name }}</span>
          <span aria-hidden="true">·</span>
          <span>{{ formatBytes(material.file_size) }}</span>
          <span aria-hidden="true">·</span>
          <span class="tabular-nums">{{ material.download_count }} 次下载</span>
          <template v-if="material.semester">
            <span aria-hidden="true">·</span>
            <span>{{ material.semester }}</span>
          </template>
        </div>

        <div
          v-if="(material.tags && material.tags.length > 0) || (material.collections && material.collections.length > 0)"
          class="flex flex-wrap gap-1.5"
        >
          <MTag
            v-for="col in material.collections"
            :key="`col-${col.id}`"
            :label="`${col.scope === 'public' ? '专题' : '个人合集'} · ${col.title}`"
            :tone="col.scope === 'public' ? 'secondary' : 'tertiary'"
            :icon="col.scope === 'public' ? 'folder_open' : 'collections_bookmark'"
          />
          <MTag v-for="tag in material.tags" :key="tag" :label="tag" tone="neutral" />
        </div>

        <!-- 互动与管理操作 -->
        <div
          class="flex flex-wrap items-center justify-between gap-2 border-t border-outline-variant/40 pt-3"
        >
          <div class="flex flex-wrap items-center gap-1">
            <MButton
              :variant="material.liked_by_me ? 'tonal' : 'text'"
              size="s"
              :tone="material.liked_by_me ? 'error' : 'neutral'"
              :icon="material.liked_by_me ? 'favorite' : 'favorite_border'"
              :icon-filled="Boolean(material.liked_by_me)"
              :loading="likeBusy"
              :aria-label="`点赞 (${material.like_count ?? 0})`"
              class="!px-2.5 !gap-1.5 tabular-nums"
              @click="handleToggleLike"
            >
              {{ material.like_count ?? 0 }}
            </MButton>
            <MButton
              :variant="material.favorited_by_me ? 'tonal' : 'text'"
              size="s"
              :tone="material.favorited_by_me ? 'favorite' : 'neutral'"
              :icon="material.favorited_by_me ? 'bookmark' : 'bookmark_border'"
              :icon-filled="Boolean(material.favorited_by_me)"
              :loading="favoriteBusy"
              :aria-label="`收藏 (${material.favorite_count ?? 0})`"
              class="!px-2.5 !gap-1.5 tabular-nums"
              @click="handleToggleFavorite"
            >
              {{ material.favorite_count ?? 0 }}
            </MButton>
            <span class="inline-flex items-center gap-1.5 px-2.5 typescale-label-lg text-on-surface-variant">
              <MIcon name="chat_bubble_outline" :size="18" />
              <span>评论 ({{ material.comment_count || 0 }})</span>
            </span>
            <MButton variant="text" size="s" tone="neutral" icon="share" @click="openMaterialShare">
              分享 ({{ material.share_count || 0 }})
            </MButton>
          </div>

          <div class="flex shrink-0 flex-wrap items-center gap-1">
            <MTooltip
              v-if="canManageOutdated"
              :text="
                material.outdated_feedback_count
                  ? `管理过时标记（${material.outdated_feedback_count} 条反馈待核实）`
                  : material.is_outdated
                    ? '管理过时标记（当前已标记过时）'
                    : '标记或管理过时状态'
              "
              placement="top"
            >
              <MIconButton
                icon="history"
                size="xs"
                :variant="material.is_outdated || material.outdated_feedback_count ? 'tonal' : 'standard'"
                aria-label="管理资料过时状态"
                @click="openOutdatedDialog"
              />
            </MTooltip>
            <MTooltip
              v-else-if="auth.canUpload"
              :text="material.outdated_feedback_by_me ? '已提交过时反馈' : '反馈该资料可能已过时'"
              placement="top"
            >
              <MIconButton
                icon="history"
                size="xs"
                :variant="material.outdated_feedback_by_me ? 'tonal' : 'standard'"
                aria-label="反馈资料可能已过时"
                @click="openOutdatedDialog"
              />
            </MTooltip>
            <MTooltip v-if="canManageOutdated" text="编辑资料信息" placement="top">
              <MIconButton
                icon="edit"
                size="xs"
                aria-label="编辑资料信息"
                @click="catalog.loadMajors(); editing = true"
              />
            </MTooltip>
            <MTooltip v-if="isOwner" text="删除资料" placement="top">
              <MIconButton
                icon="delete_outline"
                size="xs"
                tone="error"
                aria-label="删除资料"
                @click="deleting = true"
              />
            </MTooltip>
            <MTooltip v-else-if="canReportMaterial" text="举报资料" placement="top">
              <MIconButton
                icon="flag"
                size="xs"
                tone="error"
                aria-label="举报资料"
                @click="handleReportMaterial"
              />
            </MTooltip>
            <MButton
              variant="filled"
              size="s"
              icon="download"
              :loading="downloading"
              @click="handleDownload"
            >
              {{ auth.isLoggedIn ? '下载资料' : '登录后下载' }}
            </MButton>
          </div>
        </div>
      </MCard>

      <!-- 在线预览 -->
      <MCard variant="outlined" padding="none" class="overflow-hidden">
        <div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-5">
          <div class="flex min-w-0 items-center gap-2">
            <MIcon name="visibility" :size="18" class="shrink-0 text-primary" />
            <h2 class="truncate typescale-title-sm font-medium text-on-surface">在线预览</h2>
          </div>
          <span class="truncate typescale-label-sm text-on-surface-variant">
            {{ material.file_name }}
          </span>
        </div>

        <div
          v-if="!previewable"
          class="border-t border-outline-variant/40 px-4 py-8 text-center typescale-body-sm text-on-surface-variant sm:px-5"
        >
          该格式暂不支持浏览器在线预览，请直接下载查看
        </div>

        <div
          v-else-if="!auth.isLoggedIn"
          class="flex flex-col items-center gap-3 border-t border-outline-variant/40 px-4 py-8 text-center sm:px-5"
        >
          <p class="typescale-body-sm text-on-surface-variant">登录后即可在线预览该文件</p>
          <MButton
            variant="tonal"
            size="s"
            icon="login"
            @click="router.push({ path: '/auth', query: { redirect: route.fullPath } })"
          >
            去登录
          </MButton>
        </div>

        <div
          v-else
          class="flex h-[min(72dvh,760px)] flex-col overflow-hidden border-t border-outline-variant/40"
        >
          <FilePreviewPane :material="material" />
        </div>
      </MCard>

      <!-- 页面下方内联评论区 -->
      <section class="min-w-0 pb-24 md:pb-0">
        <MCard variant="outlined" padding="lg" bare-mobile class="flex flex-col space-y-4">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="typescale-title-sm font-medium text-on-surface">
              全部评论 ({{ total ?? comments.length }})
            </h2>
            <MSegmentedButton
              v-model="sort"
              :items="[
                { value: 'hot', label: '按热度' },
                { value: 'latest', label: '按时间' },
              ]"
              density="compact"
            />
          </div>

          <div v-if="commentsLoading" class="flex justify-center py-8">
            <MProgressCircular indeterminate />
          </div>

          <MBanner v-else-if="commentsError" tone="error" title="加载失败">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span>{{ commentsError }}</span>
              <MButton variant="tonal" size="xs" @click="loadComments">重试</MButton>
            </div>
          </MBanner>

          <div
            v-else-if="comments.length === 0"
            class="flex flex-col items-center justify-center py-8 text-center text-on-surface-variant"
          >
            <MIcon name="chat_bubble_outline" :size="32" class="mb-2 opacity-60" />
            <p class="typescale-title-sm text-on-surface">还没有人评论</p>
            <p class="mt-1 typescale-body-sm">快来抢沙发，分享这份资料的使用感受或勘误吧</p>
          </div>

          <div v-else class="space-y-2.5">
            <div
              v-for="item in comments"
              :key="item.id"
              :class="[
                'rounded-2xl border p-3 transition-colors',
                highlightCommentId === item.id
                  ? 'border-primary bg-primary-container/20'
                  : 'border-outline-variant/70 bg-surface-container-lowest',
              ]"
            >
              <div class="flex items-start gap-2.5">
                <button
                  type="button"
                  class="shrink-0 cursor-pointer rounded-full transition-opacity hover:opacity-85"
                  title="查看用户主页"
                  @click="openAuthorProfile(item.user_id)"
                >
                  <MAvatar :src="resolveApiUrl(item.user_avatar_url)" :name="item.user_nickname" size="s" />
                </button>

                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      class="min-w-0 cursor-pointer truncate typescale-label-lg text-on-surface hover:text-primary hover:underline"
                      @click="openAuthorProfile(item.user_id)"
                    >
                      {{ item.user_nickname }}
                    </button>
                    <MStatusPill
                      v-if="hasVerificationBadge(item.user_role, item.user_badge_kind, item.user_badge)"
                      icon-only
                      :badge="item.user_badge_kind"
                      :label="item.user_badge"
                      :role="item.user_role"
                    />
                    <MTag v-if="item.is_uploader" label="作者" tone="primary" />
                    <MTag
                      v-if="item.status === 'hidden'"
                      :label="item.moderation_source === 'admin_manual' ? '仅自己可见 · 已被临时隐藏' : '仅自己可见 · 审核中'"
                      tone="warning"
                    />
                  </div>

                  <p class="mt-1.5 whitespace-pre-wrap break-words typescale-body-md text-on-surface">
                    {{ item.content }}
                  </p>

                  <p class="mt-1.5 typescale-label-sm text-on-surface-variant">
                    {{ formatDateTime(item.created_at) }}
                  </p>

                  <div class="mt-1 flex flex-wrap items-center justify-between gap-1 text-on-surface-variant">
                    <div class="-ml-3 flex items-center gap-0.5">
                      <MButton
                        variant="text"
                        size="xs"
                        :icon="item.liked_by_me ? 'favorite' : 'favorite_border'"
                        :icon-filled="Boolean(item.liked_by_me)"
                        :tone="item.liked_by_me ? 'error' : 'neutral'"
                        class="tabular-nums"
                        :aria-label="`点赞 (${item.like_count})`"
                        @click="toggleCommentLike(item)"
                      >
                        {{ item.like_count }}
                      </MButton>
                      <MButton
                        variant="text"
                        size="xs"
                        :icon="item.favorited_by_me ? 'bookmark' : 'bookmark_border'"
                        :icon-filled="Boolean(item.favorited_by_me)"
                        :tone="item.favorited_by_me ? 'favorite' : 'neutral'"
                        class="tabular-nums"
                        :aria-label="`收藏 (${item.favorite_count})`"
                        @click="toggleCommentFavorite(item)"
                      >
                        {{ item.favorite_count }}
                      </MButton>
                      <MButton variant="text" size="xs" tone="neutral" icon="reply" @click="startReply(item.id, item)">
                        回复
                      </MButton>
                    </div>

                    <div class="flex shrink-0 items-center gap-0.5">
                      <MIconButton
                        icon="share"
                        size="xs"
                        aria-label="分享评论"
                        @click="openCommentShare(item)"
                      />
                      <MIconButton
                        v-if="canReport(item)"
                        icon="flag"
                        size="xs"
                        tone="error"
                        aria-label="举报评论"
                        @click="openReportComment(item)"
                      />
                      <MIconButton
                        v-if="canDelete(item)"
                        icon="delete_outline"
                        size="xs"
                        aria-label="删除评论"
                        @click="deleteComment(item)"
                      />
                    </div>
                  </div>

                  <!-- 楼中楼回复 -->
                  <div
                    v-if="visibleReplies(item).length > 0"
                    class="mt-2.5 space-y-2 rounded-xl bg-surface-container-low p-2.5"
                  >
                    <div
                      v-for="reply in visibleReplies(item)"
                      :key="reply.id"
                      :class="[
                        'rounded-lg p-1.5',
                        highlightCommentId === reply.id ? 'bg-primary-container/30' : '',
                      ]"
                    >
                      <div class="flex flex-wrap items-center gap-1 typescale-label-md">
                        <button
                          v-if="reply.user_avatar_url"
                          type="button"
                          class="shrink-0 cursor-pointer rounded-full transition-opacity hover:opacity-85"
                          title="查看用户主页"
                          @click="openAuthorProfile(reply.user_id)"
                        >
                          <MAvatar
                            :src="resolveApiUrl(reply.user_avatar_url)"
                            :name="reply.user_nickname"
                            size="s"
                            class="!h-5 !w-5 !typescale-label-sm"
                          />
                        </button>
                        <button
                          type="button"
                          class="min-w-0 cursor-pointer truncate text-on-surface hover:text-primary hover:underline"
                          @click="openAuthorProfile(reply.user_id)"
                        >
                          {{ reply.user_nickname }}
                        </button>
                        <MStatusPill
                          v-if="hasVerificationBadge(reply.user_role, reply.user_badge_kind, reply.user_badge)"
                          icon-only
                          :badge="reply.user_badge_kind"
                          :label="reply.user_badge"
                          :role="reply.user_role"
                        />
                        <MTag v-if="reply.is_uploader" label="作者" tone="primary" />
                        <MTag
                          v-if="reply.status === 'hidden'"
                          :label="reply.moderation_source === 'admin_manual' ? '仅自己可见 · 已被临时隐藏' : '仅自己可见 · 审核中'"
                          tone="warning"
                        />
                        <template v-if="reply.reply_to_nickname">
                          <span class="text-on-surface-variant">回复</span>
                          <button
                            v-if="reply.reply_to_user_id"
                            type="button"
                            class="cursor-pointer text-primary hover:underline"
                            @click="openAuthorProfile(reply.reply_to_user_id)"
                          >
                            @{{ reply.reply_to_nickname }}
                          </button>
                          <span v-else class="text-primary">@{{ reply.reply_to_nickname }}</span>
                        </template>
                      </div>
                      <p class="mt-1 whitespace-pre-wrap break-words typescale-body-sm text-on-surface">
                        {{ reply.content }}
                      </p>
                      <p class="mt-1 typescale-label-sm text-on-surface-variant">
                        {{ formatDateTime(reply.created_at) }}
                      </p>
                      <div class="mt-0.5 flex flex-wrap items-center justify-between gap-1 text-on-surface-variant">
                        <div class="-ml-3 flex items-center gap-0.5">
                          <MButton
                            variant="text"
                            size="xs"
                            :icon="reply.liked_by_me ? 'favorite' : 'favorite_border'"
                            :icon-filled="Boolean(reply.liked_by_me)"
                            :tone="reply.liked_by_me ? 'error' : 'neutral'"
                            class="tabular-nums"
                            :aria-label="`点赞 (${reply.like_count})`"
                            @click="toggleCommentLike(reply)"
                          >
                            {{ reply.like_count }}
                          </MButton>
                          <MButton
                            variant="text"
                            size="xs"
                            :icon="reply.favorited_by_me ? 'bookmark' : 'bookmark_border'"
                            :icon-filled="Boolean(reply.favorited_by_me)"
                            :tone="reply.favorited_by_me ? 'favorite' : 'neutral'"
                            class="tabular-nums"
                            :aria-label="`收藏 (${reply.favorite_count})`"
                            @click="toggleCommentFavorite(reply)"
                          >
                            {{ reply.favorite_count }}
                          </MButton>
                          <MButton variant="text" size="xs" tone="neutral" icon="reply" @click="startReply(item.id, reply)">
                            回复
                          </MButton>
                        </div>
                        <div class="flex shrink-0 items-center gap-0.5">
                          <MIconButton
                            icon="share"
                            size="xs"
                            aria-label="分享回复"
                            @click="openCommentShare(reply)"
                          />
                          <MIconButton
                            v-if="canReport(reply)"
                            icon="flag"
                            size="xs"
                            tone="error"
                            aria-label="举报回复"
                            @click="openReportComment(reply)"
                          />
                          <MIconButton
                            v-if="canDelete(reply)"
                            icon="delete_outline"
                            size="xs"
                            aria-label="删除回复"
                            @click="deleteComment(reply, item)"
                          />
                        </div>
                      </div>
                    </div>

                    <MButton
                      v-if="!expandedReplies[item.id] && item.reply_count > visibleReplies(item).length"
                      variant="text"
                      size="xs"
                      :loading="loadingReplies[item.id]"
                      @click="loadAllReplies(item)"
                    >
                      展开其余 {{ item.reply_count - visibleReplies(item).length }} 条回复
                    </MButton>
                  </div>
                </div>
              </div>
            </div>

            <InfiniteScrollFooter
              v-if="!commentsLoading && !commentsError && comments.length > 0"
              ref="footerRef"
              compact
              :has-more="hasMore"
              :loading-more="loadingMore"
              :has-items="comments.length > 0"
              :error="loadMoreError"
              done-text="已加载全部评论"
              @retry="loadMoreComments"
            />
          </div>

          <!-- 底部评论输入区（移动端悬浮置底；桌面端随页面流置底） -->
          <div
            class="pointer-events-none fixed inset-x-0 bottom-0 z-30 space-y-2 md:pointer-events-auto md:static md:z-auto md:pt-2"
          >
            <div
              v-if="auth.isLoggedIn && !auth.user?.is_verified"
              class="relative px-4 pt-1 pb-[max(0.75rem,var(--bth-android-bottom-inset,env(safe-area-inset-bottom)))] md:static md:p-0"
            >
              <div
                aria-hidden="true"
                class="pointer-events-none absolute inset-x-0 top-3 bottom-0 bg-gradient-to-b from-transparent via-surface/80 to-surface md:hidden"
              />
              <div
                class="pointer-events-auto relative z-10 flex items-center justify-between gap-2 rounded-2xl border border-outline-variant/70 bg-surface-container px-3.5 py-2.5 typescale-body-sm text-on-surface-variant shadow-md md:static md:z-auto md:shadow-none"
              >
                <span>完成校园身份认证后即可发表评论（可正常点赞、收藏和举报）</span>
                <MButton variant="tonal" size="xs" @click="router.push('/profile')">去认证</MButton>
              </div>
            </div>

            <template v-else>
              <div v-if="replyTarget" class="px-4 md:px-0">
                <div
                  class="pointer-events-auto flex items-center justify-between rounded-xl bg-surface-container px-3 py-1.5 typescale-label-md text-on-surface-variant shadow-md md:shadow-none"
                >
                  <span>正在回复 <strong class="text-primary">@{{ replyTarget.nickname }}</strong></span>
                  <MButton variant="text" size="xs" @click="replyTarget = null">取消</MButton>
                </div>
              </div>

              <div
                class="relative px-4 pt-1 pb-[max(0.75rem,var(--bth-android-bottom-inset,env(safe-area-inset-bottom)))] md:static md:p-0"
              >
                <div
                  aria-hidden="true"
                  class="pointer-events-none absolute inset-x-0 top-3 bottom-0 bg-gradient-to-b from-transparent via-surface/80 to-surface md:hidden"
                />
                <div
                  ref="composerRef"
                  :class="[
                    'pointer-events-auto relative z-10 flex cursor-text gap-2 rounded-2xl border border-outline-variant bg-surface-container px-3 py-1.5 shadow-lg transition-[border-color,box-shadow] spring-effects-fast focus-within:border-primary focus-within:shadow-[inset_0_0_0_1px_var(--md-sys-color-primary)] md:static md:z-auto md:shadow-none',
                    isMultiline ? 'flex-col' : 'items-center',
                  ]"
                  @click="($event.target as HTMLElement)?.closest('button') ? undefined : textareaRef?.focus()"
                >
                  <textarea
                    ref="textareaRef"
                    v-model="draft"
                    rows="1"
                    :placeholder="auth.isLoggedIn ? (replyTarget ? `回复 @${replyTarget.nickname}...` : '发一条友善的评论吧...') : '登录后即可发表评论...'"
                    aria-label="评论输入框"
                    :class="[
                      'resize-none bg-transparent py-1 typescale-body-md leading-6 text-on-surface outline-none placeholder:select-none placeholder:text-on-surface-variant/65',
                      isMultiline ? 'w-full overflow-y-auto' : 'min-w-0 flex-1 overflow-y-hidden',
                    ]"
                    style="height: 32px"
                    @keydown.ctrl.enter.prevent="submitComment"
                  />
                  <div ref="sendWrapRef" :class="['shrink-0', isMultiline ? 'flex justify-end' : '']">
                    <MButton
                      variant="filled"
                      size="xs"
                      icon="send"
                      :loading="submitting"
                      :disabled="!draft.trim()"
                      @click="submitComment"
                    >
                      发送
                    </MButton>
                  </div>
                </div>
              </div>
            </template>
          </div>
        </MCard>
      </section>
    </template>

    <ReportDialog
      :material="reportingMaterial ? material : null"
      @close="reportingMaterial = false"
      @submitted="snackbar.show('举报已提交，管理员将尽快核查处理')"
    />

    <ReportDialog
      :comment="reportingComment"
      comment-kind="material"
      @close="reportingComment = null"
      @submitted="snackbar.show('评论举报已提交，感谢反馈')"
    />

    <EditMaterialDialog
      :material="editing ? material : null"
      :majors="catalog.majors"
      @close="editing = false"
      @updated="handleMaterialEdited"
    />

    <DeleteMaterialDialog
      :material="deleting ? material : null"
      @close="deleting = false"
      @deleted="handleMaterialDeleted"
    />

    <OutdatedDialog
      :material="outdatedTarget"
      :mode="outdatedMode"
      @close="outdatedTarget = null"
      @updated="handleOutdatedUpdated"
    />

    <ShareDialog
      :open="!!shareTarget"
      :title="shareTarget?.title || ''"
      :subtitle="shareTarget?.subtitle"
      :url="shareTarget?.url || ''"
      :share-api-path="shareTarget?.shareApiPath || ''"
      @update:open="!$event && (shareTarget = null)"
      @shared="shareTarget?.onShared($event)"
    />
  </div>
</template>

<style scoped>
.featured-author-detail-label {
  border: 1px solid rgb(124 58 237 / 0.28);
  background: linear-gradient(
    120deg,
    rgb(225 29 72 / 0.1) 0%,
    rgb(234 88 12 / 0.1) 25%,
    rgb(5 150 105 / 0.1) 50%,
    rgb(2 132 199 / 0.1) 75%,
    rgb(124 58 237 / 0.1) 100%
  );
  color: var(--md-sys-color-on-surface);
}

:root[data-theme='dark'] .featured-author-detail-label {
  border-color: rgb(192 132 252 / 0.34);
  background: linear-gradient(
    120deg,
    rgb(251 113 133 / 0.16) 0%,
    rgb(251 191 36 / 0.16) 25%,
    rgb(52 211 153 / 0.16) 50%,
    rgb(56 189 248 / 0.16) 75%,
    rgb(192 132 252 / 0.16) 100%
  );
  color: var(--md-sys-color-on-surface);
}

@media (forced-colors: active) {
  .featured-author-detail-label {
    border-color: CanvasText;
    background: Canvas;
    color: CanvasText;
  }
}
</style>

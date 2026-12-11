<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import { useInfiniteScroll } from '../composables/useInfiniteScroll'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MIcon,
  MIconButton,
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
import type { CommentItem, DynamicPostItem } from '../types'
import { formatBytes, formatDateTime } from '../utils/format'
import InfiniteScrollFooter from './InfiniteScrollFooter.vue'
import ReportDialog from './ReportDialog.vue'

const props = withDefaults(
  defineProps<{
    post: DynamicPostItem
    showClose?: boolean
  }>(),
  {
    showClose: true,
  },
)

const emit = defineEmits<{
  close: []
  updated: [post: DynamicPostItem]
  deleted: [id: number]
  share: [post: DynamicPostItem]
  report: [post: DynamicPostItem]
}>()

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

const likeBusy = ref(false)
const isOwnerOrAdmin = computed(
  () => Boolean(auth.user && (auth.user.id === props.post.user_id || auth.isAdmin)),
)
const isActive = computed(() => props.post.status === 'active')

// 内置评论区状态
const commentPageSize = 30
const sort = ref<'hot' | 'latest'>('hot')
const comments = ref<CommentItem[]>([])
const total = ref(0)
const currentPage = ref(1)
const hasMore = ref(true)
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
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

function openAuthorProfile(userId?: number) {
  if (!userId) return
  router.push(`/users/${userId}`)
}

function openMaterialDetail() {
  if (!props.post.material || !props.post.material.available) return
  router.push({ path: '/', query: { material: String(props.post.material.id) } })
}

async function handleToggleLike() {
  if (!isActive.value || likeBusy.value) return
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再点赞')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  likeBusy.value = true
  try {
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      `/api/dynamics/${props.post.id}/like`,
      { method: 'POST' },
    )
    emit('updated', {
      ...props.post,
      liked_by_me: res.liked,
      like_count: res.like_count,
    })
  } catch (e) {
    snackbar.error((e as Error).message || '点赞操作失败')
  } finally {
    likeBusy.value = false
  }
}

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
  commentGen += 1
  commentController?.abort()
  commentController = null
  currentPage.value = 1
  hasMore.value = true
  loadingMore.value = false
  loadMoreError.value = ''

  if (!isActive.value) {
    comments.value = []
    total.value = 0
    hasMore.value = false
    loading.value = false
    return
  }

  const gen = commentGen
  const controller = new AbortController()
  commentController = controller
  loading.value = true
  error.value = ''
  try {
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(
      `/api/dynamics/${props.post.id}/comments?sort=${sort.value}&page=1&page_size=${commentPageSize}`,
      { signal: controller.signal },
    )
    if (gen !== commentGen) return
    comments.value = res.items
    total.value = res.total
    hasMore.value = res.items.length >= commentPageSize && comments.value.length < res.total
    expandedReplies.value = {}
  } catch (e) {
    if (isAbortError(e) || gen !== commentGen) return
    error.value = (e as Error).message || '加载评论失败'
  } finally {
    if (gen === commentGen) {
      loading.value = false
      commentController = null
    }
  }
}

async function loadMoreComments() {
  if (!isActive.value || loading.value || loadingMore.value || !hasMore.value) return
  const gen = commentGen
  const nextPage = currentPage.value + 1
  loadingMore.value = true
  loadMoreError.value = ''
  commentController?.abort()
  const controller = new AbortController()
  commentController = controller

  try {
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(
      `/api/dynamics/${props.post.id}/comments?sort=${sort.value}&page=${nextPage}&page_size=${commentPageSize}`,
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
      isActive.value &&
      !loading.value &&
      !loadingMore.value &&
      hasMore.value &&
      !loadMoreError.value,
  ),
  root: () => footerRef.value?.$el?.closest('section, #main-content') ?? null,
})

onUnmounted(() => {
  commentController?.abort()
  commentController = null
})

watch(
  () => [props.post.id, props.post.status, sort.value] as const,
  () => {
    replyTarget.value = null
    reportingComment.value = null
    void loadComments()
  },
  { immediate: true },
)

function requireLogin(): boolean {
  if (auth.isLoggedIn) return true
  snackbar.show('登录后即可参与评论互动')
  router.push({ path: '/auth', query: { redirect: route.fullPath } })
  return false
}

function requireVerifiedForComment(): boolean {
  if (!requireLogin()) return false
  if (auth.user?.is_banned) {
    snackbar.error('你的账号已被禁言，暂时无法发表评论')
    return false
  }
  if (!auth.user?.is_verified) {
    snackbar.show('发表评论需要先完成校园身份认证，点赞与举报可正常使用')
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
  if (!isActive.value || !requireVerifiedForComment()) return
  const content = draft.value.trim()
  if (!content) return
  submitting.value = true
  try {
    const res = await apiRequest<{ item: CommentItem }>(
      `/api/dynamics/${props.post.id}/comments`,
      {
        method: 'POST',
        body: JSON.stringify({
          content,
          parent_id: replyTarget.value?.parentId,
        }),
      },
    )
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
      emit('updated', {
        ...props.post,
        comment_count: (props.post.comment_count || 0) + 1,
      })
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
      `/api/dynamic-comments/${root.id}/replies?page=1&page_size=50`,
    )
    expandedReplies.value[root.id] = res.items
  } catch (e) {
    snackbar.error((e as Error).message || '加载回复失败')
  } finally {
    loadingReplies.value[root.id] = false
  }
}

async function toggleCommentLike(item: CommentItem) {
  if (!requireLogin()) return
  try {
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      `/api/dynamic-comments/${item.id}/like`,
      { method: 'POST' },
    )
    item.liked_by_me = res.liked
    item.like_count = res.like_count
  } catch (e) {
    snackbar.error((e as Error).message || '点赞失败')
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
  if (!requireLogin()) return
  reportingComment.value = item
}

async function deleteComment(item: CommentItem, root?: CommentItem) {
  try {
    await apiRequest(`/api/dynamic-comments/${item.id}`, { method: 'DELETE' })
    if (!root) {
      const removedCount = 1 + item.reply_count
      comments.value = comments.value.filter((c) => c.id !== item.id)
      total.value = Math.max(0, total.value - 1)
      emit('updated', {
        ...props.post,
        comment_count: Math.max(0, (props.post.comment_count || 0) - removedCount),
      })
    } else {
      root.reply_count = Math.max(0, root.reply_count - 1)
      if (expandedReplies.value[root.id]) {
        expandedReplies.value[root.id] = expandedReplies.value[root.id]!.filter((r) => r.id !== item.id)
      }
      if (root.preview_replies) {
        root.preview_replies = root.preview_replies.filter((r) => r.id !== item.id)
      }
      emit('updated', {
        ...props.post,
        comment_count: Math.max(0, (props.post.comment_count || 0) - 1),
      })
    }
    snackbar.show('评论已删除')
  } catch (e) {
    snackbar.error((e as Error).message || '删除失败')
  }
}

function visibleReplies(root: CommentItem): CommentItem[] {
  return expandedReplies.value[root.id] ?? root.preview_replies ?? []
}
</script>

<template>
  <MCard variant="outlined" padding="lg" bare-mobile class="flex flex-col space-y-4">
    <!-- 顶部作者与关闭按钮 -->
    <div class="flex items-start justify-between gap-3">
      <div class="flex min-w-0 items-center gap-3">
        <button
          type="button"
          class="shrink-0 cursor-pointer rounded-full transition-opacity hover:opacity-85"
          @click="openAuthorProfile(post.user_id)"
        >
          <MAvatar :src="resolveApiUrl(post.user_avatar_url)" :name="post.user_nickname" size="m" />
        </button>

        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              class="cursor-pointer truncate typescale-title-md font-semibold text-on-surface hover:text-primary hover:underline"
              @click="openAuthorProfile(post.user_id)"
            >
              {{ post.user_nickname }}
            </button>
            <MStatusPill
              icon-only
              :badge="post.user_badge_kind"
              :label="post.user_badge"
              :role="post.user_role"
            />
          </div>
          <p class="typescale-label-sm text-on-surface-variant">
            {{ formatDateTime(post.created_at) }}
          </p>
        </div>
      </div>

      <div class="flex shrink-0 items-center gap-1">
        <MTooltip v-if="isOwnerOrAdmin" text="删除动态" placement="top">
          <MIconButton
            icon="delete_outline"
            size="xs"
            tone="error"
            aria-label="删除动态"
            @click="emit('deleted', post.id)"
          />
        </MTooltip>
        <MTooltip v-else-if="isActive" text="举报动态" placement="top">
          <MIconButton
            icon="flag"
            size="xs"
            aria-label="举报动态"
            @click="emit('report', post)"
          />
        </MTooltip>
        <MTooltip v-if="showClose" text="关闭详情" placement="top">
          <MIconButton
            icon="close"
            size="s"
            aria-label="关闭动态详情"
            @click="emit('close')"
          />
        </MTooltip>
      </div>
    </div>

    <!-- 临时隐藏横幅 -->
    <MBanner
      v-if="post.status === 'hidden'"
      tone="warning"
      :title="post.moderation_source === 'admin_manual' ? '当前仅自己可见 · 管理员临时隐藏' : '当前仅自己可见 · 审核中'"
    >
      {{ post.hidden_reason || '该动态当前已暂停对其他用户公开展示，如需恢复可联系管理员或前往账号安全申诉。' }}
    </MBanner>

    <!-- 正文 -->
    <p class="whitespace-pre-wrap break-words typescale-body-lg leading-relaxed text-on-surface">
      {{ post.content }}
    </p>

    <!-- 话题标签 -->
    <div v-if="post.tags && post.tags.length > 0" class="flex flex-wrap gap-1.5">
      <MTag
        v-for="tag in post.tags"
        :key="tag"
        :label="`# ${tag}`"
        tone="secondary"
      />
    </div>

    <!-- 关联资料卡片 -->
    <div
      v-if="post.material && post.material.available"
      class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-outline-variant/60 bg-surface-container-low px-3.5 py-2.5"
    >
      <div class="flex min-w-0 flex-1 items-center gap-2.5">
        <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/12 text-primary">
          <MIcon name="description" :size="20" />
        </span>
        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-1.5">
            <MTag v-if="post.material.is_outdated" label="已过时" tone="warning" icon="history" />
            <p class="truncate typescale-label-lg font-medium text-on-surface">
              {{ post.material.title }}
            </p>
          </div>
          <p class="truncate typescale-label-sm text-on-surface-variant">
            {{ post.material.major_name }} · {{ post.material.course_name }} ·
            {{ post.material.file_ext.toUpperCase() }} · {{ formatBytes(post.material.file_size) }}
          </p>
        </div>
      </div>

      <MButton variant="tonal" size="xs" icon="open_in_new" @click="openMaterialDetail">
        查看资料
      </MButton>
    </div>

    <div
      v-else-if="post.material_unavailable"
      class="flex items-center gap-2 rounded-xl border border-outline-variant/40 bg-surface-container-low/60 px-3.5 py-2 typescale-body-sm text-on-surface-variant"
    >
      <MIcon name="info" :size="16" class="shrink-0" />
      <span>关联资料暂不可用（可能已被作者删除或管理员下线）</span>
    </div>

    <!-- 互动栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2 border-y border-outline-variant/40 py-2.5">
      <div class="flex items-center gap-1.5">
        <MButton
          :variant="post.liked_by_me ? 'tonal' : 'text'"
          size="s"
          :tone="post.liked_by_me ? 'error' : undefined"
          icon="favorite"
          :loading="likeBusy"
          :disabled="!isActive"
          @click="handleToggleLike"
        >
          {{ post.like_count || 0 }}
        </MButton>

        <span class="inline-flex items-center gap-1.5 px-2.5 typescale-label-lg text-on-surface-variant">
          <MIcon name="chat_bubble_outline" :size="18" />
          <span>评论 ({{ post.comment_count || 0 }})</span>
        </span>

        <MButton
          variant="text"
          size="s"
          icon="share"
          :disabled="!isActive"
          @click="emit('share', post)"
        >
          分享 ({{ post.share_count || 0 }})
        </MButton>
      </div>
    </div>

    <!-- 内置底部评论区（仅进入详情可见与可评论） -->
    <section v-if="isActive" class="space-y-3 pb-20 md:pb-0">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="typescale-title-sm font-medium text-on-surface">
          全部评论 ({{ total ?? comments.length }})
        </h3>
        <MSegmentedButton
          v-model="sort"
          :items="[
            { value: 'hot', label: '按热度' },
            { value: 'latest', label: '按时间' },
          ]"
          density="compact"
        />
      </div>

      <div v-if="loading" class="flex justify-center py-8">
        <MProgressCircular indeterminate />
      </div>

      <MBanner v-else-if="error" tone="error" title="加载失败">
        {{ error }}
      </MBanner>

      <div
        v-else-if="comments.length === 0"
        class="flex flex-col items-center justify-center py-8 text-center text-on-surface-variant"
      >
        <MIcon name="chat_bubble_outline" :size="32" class="mb-2 opacity-60" />
        <p class="typescale-title-sm text-on-surface">还没有人评论</p>
        <p class="mt-1 typescale-body-sm">快来抢沙发，聊聊你的看法吧</p>
      </div>

      <div v-else class="space-y-2.5">
        <div
          v-for="item in comments"
          :key="item.id"
          class="rounded-2xl border border-outline-variant/70 bg-surface-container-lowest p-3 transition-colors"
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
                    tone="neutral"
                    icon="reply"
                    @click="startReply(item.id, item)"
                  >
                    回复
                  </MButton>
                </div>

                <div class="flex shrink-0 items-center gap-0.5">
                  <MIconButton
                    icon="share"
                    size="xs"
                    aria-label="分享评论"
                    @click="catalog.requestShareComment(item)"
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
                  class="rounded-lg p-1.5"
                >
                  <div class="flex flex-wrap items-center gap-1 typescale-label-md">
                    <button
                      v-if="reply.user_avatar_url"
                      type="button"
                      class="shrink-0 cursor-pointer rounded-full transition-opacity hover:opacity-85"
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
                        tone="neutral"
                        icon="reply"
                        @click="startReply(item.id, reply)"
                      >
                        回复
                      </MButton>
                    </div>
                    <div class="flex shrink-0 items-center gap-0.5">
                      <MIconButton
                        icon="share"
                        size="xs"
                        aria-label="分享回复"
                        @click="catalog.requestShareComment(reply)"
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
          v-if="!loading && !error && comments.length > 0"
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

      <!-- 底部评论输入区（移动端悬浮置底、输入框往下至屏幕底部羽化渐变；桌面端随详情流置底） -->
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
            <span>完成校园身份认证后即可发表评论（可正常点赞和举报）</span>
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
    </section>

    <ReportDialog
      :comment="reportingComment"
      comment-kind="dynamic"
      @close="reportingComment = null"
      @submitted="snackbar.show('评论举报已提交，感谢反馈')"
    />
  </MCard>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import { useInfiniteScroll } from '../composables/useInfiniteScroll'
import InfiniteScrollFooter from './InfiniteScrollFooter.vue'
import ReportDialog from './ReportDialog.vue'
import {
  MAvatar,
  MBanner,
  MButton,
  MIcon,
  MIconButton,
  MProgressCircular,
  MStatusPill,
  MTag,
  isAbortError,
  useBackHandler,
  useSnackbar,
} from '../m3'
import { STATE_LAYER } from '../m3/tones'
import { useAuthStore } from '../stores/auth'
import type { CommentItem, DynamicPostItem, Material } from '../types'
import { formatDateTime } from '../utils/format'

const props = defineProps<{
  open: boolean
  material?: Material | null
  dynamic?: DynamicPostItem | null
  highlightCommentId?: number | null
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  'update:dragY': [value: number]
  'update:dragging': [value: boolean]
  commentCountChanged: [materialId: number, delta: number]
  dynamicCommentCountChanged: [dynamicId: number, delta: number]
  shareComment: [comment: CommentItem]
}>()

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const snackbar = useSnackbar()

const sort = ref<'hot' | 'latest'>('hot')
const sortPopoverRef = ref<HTMLElement | null>(null)
const sortPopoverOpen = ref(false)

function onSortPopoverToggle(event: Event) {
  sortPopoverOpen.value = (event as ToggleEvent).newState === 'open'
}

useBackHandler({
  active: () => props.open && sortPopoverOpen.value,
  onBack: () => {
    try {
      sortPopoverRef.value?.hidePopover?.()
    } catch {
      // ignore if already closed
    }
    sortPopoverOpen.value = false
  },
})
const commentPageSize = 30
const comments = ref<CommentItem[]>([])
const total = ref(0)
const currentPage = ref(1)
const hasMore = ref(true)
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
const loadMoreError = ref('')
const commentListRef = ref<HTMLElement | null>(null)
const footerRef = ref<InstanceType<typeof InfiniteScrollFooter> | null>(null)
const sentinelEl = computed(() => footerRef.value?.sentinelRef ?? null)

const replyTarget = ref<{ rootId: number; parentId: number; nickname: string } | null>(null)
const draft = ref('')
const submitting = ref(false)

function goToUserSpace(userId?: number) {
  if (!userId) return
  emit('update:open', false)
  router.push(`/users/${userId}`)
}

const composerRef = ref<HTMLElement | null>(null)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const sendWrapRef = ref<HTMLElement | null>(null)
const isMultiline = ref(false)
let measureCanvas: CanvasRenderingContext2D | null = null

const expandedReplies = ref<Record<number, CommentItem[]>>({})
const loadingReplies = ref<Record<number, boolean>>({})
const reportingComment = ref<CommentItem | null>(null)

const sortOptions = [
  { value: 'hot' as const, label: '按热度', desc: '点赞与回复多的评论优先' },
  { value: 'latest' as const, label: '按时间', desc: '最新发表的评论优先' },
]

const currentSortLabel = computed(() =>
  sort.value === 'hot' ? '按热度' : '按时间',
)

const isDynamic = computed(() => Boolean(props.dynamic))
const activeTarget = computed(() => props.dynamic || props.material || null)

const sheetTitle = computed(() =>
  activeTarget.value ? `评论区 (${activeTarget.value.comment_count})` : '评论区',
)

const targetSubtitle = computed(() => {
  if (props.material) return props.material.title
  if (props.dynamic) return props.dynamic.content
  return ''
})

function emitCommentCountDelta(delta: number) {
  if (props.dynamic) {
    emit('dynamicCommentCountChanged', props.dynamic.id, delta)
  } else if (props.material) {
    emit('commentCountChanged', props.material.id, delta)
  }
}

function selectSort(value: 'hot' | 'latest') {
  sort.value = value
  sortPopoverRef.value?.hidePopover?.()
}

/* -------------------------------------------------- 移动端 Bottom Sheet 跟手拖拽 */
let dragStartY = 0
let dragStartTime = 0
let activeDragY = 0
let isDragging = false

function onHandlePointerDown(event: PointerEvent) {
  if (window.matchMedia('(min-width: 840px)').matches) return
  if (event.button !== 0 && event.pointerType === 'mouse') return
  const target = event.currentTarget as HTMLElement | null
  target?.setPointerCapture?.(event.pointerId)
  isDragging = true
  dragStartY = event.clientY
  dragStartTime = performance.now()
  activeDragY = 0
  emit('update:dragging', true)
}

function onHandlePointerMove(event: PointerEvent) {
  if (!isDragging) return
  const raw = event.clientY - dragStartY
  // 初始即最高，向上拉给轻微阻尼，向下拉 1:1 实时跟手
  activeDragY = raw < 0 ? raw * 0.15 : raw
  emit('update:dragY', activeDragY)
}

function onHandlePointerEnd(event: PointerEvent) {
  if (!isDragging) return
  isDragging = false
  emit('update:dragging', false)

  const elapsed = Math.max(1, performance.now() - dragStartTime)
  const rawDelta = event.clientY - dragStartY
  const velocity = rawDelta / elapsed

  if (rawDelta > 110 || velocity > 0.55) {
    emit('update:dragY', 0)
    emit('update:open', false)
    return
  }

  emit('update:dragY', 0)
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

function buildCommentEndpoint(targetPage: number): string {
  if (!activeTarget.value) return ''
  return isDynamic.value
    ? `/api/dynamics/${activeTarget.value.id}/comments?sort=${sort.value}&page=${targetPage}&page_size=${commentPageSize}`
    : `/api/materials/${activeTarget.value.id}/comments?sort=${sort.value}&page=${targetPage}&page_size=${commentPageSize}`
}

async function loadComments() {
  if (!activeTarget.value) return
  commentGen += 1
  commentController?.abort()
  commentController = null
  currentPage.value = 1
  hasMore.value = true
  loading.value = true
  loadingMore.value = false
  error.value = ''
  loadMoreError.value = ''

  const gen = commentGen
  const controller = new AbortController()
  commentController = controller

  try {
    const endpoint = buildCommentEndpoint(1)
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(endpoint, {
      signal: controller.signal,
    })
    if (gen !== commentGen) return
    comments.value = res.items
    total.value = res.total
    hasMore.value = res.items.length >= commentPageSize && comments.value.length < res.total
    expandedReplies.value = {}
    if (props.highlightCommentId) {
      const visible = comments.value.some(
        (c) =>
          c.id === props.highlightCommentId ||
          c.preview_replies?.some((r) => r.id === props.highlightCommentId),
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
    error.value = (e as Error).message || '加载评论失败'
  } finally {
    if (gen === commentGen) {
      loading.value = false
      commentController = null
    }
  }
}

async function loadMoreComments() {
  if (!activeTarget.value || loading.value || loadingMore.value || !hasMore.value) return
  const gen = commentGen
  const nextPage = currentPage.value + 1
  loadingMore.value = true
  loadMoreError.value = ''
  commentController?.abort()
  const controller = new AbortController()
  commentController = controller

  try {
    const endpoint = buildCommentEndpoint(nextPage)
    const res = await apiRequest<{ items: CommentItem[]; total: number }>(endpoint, {
      signal: controller.signal,
    })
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
      props.open &&
      Boolean(activeTarget.value) &&
      !loading.value &&
      !loadingMore.value &&
      hasMore.value &&
      !loadMoreError.value,
  ),
  root: commentListRef,
})

onUnmounted(() => {
  commentController?.abort()
  commentController = null
})

watch(
  () => [props.open, props.material?.id, props.dynamic?.id, sort.value],
  () => {
    if (!props.open) {
      reportingComment.value = null
      return
    }
    if (props.open && activeTarget.value) {
      replyTarget.value = null
      loadComments()
      nextTick(() => syncComposerLayout())
    }
  },
)

function requireLogin(): boolean {
  if (auth.isLoggedIn) return true
  snackbar.show('登录后即可参与评论互动')
  emit('update:open', false)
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
    snackbar.show('发表评论需要先完成校园身份认证，点赞/收藏/举报可正常使用')
    return false
  }
  return true
}

function goVerify() {
  emit('update:open', false)
  router.push('/profile')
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
  if (!activeTarget.value || !requireVerifiedForComment()) return
  const content = draft.value.trim()
  if (!content) return
  submitting.value = true
  try {
    const endpoint = isDynamic.value
      ? `/api/dynamics/${activeTarget.value.id}/comments`
      : `/api/materials/${activeTarget.value.id}/comments`
    const res = await apiRequest<{ item: CommentItem }>(
      endpoint,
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
      emitCommentCountDelta(1)
    }
    draft.value = ''
    replyTarget.value = null
    snackbar.show(isHidden ? '评论已提交，因审核结果格式异常暂仅自己可见，等待管理员复核' : '评论已发布')
  } catch (e) {
    snackbar.error((e as Error).message || '发表评论失败')
  } finally {
    submitting.value = false
  }
}

async function loadAllReplies(root: CommentItem) {
  loadingReplies.value[root.id] = true
  try {
    const endpoint = isDynamic.value
      ? `/api/dynamic-comments/${root.id}/replies?page=1&page_size=50`
      : `/api/comments/${root.id}/replies?page=1&page_size=50`
    const res = await apiRequest<{ items: CommentItem[] }>(endpoint)
    expandedReplies.value[root.id] = res.items
  } catch (e) {
    snackbar.error((e as Error).message || '加载回复失败')
  } finally {
    loadingReplies.value[root.id] = false
  }
}

async function toggleLike(item: CommentItem) {
  if (!requireLogin()) return
  try {
    const endpoint = isDynamic.value
      ? `/api/dynamic-comments/${item.id}/like`
      : `/api/comments/${item.id}/like`
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      endpoint,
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
    const endpoint = isDynamic.value
      ? `/api/dynamic-comments/${item.id}`
      : `/api/comments/${item.id}`
    await apiRequest(endpoint, { method: 'DELETE' })
    if (!root) {
      const removedCount = 1 + item.reply_count
      comments.value = comments.value.filter((c) => c.id !== item.id)
      total.value = Math.max(0, total.value - 1)
      emitCommentCountDelta(-removedCount)
    } else {
      root.reply_count = Math.max(0, root.reply_count - 1)
      if (expandedReplies.value[root.id]) {
        expandedReplies.value[root.id] = expandedReplies.value[root.id]!.filter((r) => r.id !== item.id)
      }
      if (root.preview_replies) {
        root.preview_replies = root.preview_replies.filter((r) => r.id !== item.id)
      }
      emitCommentCountDelta(-1)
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
  <div class="flex h-full flex-col">
    <!-- 移动端 Bottom Sheet 拖拽把手（跟手交互） -->
    <div
      class="flex shrink-0 cursor-grab touch-none items-center justify-center pt-2.5 pb-1 select-none active:cursor-grabbing md:hidden"
      aria-label="拖动调整或关闭评论区"
      @pointerdown="onHandlePointerDown"
      @pointermove="onHandlePointerMove"
      @pointerup="onHandlePointerEnd"
      @pointercancel="onHandlePointerEnd"
    >
      <span class="h-1.5 w-10 rounded-full bg-on-surface-variant/35" />
    </div>

    <!-- 顶部栏：居左关闭按钮 + 标题 + 排序浮层选择卡片触发器 -->
    <div class="flex h-12 shrink-0 items-center justify-between gap-2 px-3 md:h-16">
      <div class="flex min-w-0 items-center gap-1.5">
        <MIconButton
          icon="close"
          size="s"
          aria-label="关闭评论区"
          @click="emit('update:open', false)"
        />
        <h2 class="min-w-0 truncate typescale-title-md font-medium text-on-surface">
          {{ sheetTitle }}
        </h2>
      </div>

      <button
        type="button"
        popovertarget="comment-sort-popover"
        :class="[
          'comment-sort-trigger inline-flex h-8 shrink-0 cursor-pointer items-center gap-1 rounded-full border border-outline-variant/70 bg-surface-container px-2.5 typescale-label-md text-on-surface select-none',
          'transition-colors spring-effects-fast',
          STATE_LAYER,
          'after:rounded-full',
        ]"
      >
        <MIcon name="filter_list" :size="16" class="text-primary" />
        <span>{{ currentSortLabel }}</span>
        <MIcon name="expand_more" :size="16" class="text-on-surface-variant" />
      </button>
    </div>

    <!-- 排序选择浮层卡片 -->
    <div
      id="comment-sort-popover"
      ref="sortPopoverRef"
      popover="auto"
      class="comment-sort-popover w-52 rounded-2xl border border-outline-variant/60 bg-surface-container p-1.5 text-on-surface shadow-lg"
      @toggle="onSortPopoverToggle"
    >
      <button
        v-for="opt in sortOptions"
        :key="opt.value"
        type="button"
        :class="[
          'flex w-full cursor-pointer items-center gap-2.5 rounded-xl px-3 py-2 text-left transition-colors spring-effects-fast',
          sort === opt.value
            ? 'bg-secondary-container text-on-secondary-container'
            : 'text-on-surface hover:bg-on-surface/8',
        ]"
        @click="selectSort(opt.value)"
      >
        <MIcon
          :name="sort === opt.value ? 'check' : 'schedule'"
          :size="16"
          :class="sort === opt.value ? 'text-primary' : 'opacity-0'"
        />
        <div class="min-w-0 flex-1">
          <p class="typescale-label-lg font-medium">{{ opt.label }}</p>
          <p class="typescale-label-sm text-on-surface-variant">{{ opt.desc }}</p>
        </div>
      </button>
    </div>

    <div v-if="activeTarget" class="flex min-h-0 flex-1 flex-col gap-2.5 px-3 pb-3">
      <p class="truncate px-1 typescale-body-sm font-medium text-on-surface-variant">
        {{ targetSubtitle }}
      </p>

      <div ref="commentListRef" class="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain pr-1">
        <div v-if="loading" class="flex justify-center py-10">
          <MProgressCircular indeterminate />
        </div>

        <MBanner v-else-if="error" tone="error" title="加载失败">
          {{ error }}
        </MBanner>

        <div
          v-else-if="comments.length === 0"
          class="flex flex-col items-center justify-center py-12 text-center text-on-surface-variant"
        >
          <MIcon name="chat_bubble_outline" :size="36" class="mb-2 opacity-60" />
          <p class="typescale-title-sm text-on-surface">还没有人评论</p>
          <p class="mt-1 typescale-body-sm">快来抢沙发，分享这份资料的使用感受或勘误吧</p>
        </div>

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
              @click="goToUserSpace(item.user_id)"
            >
              <MAvatar :src="resolveApiUrl(item.user_avatar_url)" :name="item.user_nickname" size="s" />
            </button>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  class="min-w-0 cursor-pointer truncate typescale-label-lg text-on-surface hover:text-primary hover:underline"
                  @click="goToUserSpace(item.user_id)"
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
                    @click="toggleLike(item)"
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
                    @click="emit('shareComment', item)"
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
                      @click="goToUserSpace(reply.user_id)"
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
                      @click="goToUserSpace(reply.user_id)"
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
                        @click="goToUserSpace(reply.reply_to_user_id)"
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
                        @click="toggleLike(reply)"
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
                        @click="emit('shareComment', reply)"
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

      <!-- 底部输入区（无上方分割线；发送按钮内置于输入框右侧；多行时自动上下换行） -->
      <div class="space-y-2 pt-1 pb-[env(safe-area-inset-bottom)]">
        <div
          v-if="auth.isLoggedIn && !auth.user?.is_verified"
          class="flex items-center justify-between gap-2 rounded-2xl border border-outline-variant/70 bg-surface-container px-3.5 py-2.5 typescale-body-sm text-on-surface-variant"
        >
          <span>完成校园身份认证后即可发表评论（可正常点赞、收藏和举报）</span>
          <MButton variant="tonal" size="xs" @click="goVerify">去认证</MButton>
        </div>

        <template v-else>
        <div
          v-if="replyTarget"
          class="flex items-center justify-between rounded-xl bg-surface-container px-3 py-1.5 typescale-label-md text-on-surface-variant"
        >
          <span>正在回复 <strong class="text-primary">@{{ replyTarget.nickname }}</strong></span>
          <MButton variant="text" size="xs" @click="replyTarget = null">取消</MButton>
        </div>

        <div
          ref="composerRef"
          :class="[
            'flex cursor-text gap-2 rounded-2xl border border-outline-variant bg-surface-container px-3 py-1.5 transition-[border-color,box-shadow] spring-effects-fast focus-within:border-primary focus-within:shadow-[inset_0_0_0_1px_var(--md-sys-color-primary)]',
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
          <div
            ref="sendWrapRef"
            :class="['shrink-0', isMultiline ? 'flex justify-end' : '']"
          >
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
        </template>
      </div>
    </div>

    <ReportDialog
      :comment="reportingComment"
      :comment-kind="isDynamic ? 'dynamic' : 'material'"
      @close="reportingComment = null"
      @submitted="snackbar.show('评论举报已提交，感谢反馈')"
    />
  </div>
</template>

<style scoped>
.comment-sort-trigger {
  anchor-name: --comment-sort-trigger;
}

.comment-sort-popover {
  opacity: 0;
  transition-property: opacity, transform, display, overlay;
  transition-duration: 0.18s;
  transition-timing-function: ease-out;
  transition-behavior: allow-discrete;
}

@media (prefers-reduced-motion: no-preference) {
  .comment-sort-popover {
    transform: translateY(-4px) scale(0.97);
  }
}

.comment-sort-popover:popover-open {
  opacity: 1;
}

@starting-style {
  .comment-sort-popover:popover-open {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: no-preference) {
  .comment-sort-popover:popover-open {
    transform: translateY(0) scale(1);
  }

  @starting-style {
    .comment-sort-popover:popover-open {
      transform: translateY(-4px) scale(0.97);
    }
  }
}

@supports (position-area: block-end) {
  .comment-sort-popover {
    position-anchor: --comment-sort-trigger;
    inset: auto;
    margin: 0;
    margin-block-start: 6px;
    position-area: block-end span-inline-start;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
  }
}

@supports not (position-area: block-end) {
  .comment-sort-popover {
    position: fixed;
    inset: auto;
    top: 4rem;
    right: 1rem;
    margin: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .comment-sort-popover {
    transition-duration: 0.1s;
  }
}
</style>

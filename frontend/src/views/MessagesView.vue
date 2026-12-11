<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest } from '../api/client'
import InfiniteScrollFooter from '../components/InfiniteScrollFooter.vue'
import { useInfiniteScroll } from '../composables/useInfiniteScroll'
import {
  MBanner,
  MButton,
  MCard,
  MEmptyState,
  MIcon,
  MIconButton,
  MLoadingIndicator,
  MTag,
  MTooltip,
  isAbortError,
  useSnackbar,
  type IconName,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import { useNotificationStore } from '../stores/notifications'
import type { Announcement, AnnouncementLevel, NotificationCategory, NotificationItem } from '../types'
import { formatDateTime } from '../utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const notifStore = useNotificationStore()
const snackbar = useSnackbar()

type ActiveTab = 'inbox' | 'announcements'

// 由顶栏控制的筛选与分页参数（与 route.query 同步）
const activeTab = computed<ActiveTab>(() => {
  if (route.query.tab === 'announcements') return 'announcements'
  if (route.query.tab === 'inbox') return 'inbox'
  return auth.isLoggedIn ? 'inbox' : 'announcements'
})
const notifCategory = computed<'all' | NotificationCategory>(() => {
  const raw = typeof route.query.category === 'string' ? route.query.category : ''
  if (raw === 'featured' || raw === 'interaction' || raw === 'moderation' || raw === 'system') {
    return raw
  }
  return 'all'
})
const unreadOnly = computed(() => route.query.unread === '1')
const selectedId = computed<number | null>(() => {
  const n = Number(route.query.id)
  return Number.isInteger(n) && n > 0 ? n : null
})
const isDetailMode = computed(() => selectedId.value !== null)

function setQuery(patch: Record<string, string | null | undefined>) {
  const merged: Record<string, unknown> = { ...route.query, ...patch }
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(merged)) {
    if (value === null || value === undefined || value === '') continue
    next[key] = String(value)
  }
  router.replace({ path: '/messages', query: next })
}

// --- 站内信 ---
const notifPageSize = 20
const notifPage = ref(1)
const notifTotal = ref(0)
const notifHasMore = ref(true)
const notifications = ref<NotificationItem[]>([])
const notifLoading = ref(false)
const notifLoadingMore = ref(false)
const notifError = ref('')
const notifLoadMoreError = ref('')

// --- 平台公告 ---
const annPageSize = 20
const annPage = ref(1)
const annTotal = ref(0)
const annHasMore = ref(true)
const announcements = ref<Announcement[]>([])
const annLoading = ref(false)
const annLoadingMore = ref(false)
const annError = ref('')
const annLoadMoreError = ref('')

const leftListRef = ref<HTMLElement | null>(null)
const gridFooterRef = ref<InstanceType<typeof InfiniteScrollFooter> | null>(null)
const asideFooterRef = ref<InstanceType<typeof InfiniteScrollFooter> | null>(null)
const gridSentinelEl = computed(() => gridFooterRef.value?.sentinelRef ?? null)
const asideSentinelEl = computed(() => asideFooterRef.value?.sentinelRef ?? null)

const loading = computed(() => (activeTab.value === 'inbox' ? notifLoading.value : annLoading.value))
const loadingMore = computed(() =>
  activeTab.value === 'inbox' ? notifLoadingMore.value : annLoadingMore.value,
)
const hasMore = computed(() => (activeTab.value === 'inbox' ? notifHasMore.value : annHasMore.value))
const loadError = computed(() => (activeTab.value === 'inbox' ? notifError.value : annError.value))
const loadMoreError = computed(() =>
  activeTab.value === 'inbox' ? notifLoadMoreError.value : annLoadMoreError.value,
)
const hasItems = computed(() =>
  activeTab.value === 'inbox' ? orderedNotifications.value.length > 0 : orderedAnnouncements.value.length > 0,
)

const selectedNotification = computed<NotificationItem | null>(() => {
  if (activeTab.value !== 'inbox' || !selectedId.value) return null
  return notifications.value.find((n) => n.id === selectedId.value) ?? null
})

const selectedAnnouncement = ref<Announcement | null>(null)
const annDetailLoading = ref(false)

const orderedNotifications = computed(() => {
  if (!selectedId.value) return notifications.value
  const active = notifications.value.find((n) => n.id === selectedId.value)
  if (!active) return notifications.value
  return [active, ...notifications.value.filter((n) => n.id !== active.id)]
})

const orderedAnnouncements = computed(() => {
  if (!selectedId.value) return announcements.value
  const active = announcements.value.find((a) => a.id === selectedId.value) ?? selectedAnnouncement.value
  if (!active) return announcements.value
  return [active, ...announcements.value.filter((a) => a.id !== active.id)]
})

let notifGen = 0
let notifController: AbortController | null = null
let annGen = 0
let annController: AbortController | null = null

async function fetchNotifications(append = false) {
  if (!auth.isLoggedIn) {
    notifGen += 1
    notifController?.abort()
    notifController = null
    notifications.value = []
    notifTotal.value = 0
    notifPage.value = 1
    notifHasMore.value = false
    notifLoading.value = false
    notifLoadingMore.value = false
    notifLoadMoreError.value = ''
    return
  }

  if (append) {
    if (notifLoading.value || notifLoadingMore.value || !notifHasMore.value) return
    notifLoadingMore.value = true
    notifLoadMoreError.value = ''
  } else {
    notifGen += 1
    notifController?.abort()
    notifController = null
    notifPage.value = 1
    notifHasMore.value = true
    notifLoading.value = true
    notifLoadingMore.value = false
    notifError.value = ''
    notifLoadMoreError.value = ''
  }

  const gen = notifGen
  const targetPage = append ? notifPage.value + 1 : 1
  const controller = new AbortController()
  notifController = controller

  try {
    const params = new URLSearchParams({
      page: String(targetPage),
      page_size: String(notifPageSize),
    })
    if (notifCategory.value !== 'all') params.set('category', notifCategory.value)
    if (unreadOnly.value) params.set('unread_only', 'true')
    const res = await apiRequest<{ items: NotificationItem[]; total: number }>(
      `/api/notifications?${params.toString()}`,
      { signal: controller.signal },
    )
    if (gen !== notifGen) return
    const items = res.items ?? []
    if (append) {
      const existingIds = new Set(notifications.value.map((n) => n.id))
      const appended = items.filter((n) => !existingIds.has(n.id))
      if (appended.length > 0) {
        notifications.value = [...notifications.value, ...appended]
      }
      notifPage.value = targetPage
    } else {
      notifications.value = items
      notifPage.value = 1
    }
    notifTotal.value = res.total ?? 0
    notifHasMore.value = items.length >= notifPageSize && notifications.value.length < notifTotal.value
  } catch (err) {
    if (isAbortError(err) || gen !== notifGen) return
    const msg = (err as Error).message || '加载站内信失败'
    if (append) notifLoadMoreError.value = msg
    else notifError.value = msg
  } finally {
    if (gen === notifGen) {
      notifLoading.value = false
      notifLoadingMore.value = false
      notifController = null
    }
  }
}

async function fetchAnnouncements(append = false) {
  if (append) {
    if (annLoading.value || annLoadingMore.value || !annHasMore.value) return
    annLoadingMore.value = true
    annLoadMoreError.value = ''
  } else {
    annGen += 1
    annController?.abort()
    annController = null
    annPage.value = 1
    annHasMore.value = true
    annLoading.value = true
    annLoadingMore.value = false
    annError.value = ''
    annLoadMoreError.value = ''
  }

  const gen = annGen
  const targetPage = append ? annPage.value + 1 : 1
  const controller = new AbortController()
  annController = controller

  try {
    const params = new URLSearchParams({
      page: String(targetPage),
      page_size: String(annPageSize),
    })
    const res = await apiRequest<{ items: Announcement[]; total: number }>(
      `/api/announcements?${params.toString()}`,
      { skipUnauthorized: true, signal: controller.signal },
    )
    if (gen !== annGen) return
    const items = res.items ?? []
    if (append) {
      const existingIds = new Set(announcements.value.map((a) => a.id))
      const appended = items.filter((a) => !existingIds.has(a.id))
      if (appended.length > 0) {
        announcements.value = [...announcements.value, ...appended]
      }
      annPage.value = targetPage
    } else {
      announcements.value = items
      annPage.value = 1
    }
    annTotal.value = res.total ?? 0
    annHasMore.value = items.length >= annPageSize && announcements.value.length < annTotal.value
  } catch (err) {
    if (isAbortError(err) || gen !== annGen) return
    const msg = (err as Error).message || '加载平台公告失败'
    if (append) annLoadMoreError.value = msg
    else annError.value = msg
  } finally {
    if (gen === annGen) {
      annLoading.value = false
      annLoadingMore.value = false
      annController = null
    }
  }
}

async function loadAnnouncementDetail(id: number) {
  const existing = announcements.value.find((a) => a.id === id)
  if (existing) {
    selectedAnnouncement.value = existing
  }
  annDetailLoading.value = !existing
  try {
    const res = await apiRequest<{ announcement: Announcement }>(`/api/announcements/${id}`, {
      skipUnauthorized: true,
    })
    selectedAnnouncement.value = res.announcement
    if (auth.isLoggedIn && !res.announcement.is_read) {
      await markAnnouncementRead(res.announcement)
    }
  } catch {
    if (!existing) {
      selectedAnnouncement.value = null
      snackbar.error('公告不存在或暂不可见')
      setQuery({ id: null })
    }
  } finally {
    annDetailLoading.value = false
  }
}

function loadActiveTab() {
  if (activeTab.value === 'inbox') {
    void fetchNotifications(false)
  } else {
    void fetchAnnouncements(false)
  }
}

function loadMoreActiveTab() {
  if (activeTab.value === 'inbox') {
    void fetchNotifications(true)
  } else {
    void fetchAnnouncements(true)
  }
}

const infiniteEnabled = computed(
  () => !loading.value && !loadingMore.value && hasMore.value && !loadMoreError.value,
)

useInfiniteScroll({
  sentinelRef: gridSentinelEl,
  onLoadMore: loadMoreActiveTab,
  enabled: infiniteEnabled,
})

useInfiniteScroll({
  sentinelRef: asideSentinelEl,
  onLoadMore: loadMoreActiveTab,
  enabled: infiniteEnabled,
  root: leftListRef,
})

async function markNotificationRead(item: NotificationItem) {
  if (item.is_read) return
  try {
    await apiRequest(`/api/notifications/${item.id}/read`, { method: 'POST' })
    item.is_read = true
    item.read_at = new Date().toISOString()
    void notifStore.fetchSummary()
  } catch {
    // ignore
  }
}

async function markAnnouncementRead(item: Announcement) {
  if (!auth.isLoggedIn || item.is_read) return
  try {
    await apiRequest(`/api/announcements/${item.id}/read`, { method: 'POST' })
    item.is_read = true
    const inList = announcements.value.find((a) => a.id === item.id)
    if (inList) inList.is_read = true
    void notifStore.fetchSummary()
  } catch {
    // ignore
  }
}

async function openNotificationDetail(item: NotificationItem) {
  setQuery({ id: String(item.id) })
  await markNotificationRead(item)
}

async function openAnnouncementDetail(item: Announcement) {
  selectedAnnouncement.value = item
  setQuery({ id: String(item.id) })
  await markAnnouncementRead(item)
}

function closeDetail() {
  selectedAnnouncement.value = null
  setQuery({ id: null })
}

async function deleteNotification(item: NotificationItem) {
  try {
    await apiRequest(`/api/notifications/${item.id}`, { method: 'DELETE' })
    notifications.value = notifications.value.filter((n) => n.id !== item.id)
    notifTotal.value = Math.max(0, notifTotal.value - 1)
    if (selectedId.value === item.id) {
      setQuery({ id: null })
    }
    snackbar.show('已删除该条通知')
    void notifStore.fetchSummary()
  } catch (err) {
    snackbar.error((err as Error).message || '删除失败')
  }
}

function canNavigateTarget(item: NotificationItem): boolean {
  const extra = item.extra || {}
  if (extra.material_id || extra.dynamic_id || extra.user_id) return true
  if (item.type === 'appeal_resolved') return true
  return false
}

async function openNotificationTarget(item: NotificationItem) {
  await markNotificationRead(item)
  const extra = item.extra || {}
  if (extra.material_id) {
    const query: Record<string, string> = { material: String(extra.material_id) }
    if (extra.comment_id) query.comment = String(extra.comment_id)
    void router.push({ path: '/', query })
    return
  }
  if (extra.dynamic_id) {
    void router.push(`/dynamics/${extra.dynamic_id}`)
    return
  }
  if (extra.user_id) {
    void router.push(`/users/${extra.user_id}`)
    return
  }
  if (item.type === 'appeal_resolved') {
    void router.push('/profile/appeals')
  }
}

function notificationIcon(item: NotificationItem): IconName {
  switch (item.type) {
    case 'material_favorited':
    case 'comment_favorited':
      return 'bookmark'
    case 'material_featured':
    case 'user_featured_author':
    case 'user_contributor':
      return 'workspace_premium'
    case 'material_commented':
    case 'comment_replied':
    case 'dynamic_commented':
      return 'reply'
    case 'user_followed':
      return 'person_add'
    case 'report_resolved':
    case 'appeal_resolved':
    case 'moderation_action':
      return 'verified_user'
    default:
      return 'mail'
  }
}

function notificationCategoryLabel(cat: NotificationCategory): string {
  switch (cat) {
    case 'featured':
      return '收藏与精选'
    case 'interaction':
      return '互动'
    case 'moderation':
      return '审核'
    default:
      return '系统'
  }
}

function notificationCategoryTone(cat: NotificationCategory): 'primary' | 'secondary' | 'warning' | 'neutral' {
  switch (cat) {
    case 'featured':
      return 'primary'
    case 'interaction':
      return 'secondary'
    case 'moderation':
      return 'warning'
    default:
      return 'neutral'
  }
}

function levelLabel(level: AnnouncementLevel): string {
  switch (level) {
    case 'important':
      return '重要公告'
    case 'feature':
      return '功能更新'
    default:
      return '平台通知'
  }
}

function levelTone(level: AnnouncementLevel): 'error' | 'primary' | 'neutral' {
  switch (level) {
    case 'important':
      return 'error'
    case 'feature':
      return 'primary'
    default:
      return 'neutral'
  }
}

function handleExternalRefresh() {
  loadActiveTab()
}

watch(
  [activeTab, notifCategory, unreadOnly, () => auth.isLoggedIn],
  () => {
    document.getElementById('main-content')?.scrollTo({ top: 0 })
    loadActiveTab()
  },
)

watch(
  [activeTab, selectedId],
  ([tab, id]) => {
    if (!id) {
      selectedAnnouncement.value = null
      return
    }
    if (tab === 'announcements') {
      void loadAnnouncementDetail(id)
    }
  },
  { immediate: true },
)

onMounted(() => {
  window.addEventListener('nekohub:messages-refresh', handleExternalRefresh)
  loadActiveTab()
  if (auth.isLoggedIn) {
    void notifStore.fetchSummary()
  }
})

onUnmounted(() => {
  notifController?.abort()
  notifController = null
  annController?.abort()
  annController = null
  window.removeEventListener('nekohub:messages-refresh', handleExternalRefresh)
})
</script>

<template>
  <div class="w-full px-4 py-5 sm:px-6">
    <!-- 未登录查看站内信 -->
    <MEmptyState
      v-if="activeTab === 'inbox' && !auth.isLoggedIn"
      icon="inbox"
      title="登录后查看你的站内信"
      description="当你上传的资料被收藏、设为精选，或收到评论与审核通知时，会在这里第一时间提醒你。"
      class="py-16"
    >
      <template #action>
        <div class="flex flex-wrap justify-center gap-2">
          <MButton
            variant="filled"
            icon="login"
            @click="router.push({ name: 'auth', query: { redirect: route.fullPath } })"
          >
            登录 / 注册
          </MButton>
          <MButton
            variant="tonal"
            icon="campaign"
            @click="setQuery({ tab: 'announcements', id: null, page: null })"
          >
            查看平台公告
          </MButton>
        </div>
      </template>
    </MEmptyState>

    <!-- 加载 / 错误 / 空状态 -->
    <div
      v-else-if="loading && (activeTab === 'inbox' ? notifications.length === 0 : announcements.length === 0)"
      class="flex justify-center py-20"
    >
      <MLoadingIndicator :size="36" />
    </div>

    <MBanner v-else-if="loadError" tone="error" title="加载失败">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <span>{{ loadError }}</span>
        <MButton variant="tonal" size="xs" @click="loadActiveTab">重试</MButton>
      </div>
    </MBanner>

    <MEmptyState
      v-else-if="!isDetailMode && (activeTab === 'inbox' ? orderedNotifications.length === 0 : orderedAnnouncements.length === 0)"
      :icon="activeTab === 'inbox' ? 'notifications' : 'campaign'"
      :title="activeTab === 'inbox' ? (unreadOnly ? '没有未读站内信' : '暂无站内信') : '暂无平台公告'"
      :description="activeTab === 'inbox'
        ? (unreadOnly ? '全部通知都已阅读过啦，可在顶栏筛选中关闭「仅看未读」。' : '被收藏、被精选、评论互动与审核结果会出现在这里。')
        : '管理员发布的新公告与维护通知会显示在这里。'"
      class="py-16"
    />

    <!-- 模式一：未进入详情 -> PC 自适应瀑布流（移动端单列，占满宽度，与校园动态一致） -->
    <template v-else-if="!isDetailMode">
      <div
        v-if="activeTab === 'inbox'"
        class="columns-1 gap-4 sm:columns-2 lg:columns-3 xl:columns-4 2xl:columns-5"
      >
        <div
          v-for="item in orderedNotifications"
          :key="item.id"
          class="mb-4 break-inside-avoid"
        >
          <MCard
            :variant="item.is_read ? 'outlined' : 'filled'"
            interactive
            :class="[
              'cursor-pointer p-4 transition-all',
              !item.is_read ? 'border border-primary/35 bg-primary-container/15' : '',
            ]"
            @click="openNotificationDetail(item)"
          >
            <div class="flex items-start gap-3">
              <div
                :class="[
                  'mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl',
                  item.is_read ? 'bg-surface-container-high text-on-surface-variant' : 'bg-primary/15 text-primary',
                ]"
              >
                <MIcon :name="notificationIcon(item)" :size="18" />
              </div>

              <div class="min-w-0 flex-1">
                <div class="flex items-start justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-1.5">
                    <span
                      v-if="!item.is_read"
                      class="inline-block h-2 w-2 shrink-0 rounded-full bg-primary"
                      aria-label="未读"
                    />
                    <h3 class="truncate typescale-title-sm font-medium text-on-surface">
                      {{ item.title }}
                    </h3>
                  </div>
                  <MTag :tone="notificationCategoryTone(item.category)" size="sm" class="shrink-0">
                    {{ notificationCategoryLabel(item.category) }}
                  </MTag>
                </div>

                <p
                  v-if="item.content"
                  class="mt-2 line-clamp-4 whitespace-pre-wrap typescale-body-sm text-on-surface-variant"
                >
                  {{ item.content }}
                </p>

                <div class="mt-3 flex items-center justify-between gap-2">
                  <span class="typescale-label-sm text-on-surface-variant">
                    {{ formatDateTime(item.created_at) }}
                  </span>
                  <div class="flex items-center gap-0.5" @click.stop>
                    <MTooltip v-if="canNavigateTarget(item)" text="查看关联内容">
                      <MIconButton
                        icon="open_in_new"
                        size="xs"
                        aria-label="查看关联内容"
                        @click="openNotificationTarget(item)"
                      />
                    </MTooltip>
                    <MTooltip text="删除通知">
                      <MIconButton
                        icon="delete_outline"
                        size="xs"
                        aria-label="删除通知"
                        @click="deleteNotification(item)"
                      />
                    </MTooltip>
                  </div>
                </div>
              </div>
            </div>
          </MCard>
        </div>
      </div>

      <div
        v-else
        class="columns-1 gap-4 sm:columns-2 lg:columns-3 xl:columns-4 2xl:columns-5"
      >
        <div
          v-for="item in orderedAnnouncements"
          :key="item.id"
          class="mb-4 break-inside-avoid"
        >
          <MCard
            variant="outlined"
            interactive
            :class="[
              'cursor-pointer p-4 transition-all',
              auth.isLoggedIn && !item.is_read ? 'border-primary/45 bg-primary-container/12' : '',
            ]"
            @click="openAnnouncementDetail(item)"
          >
            <div class="flex flex-wrap items-center gap-1.5">
              <span
                v-if="auth.isLoggedIn && !item.is_read"
                class="inline-block h-2 w-2 shrink-0 rounded-full bg-primary"
                aria-label="未读公告"
              />
              <MTag v-if="item.is_pinned" tone="warning" size="sm" icon="push_pin">置顶</MTag>
              <MTag :tone="levelTone(item.level)" size="sm">
                {{ levelLabel(item.level) }}
              </MTag>
            </div>

            <h3 class="mt-2 typescale-title-md font-medium text-on-surface">
              {{ item.title }}
            </h3>
            <p class="mt-2 line-clamp-5 whitespace-pre-wrap typescale-body-sm text-on-surface-variant">
              {{ item.content }}
            </p>
            <div class="mt-3 flex items-center justify-between gap-2 typescale-label-sm text-on-surface-variant">
              <span>{{ formatDateTime(item.published_at || item.created_at) }}</span>
              <span class="inline-flex items-center gap-0.5 text-primary">
                阅读全文
                <MIcon name="chevron_right" :size="16" />
              </span>
            </div>
          </MCard>
        </div>
      </div>

      <InfiniteScrollFooter
        ref="gridFooterRef"
        :has-more="hasMore"
        :loading-more="loadingMore"
        :has-items="hasItems"
        :error="loadMoreError"
        :done-text="activeTab === 'inbox' ? '已加载全部站内信' : '已加载全部公告'"
        @retry="loadMoreActiveTab"
      />
    </template>

    <!-- 模式二：进入详情 -> PC 左列表 + 右详情；移动端仅显示次级详情页 -->
    <div
      v-else
      class="grid grid-cols-1 gap-5 md:grid-cols-[360px_minmax(0,1fr)] lg:grid-cols-[420px_minmax(0,1fr)]"
    >
      <!-- 左侧列表 -->
      <aside
        ref="leftListRef"
        class="-m-1.5 hidden space-y-3 p-1.5 md:block md:max-h-[calc(100dvh-7.5rem)] md:overflow-y-auto md:overscroll-contain"
      >
        <template v-if="activeTab === 'inbox'">
          <MCard
            v-for="item in orderedNotifications"
            :key="item.id"
            :variant="item.is_read ? 'outlined' : 'filled'"
            interactive
            :class="[
              'cursor-pointer p-3.5 transition-all',
              selectedId === item.id ? 'ring-2 ring-primary/60' : '',
              !item.is_read ? 'bg-primary-container/15' : '',
            ]"
            @click="openNotificationDetail(item)"
          >
            <div class="flex items-start gap-2.5">
              <div
                :class="[
                  'mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl',
                  item.is_read ? 'bg-surface-container-high text-on-surface-variant' : 'bg-primary/15 text-primary',
                ]"
              >
                <MIcon :name="notificationIcon(item)" :size="16" />
              </div>
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-1.5">
                  <span v-if="!item.is_read" class="inline-block h-2 w-2 shrink-0 rounded-full bg-primary" />
                  <h4 class="truncate typescale-title-sm font-medium text-on-surface">{{ item.title }}</h4>
                </div>
                <p v-if="item.content" class="mt-1 line-clamp-2 typescale-body-sm text-on-surface-variant">
                  {{ item.content }}
                </p>
                <p class="mt-1.5 typescale-label-sm text-on-surface-variant">
                  {{ formatDateTime(item.created_at) }}
                </p>
              </div>
            </div>
          </MCard>
        </template>

        <template v-else>
          <MCard
            v-for="item in orderedAnnouncements"
            :key="item.id"
            variant="outlined"
            interactive
            :class="[
              'cursor-pointer p-3.5 transition-all',
              selectedId === item.id ? 'ring-2 ring-primary/60' : '',
              auth.isLoggedIn && !item.is_read ? 'bg-primary-container/10' : '',
            ]"
            @click="openAnnouncementDetail(item)"
          >
            <div class="flex flex-wrap items-center gap-1.5">
              <span v-if="auth.isLoggedIn && !item.is_read" class="inline-block h-2 w-2 shrink-0 rounded-full bg-primary" />
              <MTag v-if="item.is_pinned" tone="warning" size="sm" icon="push_pin">置顶</MTag>
              <MTag :tone="levelTone(item.level)" size="sm">{{ levelLabel(item.level) }}</MTag>
            </div>
            <h4 class="mt-1.5 truncate typescale-title-sm font-medium text-on-surface">{{ item.title }}</h4>
            <p class="mt-1 line-clamp-2 typescale-body-sm text-on-surface-variant">{{ item.content }}</p>
            <p class="mt-1.5 typescale-label-sm text-on-surface-variant">
              {{ formatDateTime(item.published_at || item.created_at) }}
            </p>
          </MCard>
        </template>

        <InfiniteScrollFooter
          ref="asideFooterRef"
          compact
          :has-more="hasMore"
          :loading-more="loadingMore"
          :has-items="hasItems"
          :error="loadMoreError"
          :done-text="activeTab === 'inbox' ? '已加载全部站内信' : '已加载全部公告'"
          @retry="loadMoreActiveTab"
        />
      </aside>

      <!-- 右侧详情 -->
      <section class="min-w-0 md:max-h-[calc(100dvh-7.5rem)] md:overflow-y-auto md:overscroll-contain md:pr-1">
        <!-- 站内信详情 -->
        <MCard v-if="activeTab === 'inbox' && selectedNotification" variant="outlined" class="p-5 sm:p-6">
          <div class="flex items-start justify-between gap-3 border-b border-outline-variant/40 pb-4">
            <div class="flex min-w-0 items-start gap-3">
              <div class="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl bg-primary/15 text-primary">
                <MIcon :name="notificationIcon(selectedNotification)" :size="22" />
              </div>
              <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                  <MTag :tone="notificationCategoryTone(selectedNotification.category)" size="sm">
                    {{ notificationCategoryLabel(selectedNotification.category) }}
                  </MTag>
                  <span class="typescale-label-sm text-on-surface-variant">
                    {{ formatDateTime(selectedNotification.created_at) }}
                  </span>
                </div>
                <h2 class="mt-1.5 typescale-title-lg font-medium text-on-surface">
                  {{ selectedNotification.title }}
                </h2>
              </div>
            </div>

            <MIconButton
              icon="close"
              size="s"
              aria-label="关闭详情"
              class="hidden md:inline-flex"
              @click="closeDetail"
            />
          </div>

          <div class="py-5 whitespace-pre-wrap typescale-body-lg leading-relaxed text-on-surface">
            {{ selectedNotification.content || '暂无更多正文内容。' }}
          </div>

          <div class="flex flex-wrap items-center justify-between gap-3 border-t border-outline-variant/40 pt-4">
            <p class="typescale-label-sm text-on-surface-variant">
              单向系统站内信 · 不可回复
            </p>
            <div class="flex flex-wrap items-center gap-2">
              <MButton
                v-if="canNavigateTarget(selectedNotification)"
                variant="filled"
                size="s"
                icon="open_in_new"
                @click="openNotificationTarget(selectedNotification)"
              >
                前往查看详情
              </MButton>
              <MButton
                variant="outlined"
                size="s"
                tone="error"
                icon="delete_outline"
                @click="deleteNotification(selectedNotification)"
              >
                删除
              </MButton>
            </div>
          </div>
        </MCard>

        <!-- 公告详情 -->
        <div v-else-if="activeTab === 'announcements' && annDetailLoading && !selectedAnnouncement" class="flex justify-center py-20">
          <MLoadingIndicator :size="36" />
        </div>

        <MCard v-else-if="activeTab === 'announcements' && selectedAnnouncement" variant="outlined" class="p-5 sm:p-6">
          <div class="flex items-start justify-between gap-3 border-b border-outline-variant/40 pb-4">
            <div class="min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <MTag v-if="selectedAnnouncement.is_pinned" tone="warning" size="sm" icon="push_pin">置顶</MTag>
                <MTag :tone="levelTone(selectedAnnouncement.level)" size="sm">
                  {{ levelLabel(selectedAnnouncement.level) }}
                </MTag>
                <span class="typescale-label-sm text-on-surface-variant">
                  发布于 {{ formatDateTime(selectedAnnouncement.published_at || selectedAnnouncement.created_at) }}
                </span>
              </div>
              <h2 class="mt-2 typescale-headline-sm font-medium text-on-surface">
                {{ selectedAnnouncement.title }}
              </h2>
            </div>

            <MIconButton
              icon="close"
              size="s"
              aria-label="关闭详情"
              class="hidden md:inline-flex"
              @click="closeDetail"
            />
          </div>

          <div class="py-5 whitespace-pre-wrap typescale-body-lg leading-relaxed text-on-surface">
            {{ selectedAnnouncement.content }}
          </div>
        </MCard>

        <MEmptyState
          v-else
          icon="inbox"
          title="未找到对应记录"
          description="该消息可能已被删除或不在当前筛选范围内。"
          class="py-12"
        >
          <template #action>
            <MButton variant="tonal" @click="closeDetail">返回列表</MButton>
          </template>
        </MEmptyState>
      </section>
    </div>
  </div>
</template>

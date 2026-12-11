<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { resolveApiUrl, apiRequest } from './api/client'
import AppSidebar from './components/AppSidebar.vue'
import CommentSheet from './components/CommentSheet.vue'
import FilePreviewPane from './components/FilePreviewPane.vue'
import PrivacyConsentDialog from './components/PrivacyConsentDialog.vue'
import QuickLoginDialog from './components/QuickLoginDialog.vue'
import ReportDialog from './components/ReportDialog.vue'
import ShareDialog from './components/ShareDialog.vue'
import UploadDialog from './components/UploadDialog.vue'
import {
  type BetterHRBUSTMatchedAccount,
  getClientDetectToken,
  isBetterHRBUSTAndroid,
  setShellBackVisible,
} from './utils/betterhrbust'
import { downloadMaterialDirect } from './utils/download'
import { loadUploadSession } from './utils/uploadSession'
import {
  MAvatar,
  MBadge,
  MButton,
  MChip,
  MIcon,
  MIconButton,
  MNavigationDrawer,
  MSearchBar,
  MSegmentedButton,
  MSelect,
  MSnackbarHost,
  MStatusPill,
  MThemeToggle,
  MTag,
  MTooltip,
  MTopAppBar,
  useBackHandler,
  useDebouncedFn,
  useSnackbar,
} from './m3'
import { STATE_LAYER } from './m3/tones'
import { useAuthStore } from './stores/auth'
import { useCatalogStore } from './stores/catalog'
import { useNotificationStore } from './stores/notifications'
import { DYNAMIC_TAGS, MATERIAL_TAGS, SEMESTER_OPTIONS, formatBytes } from './utils/format'

const auth = useAuthStore()
const catalog = useCatalogStore()
const notifStore = useNotificationStore()
const snackbar = useSnackbar()

watch(
  () => auth.isLoggedIn,
  (loggedIn) => {
    if (loggedIn) {
      void notifStore.fetchSummary()
    } else {
      notifStore.reset()
    }
  },
  { immediate: true },
)
const router = useRouter()
const route = useRoute()

const showSidebar = computed(() => route.name === 'home')
const isProfile = computed(() => route.name === 'profile' || route.name === 'profile-section')
const isProfileSection = computed(() => route.name === 'profile-section')
const isMessages = computed(() => route.name === 'messages')
const isSpace = computed(() => route.name === 'space')
const isUserSpace = computed(() => route.name === 'user-space')
const isDynamicsList = computed(() => route.name === 'dynamics')
const isDynamicDetail = computed(() => route.name === 'dynamics-detail')
const isDynamics = computed(() => isDynamicsList.value || isDynamicDetail.value)
const isDynamicPublish = computed(() => route.name === 'dynamics-new')
const isMaterialDetail = computed(() => route.name === 'material-detail')
const isLinks = computed(() => route.name === 'links')
const hasTopbarCenter = computed(
  () => (showSidebar.value && !isPreview.value) || isDynamics.value || isLinks.value || isMessages.value,
)
const topbarTitleVisibility = computed<'always' | 'sm' | 'lg'>(() => 'sm')
const inBetterHRBUSTAndroid = ref(isBetterHRBUSTAndroid())

const PROFILE_SECTION_TITLES: Record<string, string> = {
  overview: '账号概览',
  verify: '校园身份认证',
  profile: '个人资料设置',
  privacy: '空间隐私设置',
  appeals: '被举报申诉',
  security: '账号安全与密码',
  about: '关于',
}

const profileMobileTitle = computed(() => {
  if (!isProfileSection.value) return '设置'
  const sec = typeof route.params.section === 'string' ? route.params.section : ''
  return PROFILE_SECTION_TITLES[sec] || '设置'
})

const QUICK_LOGIN_DISMISSED_KEY = 'nekohub_bth_quick_login_dismissed'
const quickLoginOpen = ref(false)
const quickLoginAccount = ref<BetterHRBUSTMatchedAccount | null>(null)
const quickLoginCheckedToken = ref('')
let quickLoginDetecting = false

function isQuickLoginDismissed(): boolean {
  try {
    return sessionStorage.getItem(QUICK_LOGIN_DISMISSED_KEY) === '1'
  } catch {
    return false
  }
}

function markQuickLoginDismissed() {
  try {
    sessionStorage.setItem(QUICK_LOGIN_DISMISSED_KEY, '1')
  } catch {
    // ignore storage limits
  }
}

function clearQuickLoginDismissed() {
  try {
    sessionStorage.removeItem(QUICK_LOGIN_DISMISSED_KEY)
  } catch {
    // ignore storage limits
  }
}

async function detectBetterHRBUSTQuickLogin() {
  if (!auth.initialized || auth.isLoggedIn) return
  if (isQuickLoginDismissed() || quickLoginDetecting) return
  const token = getClientDetectToken()
  if (!token || token === quickLoginCheckedToken.value) return
  quickLoginDetecting = true
  try {
    const res = await apiRequest<{
      matched?: boolean
      account?: BetterHRBUSTMatchedAccount
    }>('/api/auth/betterhrbust/detect', {
      method: 'POST',
      body: JSON.stringify({ client_token: token }),
      skipUnauthorized: true,
    })
    quickLoginCheckedToken.value = token
    if (res.matched && res.account && !auth.isLoggedIn && !isQuickLoginDismissed()) {
      quickLoginAccount.value = res.account
      quickLoginOpen.value = true
    }
  } catch {
    // 探测失败静默忽略，不影响游客正常浏览
  } finally {
    quickLoginDetecting = false
  }
}

function handleBetterHRBUSTBridgeReady() {
  inBetterHRBUSTAndroid.value = isBetterHRBUSTAndroid()
  if (inBetterHRBUSTAndroid.value) {
    document.documentElement.classList.add('bth-android')
    setShellBackVisible(showAndroidShellBack.value)
  }
  if (!auth.isLoggedIn && !isQuickLoginDismissed()) {
    quickLoginCheckedToken.value = ''
  }
  void detectBetterHRBUSTQuickLogin()
}
const isPreview = computed(() => Boolean(catalog.previewMaterial))
/**
 * Android 外壳左上角原生返回按钮的显示条件：与顶栏自带的返回按钮严格互补，
 * 即只有网页自己没提供返回控件时（首页、登录页、404）才交给原生按钮兜底。
 */
const showAndroidShellBack = computed(
  () => !(isProfile.value || isSpace.value || isUserSpace.value || isMessages.value || isDynamics.value || isDynamicPublish.value || isMaterialDetail.value || isPreview.value),
)
const previewTitle = computed(() => catalog.previewMaterial?.file_name || '文件预览')
const previewExtLabel = computed(() =>
  (catalog.previewMaterial?.file_ext || '').toUpperCase().replace(/^\./, ''),
)
const previewDownloading = ref(false)
const previewLikeBusy = ref(false)
const previewFavoriteBusy = ref(false)
const previewShareOpen = ref(false)
const previewReportingOpen = ref(false)
const previewShareUrl = computed(() =>
  catalog.previewMaterial
    ? `${window.location.origin}${window.location.pathname}#/materials/${catalog.previewMaterial.id}`
    : '',
)

async function handlePreviewDownload() {
  if (!catalog.previewMaterial || previewDownloading.value) return
  previewDownloading.value = true
  try {
    await downloadMaterialDirect(catalog.previewMaterial.id)
  } catch (e) {
    snackbar.error((e as Error).message || '下载失败，请稍后重试')
  } finally {
    previewDownloading.value = false
  }
}

async function handlePreviewToggleLike() {
  const item = catalog.previewMaterial
  if (!item || previewLikeBusy.value) return
  if (!auth.isLoggedIn) {
    snackbar.show('登录后即可点赞资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  previewLikeBusy.value = true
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
    previewLikeBusy.value = false
  }
}

async function handlePreviewToggleFavorite() {
  const item = catalog.previewMaterial
  if (!item || previewFavoriteBusy.value) return
  if (!auth.isLoggedIn) {
    snackbar.show('登录后即可收藏资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  previewFavoriteBusy.value = true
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
    previewFavoriteBusy.value = false
  }
}

function handlePreviewReport() {
  if (!catalog.previewMaterial) return
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再提交举报')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  previewReportingOpen.value = true
}

/* ------------------------------------------------------ 首页顶栏筛选与搜索 */
const searchInput = ref('')

function parseOptionalInt(raw: unknown): number | null {
  if (typeof raw !== 'string' || raw.trim() === '') return null
  const num = Number(raw)
  return Number.isInteger(num) ? num : null
}

const homeCollege = computed(() =>
  showSidebar.value && typeof route.query.college === 'string' ? route.query.college : '',
)
const homeMajorId = computed(() => {
  if (!showSidebar.value) return null
  const n = parseOptionalInt(route.query.major)
  return n !== null && n > 0 ? n : null
})
const homeGrade = computed(() => {
  if (!showSidebar.value) return null
  const n = parseOptionalInt(route.query.grade)
  return n !== null && n >= 0 && n <= 4 ? n : null
})
const homeKeyword = computed(() =>
  showSidebar.value && typeof route.query.q === 'string' ? route.query.q : '',
)
const homeCourse = computed(() =>
  showSidebar.value && typeof route.query.course === 'string' ? route.query.course.trim() : '',
)
const homeCollection = computed(() => {
  if (!showSidebar.value) return null
  const n = parseOptionalInt(route.query.collection)
  return n !== null && n > 0 ? n : null
})
const homeTag = computed(() =>
  showSidebar.value && typeof route.query.tag === 'string' ? route.query.tag : '',
)
const homeSemester = computed(() =>
  showSidebar.value && typeof route.query.semester === 'string' ? route.query.semester : '',
)
const homeFeatured = computed(() =>
  showSidebar.value && (route.query.featured === '1' || route.query.featured === 'true'),
)
const homeFeaturedAuthor = computed(() =>
  showSidebar.value && (route.query.featured_author === '1' || route.query.featured_author === 'true'),
)
const homeContributor = computed(() =>
  showSidebar.value && (route.query.contributor === '1' || route.query.contributor === 'true'),
)
const homeOutdated = computed(() => {
  if (!showSidebar.value || typeof route.query.outdated !== 'string') return ''
  const v = route.query.outdated.trim()
  return v === 'only' || v === 'exclude' ? v : ''
})
const homeSortBy = computed(() => {
  const s = showSidebar.value && typeof route.query.sort === 'string' ? route.query.sort : 'latest'
  return s === 'hot' || s === 'likes' ? s : 'latest'
})

const activeHomeMajor = computed(() =>
  homeMajorId.value ? catalog.majors.find((item) => item.id === homeMajorId.value) ?? null : null,
)

const scopeTitle = computed(() => {
  if (homeCollection.value) return '学习合集'
  if (homeCourse.value) return homeCourse.value
  if (activeHomeMajor.value) return activeHomeMajor.value.name
  if (homeCollege.value) return homeCollege.value
  return '全校学习资料'
})

const activeFilterCount = computed(() => {
  let count = 0
  if (homeGrade.value !== null) count += 1
  if (homeTag.value) count += 1
  if (homeSemester.value) count += 1
  if (homeFeatured.value) count += 1
  if (homeFeaturedAuthor.value) count += 1
  if (homeOutdated.value) count += 1
  if (homeSortBy.value !== 'latest') count += 1
  return count
})

const hasAnyHomeFilter = computed(
  () =>
    Boolean(
      homeMajorId.value ||
        homeCollege.value ||
        homeCourse.value ||
        homeCollection.value ||
        homeGrade.value !== null ||
        homeKeyword.value.trim() ||
        homeTag.value ||
        homeSemester.value ||
        homeFeatured.value ||
        homeFeaturedAuthor.value ||
        homeOutdated.value ||
        homeSortBy.value !== 'latest',
    ),
)

const grades = [
  { value: null, label: '全部年级' },
  { value: 1, label: '大一' },
  { value: 2, label: '大二' },
  { value: 3, label: '大三' },
  { value: 4, label: '大四' },
  { value: 0, label: '通用' },
]

const sortOptions = [
  { value: 'latest', label: '最新' },
  { value: 'hot', label: '最热下载' },
  { value: 'likes', label: '最多点赞' },
]

const semesterFilterOptions = [
  { value: '', label: '全部学期' },
  ...SEMESTER_OPTIONS.filter((s) => s !== '通用').map((s) => ({ value: s, label: s })),
]

function setHomeQuery(patch: Record<string, string | number | null | undefined>) {
  const merged: Record<string, unknown> = { ...route.query, ...patch }
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(merged)) {
    if (value === null || value === undefined || value === '') continue
    next[key] = String(value)
  }
  router.replace({ query: next })
}

const debouncedSearch = useDebouncedFn(() => {
  setHomeQuery({ q: searchInput.value.trim() || null, page: null })
}, 300)

function onSearchInput(value: string) {
  searchInput.value = value
  debouncedSearch.run()
}

function onSearchSubmit(value: string) {
  debouncedSearch.cancel()
  searchInput.value = value
  setHomeQuery({ q: value.trim() || null, page: null })
}

function selectHomeGrade(value: number | null) {
  setHomeQuery({ grade: homeGrade.value === value ? null : value, page: null })
}

function resetAllHomeFilters() {
  debouncedSearch.cancel()
  searchInput.value = ''
  router.replace({ query: {} })
}

watch(
  homeKeyword,
  (next) => {
    if (next !== searchInput.value) searchInput.value = next
  },
  { immediate: true },
)

const currentCollege = computed(() => {
  if (route.name === 'home' && typeof route.query.college === 'string' && route.query.college) {
    return route.query.college
  }
  return auth.user?.college || ''
})
const currentMajorId = computed(() => {
  if (route.name === 'home' && route.query.major) {
    return Number(route.query.major)
  }
  return auth.user?.major_id ?? null
})
const currentGrade = computed(() => {
  if (route.name === 'home' && route.query.grade !== undefined && route.query.grade !== '') {
    const parsed = Number(route.query.grade)
    if (!Number.isNaN(parsed) && parsed >= 0 && parsed <= 4) return parsed
  }
  if (auth.user?.grade && auth.user.grade >= 1 && auth.user.grade <= 4) {
    return auth.user.grade
  }
  return 1
})

watch(
  [() => auth.user?.major_id, () => auth.user?.college, () => catalog.majorsLoaded],
  ([majorId, college, loaded]) => {
    if (!loaded) return
    const matched = majorId ? catalog.majors.find((item) => item.id === majorId) : undefined
    const targetCollege = matched?.college || college
    if (targetCollege) {
      catalog.syncUserCollege(targetCollege)
    }
  },
  { immediate: true },
)

async function handleOpenUpload() {
  if (!auth.isLoggedIn) {
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  if (!auth.canUpload) {
    snackbar.show(
      auth.user?.is_banned
        ? '你的账号已被禁言，无法上传资料，但仍可正常下载'
        : '上传资料需要先完成校园身份认证，请前往设置页完成认证',
    )
    return
  }
  await catalog.loadMajors()
  catalog.uploadOpen = true
}

function handleLogout() {
  auth.logout()
  snackbar.show('已退出登录')
  router.push('/')
}

function handleBackFromHeader() {
  if (isPreview.value) {
    catalog.closePreview(true)
    return
  }
  if (isDynamicDetail.value || isDynamicPublish.value) {
    if (window.history.state?.back === '/dynamics') {
      router.back()
    } else {
      router.push('/dynamics')
    }
    return
  }
  if (isProfileSection.value && window.matchMedia('(max-width: 767px)').matches) {
    if (window.history.state?.back === '/profile') {
      router.back()
    } else {
      router.push('/profile')
    }
    return
  }
  if ((isUserSpace.value || isMaterialDetail.value) && window.history.state?.back) {
    router.back()
    return
  }
  if (isMessages.value && route.query.id) {
    const next: Record<string, string> = {}
    for (const [key, value] of Object.entries(route.query)) {
      if (key === 'id') continue
      if (typeof value === 'string' && value) next[key] = value
    }
    router.replace({ path: '/messages', query: next })
    return
  }
  if ((isProfile.value || isSpace.value || isDynamicsList.value || isLinks.value || isMessages.value) && window.history.state?.back === '/') {
    router.back()
    return
  }
  router.push('/')
}

// 路由切换与预览开合都会重算，无需额外事件；桥在页面加载前已注入，首屏即可回报。
watch(
  [showAndroidShellBack, inBetterHRBUSTAndroid],
  ([visible, android]) => {
    if (android) setShellBackVisible(visible)
  },
  { immediate: true },
)

const filterPopoverRef = ref<HTMLElement | null>(null)
const filterPopoverOpen = ref(false)
const dynamicsFilterPopoverRef = ref<HTMLElement | null>(null)
const dynamicsFilterPopoverOpen = ref(false)
const messagesFilterPopoverRef = ref<HTMLElement | null>(null)
const messagesFilterPopoverOpen = ref(false)

function onFilterPopoverToggle(event: Event) {
  filterPopoverOpen.value = (event as ToggleEvent).newState === 'open'
}

function onDynamicsFilterPopoverToggle(event: Event) {
  dynamicsFilterPopoverOpen.value = (event as ToggleEvent).newState === 'open'
}

function onMessagesFilterPopoverToggle(event: Event) {
  messagesFilterPopoverOpen.value = (event as ToggleEvent).newState === 'open'
}

useBackHandler({
  active: () => showSidebar.value && filterPopoverOpen.value,
  onBack: () => {
    try {
      filterPopoverRef.value?.hidePopover?.()
    } catch {
      // ignore if already closed
    }
    filterPopoverOpen.value = false
  },
})

useBackHandler({
  active: () => isDynamics.value && dynamicsFilterPopoverOpen.value,
  onBack: () => {
    try {
      dynamicsFilterPopoverRef.value?.hidePopover?.()
    } catch {
      // ignore if already closed
    }
    dynamicsFilterPopoverOpen.value = false
  },
})

useBackHandler({
  active: () => isMessages.value && messagesFilterPopoverOpen.value,
  onBack: () => {
    try {
      messagesFilterPopoverRef.value?.hidePopover?.()
    } catch {
      // ignore if already closed
    }
    messagesFilterPopoverOpen.value = false
  },
})

// 消息中心顶栏控制（与 route.query 同步）
const messageTab = computed<'inbox' | 'announcements'>(() => {
  if (route.query.tab === 'announcements') return 'announcements'
  if (route.query.tab === 'inbox') return 'inbox'
  return auth.isLoggedIn ? 'inbox' : 'announcements'
})
const messageCategory = computed(() =>
  typeof route.query.category === 'string' && route.query.category ? route.query.category : 'all',
)
const messageUnreadOnly = computed(() => route.query.unread === '1')
const messageFilterCount = computed(
  () => (messageCategory.value !== 'all' ? 1 : 0) + (messageUnreadOnly.value ? 1 : 0),
)
const messageTabItems = computed(() => [
  {
    value: 'inbox',
    label: auth.isLoggedIn ? `站内信 (${notifStore.unreadNotifications})` : '站内信',
    icon: 'inbox' as const,
  },
  {
    value: 'announcements',
    label: auth.isLoggedIn ? `平台公告 (${notifStore.unreadAnnouncements})` : '平台公告',
    icon: 'campaign' as const,
  },
])
const MESSAGE_CATEGORY_OPTIONS = [
  { value: 'all', label: '全部' },
  { value: 'featured', label: '被收藏与精选' },
  { value: 'interaction', label: '评论与关注' },
  { value: 'moderation', label: '审核与申诉' },
  { value: 'system', label: '官方通知' },
] as const
const messageCategoryLabel = computed(
  () => MESSAGE_CATEGORY_OPTIONS.find((o) => o.value === messageCategory.value)?.label || '筛选',
)
const messagesReadAllBusy = ref(false)
const canMarkAllMessagesRead = computed(() => {
  if (!auth.isLoggedIn) return false
  return messageTab.value === 'announcements'
    ? notifStore.unreadAnnouncements > 0
    : notifStore.unreadNotifications > 0
})

function setMessageQuery(patch: Record<string, string | null | undefined>) {
  const merged: Record<string, unknown> = { ...route.query, ...patch }
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(merged)) {
    if (value === null || value === undefined || value === '') continue
    next[key] = String(value)
  }
  router.replace({ path: '/messages', query: next })
}

function switchMessageTab(val: string | number) {
  const nextTab = val === 'announcements' ? 'announcements' : 'inbox'
  setMessageQuery({ tab: nextTab, id: null, page: null })
}

function selectMessageCategory(cat: string) {
  setMessageQuery({ category: cat === 'all' ? null : cat, id: null, page: null })
}

function toggleMessageUnreadOnly() {
  setMessageQuery({ unread: messageUnreadOnly.value ? null : '1', id: null, page: null })
}

function resetAllMessageFilters() {
  setMessageQuery({ category: null, unread: null, id: null, page: null })
  try {
    messagesFilterPopoverRef.value?.hidePopover?.()
  } catch {
    // ignore
  }
}

async function handleMarkAllMessagesRead() {
  if (!canMarkAllMessagesRead.value || messagesReadAllBusy.value) return
  messagesReadAllBusy.value = true
  try {
    if (messageTab.value === 'announcements') {
      await apiRequest('/api/announcements/read-all', { method: 'POST' })
      snackbar.show('已将全部公告标为已读')
    } else {
      await apiRequest('/api/notifications/read-all', {
        method: 'POST',
        body: JSON.stringify({ category: messageCategory.value }),
      })
      snackbar.show('已将当前分类下的站内信全部标为已读')
    }
    await notifStore.fetchSummary()
    window.dispatchEvent(new CustomEvent('nekohub:messages-refresh'))
  } catch (err) {
    snackbar.error((err as Error).message || '操作失败')
  } finally {
    messagesReadAllBusy.value = false
  }
}

// 校园动态顶栏搜索与筛选（与 route.query 同步）
const dynamicSearchInput = ref(typeof route.query.q === 'string' ? route.query.q : '')
const dynamicActiveTag = computed(() => (typeof route.query.tag === 'string' ? route.query.tag : ''))
const dynamicSortBy = computed(() => (route.query.sort === 'hot' ? 'hot' : 'latest'))
const dynamicFilterCount = computed(
  () => (dynamicActiveTag.value ? 1 : 0) + (dynamicSortBy.value === 'hot' ? 1 : 0),
)

watch(
  () => [isDynamics.value, route.query.q] as const,
  ([inDyn, q]) => {
    if (inDyn) {
      dynamicSearchInput.value = typeof q === 'string' ? q : ''
    }
  },
)

function setDynamicQuery(patch: Record<string, string | null | undefined>) {
  const merged: Record<string, unknown> = { ...route.query, ...patch }
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(merged)) {
    if (value === null || value === undefined || value === '') continue
    next[key] = String(value)
  }
  router.replace({ query: next })
}

const debouncedDynamicSearch = useDebouncedFn((val: string) => {
  setDynamicQuery({ q: val.trim() || null, page: null })
}, 300)

function onDynamicSearchInput(val: string) {
  dynamicSearchInput.value = val
  debouncedDynamicSearch.run(val)
}

function onDynamicSearchSubmit(val: string) {
  debouncedDynamicSearch.cancel()
  setDynamicQuery({ q: val.trim() || null, page: null })
}

function toggleDynamicTag(tag: string) {
  setDynamicQuery({ tag: dynamicActiveTag.value === tag ? null : tag, page: null })
}

function setDynamicSort(next: string | number) {
  setDynamicQuery({ sort: next === 'hot' ? 'hot' : null, page: null })
}

function resetAllDynamicFilters() {
  dynamicSearchInput.value = ''
  setDynamicQuery({ q: null, tag: null, sort: null, page: null })
}

// 猫咖严选顶栏搜索（与 route.query.q 同步）
const linksSearchInput = ref(typeof route.query.q === 'string' ? route.query.q : '')

watch(
  () => [isLinks.value, route.query.q] as const,
  ([inLinks, q]) => {
    if (inLinks) {
      linksSearchInput.value = typeof q === 'string' ? q : ''
    }
  },
)

const debouncedLinksSearch = useDebouncedFn((val: string) => {
  setDynamicQuery({ q: val.trim() || null })
}, 200)

function onLinksSearchInput(val: string) {
  linksSearchInput.value = val
  debouncedLinksSearch.run(val)
}

function onLinksSearchSubmit(val: string) {
  debouncedLinksSearch.cancel()
  setDynamicQuery({ q: val.trim() || null })
}

function goToDynamicPublish() {
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再发布动态')
    router.push({ path: '/auth', query: { redirect: '/dynamics/new' } })
    return
  }
  if (!auth.canUpload) {
    snackbar.error('完成校园认证且账号正常后方可发布校园动态')
    return
  }
  router.push('/dynamics/new')
}

const showCommentDrawer = computed(
  () => showSidebar.value || isSpace.value || isUserSpace.value,
)
const hasCommentTarget = computed(
  () => Boolean(catalog.commentTarget || catalog.dynamicCommentTarget),
)

useBackHandler({
  active: () => showCommentDrawer.value && hasCommentTarget.value,
  onBack: () => catalog.closeComments(),
})

useBackHandler({
  active: isPreview,
  onBack: () => catalog.closePreview(true),
})

function handlePreviewKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape' && isPreview.value && !previewShareOpen.value) {
    catalog.closePreview(true)
  }
}

watch(
  () => catalog.uploadRequestSeq,
  () => {
    handleOpenUpload()
  },
)

watch(
  () => route.name,
  (name) => {
    if (catalog.previewMaterial) {
      previewShareOpen.value = false
      catalog.closePreview(false)
    }
    if (name !== 'home') {
      catalog.closeComments()
      filterPopoverOpen.value = false
    }
  },
)

const commentSheetDragY = ref(0)
const commentSheetDragging = ref(false)
const topbarWrapRef = ref<HTMLElement | null>(null)
const topbarHeight = ref(64)
let topbarObserver: ResizeObserver | null = null

const leftClosing = ref(false)
const rightClosing = ref(false)
const rightMaterialCache = ref(catalog.commentTarget)
const rightDynamicCache = ref(catalog.dynamicCommentTarget)
let leftCloseTimer: number | undefined
let rightCloseTimer: number | undefined

watch(
  () => catalog.sidebarCollapsed,
  (collapsed, prev) => {
    if (prev === undefined) return
    if (leftCloseTimer) clearTimeout(leftCloseTimer)
    if (collapsed) {
      leftClosing.value = true
      leftCloseTimer = window.setTimeout(() => {
        leftClosing.value = false
      }, 300)
    } else {
      leftClosing.value = false
    }
  },
)

watch(
  () => [catalog.commentTarget, catalog.dynamicCommentTarget] as const,
  ([matTarget, dynTarget], prev) => {
    commentSheetDragY.value = 0
    commentSheetDragging.value = false
    if (rightCloseTimer) clearTimeout(rightCloseTimer)
    if (matTarget || dynTarget) {
      if (matTarget) {
        rightMaterialCache.value = matTarget
        rightDynamicCache.value = null
      } else if (dynTarget) {
        rightDynamicCache.value = dynTarget
        rightMaterialCache.value = null
      }
      rightClosing.value = false
    } else if (prev && (prev[0] || prev[1])) {
      rightClosing.value = true
      rightCloseTimer = window.setTimeout(() => {
        rightClosing.value = false
        if (!catalog.commentTarget && !catalog.dynamicCommentTarget) {
          rightMaterialCache.value = null
          rightDynamicCache.value = null
        }
      }, 300)
    }
  },
)

watch(
  () => route.fullPath,
  () => {
    catalog.closeComments()
  },
)

const activeCommentMaterial = computed(() =>
  catalog.dynamicCommentTarget ? null : (catalog.commentTarget ?? rightMaterialCache.value),
)
const activeCommentDynamic = computed(() =>
  catalog.commentTarget ? null : (catalog.dynamicCommentTarget ?? rightDynamicCache.value),
)

const commentSheetStyle = computed(() => {
  if (!catalog.commentTarget) return undefined
  if (!commentSheetDragging.value && commentSheetDragY.value === 0) return undefined
  return {
    transform: `translateY(${commentSheetDragY.value}px)`,
  }
})

onMounted(async () => {
  window.addEventListener('keydown', handlePreviewKeydown)
  window.addEventListener('betterhrbust:bridge-ready', handleBetterHRBUSTBridgeReady)
  if (inBetterHRBUSTAndroid.value) {
    document.documentElement.classList.add('bth-android')
  }
  void detectBetterHRBUSTQuickLogin()
  notifStore.startPolling()
  if (topbarWrapRef.value) {
    topbarHeight.value = topbarWrapRef.value.offsetHeight || 64
    topbarObserver = new ResizeObserver((entries) => {
      const h = entries[0]?.target instanceof HTMLElement ? entries[0].target.offsetHeight : 64
      if (h > 0) topbarHeight.value = h
    })
    topbarObserver.observe(topbarWrapRef.value)
  }
  if (!auth.canUpload) return
  const pending = await loadUploadSession()
  if (pending) {
    await catalog.loadMajors()
    catalog.uploadOpen = true
  }
})

watch(
  () => [auth.initialized, auth.isLoggedIn, route.name] as const,
  ([initialized, loggedIn], prev) => {
    if (loggedIn) {
      quickLoginOpen.value = false
      return
    }
    const wasLoggedIn = prev?.[1] === true
    if (wasLoggedIn) {
      clearQuickLoginDismissed()
      quickLoginCheckedToken.value = ''
    }
    if (initialized) {
      void detectBetterHRBUSTQuickLogin()
    }
  },
)

onUnmounted(() => {
  notifStore.stopPolling()
  window.removeEventListener('keydown', handlePreviewKeydown)
  window.removeEventListener('betterhrbust:bridge-ready', handleBetterHRBUSTBridgeReady)
  topbarObserver?.disconnect()
  topbarObserver = null
  if (leftCloseTimer) clearTimeout(leftCloseTimer)
  if (rightCloseTimer) clearTimeout(rightCloseTimer)
})
</script>

<template>
  <div
    :class="[
      'flex h-dvh w-full overflow-hidden bg-surface text-on-surface',
      inBetterHRBUSTAndroid ? 'bth-android' : '',
    ]"
    :style="{ '--topbar-height': `${topbarHeight}px` }"
  >
    <a
      href="#main-content"
      class="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-full focus:bg-primary focus:px-4 focus:py-2 focus:typescale-label-lg focus:text-on-primary"
    >
      跳转到主要内容
    </a>

    <aside
      v-if="showSidebar"
      aria-label="侧栏专业目录"
      :aria-hidden="catalog.sidebarCollapsed || undefined"
      :inert="catalog.sidebarCollapsed || undefined"
      :class="[
        'hidden h-dvh shrink-0 rounded-tr-3xl rounded-br-3xl bg-surface-container-low md:block',
        catalog.sidebarCollapsed
          ? leftClosing
            ? 'pointer-events-none relative w-0 overflow-visible border-r-0'
            : 'pointer-events-none w-0 overflow-hidden border-r-0'
          : 'w-64 overflow-hidden border-r border-outline-variant/30 lg:w-72 xl:w-80',
      ]"
    >
      <div
        :class="[
          'flex h-full w-64 flex-col rounded-tr-3xl rounded-br-3xl bg-surface-container-low transition-[transform,opacity] duration-300 ease-emphasized lg:w-72 xl:w-80',
          catalog.sidebarCollapsed
            ? leftClosing
              ? 'fixed inset-y-0 left-0 z-30 -translate-x-full border-r border-outline-variant/30 opacity-0'
              : '-translate-x-full opacity-0'
            : 'drawer-enter-left translate-x-0 opacity-100',
        ]"
      >
        <AppSidebar />
      </div>
    </aside>

    <div class="relative flex h-dvh min-w-0 flex-1 flex-col">
      <div ref="topbarWrapRef" class="pointer-events-none absolute inset-x-0 top-0 z-30">
        <MTopAppBar full-width translucent :sticky="false" :title-visibility="topbarTitleVisibility">
        <template #leading>
          <Transition name="topbar-swap" mode="out-in">
            <!-- 设置 / 个人空间 / 他人主页 / 消息中心 / 文件预览顶栏左侧：返回按钮 + 页面标题 -->
            <div v-if="isProfile || isSpace || isUserSpace || isMessages || isDynamics || isDynamicPublish || isLinks || isMaterialDetail || isPreview" key="subpage-or-preview" class="flex min-w-0 items-center gap-1.5 sm:gap-2">
              <span class="sm:hidden">
                <MIconButton
                  icon="arrow_back"
                  size="s"
                  :aria-label="isPreview || isUserSpace || isProfileSection || isDynamicPublish || isMaterialDetail ? '返回' : '返回资料目录'"
                  @click="handleBackFromHeader"
                />
              </span>
              <span class="hidden sm:inline-flex">
                <MButton
                  variant="tonal"
                  size="s"
                  icon="arrow_back"
                  @click="handleBackFromHeader"
                >
                  {{ isDynamicPublish || isDynamicDetail ? '返回校园动态' : isPreview || isUserSpace || isMaterialDetail ? '返回' : '返回资料目录' }}
                </MButton>
              </span>
              <h1 class="truncate typescale-title-md font-medium text-on-surface sm:typescale-title-lg">
                <template v-if="isPreview">{{ previewTitle }}</template>
                <template v-else-if="isSpace">个人空间</template>
                <template v-else-if="isMessages">消息中心</template>
                <template v-else-if="isDynamicPublish">发布动态</template>
                <template v-else-if="isDynamicDetail">
                  <span class="md:hidden">动态详情</span>
                  <span class="hidden md:inline">校园动态</span>
                </template>
                <template v-else-if="isDynamics">校园动态</template>
                <template v-else-if="isLinks">猫咖严选</template>
                <template v-else-if="isMaterialDetail">文件详情</template>
                <template v-else-if="isUserSpace">
                  {{ catalog.viewingSpace ? `${catalog.viewingSpace.nickname} 的空间` : '用户空间' }}
                </template>
                <template v-else>
                  <span class="md:hidden">{{ profileMobileTitle }}</span>
                  <span class="hidden md:inline">设置</span>
                </template>
              </h1>
              <MTag
                v-if="isPreview && catalog.previewMaterial?.is_outdated"
                label="已过时"
                tone="warning"
                icon="history"
                class="hidden shrink-0 sm:inline-flex"
              />
              <MTooltip
                v-if="isPreview && catalog.previewMaterial"
                :text="`${catalog.previewMaterial.title} · ${formatBytes(catalog.previewMaterial.file_size)}`"
                placement="bottom"
              >
                <span class="hidden shrink-0 items-center gap-1.5 rounded-full bg-surface-container-high/80 px-2.5 py-1 typescale-label-sm text-on-surface-variant sm:inline-flex">
                  <span class="font-medium text-primary">{{ previewExtLabel }}</span>
                  <span>·</span>
                  <span class="tabular-nums">{{ formatBytes(catalog.previewMaterial.file_size) }}</span>
                </span>
              </MTooltip>
            </div>

            <!-- 其他非首页页面顶栏左侧：品牌 -->
            <RouterLink
              v-else-if="!showSidebar"
              key="brand"
              to="/"
              class="hidden min-w-0 items-end gap-2 rounded-xl sm:flex sm:gap-2.5 sm:pr-2"
            >
              <picture class="shrink-0">
                <source srcset="/hrbustnekohub.webp" type="image/webp" />
                <img
                  src="/hrbustnekohub.png"
                  alt="理工猫咖"
                  width="192"
                  height="192"
                  class="h-8 w-8 shrink-0 rounded-xl object-contain sm:h-9 sm:w-9"
                />
              </picture>
              <span class="truncate font-neko text-[26px] leading-none text-primary sm:text-[32px]">
                理工猫咖
              </span>
            </RouterLink>

            <!-- 首页顶栏左侧：侧栏开关 + 移动端品牌 + 桌面端范围标题与统计 -->
            <div v-else key="home" :class="['flex min-w-0 items-center', inBetterHRBUSTAndroid ? 'gap-1' : 'gap-1.5 sm:gap-2']">
              <button
                type="button"
                :class="[
                  'inline-flex shrink-0 cursor-pointer items-center justify-center rounded-full text-on-surface-variant select-none md:hidden',
                  inBetterHRBUSTAndroid ? 'h-7 w-7' : 'h-8 w-8 sm:h-10 sm:w-10',
                  'transition-colors spring-effects-fast',
                  STATE_LAYER,
                  'after:rounded-full',
                ]"
                aria-label="打开专业目录"
                :aria-expanded="catalog.drawerOpen"
                @click="catalog.drawerOpen = true"
              >
                <svg
                  width="20"
                  height="20"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                  stroke-linecap="round"
                  aria-hidden="true"
                >
                  <line x1="4" y1="8.5" x2="20" y2="8.5" />
                  <line x1="4" y1="15.5" x2="14" y2="15.5" />
                </svg>
              </button>

              <span class="hidden md:inline-flex">
                <button
                  type="button"
                  :class="[
                    'group inline-flex h-10 w-10 shrink-0 cursor-pointer items-center justify-center rounded-full text-on-surface-variant select-none',
                    'transition-colors spring-effects-fast',
                    STATE_LAYER,
                    'after:rounded-full',
                  ]"
                  :aria-label="catalog.sidebarCollapsed ? '展开侧栏' : '收起侧栏'"
                  :aria-expanded="!catalog.sidebarCollapsed"
                  @click="catalog.sidebarCollapsed = !catalog.sidebarCollapsed"
                >
                  <svg
                    width="20"
                    height="20"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    aria-hidden="true"
                  >
                    <line x1="4" y1="8.5" x2="20" y2="8.5" />
                    <line
                      x1="4"
                      y1="15.5"
                      x2="16"
                      y2="15.5"
                      style="transform-origin: 4px 15.5px"
                      :class="[
                        'transition-transform spring-spatial-fast',
                        catalog.sidebarCollapsed ? 'scale-x-100' : 'scale-x-[0.75]',
                      ]"
                    />
                  </svg>
                </button>
              </span>

              <div class="hidden min-w-0 items-center gap-2 sm:flex">
                <h1 class="max-w-44 truncate typescale-title-md font-semibold text-on-surface lg:max-w-60">
                  {{ scopeTitle }}
                </h1>
                <span class="shrink-0 rounded-full bg-secondary-container/80 px-2.5 py-0.5 typescale-label-sm tabular-nums text-on-secondary-container">
                  共 {{ catalog.materialsTotal }} 份
                </span>
              </div>
            </div>
          </Transition>
        </template>

        <!-- 顶栏中间区：仅在有可见控件的页面挂载，避免空 flex-1 挤压左侧标题 -->
        <template v-if="hasTopbarCenter" #title>
          <!-- 首页顶栏中间区：原生集成搜索框 + 筛选按钮（sm+） -->
          <Transition v-if="showSidebar" name="topbar-center">
            <div v-if="!isPreview" class="mx-auto hidden w-full max-w-xl items-center gap-2 sm:flex">
              <MSearchBar
                compact
                class="min-w-0 flex-1"
                :model-value="searchInput"
                placeholder="搜索资料名称、课程名称..."
                :loading="catalog.materialsLoading"
                @update:model-value="onSearchInput"
                @submit="onSearchSubmit"
              />

              <button
                type="button"
                popovertarget="home-filter-popover"
                :class="[
                  'home-filter-trigger inline-flex h-10 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3.5 typescale-label-lg select-none',
                  'transition-colors spring-effects-fast',
                  STATE_LAYER,
                  'after:rounded-full',
                  activeFilterCount > 0
                    ? 'border-primary/40 bg-primary-container text-on-primary-container'
                    : 'border-outline-variant/70 bg-surface-container text-on-surface',
                ]"
              >
                <MIcon name="tune" :size="18" />
                <span>筛选</span>
                <span
                  v-if="activeFilterCount > 0"
                  class="inline-flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
                >
                  {{ activeFilterCount }}
                </span>
              </button>
            </div>
          </Transition>

          <!-- 校园动态顶栏中间区：搜索框 + 标签/排序呼出卡片（sm+） -->
          <div v-else-if="isDynamics" class="mx-auto hidden w-full max-w-xl items-center gap-2 sm:flex">
            <MSearchBar
              compact
              class="min-w-0 flex-1"
              :model-value="dynamicSearchInput"
              placeholder="搜索校园动态内容..."
              @update:model-value="onDynamicSearchInput"
              @submit="onDynamicSearchSubmit"
            />
            <button
              type="button"
              popovertarget="dynamics-filter-popover"
              :class="[
                'dynamics-filter-trigger inline-flex h-10 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3.5 typescale-label-lg select-none',
                'transition-colors spring-effects-fast',
                STATE_LAYER,
                'after:rounded-full',
                dynamicFilterCount > 0
                  ? 'border-primary/40 bg-primary-container text-on-primary-container'
                  : 'border-outline-variant/70 bg-surface-container text-on-surface',
              ]"
            >
              <MIcon name="tune" :size="18" />
              <span>{{ dynamicActiveTag || '标签与排序' }}</span>
              <span
                v-if="dynamicFilterCount > 0"
                class="inline-flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
              >
                {{ dynamicFilterCount }}
              </span>
            </button>
          </div>

          <!-- 猫咖严选顶栏中间区：搜索框（sm+） -->
          <div v-else-if="isLinks" class="mx-auto hidden w-full max-w-xl items-center gap-2 sm:flex">
            <MSearchBar
              compact
              class="min-w-0 flex-1"
              :model-value="linksSearchInput"
              placeholder="搜索站点、教程或标签..."
              @update:model-value="onLinksSearchInput"
              @submit="onLinksSearchSubmit"
            />
          </div>

          <!-- 消息中心顶栏中间区：站内信/公告切换 + 筛选呼出卡片（sm+） -->
          <div v-else-if="isMessages" class="mx-auto hidden items-center justify-center gap-2 sm:flex">
            <MSegmentedButton
              :model-value="messageTab"
              :items="messageTabItems"
              density="compact"
              @update:model-value="switchMessageTab"
            />
            <button
              v-if="messageTab === 'inbox' && auth.isLoggedIn"
              type="button"
              popovertarget="messages-filter-popover"
              :class="[
                'messages-filter-trigger inline-flex h-10 shrink-0 cursor-pointer items-center gap-1.5 rounded-full border px-3.5 typescale-label-lg select-none',
                'transition-colors spring-effects-fast',
                STATE_LAYER,
                'after:rounded-full',
                messageFilterCount > 0
                  ? 'border-primary/40 bg-primary-container text-on-primary-container'
                  : 'border-outline-variant/70 bg-surface-container text-on-surface',
              ]"
            >
              <MIcon name="tune" :size="18" />
              <span>{{ messageCategory !== 'all' ? messageCategoryLabel : '筛选' }}</span>
              <span
                v-if="messageFilterCount > 0"
                class="inline-flex h-4.5 min-w-4.5 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
              >
                {{ messageFilterCount }}
              </span>
            </button>
          </div>
        </template>

        <!-- 移动端首页顶栏第二行：标题计数 + 搜索框 + 筛选按钮 -->
        <template v-if="showSidebar" #subbar>
          <Transition name="topbar-subbar">
            <div v-if="!isPreview" class="flex flex-col gap-2 pb-2.5 sm:hidden">
            <div class="flex items-center justify-between gap-2">
              <div class="flex min-w-0 items-center gap-2">
                <h1 class="truncate typescale-title-sm font-semibold text-on-surface">
                  {{ scopeTitle }}
                </h1>
                <span class="shrink-0 rounded-full bg-secondary-container/80 px-2 py-0.5 typescale-label-sm tabular-nums text-on-secondary-container">
                  共 {{ catalog.materialsTotal }} 份
                </span>
              </div>
              <MButton
                v-if="hasAnyHomeFilter"
                variant="text"
                size="xs"
                icon="close"
                @click="resetAllHomeFilters"
              >
                清除
              </MButton>
            </div>

            <div class="flex items-center gap-2">
              <MSearchBar
                compact
                class="min-w-0 flex-1"
                :model-value="searchInput"
                placeholder="搜索资料或课程..."
                :loading="catalog.materialsLoading"
                @update:model-value="onSearchInput"
                @submit="onSearchSubmit"
              />
              <button
                type="button"
                popovertarget="home-filter-popover"
                :class="[
                  'inline-flex h-10 shrink-0 cursor-pointer items-center gap-1 rounded-full border px-3 typescale-label-md select-none',
                  'transition-colors spring-effects-fast',
                  activeFilterCount > 0
                    ? 'border-primary/40 bg-primary-container text-on-primary-container'
                    : 'border-outline-variant/70 bg-surface-container text-on-surface',
                ]"
              >
                <MIcon name="tune" :size="18" />
                <span>筛选</span>
                <span
                  v-if="activeFilterCount > 0"
                  class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
                >
                  {{ activeFilterCount }}
                </span>
              </button>
            </div>
            </div>
          </Transition>
        </template>

        <!-- 移动端猫咖严选顶栏第二行：搜索框 -->
        <template v-else-if="isLinks" #subbar>
          <div class="flex items-center gap-2 pb-2.5 sm:hidden">
            <MSearchBar
              compact
              class="min-w-0 flex-1"
              :model-value="linksSearchInput"
              placeholder="搜索站点、教程或标签..."
              @update:model-value="onLinksSearchInput"
              @submit="onLinksSearchSubmit"
            />
          </div>
        </template>

        <!-- 移动端校园动态顶栏第二行：搜索框 + 标签排序呼出卡片 -->
        <template v-else-if="isDynamics && !isDynamicDetail" #subbar>
          <div class="flex items-center gap-2 pb-2.5 sm:hidden">
            <MSearchBar
              compact
              class="min-w-0 flex-1"
              :model-value="dynamicSearchInput"
              placeholder="搜索校园动态..."
              @update:model-value="onDynamicSearchInput"
              @submit="onDynamicSearchSubmit"
            />
            <button
              type="button"
              popovertarget="dynamics-filter-popover"
              :class="[
                'inline-flex h-10 shrink-0 cursor-pointer items-center gap-1 rounded-full border px-3 typescale-label-md select-none',
                'transition-colors spring-effects-fast',
                dynamicFilterCount > 0
                  ? 'border-primary/40 bg-primary-container text-on-primary-container'
                  : 'border-outline-variant/70 bg-surface-container text-on-surface',
              ]"
            >
              <MIcon name="tune" :size="18" />
              <span>{{ dynamicActiveTag || '筛选' }}</span>
              <span
                v-if="dynamicFilterCount > 0"
                class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
              >
                {{ dynamicFilterCount }}
              </span>
            </button>
          </div>
        </template>

        <!-- 移动端消息中心顶栏第二行：站内信/公告切换 + 筛选按钮 -->
        <template v-else-if="isMessages && !route.query.id" #subbar>
          <div class="flex items-center justify-between gap-2 pb-2.5 sm:hidden">
            <MSegmentedButton
              :model-value="messageTab"
              :items="messageTabItems"
              density="compact"
              class="min-w-0 flex-1"
              @update:model-value="switchMessageTab"
            />
            <button
              v-if="messageTab === 'inbox' && auth.isLoggedIn"
              type="button"
              popovertarget="messages-filter-popover"
              :class="[
                'inline-flex h-10 shrink-0 cursor-pointer items-center gap-1 rounded-full border px-3 typescale-label-md select-none',
                'transition-colors spring-effects-fast',
                messageFilterCount > 0
                  ? 'border-primary/40 bg-primary-container text-on-primary-container'
                  : 'border-outline-variant/70 bg-surface-container text-on-surface',
              ]"
            >
              <MIcon name="tune" :size="18" />
              <span
                v-if="messageFilterCount > 0"
                class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 typescale-label-sm tabular-nums text-on-primary"
              >
                {{ messageFilterCount }}
              </span>
            </button>
          </div>
        </template>

        <template #trailing>
          <Transition name="topbar-action" mode="out-in">
            <!-- 预览页：点赞、收藏、举报、分享与下载 -->
            <div v-if="isPreview && catalog.previewMaterial" key="preview-actions" class="flex items-center gap-1 sm:gap-1.5">
              <span class="hidden sm:inline-flex">
                <MButton
                  :variant="catalog.previewMaterial.liked_by_me ? 'tonal' : 'text'"
                  size="s"
                  :icon="catalog.previewMaterial.liked_by_me ? 'favorite' : 'favorite_border'"
                  :icon-filled="Boolean(catalog.previewMaterial.liked_by_me)"
                  :tone="catalog.previewMaterial.liked_by_me ? 'error' : 'neutral'"
                  :loading="previewLikeBusy"
                  :aria-label="`点赞 (${catalog.previewMaterial.like_count ?? 0})`"
                  class="!px-2.5 !gap-1.5 tabular-nums"
                  @click="handlePreviewToggleLike"
                >
                  {{ catalog.previewMaterial.like_count ?? 0 }}
                </MButton>
              </span>
              <MTooltip :text="`点赞 (${catalog.previewMaterial.like_count ?? 0})`" placement="bottom" class="sm:hidden">
                <MIconButton
                  :variant="catalog.previewMaterial.liked_by_me ? 'tonal' : 'standard'"
                  size="xs"
                  :icon="catalog.previewMaterial.liked_by_me ? 'favorite' : 'favorite_border'"
                  :filled="Boolean(catalog.previewMaterial.liked_by_me)"
                  :tone="catalog.previewMaterial.liked_by_me ? 'error' : 'default'"
                  :disabled="previewLikeBusy"
                  :aria-label="`点赞 (${catalog.previewMaterial.like_count ?? 0})`"
                  @click="handlePreviewToggleLike"
                />
              </MTooltip>

              <span class="hidden sm:inline-flex">
                <MButton
                  :variant="catalog.previewMaterial.favorited_by_me ? 'tonal' : 'text'"
                  size="s"
                  :icon="catalog.previewMaterial.favorited_by_me ? 'bookmark' : 'bookmark_border'"
                  :icon-filled="Boolean(catalog.previewMaterial.favorited_by_me)"
                  :tone="catalog.previewMaterial.favorited_by_me ? 'favorite' : 'neutral'"
                  :loading="previewFavoriteBusy"
                  :aria-label="`收藏 (${catalog.previewMaterial.favorite_count ?? 0})`"
                  class="!px-2.5 !gap-1.5 tabular-nums"
                  @click="handlePreviewToggleFavorite"
                >
                  {{ catalog.previewMaterial.favorite_count ?? 0 }}
                </MButton>
              </span>
              <MTooltip :text="`收藏 (${catalog.previewMaterial.favorite_count ?? 0})`" placement="bottom" class="sm:hidden">
                <MIconButton
                  :variant="catalog.previewMaterial.favorited_by_me ? 'tonal' : 'standard'"
                  size="xs"
                  :icon="catalog.previewMaterial.favorited_by_me ? 'bookmark' : 'bookmark_border'"
                  :filled="Boolean(catalog.previewMaterial.favorited_by_me)"
                  :tone="catalog.previewMaterial.favorited_by_me ? 'favorite' : 'default'"
                  :disabled="previewFavoriteBusy"
                  :aria-label="`收藏 (${catalog.previewMaterial.favorite_count ?? 0})`"
                  @click="handlePreviewToggleFavorite"
                />
              </MTooltip>

              <template v-if="!auth.user || auth.user.id !== catalog.previewMaterial.uploader_id">
                <span class="hidden sm:inline-flex">
                  <MButton
                    variant="text"
                    size="s"
                    tone="error"
                    icon="flag"
                    class="!px-2.5 !gap-1.5"
                    @click="handlePreviewReport"
                  >
                    举报
                  </MButton>
                </span>
                <MTooltip text="举报资料" placement="bottom" class="sm:hidden">
                  <MIconButton
                    variant="standard"
                    size="xs"
                    tone="error"
                    icon="flag"
                    aria-label="举报资料"
                    @click="handlePreviewReport"
                  />
                </MTooltip>
              </template>

              <span class="hidden sm:inline-flex">
                <MButton
                  variant="tonal"
                  size="s"
                  icon="share"
                  @click="previewShareOpen = true"
                >
                  分享
                </MButton>
              </span>
              <MTooltip text="分享" placement="bottom" class="sm:hidden">
                <MIconButton
                  variant="tonal"
                  size="xs"
                  icon="share"
                  aria-label="分享"
                  @click="previewShareOpen = true"
                />
              </MTooltip>

              <span class="hidden sm:inline-flex">
                <MButton
                  variant="tonal"
                  size="s"
                  icon="download"
                  :loading="previewDownloading"
                  @click="handlePreviewDownload"
                >
                  下载
                </MButton>
              </span>
              <MTooltip text="下载原文件" placement="bottom" class="sm:hidden">
                <MIconButton
                  variant="tonal"
                  size="xs"
                  icon="download"
                  aria-label="下载原文件"
                  :loading="previewDownloading"
                  @click="handlePreviewDownload"
                />
              </MTooltip>
            </div>

            <!-- 校园动态页顶栏右侧：我的动态 + 发布动态 -->
            <div v-else-if="isDynamics && !(isDynamicDetail && false)" key="dynamics-actions" class="flex items-center gap-1.5 sm:gap-2">
              <template v-if="auth.isLoggedIn">
                <span class="hidden sm:inline-flex">
                  <MButton
                    variant="tonal"
                    size="s"
                    icon="dynamic_feed"
                    @click="router.push({ path: '/space', query: { tab: 'dynamics' } })"
                  >
                    我的动态
                  </MButton>
                </span>
                <MTooltip text="我的动态" placement="bottom" class="sm:hidden">
                  <MIconButton
                    variant="tonal"
                    size="xs"
                    icon="dynamic_feed"
                    aria-label="我的动态"
                    :class="inBetterHRBUSTAndroid ? '!h-7 !w-7' : ''"
                    @click="router.push({ path: '/space', query: { tab: 'dynamics' } })"
                  />
                </MTooltip>
              </template>

              <span class="hidden sm:inline-flex">
                <MButton
                  variant="filled"
                  size="s"
                  icon="edit"
                  @click="goToDynamicPublish"
                >
                  发布动态
                </MButton>
              </span>
              <span class="sm:hidden">
                <MButton
                  variant="filled"
                  size="xs"
                  icon="edit"
                  :class="inBetterHRBUSTAndroid ? '!h-7 !px-2' : ''"
                  @click="goToDynamicPublish"
                >
                  发布
                </MButton>
              </span>
            </div>

            <!-- 消息中心顶栏右侧：全部已读 -->
            <div v-else-if="isMessages" key="messages-actions" class="flex items-center gap-1.5 sm:gap-2">
              <template v-if="auth.isLoggedIn">
                <span class="hidden sm:inline-flex">
                  <MButton
                    variant="tonal"
                    size="s"
                    icon="check"
                    :disabled="!canMarkAllMessagesRead"
                    :loading="messagesReadAllBusy"
                    @click="handleMarkAllMessagesRead"
                  >
                    全部已读
                  </MButton>
                </span>
                <MTooltip text="全部标为已读" placement="bottom" class="sm:hidden">
                  <MIconButton
                    variant="tonal"
                    size="xs"
                    icon="check"
                    aria-label="全部标为已读"
                    :disabled="!canMarkAllMessagesRead || messagesReadAllBusy"
                    :class="inBetterHRBUSTAndroid ? '!h-7 !w-7' : ''"
                    @click="handleMarkAllMessagesRead"
                  />
                </MTooltip>
              </template>
            </div>

            <!-- 设置、他人主页、消息中心、动态页或猫咖严选隐藏顶部上传按钮 -->
            <div v-else-if="!isProfile && !isUserSpace && !isMessages && !isDynamics && !isDynamicPublish && !isLinks && !isMaterialDetail" key="upload-action" class="flex items-center">
              <span class="hidden sm:inline-flex">
                <MButton
                  variant="filled"
                  size="s"
                  icon="upload"
                  @click="handleOpenUpload"
                >
                  上传资料
                </MButton>
              </span>
              <span class="sm:hidden">
                <MButton
                  variant="filled"
                  size="xs"
                  icon="upload"
                  :class="inBetterHRBUSTAndroid ? '!h-7 !px-2' : ''"
                  @click="handleOpenUpload"
                >
                  上传
                </MButton>
              </span>
            </div>
          </Transition>

          <!-- 个人空间入口（点赞 / 收藏 / 合集 / 上传管理；动态页、猫咖严选、消息中心与他人空间隐藏） -->
          <template v-if="!isSpace && !isUserSpace && !isMessages && !isDynamics && !isDynamicPublish && !isLinks">
            <span class="hidden sm:inline-flex">
              <MButton
                variant="tonal"
                size="s"
                icon="bookmarks"
                @click="router.push('/space')"
              >
                个人空间
              </MButton>
            </span>
            <span class="sm:hidden">
              <MButton
                variant="tonal"
                size="xs"
                icon="bookmarks"
                :class="inBetterHRBUSTAndroid ? '!h-7 !px-2' : ''"
                @click="router.push('/space')"
              >
                空间
              </MButton>
            </span>
          </template>

          <!-- 消息中心入口（站内信与平台公告） -->
          <MTooltip v-if="!isMessages" text="消息中心" placement="bottom">
            <MBadge :value="notifStore.totalUnread" :max="99" :show="auth.isLoggedIn && notifStore.totalUnread > 0">
              <MIconButton
                variant="tonal"
                size="s"
                icon="notifications"
                aria-label="消息中心"
                :class="inBetterHRBUSTAndroid ? '!h-7 !w-7' : ''"
                @click="router.push('/messages')"
              />
            </MBadge>
          </MTooltip>

          <span v-if="isProfile && auth.isLoggedIn" class="hidden md:inline-flex">
            <MButton
              variant="outlined"
              size="s"
              tone="error"
              icon="logout"
              @click="handleLogout"
            >
              退出登录
            </MButton>
          </span>

          <RouterLink
            v-if="!isProfile && auth.isLoggedIn && auth.user"
            to="/profile"
            aria-label="设置"
            :class="[
              'inline-flex h-8 w-8 shrink-0 items-center justify-center gap-2 rounded-full text-on-surface transition-colors spring-effects-fast hover:bg-on-surface/8 sm:h-10 sm:w-auto sm:justify-start sm:pr-3.5 sm:pl-1',
              auth.user.avatar_url
                ? 'bg-transparent sm:bg-surface-container-high/70'
                : 'bg-surface-container-high/70',
            ]"
          >
            <MAvatar :src="resolveApiUrl(auth.user.avatar_url)" :name="auth.user.nickname" size="s" />
            <span class="hidden typescale-label-lg sm:inline">设置</span>
          </RouterLink>

          <template v-else-if="!isProfile">
            <span class="hidden sm:inline-flex">
              <MButton
                variant="outlined"
                size="s"
                icon="person"
                @click="router.push('/profile')"
              >
                设置
              </MButton>
            </span>
            <MTooltip text="设置" placement="bottom" class="sm:hidden">
              <MIconButton
                variant="outlined"
                size="xs"
                icon="person"
                aria-label="设置"
                :class="inBetterHRBUSTAndroid ? '!h-7 !w-7' : ''"
                @click="router.push('/profile')"
              />
            </MTooltip>
          </template>

          <span class="hidden sm:inline-flex">
            <MThemeToggle size="s" />
          </span>

          <template v-if="!auth.isLoggedIn && route.name !== 'auth'">
            <span class="hidden sm:inline-flex">
              <MButton
                variant="tonal"
                size="s"
                @click="router.push('/auth')"
              >
                登录 / 注册
              </MButton>
            </span>
            <span class="sm:hidden">
              <MButton
                variant="tonal"
                size="xs"
                :class="inBetterHRBUSTAndroid ? '!h-7 !px-2' : 'px-2.5'"
                @click="router.push('/auth')"
              >
                登录
              </MButton>
            </span>
          </template>
        </template>
      </MTopAppBar>
      </div>

      <!-- 消息中心筛选浮层卡片 -->
      <div
        v-if="isMessages"
        id="messages-filter-popover"
        ref="messagesFilterPopoverRef"
        popover="auto"
        class="messages-filter-popover max-h-[82dvh] w-[min(92dvw,380px)] overflow-y-auto overscroll-contain rounded-3xl border border-outline-variant/60 bg-surface-container p-4 text-on-surface shadow-lg"
        @toggle="onMessagesFilterPopoverToggle"
      >
        <div class="flex items-center justify-between gap-2 border-b border-outline-variant/40 pb-3">
          <div class="flex items-center gap-2">
            <MIcon name="tune" :size="18" class="text-primary" />
            <span class="typescale-title-sm font-semibold text-on-surface">站内信筛选</span>
          </div>
          <div class="flex items-center gap-1">
            <MButton
              v-if="messageFilterCount > 0"
              variant="text"
              size="xs"
              icon="close"
              @click="resetAllMessageFilters"
            >
              重置全部
            </MButton>
            <MIconButton
              icon="close"
              size="xs"
              aria-label="关闭筛选面板"
              popovertarget="messages-filter-popover"
              popovertargetaction="hide"
            />
          </div>
        </div>

        <div class="space-y-4 pt-3">
          <div class="space-y-2">
            <p class="typescale-label-md font-medium text-on-surface-variant">消息分类</p>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                v-for="opt in MESSAGE_CATEGORY_OPTIONS"
                :key="opt.value"
                variant="filter"
                :label="opt.label"
                :selected="messageCategory === opt.value"
                @update:selected="selectMessageCategory(opt.value)"
              />
            </div>
          </div>

          <div class="space-y-2">
            <p class="typescale-label-md font-medium text-on-surface-variant">阅读状态</p>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                variant="filter"
                label="仅看未读"
                :selected="messageUnreadOnly"
                @update:selected="toggleMessageUnreadOnly"
              />
            </div>
          </div>
        </div>
      </div>

      <!-- 校园动态标签与排序浮层卡片 -->
      <div
        v-if="isDynamics"
        id="dynamics-filter-popover"
        ref="dynamicsFilterPopoverRef"
        popover="auto"
        class="dynamics-filter-popover max-h-[82dvh] w-[min(92dvw,380px)] overflow-y-auto overscroll-contain rounded-3xl border border-outline-variant/60 bg-surface-container p-4 text-on-surface shadow-lg"
        @toggle="onDynamicsFilterPopoverToggle"
      >
        <div class="flex items-center justify-between gap-2 border-b border-outline-variant/40 pb-3">
          <div class="flex items-center gap-2">
            <MIcon name="tune" :size="18" class="text-primary" />
            <span class="typescale-title-sm font-semibold text-on-surface">标签与排序</span>
          </div>
          <div class="flex items-center gap-1">
            <MButton
              v-if="dynamicFilterCount > 0 || dynamicSearchInput"
              variant="text"
              size="xs"
              icon="close"
              @click="resetAllDynamicFilters"
            >
              重置全部
            </MButton>
            <MIconButton
              icon="close"
              size="xs"
              aria-label="关闭筛选面板"
              popovertarget="dynamics-filter-popover"
              popovertargetaction="hide"
            />
          </div>
        </div>

        <div class="space-y-4 pt-3">
          <div class="space-y-2">
            <p class="typescale-label-md font-medium text-on-surface-variant">排序方式</p>
            <MSegmentedButton
              :model-value="dynamicSortBy"
              :items="[
                { value: 'latest', label: '最新发布' },
                { value: 'hot', label: '热度优先' },
              ]"
              density="compact"
              class="w-full"
              @update:model-value="setDynamicSort"
            />
          </div>

          <div class="space-y-2">
            <p class="typescale-label-md font-medium text-on-surface-variant">话题标签</p>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                v-for="tag in DYNAMIC_TAGS"
                :key="tag"
                variant="filter"
                :label="tag"
                :selected="dynamicActiveTag === tag"
                @update:selected="toggleDynamicTag(tag)"
              />
            </div>
          </div>
        </div>
      </div>

      <!-- 首页筛选浮层卡片（原生 Popover + Anchor Positioning） -->
      <div
        v-if="showSidebar"
        id="home-filter-popover"
        ref="filterPopoverRef"
        popover="auto"
        class="home-filter-popover max-h-[82dvh] w-[min(92dvw,420px)] overflow-y-auto overscroll-contain rounded-3xl border border-outline-variant/60 bg-surface-container p-4 text-on-surface shadow-lg"
        @toggle="onFilterPopoverToggle"
      >
        <div class="flex items-center justify-between gap-2 pb-3 border-b border-outline-variant/40">
          <div class="flex items-center gap-2">
            <MIcon name="tune" :size="18" class="text-primary" />
            <span class="typescale-title-sm font-semibold text-on-surface">筛选与排序</span>
          </div>
          <div class="flex items-center gap-1">
            <MButton
              v-if="hasAnyHomeFilter"
              variant="text"
              size="xs"
              icon="close"
              @click="resetAllHomeFilters"
            >
              重置全部
            </MButton>
            <MIconButton
              icon="close"
              size="xs"
              aria-label="关闭筛选面板"
              popovertarget="home-filter-popover"
              popovertargetaction="hide"
            />
          </div>
        </div>

        <div class="mt-3.5 space-y-4">
          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">排序方式</span>
            <MSegmentedButton
              class="w-full"
              :model-value="homeSortBy"
              :items="sortOptions"
              density="compact"
              @update:model-value="setHomeQuery({ sort: $event === 'latest' ? null : String($event), page: null })"
            />
          </div>

          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">适用年级</span>
            <div class="grid grid-cols-3 gap-1.5">
              <MChip
                v-for="item in grades"
                :key="String(item.value)"
                variant="filter"
                :label="item.label"
                :selected="homeGrade === item.value"
                class="justify-center"
                @update:selected="selectHomeGrade(item.value)"
              />
            </div>
          </div>

          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">资料标签</span>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                v-for="tag in MATERIAL_TAGS"
                :key="tag"
                variant="filter"
                :label="tag"
                :selected="homeTag === tag"
                @update:selected="setHomeQuery({ tag: homeTag === tag ? null : tag, page: null })"
              />
            </div>
          </div>

          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">学年学期</span>
            <MSelect
              :model-value="homeSemester"
              :options="semesterFilterOptions"
              aria-label="按学期筛选"
              @update:model-value="setHomeQuery({ semester: $event ? String($event) : null, page: null })"
            />
          </div>

          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">内容精选</span>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                variant="filter"
                label="精选作者"
                icon="auto_awesome"
                :selected="homeFeaturedAuthor"
                @update:selected="setHomeQuery({ featured_author: homeFeaturedAuthor ? null : '1', page: null })"
              />
              <MChip
                variant="filter"
                label="贡献者"
                icon="workspace_premium"
                :selected="homeContributor"
                @update:selected="setHomeQuery({ contributor: homeContributor ? null : '1', page: null })"
              />
              <MChip
                variant="filter"
                label="精选文件"
                icon="workspace_premium"
                :selected="homeFeatured"
                @update:selected="setHomeQuery({ featured: homeFeatured ? null : '1', page: null })"
              />
            </div>
          </div>

          <div class="space-y-1.5">
            <span class="block typescale-label-md text-on-surface-variant">时效筛选</span>
            <div class="flex flex-wrap gap-1.5">
              <MChip
                variant="filter"
                label="隐藏已过时资料"
                icon="auto_awesome"
                :selected="homeOutdated === 'exclude'"
                @update:selected="setHomeQuery({ outdated: homeOutdated === 'exclude' ? null : 'exclude', page: null })"
              />
              <MChip
                variant="filter"
                label="仅看已过时资料"
                icon="history"
                :selected="homeOutdated === 'only'"
                @update:selected="setHomeQuery({ outdated: homeOutdated === 'only' ? null : 'only', page: null })"
              />
            </div>
          </div>
        </div>
      </div>

      <main
        id="main-content"
        tabindex="-1"
        :class="[
          'scrollbar-inset-rounded flex h-full min-h-0 min-w-0 flex-1 flex-col overscroll-contain outline-none',
          isPreview ? 'overflow-hidden' : 'overflow-y-auto',
        ]"
        :style="{ '--scrollbar-inset-top': `${topbarHeight + 12}px` }"
      >
        <div
          :class="[
            'flex flex-1 flex-col pb-[var(--bth-android-bottom-inset,env(safe-area-inset-bottom))]',
            isPreview ? 'h-full min-h-0 overflow-hidden' : '',
          ]"
          :style="{ paddingTop: `${topbarHeight}px` }"
        >
          <div
            v-show="!isPreview"
            :class="[
              'flex flex-1 flex-col transition-[opacity,transform] duration-200 ease-emphasized',
              isPreview ? 'pointer-events-none scale-[0.985] opacity-0' : 'opacity-100',
            ]"
          >
            <RouterView />
          </div>

          <Transition name="preview-stage">
            <FilePreviewPane
              v-if="isPreview && catalog.previewMaterial"
              :material="catalog.previewMaterial"
            />
          </Transition>
        </div>
      </main>
    </div>

    <!-- 评论区：桌面端右侧停靠抽屉（布局宽度一步到位避免三变二先窄后宽）；移动端响应式 Bottom Sheet -->
    <aside
      v-if="showCommentDrawer"
      aria-label="评论区侧栏"
      :aria-hidden="!hasCommentTarget || undefined"
      :inert="!hasCommentTarget || undefined"
      :style="commentSheetStyle"
      :class="[
        'fixed inset-x-0 bottom-0 z-40 bg-surface-container-low',
        'rounded-t-3xl md:inset-x-auto md:inset-y-0 md:right-0 md:rounded-t-none md:rounded-tl-3xl md:rounded-bl-3xl',
        'md:static md:z-auto md:h-dvh md:shrink-0 md:!translate-y-0',
        commentSheetDragging
          ? ''
          : 'transition-[height,opacity,transform] duration-300 ease-emphasized md:transition-none',
        !hasCommentTarget
          ? [
              'pointer-events-none h-0 translate-y-full overflow-hidden border-t-0 opacity-0',
              rightClosing
                ? 'md:relative md:h-dvh md:w-0 md:translate-y-0 md:overflow-visible md:border-l-0 md:opacity-100'
                : 'md:h-dvh md:w-0 md:translate-y-0 md:overflow-hidden md:border-l-0 md:opacity-0',
            ]
          : [
              'h-[88dvh] translate-y-0 overflow-hidden opacity-100 shadow-xl border-t border-outline-variant/40',
              'md:h-dvh md:w-[340px] md:border-t-0 md:border-l md:border-outline-variant/30 md:shadow-none xl:w-[360px]',
            ],
      ]"
    >
      <div
        :class="[
          'flex h-full w-full flex-col rounded-tl-3xl rounded-bl-3xl bg-surface-container-low md:w-[340px] md:transition-[transform,opacity] md:duration-300 md:ease-emphasized xl:w-[360px]',
          !hasCommentTarget
            ? rightClosing
              ? 'md:fixed md:inset-y-0 md:right-0 md:z-40 md:translate-x-full md:border-l md:border-outline-variant/30 md:opacity-0'
              : 'md:translate-x-full md:opacity-0'
            : 'md:drawer-enter-right md:translate-x-0 md:opacity-100',
        ]"
      >
        <CommentSheet
          :open="hasCommentTarget"
          :material="activeCommentMaterial"
          :dynamic="activeCommentDynamic"
          :highlight-comment-id="catalog.highlightCommentId"
          @update:open="!$event && catalog.closeComments()"
          @update:drag-y="commentSheetDragY = $event"
          @update:dragging="commentSheetDragging = $event"
          @comment-count-changed="catalog.applyCommentCountDelta"
          @dynamic-comment-count-changed="catalog.applyDynamicCommentCountDelta"
          @share-comment="catalog.requestShareComment($event)"
        />
      </div>
    </aside>

    <MNavigationDrawer v-if="showSidebar" v-model:open="catalog.drawerOpen" aria-label="专业目录">
      <template #header>
        <RouterLink
          to="/"
          :class="['flex min-w-0 items-center rounded-xl pr-2', inBetterHRBUSTAndroid ? 'gap-2' : 'gap-2.5']"
          @click="catalog.drawerOpen = false"
        >
          <picture class="shrink-0">
            <source srcset="/hrbustnekohub.webp" type="image/webp" />
            <img
              src="/hrbustnekohub.png"
              alt="理工猫咖"
              width="192"
              height="192"
              :class="['shrink-0 rounded-xl object-contain', inBetterHRBUSTAndroid ? 'h-8 w-8' : 'h-9 w-9']"
            />
          </picture>
          <span
            :class="[
              'min-w-0 truncate font-neko leading-none text-primary',
              inBetterHRBUSTAndroid ? 'text-[22px]' : 'text-[32px]',
            ]"
          >
            理工猫咖
          </span>
        </RouterLink>
      </template>

      <AppSidebar in-drawer />
    </MNavigationDrawer>

    <UploadDialog
      v-model:open="catalog.uploadOpen"
      :majors="catalog.majors"
      :default-college="currentCollege"
      :default-major-id="currentMajorId"
      :default-grade="currentGrade"
      @uploaded="catalog.notifyUploaded()"
      @collection-created="catalog.notifyCollectionsChanged()"
      @major-added="catalog.addMajor($event)"
    />

    <ShareDialog
      v-if="catalog.previewMaterial"
      :open="previewShareOpen"
      :title="catalog.previewMaterial.title"
      :subtitle="`${catalog.previewMaterial.major_name} · ${catalog.previewMaterial.course_name}`"
      :url="previewShareUrl"
      :share-api-path="`/api/materials/${catalog.previewMaterial.id}/share`"
      @update:open="previewShareOpen = $event"
      @shared="catalog.previewMaterial.share_count = $event"
    />

    <ReportDialog
      :material="previewReportingOpen ? catalog.previewMaterial : null"
      @close="previewReportingOpen = false"
      @submitted="snackbar.show('举报已提交，管理员将尽快核查处理')"
    />

    <PrivacyConsentDialog :open="auth.needsPrivacyConsent" />

    <QuickLoginDialog
      v-model:open="quickLoginOpen"
      :account="quickLoginAccount"
      @dismissed="markQuickLoginDismissed"
    />

    <MSnackbarHost />
  </div>
</template>

<style scoped>
@media (prefers-reduced-motion: no-preference) {
  .drawer-enter-left {
    @starting-style {
      transform: translateX(-100%);
      opacity: 0;
    }
  }

  @media (min-width: 840px) {
    .md\:drawer-enter-right {
      @starting-style {
        transform: translateX(100%);
        opacity: 0;
      }
    }
  }
}

.home-filter-trigger {
  anchor-name: --home-filter-trigger;
}

.dynamics-filter-trigger {
  anchor-name: --dynamics-filter-trigger;
}

.messages-filter-trigger {
  anchor-name: --messages-filter-trigger;
}

.home-filter-popover,
.dynamics-filter-popover,
.messages-filter-popover {
  opacity: 0;
  transition-property: opacity, transform, display, overlay;
  transition-duration: 0.2s;
  transition-timing-function: ease-out;
  transition-behavior: allow-discrete;
}

@media (prefers-reduced-motion: no-preference) {
  .home-filter-popover,
  .dynamics-filter-popover,
  .messages-filter-popover {
    transform: translateY(-6px) scale(0.97);
  }
}

.home-filter-popover:popover-open,
.dynamics-filter-popover:popover-open,
.messages-filter-popover:popover-open {
  opacity: 1;
}

@starting-style {
  .home-filter-popover:popover-open,
  .dynamics-filter-popover:popover-open,
  .messages-filter-popover:popover-open {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: no-preference) {
  .home-filter-popover:popover-open,
  .dynamics-filter-popover:popover-open,
  .messages-filter-popover:popover-open {
    transform: translateY(0) scale(1);
  }

  @starting-style {
    .home-filter-popover:popover-open,
    .dynamics-filter-popover:popover-open,
    .messages-filter-popover:popover-open {
      transform: translateY(-6px) scale(0.97);
    }
  }
}

@supports (position-area: block-end) {
  .home-filter-popover {
    position-anchor: --home-filter-trigger;
    inset: auto;
    margin: 0;
    margin-block-start: 8px;
    position-area: block-end span-inline-start;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
  }

  .dynamics-filter-popover {
    position-anchor: --dynamics-filter-trigger;
    inset: auto;
    margin: 0;
    margin-block-start: 8px;
    position-area: block-end span-inline-start;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
  }

  .messages-filter-popover {
    position-anchor: --messages-filter-trigger;
    inset: auto;
    margin: 0;
    margin-block-start: 8px;
    position-area: block-end span-inline-start;
    position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline;
  }
}

@supports not (position-area: block-end) {
  .home-filter-popover,
  .dynamics-filter-popover,
  .messages-filter-popover {
    position: fixed;
    inset: auto;
    top: calc(var(--topbar-height, 64px) + 8px);
    right: 1rem;
    margin: 0;
  }
}

@media (max-width: 639px) {
  .home-filter-popover,
  .dynamics-filter-popover,
  .messages-filter-popover {
    position: fixed;
    position-anchor: none;
    position-area: none;
    inset: auto;
    top: calc(var(--topbar-height, 108px) + 8px);
    left: 0;
    right: 0;
    margin-inline: auto;
    max-height: calc(100dvh - var(--topbar-height, 108px) - 24px);
  }
}

@media (prefers-reduced-motion: reduce) {
  .home-filter-popover,
  .dynamics-filter-popover,
  .messages-filter-popover {
    transition-duration: 0.1s;
  }
}

/* 顶栏与主区域原地预览 M3E 动效 */
.topbar-swap-enter-active,
.topbar-swap-leave-active {
  transition:
    opacity var(--md-sys-motion-spring-effects-default-duration, 231ms)
      var(--md-sys-motion-spring-effects-default, cubic-bezier(0.2, 0, 0, 1)),
    transform var(--md-sys-motion-spring-spatial-fast-duration, 360ms)
      var(--md-sys-motion-spring-spatial-fast, cubic-bezier(0.2, 0, 0, 1));
}
.topbar-swap-enter-from {
  opacity: 0;
  transform: translateX(8px);
}
.topbar-swap-leave-to {
  opacity: 0;
  transform: translateX(-8px);
}

.topbar-center-enter-active,
.topbar-center-leave-active,
.topbar-action-enter-active,
.topbar-action-leave-active {
  transition:
    opacity var(--md-sys-motion-spring-effects-default-duration, 231ms)
      var(--md-sys-motion-spring-effects-default, cubic-bezier(0.2, 0, 0, 1)),
    transform var(--md-sys-motion-spring-spatial-fast-duration, 360ms)
      var(--md-sys-motion-spring-spatial-fast, cubic-bezier(0.2, 0, 0, 1));
}
.topbar-center-enter-from,
.topbar-center-leave-to {
  opacity: 0;
  transform: translateY(-6px) scale(0.97);
}
.topbar-action-enter-from,
.topbar-action-leave-to {
  opacity: 0;
  transform: scale(0.9);
}

.topbar-subbar-enter-active,
.topbar-subbar-leave-active {
  transition:
    opacity var(--md-sys-motion-spring-effects-default-duration, 231ms)
      var(--md-sys-motion-spring-effects-default, cubic-bezier(0.2, 0, 0, 1)),
    transform var(--md-sys-motion-spring-spatial-fast-duration, 360ms)
      var(--md-sys-motion-spring-spatial-fast, cubic-bezier(0.2, 0, 0, 1));
}
.topbar-subbar-enter-from,
.topbar-subbar-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}

.preview-stage-enter-active,
.preview-stage-leave-active {
  transition:
    opacity var(--md-sys-motion-spring-effects-default-duration, 231ms)
      var(--md-sys-motion-spring-effects-default, cubic-bezier(0.2, 0, 0, 1)),
    transform var(--md-sys-motion-spring-spatial-default-duration, 435ms)
      var(--md-sys-motion-spring-spatial-default, cubic-bezier(0.2, 0, 0, 1));
}
.preview-stage-enter-from,
.preview-stage-leave-to {
  opacity: 0;
  transform: translateY(12px) scale(0.985);
}

@media (prefers-reduced-motion: reduce) {
  .topbar-swap-enter-active,
  .topbar-swap-leave-active,
  .topbar-center-enter-active,
  .topbar-center-leave-active,
  .topbar-action-enter-active,
  .topbar-action-leave-active,
  .topbar-subbar-enter-active,
  .topbar-subbar-leave-active,
  .preview-stage-enter-active,
  .preview-stage-leave-active {
    transition-duration: 0.1s;
    transform: none;
  }
}
</style>

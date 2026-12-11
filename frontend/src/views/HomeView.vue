<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import DeleteMaterialDialog from '../components/DeleteMaterialDialog.vue'
import EditMaterialDialog from '../components/EditMaterialDialog.vue'
import InfiniteScrollFooter from '../components/InfiniteScrollFooter.vue'
import LinkCourseDialog from '../components/LinkCourseDialog.vue'
import OutdatedDialog from '../components/OutdatedDialog.vue'
import ReportDialog from '../components/ReportDialog.vue'
import ShareDialog from '../components/ShareDialog.vue'
import { useInfiniteScroll } from '../composables/useInfiniteScroll'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MChip,
  MEmptyState,
  MIcon,
  MIconButton,
  MSkeleton,
  MStatusPill,
  MTag,
  MTooltip,
  isAbortError,
  useLatestRequest,
  useSnackbar,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import { useCatalogStore } from '../stores/catalog'
import type { CollectionPublic, CommentItem, Course, Material, MaterialCategory, MaterialPage } from '../types'
import { formatCourseShareLabel, isCourseVisibleToMajor } from '../utils/catalog'
import { downloadMaterialDirect } from '../utils/download'
import { canPreviewExt, formatBytes, gradeLabel } from '../utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

const pageSize = 20

const materials = ref<Material[]>([])
const total = ref(0)
const currentPage = ref(1)
const hasMore = ref(true)
const loading = ref(true)
const loadingMore = ref(false)
const loadError = ref('')
const loadMoreError = ref('')
const footerRef = ref<InstanceType<typeof InfiniteScrollFooter> | null>(null)
const sentinelEl = computed(() => footerRef.value?.sentinelRef ?? null)
const majorCourses = ref<Course[]>([])
const courseChipsRef = ref<HTMLElement | null>(null)
const courseBarExpanded = ref(false)
const courseChipsOverflow = ref(false)
let courseChipsResizeObserver: ResizeObserver | null = null
const activeCollection = ref<CollectionPublic | null>(null)
const cardGridRef = ref<HTMLElement | null>(null)
const masonryHostRef = ref<HTMLElement | null>(null)
const masonryColumns = ref(1)
const MASONRY_MIN_COL_WIDTH = 340
const MASONRY_GAP = 16

function computeMasonryColumns(width: number): number {
  if (width <= 0) return 1
  return Math.max(1, Math.floor((width + MASONRY_GAP) / (MASONRY_MIN_COL_WIDTH + MASONRY_GAP)))
}

const masonryColumnItems = computed(() => {
  const cols = Math.max(1, masonryColumns.value)
  const buckets: Material[][] = Array.from({ length: cols }, () => [])
  materials.value.forEach((item, index) => {
    buckets[index % cols]!.push(item)
  })
  return buckets
})
const reporting = ref<Material | null>(null)
const outdatedTarget = ref<Material | null>(null)
const outdatedMode = ref<'manage' | 'feedback'>('feedback')
const editingMaterial = ref<Material | null>(null)
const deleting = ref<Material | null>(null)
const downloadingId = ref<number | null>(null)
const linkCourseOpen = ref(false)
const viewedCourseMeta = ref<Course | null>(null)
const syncingCourseToMyMajor = ref(false)
const shareTarget = ref<{
  title: string
  subtitle?: string
  url: string
  shareApiPath: string
  onShared: (count: number) => void
} | null>(null)

function parseOptionalInt(raw: unknown): number | null {
  if (typeof raw !== 'string' || raw.trim() === '') return null
  const num = Number(raw)
  return Number.isInteger(num) ? num : null
}

/* ---------------------------------------------- 筛选条件以路由 query 为准 */
const activeCategory = computed<MaterialCategory>(() =>
  route.query.category === 'major' ? 'major' : 'course',
)
const college = computed(() => (typeof route.query.college === 'string' ? route.query.college : ''))
const majorId = computed(() => {
  const n = parseOptionalInt(route.query.major)
  return n !== null && n > 0 ? n : null
})
const grade = computed(() => {
  const n = parseOptionalInt(route.query.grade)
  return n !== null && n >= 0 && n <= 4 ? n : null
})
const keyword = computed(() => (typeof route.query.q === 'string' ? route.query.q : ''))
const courseName = computed(() => (typeof route.query.course === 'string' ? route.query.course.trim() : ''))
const collectionId = computed(() => {
  const n = parseOptionalInt(route.query.collection)
  return n !== null && n > 0 ? n : null
})
const activeTag = computed(() => (typeof route.query.tag === 'string' ? route.query.tag : ''))
const activeSemester = computed(() => (typeof route.query.semester === 'string' ? route.query.semester : ''))
const featuredOnly = computed(() => route.query.featured === '1' || route.query.featured === 'true')
const featuredAuthorOnly = computed(
  () => route.query.featured_author === '1' || route.query.featured_author === 'true',
)
const contributorOnly = computed(
  () => route.query.contributor === '1' || route.query.contributor === 'true',
)
const outdatedFilter = computed(() => {
  const v = typeof route.query.outdated === 'string' ? route.query.outdated.trim() : ''
  return v === 'only' || v === 'exclude' ? v : ''
})
const sortBy = computed(() => {
  const s = typeof route.query.sort === 'string' ? route.query.sort : 'latest'
  return s === 'hot' || s === 'likes' ? s : 'latest'
})

const hasActiveFilters = computed(
  () =>
    Boolean(
      majorId.value ||
        college.value ||
        courseName.value ||
        collectionId.value ||
        grade.value !== null ||
        keyword.value.trim() ||
        activeTag.value ||
        activeSemester.value ||
        featuredOnly.value ||
        featuredAuthorOnly.value ||
        outdatedFilter.value,
    ),
)

const displayCourseChips = computed(() => {
  const list = [...majorCourses.value]
  if (courseName.value && !list.some((c) => c.name.toLowerCase() === courseName.value.toLowerCase())) {
    list.unshift({
      id: 0,
      major_id: majorId.value,
      grade: 0,
      name: courseName.value,
      is_custom: true,
    })
  }
  return list
})

const activeMajorObj = computed(() =>
  majorId.value ? catalog.majors.find((m) => m.id === majorId.value) ?? null : null,
)
const userOwnMajor = computed(() =>
  auth.user?.major_id ? catalog.majors.find((m) => m.id === auth.user?.major_id) ?? null : null,
)
const canSyncViewedCourseToMyMajor = computed(
  () =>
    Boolean(
      courseName.value &&
        auth.canUpload &&
        userOwnMajor.value &&
        userOwnMajor.value.code !== 'GENERAL' &&
        viewedCourseMeta.value &&
        !isCourseVisibleToMajor(viewedCourseMeta.value, userOwnMajor.value.id),
    ),
)

function setQuery(patch: Record<string, string | number | null | undefined>) {
  const merged: Record<string, unknown> = { ...route.query, ...patch }
  const next: Record<string, string> = {}
  for (const [key, value] of Object.entries(merged)) {
    if (value === null || value === undefined || value === '') continue
    next[key] = String(value)
  }
  router.replace({ query: next })
}

/* ------------------------------------------------------------------ 数据 */
const latest = useLatestRequest()

async function loadMajorCourses() {
  if (!majorId.value) {
    majorCourses.value = []
    return
  }
  try {
    const params = new URLSearchParams({
      major_id: String(majorId.value),
      only_materials: '1',
    })
    if (grade.value !== null) params.set('grade', String(grade.value))
    const res = await apiRequest<{ items: Course[] }>(`/api/courses?${params.toString()}`)
    majorCourses.value = res.items
  } catch {
    majorCourses.value = []
  }
}

async function loadViewedCourseMeta() {
  if (!courseName.value) {
    viewedCourseMeta.value = null
    return
  }
  try {
    const params = new URLSearchParams({
      scope: 'all',
      include_materials: '1',
      q: courseName.value,
    })
    const res = await apiRequest<{ items: Course[] }>(`/api/courses?${params.toString()}`)
    const norm = courseName.value.toLowerCase()
    viewedCourseMeta.value = res.items.find((c) => c.name.trim().toLowerCase() === norm) ?? null
  } catch {
    viewedCourseMeta.value = null
  }
}

async function syncViewedCourseToMyMajor() {
  if (!courseName.value || !userOwnMajor.value || syncingCourseToMyMajor.value) return
  syncingCourseToMyMajor.value = true
  try {
    await apiRequest('/api/courses/link-majors', {
      method: 'POST',
      body: JSON.stringify({
        course_id: viewedCourseMeta.value?.id ? viewedCourseMeta.value.id : undefined,
        course_name: courseName.value,
        grade: grade.value !== null && grade.value >= 1 && grade.value <= 4 ? grade.value : undefined,
        share_scope: 'shared',
        shared_major_ids: [userOwnMajor.value.id],
      }),
    })
    snackbar.show(`已将「${courseName.value}」同步到「${userOwnMajor.value.name}」目录，无需重复上传`)
    await Promise.all([loadViewedCourseMeta(), loadMajorCourses()])
  } catch (e) {
    snackbar.error((e as Error).message || '同步课程失败')
  } finally {
    syncingCourseToMyMajor.value = false
  }
}

function onCourseLinked() {
  loadMajorCourses()
  loadMaterials()
  loadViewedCourseMeta()
}

function measureCourseChipsOverflow() {
  const el = courseChipsRef.value
  if (!el) {
    courseChipsOverflow.value = false
    return
  }
  // Collapsed cap is 74px (~2 rows of 32px chips + 6px gap). Checking scrollHeight keeps
  // overflow detection accurate even while expanded.
  courseChipsOverflow.value = el.scrollHeight > 78
}

async function loadCollectionMeta() {
  if (!collectionId.value) {
    activeCollection.value = null
    return
  }
  try {
    const res = await apiRequest<{ collection: CollectionPublic }>(`/api/collections/${collectionId.value}`)
    activeCollection.value = res.collection
    if (res.collection.scope === 'public' && activeCategory.value !== 'major') {
      setQuery({ category: 'major', college: null, major: null, course: null, grade: null, page: null })
    }
  } catch {
    activeCollection.value = null
  }
}

let requestGen = 0
let loadMoreController: AbortController | null = null

function buildMaterialParams(targetPage: number): URLSearchParams {
  const params = new URLSearchParams({
    page: String(targetPage),
    page_size: String(pageSize),
    category: activeCategory.value,
  })
  if (collectionId.value) params.set('collection_id', String(collectionId.value))
  if (activeCategory.value === 'course') {
    if (courseName.value) params.set('course', courseName.value)
    if (majorId.value) params.set('major_id', String(majorId.value))
    else if (!courseName.value && college.value) params.set('college', college.value)
    if (grade.value !== null) params.set('grade', String(grade.value))
  }
  if (activeTag.value) params.set('tag', activeTag.value)
  if (activeSemester.value) params.set('semester', activeSemester.value)
  if (featuredOnly.value) params.set('featured', '1')
  if (featuredAuthorOnly.value) params.set('featured_author', '1')
  if (contributorOnly.value) params.set('contributor', '1')
  if (outdatedFilter.value) params.set('outdated', outdatedFilter.value)
  if (sortBy.value !== 'latest') params.set('sort', sortBy.value)
  if (keyword.value.trim()) params.set('q', keyword.value.trim())
  return params
}

async function loadMaterials() {
  requestGen += 1
  loadMoreController?.abort()
  loadMoreController = null
  loadingMore.value = false
  loadMoreError.value = ''
  currentPage.value = 1
  hasMore.value = true

  loading.value = true
  catalog.materialsLoading = true
  loadError.value = ''
  const params = buildMaterialParams(1)

  try {
    const res = await latest.run((signal) =>
      apiRequest<MaterialPage>(`/api/materials?${params.toString()}`, { signal }),
    )
    if (res === undefined) return
    materials.value = res.items
    total.value = res.total
    catalog.materialsTotal = res.total
    hasMore.value = res.items.length >= pageSize && materials.value.length < res.total
    loading.value = false
    catalog.materialsLoading = false
  } catch (error) {
    loading.value = false
    catalog.materialsLoading = false
    loadError.value = (error as Error).message || '加载资料失败'
  }
}

async function loadMoreMaterials() {
  if (loading.value || loadingMore.value || !hasMore.value) return
  const gen = requestGen
  const nextPage = currentPage.value + 1
  loadingMore.value = true
  loadMoreError.value = ''
  loadMoreController?.abort()
  const controller = new AbortController()
  loadMoreController = controller

  try {
    const params = buildMaterialParams(nextPage)
    const res = await apiRequest<MaterialPage>(`/api/materials?${params.toString()}`, {
      signal: controller.signal,
    })
    if (gen !== requestGen) return
    const existingIds = new Set(materials.value.map((m) => m.id))
    const appended = res.items.filter((m) => !existingIds.has(m.id))
    if (appended.length > 0) {
      materials.value = [...materials.value, ...appended]
    }
    currentPage.value = nextPage
    total.value = res.total
    catalog.materialsTotal = res.total
    hasMore.value = res.items.length >= pageSize && materials.value.length < res.total
  } catch (error) {
    if (isAbortError(error) || gen !== requestGen) return
    loadMoreError.value = (error as Error).message || '加载更多资料失败'
  } finally {
    if (gen === requestGen) {
      loadingMore.value = false
      loadMoreController = null
    }
  }
}

useInfiniteScroll({
  sentinelRef: sentinelEl,
  onLoadMore: loadMoreMaterials,
  enabled: computed(() => !loading.value && !loadingMore.value && hasMore.value && !loadMoreError.value),
})

/* ------------------------------------------------------------------ 交互 */
function selectCourse(name: string | null) {
  const next = name && courseName.value !== name ? name : null
  setQuery({ course: next, collection: null, page: null })
}

function selectCollection(colId: number | null) {
  setQuery({ collection: colId, course: null, page: null })
}

function resetAllFilters() {
  router.replace({ query: activeCategory.value === 'major' ? { category: 'major' } : {} })
}

async function handleDownload(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('游客可浏览目录，登录后即可免费下载资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  if (downloadingId.value === item.id) return
  downloadingId.value = item.id
  try {
    await downloadMaterialDirect(item.id)
    item.download_count += 1
  } catch (error) {
    snackbar.error((error as Error).message || '获取下载链接失败')
  } finally {
    downloadingId.value = null
  }
}

function isOwner(item: Material): boolean {
  return !!auth.user && item.uploader_id === auth.user.id
}

function canManageOutdated(item: Material): boolean {
  return isOwner(item) || auth.isAdmin
}

function openOutdatedDialog(item: Material) {
  outdatedTarget.value = item
  outdatedMode.value = canManageOutdated(item) ? 'manage' : 'feedback'
}

function handleOutdatedUpdated(payload: Partial<Material> & { id: number }) {
  materials.value = materials.value.map((m) => (m.id === payload.id ? { ...m, ...payload } : m))
  if (catalog.previewMaterial?.id === payload.id) {
    catalog.previewMaterial = { ...catalog.previewMaterial, ...payload }
  }
}

function handleMaterialEdited(updated: Material) {
  materials.value = materials.value.map((m) => (m.id === updated.id ? updated : m))
  if (catalog.previewMaterial?.id === updated.id) {
    catalog.previewMaterial = updated
  }
  loadMajorCourses()
  loadMaterials()
}

function handleReport(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再提交举报')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  reporting.value = item
}

function openMaterialDetail(item: Material, commentId: number | null = null) {
  router.push({
    path: `/materials/${item.id}`,
    query: commentId ? { comment: String(commentId) } : {},
  })
}

function handlePreview(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('登录后即可在线预览资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  catalog.openPreview(item)
}

async function handleToggleLike(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('登录后即可点赞资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  try {
    const res = await apiRequest<{ liked: boolean; like_count: number }>(
      `/api/materials/${item.id}/like`,
      { method: 'POST' },
    )
    item.liked_by_me = res.liked
    item.like_count = res.like_count
  } catch (e) {
    snackbar.error((e as Error).message || '点赞失败')
  }
}

async function handleToggleFavorite(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('登录后即可收藏资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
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
  }
}

function openComments(item: Material, commentId: number | null = null) {
  openMaterialDetail(item, commentId)
}

function openMaterialShare(item: Material) {
  const url = `${window.location.origin}${window.location.pathname}#/materials/${item.id}`
  shareTarget.value = {
    title: item.title,
    subtitle: `${item.major_name} · ${item.course_name}`,
    url,
    shareApiPath: `/api/materials/${item.id}/share`,
    onShared: (count) => {
      item.share_count = count
    },
  }
}

function openCommentShare(comment: CommentItem) {
  const url = `${window.location.origin}${window.location.pathname}#/materials/${comment.material_id}?comment=${comment.id}`
  shareTarget.value = {
    title: `来自 ${comment.user_nickname} 的评论`,
    subtitle: comment.content.slice(0, 80),
    url,
    shareApiPath: `/api/comments/${comment.id}/share`,
    onShared: (count) => {
      comment.share_count = count
    },
  }
}

watch(
  () => catalog.lastCommentDelta.seq,
  () => {
    const { materialId, delta } = catalog.lastCommentDelta
    const target = materials.value.find((m) => m.id === materialId)
    if (target && (!catalog.commentTarget || catalog.commentTarget.id !== materialId)) {
      target.comment_count = Math.max(0, target.comment_count + delta)
    }
  },
)

watch(
  () => catalog.shareCommentSeq,
  () => {
    if (catalog.shareCommentTarget) {
      openCommentShare(catalog.shareCommentTarget)
    }
  },
)

async function syncDeepLinkComment() {
  const matId = parseOptionalInt(route.query.material)
  if (!matId) return
  const cmtId = parseOptionalInt(route.query.comment)
  await router.replace({
    path: `/materials/${matId}`,
    query: cmtId ? { comment: String(cmtId) } : {},
  })
}

watch(
  () => route.fullPath,
  () => {
    document.getElementById('main-content')?.scrollTo({ top: 0 })
    loadMaterials()
  },
)

watch(
  () => [majorId.value, grade.value],
  () => {
    courseBarExpanded.value = false
    loadMajorCourses()
  },
  { immediate: true },
)

watch(
  displayCourseChips,
  async () => {
    await nextTick()
    measureCourseChipsOverflow()
    if (courseChipsRef.value && courseChipsResizeObserver) {
      courseChipsResizeObserver.disconnect()
      courseChipsResizeObserver.observe(courseChipsRef.value)
    }
  },
  { flush: 'post' },
)

watch(
  collectionId,
  () => {
    loadCollectionMeta()
  },
  { immediate: true },
)

watch(
  courseName,
  () => {
    loadViewedCourseMeta()
  },
  { immediate: true },
)

watch(
  () => [catalog.uploadSeq, catalog.collectionSeq],
  () => {
    loadMaterials()
    loadMajorCourses()
    loadCollectionMeta()
    loadViewedCourseMeta()
  },
)

/* -------------------------------------------------- 卡片换位与宽变一次到位 FLIP 动画 */
const prevCardRects = new Map<string, { left: number; top: number; width: number }>()
const activeFlipAnimations = new WeakMap<HTMLElement, Animation>()
let gridResizeObserver: ResizeObserver | null = null
let lastObservedGridWidth = 0
let layoutFlipPending = false

function snapshotCardOffsets() {
  prevCardRects.clear()
  const grid = cardGridRef.value
  if (!grid) return
  lastObservedGridWidth = grid.clientWidth
  for (const child of Array.from(grid.querySelectorAll<HTMLElement>('[data-masonry-card]'))) {
    const id = child.dataset.materialId
    if (!id) continue
    const rect = child.getBoundingClientRect()
    prevCardRects.set(id, {
      left: rect.left,
      top: rect.top,
      width: rect.width,
    })
  }
}

function animateCardReposition(animateWidth = false) {
  const grid = cardGridRef.value
  if (!grid) return
  const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches

  for (const child of Array.from(grid.querySelectorAll<HTMLElement>('[data-masonry-card]'))) {
    const id = child.dataset.materialId
    if (!id) continue
    // 先暂时取消旧动画以读取真实最终布局位置
    activeFlipAnimations.get(child)?.cancel()
    const rect = child.getBoundingClientRect()
    const prev = prevCardRects.get(id)
    prevCardRects.set(id, { left: rect.left, top: rect.top, width: rect.width })

    if (!prev || reduceMotion || rect.width <= 0) continue
    const dx = prev.left - rect.left
    const dy = prev.top - rect.top
    const dw = Math.abs(prev.width - rect.width)
    if (Math.abs(dx) < 1 && Math.abs(dy) < 1 && (!animateWidth || dw < 1)) continue

    const keyframes: Keyframe[] = animateWidth
      ? [
          {
            width: `${prev.width}px`,
            transform: `translate(${dx}px, ${dy}px)`,
          },
          {
            width: `${rect.width}px`,
            transform: 'translate(0, 0)',
          },
        ]
      : [
          { transform: `translate(${dx}px, ${dy}px)` },
          { transform: 'translate(0, 0)' },
        ]

    const anim = child.animate(keyframes, {
      duration: 300,
      easing: 'cubic-bezier(0.2, 0, 0, 1)',
    })
    activeFlipAnimations.set(child, anim)
  }
}

watch(
  [() => !!catalog.commentTarget, () => catalog.sidebarCollapsed],
  async () => {
    if (loading.value || !cardGridRef.value) return
    layoutFlipPending = true
    snapshotCardOffsets()
    await nextTick()
    if (masonryHostRef.value) {
      const w = masonryHostRef.value.clientWidth
      lastObservedGridWidth = w
      masonryColumns.value = computeMasonryColumns(w)
      await nextTick()
    }
    animateCardReposition(true)
    layoutFlipPending = false
  },
  { flush: 'sync' },
)

watch(
  () => [materials.value, loading.value] as const,
  async ([, isLoading]) => {
    if (isLoading) {
      prevCardRects.clear()
      return
    }
    if (masonryHostRef.value) {
      masonryColumns.value = computeMasonryColumns(masonryHostRef.value.clientWidth)
    }
    await nextTick()
    snapshotCardOffsets()
  },
)

onMounted(async () => {
  courseChipsResizeObserver = new ResizeObserver(() => {
    measureCourseChipsOverflow()
  })
  gridResizeObserver = new ResizeObserver(async (entries) => {
    const entry = entries[0]
    const width = entry?.contentRect.width ?? masonryHostRef.value?.clientWidth ?? 0
    if (width <= 0) return
    const nextCols = computeMasonryColumns(width)
    if (nextCols !== masonryColumns.value) {
      snapshotCardOffsets()
      masonryColumns.value = nextCols
      await nextTick()
      lastObservedGridWidth = width
      animateCardReposition(false)
      return
    }
    if (!cardGridRef.value || layoutFlipPending) return
    if (Math.abs(width - lastObservedGridWidth) < 2) return
    lastObservedGridWidth = width
    animateCardReposition(false)
  })
  if (masonryHostRef.value) {
    masonryColumns.value = computeMasonryColumns(masonryHostRef.value.clientWidth)
    gridResizeObserver.observe(masonryHostRef.value)
  }
  await Promise.all([catalog.loadMajors(), loadMaterials()])
  await syncDeepLinkComment()
})

onUnmounted(() => {
  loadMoreController?.abort()
  loadMoreController = null
  courseChipsResizeObserver?.disconnect()
  courseChipsResizeObserver = null
  gridResizeObserver?.disconnect()
  gridResizeObserver = null
})
</script>

<template>
  <div class="w-full space-y-5 px-4 py-4 sm:px-6 lg:px-8">
    <!-- 当前合集筛选横幅 -->
    <div
      v-if="collectionId && activeCollection"
      class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-outline-variant/60 bg-surface-container-low px-4 py-3.5"
    >
      <div class="min-w-0 space-y-1">
        <div class="flex flex-wrap items-center gap-2">
          <MIcon
            :name="activeCollection.scope === 'public' ? 'folder_open' : 'collections_bookmark'"
            :size="20"
            class="text-primary"
          />
          <h2 class="typescale-title-md font-semibold text-on-surface">{{ activeCollection.title }}</h2>
          <MTag
            :label="`${activeCollection.scope === 'public' ? '专业专题' : '个人合集'} · ${activeCollection.item_count} 份资料`"
            :tone="activeCollection.scope === 'public' ? 'secondary' : 'tertiary'"
          />
          <MTag
            v-if="activeCollection.scope !== 'public' && activeCollection.creator_major_name"
            :label="activeCollection.creator_major_name"
            tone="secondary"
            icon="school"
          />
        </div>
        <p class="typescale-body-sm text-on-surface-variant">
          <template v-if="activeCollection.scope === 'public'">
            公共专业专题 · 所有同学均可向本专题投递资料<template v-if="activeCollection.description"> · {{ activeCollection.description }}</template>
          </template>
          <template v-else>
            由
            <button
              type="button"
              class="cursor-pointer font-medium text-primary hover:underline"
              @click="router.push(`/users/${activeCollection.user_id}`)"
            >
              {{ activeCollection.creator_nickname }}
            </button>
            整理<template v-if="activeCollection.description"> · {{ activeCollection.description }}</template>
          </template>
        </p>
      </div>
      <MButton variant="tonal" size="s" icon="close" @click="selectCollection(null)">
        {{ activeCollection.scope === 'public' ? '退出专题视图' : '退出合集视图' }}
      </MButton>
    </div>

    <!-- 跨专业同课程快速筛选条 -->
    <div
      v-else-if="activeCategory === 'course' && (majorId || courseName)"
      class="space-y-2 rounded-2xl border border-outline-variant/40 bg-surface-container-low/60 px-4 py-3"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5 typescale-label-md text-on-surface-variant">
          <MIcon name="menu_book" :size="16" class="text-primary" />
          <span>
            <template v-if="courseName">
              正在查看「<strong class="text-on-surface">{{ courseName }}</strong>」跨专业共享资料
              <template v-if="viewedCourseMeta">（{{ formatCourseShareLabel(viewedCourseMeta) }}）</template>
            </template>
            <template v-else-if="displayCourseChips.length > 0">
              按课程筛选（同课程自动汇聚全校共享资料）
            </template>
            <template v-else>
              当前专业下暂无已上传课程，可直接关联其他专业已有课程
            </template>
          </span>
          <span
            v-if="displayCourseChips.length > 0"
            class="rounded-full bg-surface-container-high px-2 py-0.5 typescale-label-sm tabular-nums text-on-surface-variant"
          >
            {{ displayCourseChips.length }} 门课程
          </span>
        </div>
        <div class="flex shrink-0 flex-wrap items-center gap-1.5">
          <MButton
            v-if="canSyncViewedCourseToMyMajor && userOwnMajor"
            variant="tonal"
            size="xs"
            icon="link"
            :loading="syncingCourseToMyMajor"
            @click="syncViewedCourseToMyMajor"
          >
            同步到「{{ userOwnMajor.name }}」
          </MButton>
          <MButton
            v-if="activeMajorObj && activeMajorObj.code !== 'GENERAL'"
            variant="tonal"
            size="xs"
            icon="link"
            @click="linkCourseOpen = true"
          >
            关联跨专业课程
          </MButton>
          <MButton v-if="courseName" variant="text" size="xs" icon="close" @click="selectCourse(null)">
            全部课程
          </MButton>
          <MButton
            v-if="courseChipsOverflow"
            variant="text"
            size="xs"
            :trailing-icon="courseBarExpanded ? 'arrow_drop_up' : 'arrow_drop_down'"
            :aria-expanded="courseBarExpanded"
            aria-controls="home-course-chips"
            @click="courseBarExpanded = !courseBarExpanded"
          >
            {{ courseBarExpanded ? '收起' : `展开全部 (${displayCourseChips.length})` }}
          </MButton>
        </div>
      </div>
      <div
        v-if="displayCourseChips.length > 0"
        id="home-course-chips"
        ref="courseChipsRef"
        :class="[
          'flex flex-wrap gap-1.5 transition-[max-height] spring-spatial-fast',
          courseBarExpanded
            ? 'max-h-[320px] overflow-y-auto overscroll-contain pr-1'
            : 'max-h-[74px] overflow-hidden',
        ]"
      >
        <MChip
          variant="filter"
          label="全部课程"
          :selected="!courseName"
          @update:selected="selectCourse(null)"
        />
        <MChip
          v-for="courseItem in displayCourseChips"
          :key="courseItem.name"
          variant="filter"
          :label="courseItem.name"
          :title="formatCourseShareLabel(courseItem)"
          :selected="courseName === courseItem.name"
          @update:selected="selectCourse(courseItem.name)"
        />
      </div>
    </div>

    <MBanner v-if="loadError" tone="error" title="加载资料失败">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <span>{{ loadError }}</span>
        <MButton variant="tonal" size="xs" @click="loadMaterials">重新加载</MButton>
      </div>
    </MBanner>

    <div ref="masonryHostRef" class="w-full">
      <div
        v-if="loading"
        class="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,340px),1fr))]"
      >
        <MCard v-for="index in 6" :key="index" variant="outlined">
          <MSkeleton variant="text" :lines="4" />
        </MCard>
      </div>

      <MEmptyState
        v-else-if="!loadError && materials.length === 0"
        icon="folder_open"
        title="当前筛选条件下暂无资料"
        description="可以直接关联其他专业已有课程到本目录，或成为第一个分享该课程资料的同学"
      >
        <template #actions>
          <MButton v-if="hasActiveFilters" variant="tonal" @click="resetAllFilters">
            查看全部资料
          </MButton>
          <MButton
            v-if="activeMajorObj && activeMajorObj.code !== 'GENERAL'"
            variant="tonal"
            icon="link"
            @click="linkCourseOpen = true"
          >
            关联跨专业课程
          </MButton>
          <MButton variant="filled" icon="upload" @click="catalog.requestUpload()">
            上传资料
          </MButton>
        </template>
      </MEmptyState>

      <div
        v-else-if="materials.length > 0"
        ref="cardGridRef"
        class="flex items-start gap-4"
      >
        <div
          v-for="(colItems, colIdx) in masonryColumnItems"
          :key="`col-${colIdx}`"
          class="flex min-w-0 flex-1 flex-col gap-4"
        >
          <MCard
            v-for="item in colItems"
            :key="item.id"
            data-masonry-card
            :data-material-id="item.id"
            variant="outlined"
            class="flex min-w-0 flex-col transition-[box-shadow,border-color] spring-effects-fast hover:border-outline hover:shadow-xs"
          >
        <div class="flex items-start gap-2.5">
          <div class="mt-0.5 flex shrink-0 items-center gap-1.5">
            <MTag
              v-if="item.is_featured"
              label="精选"
              tone="warning"
              icon="workspace_premium"
            />
            <MTag
              v-if="item.is_outdated"
              label="已过时"
              tone="warning"
              icon="history"
            />
            <MTag
              :label="(item.file_ext || 'file').toUpperCase()"
              tone="primary"
            />
          </div>
          <button
            type="button"
            class="min-w-0 flex-1 cursor-pointer text-left line-clamp-2 typescale-title-md text-on-surface transition-colors hover:text-primary"
            @click="openMaterialDetail(item)"
          >
            {{ item.title }}
          </button>
        </div>
        <p
          v-if="item.is_outdated && item.outdated_reason"
          class="rounded-lg bg-warning-container/40 px-2.5 py-1.5 typescale-body-sm text-on-surface-variant"
        >
          <span class="font-medium text-on-surface">过时提示：</span>{{ item.outdated_reason }}
        </p>

        <p
          v-if="item.description"
          class="mt-2.5 line-clamp-2 typescale-body-md text-on-surface-variant"
        >
          {{ item.description }}
        </p>

        <div
          class="mt-3 flex flex-wrap items-center gap-x-1.5 gap-y-1 typescale-body-sm text-on-surface-variant"
          :title="
            item.category === 'major'
              ? `专业资料 · ${formatBytes(item.file_size)} · ${item.download_count} 次下载${item.semester ? ` · ${item.semester}` : ''}`
              : `${item.major_name} · ${gradeLabel(item.grade)} · ${item.course_name} · ${formatBytes(item.file_size)} · ${item.download_count} 次下载${item.semester ? ` · ${item.semester}` : ''}`
          "
        >
          <template v-if="item.category === 'major'">
            <MTag
              label="专业资料"
              tone="secondary"
              icon="folder_open"
              class="shrink-0"
            />
          </template>
          <template v-else>
            <MTooltip
              :text="
                item.uploader_major_name && item.uploader_major_name !== item.major_name
                  ? `${item.college ? `${item.college} · ` : ''}${item.major_name}（上传者：${item.uploader_major_name}）`
                  : item.college
                    ? `${item.college} · ${item.major_name}`
                    : item.major_name
              "
              placement="top"
            >
              <MTag
                :label="item.major_name"
                tone="secondary"
                icon="school"
                class="max-w-44 truncate"
              />
            </MTooltip>
            <span aria-hidden="true">·</span>
            <span>{{ gradeLabel(item.grade) }}</span>
            <span aria-hidden="true">·</span>
            <button
              type="button"
              class="cursor-pointer rounded-md px-1 py-0.5 font-medium text-primary transition-colors hover:bg-primary/10"
              title="点击查看全校各专业该课程的全部资料"
              @click="selectCourse(item.course_name)"
            >
              {{ item.course_name }}
            </button>
          </template>
          <span aria-hidden="true">·</span>
          <span>{{ formatBytes(item.file_size) }}</span>
          <span aria-hidden="true">·</span>
          <span class="tabular-nums">{{ item.download_count }} 次下载</span>
          <template v-if="item.semester">
            <span aria-hidden="true">·</span>
            <span>{{ item.semester }}</span>
          </template>
        </div>

        <div
          v-if="(item.tags && item.tags.length > 0) || (item.collections && item.collections.length > 0)"
          class="mt-2.5 flex flex-wrap gap-1.5"
        >
          <button
            v-for="col in item.collections"
            :key="`col-${col.id}`"
            type="button"
            class="cursor-pointer rounded-sm transition-opacity hover:opacity-85"
            :title="col.scope === 'public' ? '点击查看该专业专题全部资料' : '点击查看该个人合集全部资料'"
            @click="selectCollection(col.id)"
          >
            <MTag
              :label="`${col.scope === 'public' ? '专题' : '个人合集'} · ${col.title}`"
              :tone="col.scope === 'public' ? 'secondary' : 'tertiary'"
              :icon="col.scope === 'public' ? 'folder_open' : 'collections_bookmark'"
            />
          </button>
          <button
            v-for="tag in item.tags"
            :key="tag"
            type="button"
            class="cursor-pointer rounded-sm transition-opacity hover:opacity-85"
            title="点击按该标签筛选"
            @click="setQuery({ tag: activeTag === tag ? null : tag, page: null })"
          >
            <MTag :label="tag" :tone="activeTag === tag ? 'primary' : 'neutral'" />
          </button>
        </div>

        <div class="mt-auto pt-4 space-y-2">
          <!-- 作者行：头像、名称、徽章与「精选作者」保持在同一行 -->
          <div class="flex min-w-0 items-center gap-1.5 typescale-body-sm text-on-surface-variant">
            <button
              type="button"
              class="group/user inline-flex min-w-0 cursor-pointer items-center gap-1.5 rounded-full py-0.5 pr-1 text-left transition-colors hover:text-primary"
              title="查看该用户的个人主页"
              @click="router.push(`/users/${item.uploader_id}`)"
            >
              <MAvatar
                :src="resolveApiUrl(item.uploader_avatar_url)"
                :name="item.uploader_nickname"
                size="s"
                class="!h-6 !w-6 shrink-0 !typescale-label-sm"
              />
              <span class="truncate group-hover/user:underline">{{ item.uploader_nickname }}</span>
            </button>
            <span class="inline-flex shrink-0 items-center gap-1">
              <MStatusPill
                icon-only
                :badge="item.uploader_badge_kind"
                :label="item.uploader_badge"
                :role="item.uploader_role"
              />
              <span
                v-if="(item.uploader_is_featured_author || item.uploader_badge_kind === 'featured_author') && item.uploader_role !== 'admin'"
                class="featured-author-home-label inline-flex items-center rounded-full px-1.5 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
              >
                精选作者
              </span>
              <span
                v-if="(item.uploader_is_contributor || item.uploader_badge_kind === 'contributor') && item.uploader_role !== 'admin'"
                class="contributor-badge-pill inline-flex items-center gap-0.5 rounded-full px-1.5 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
              >
                <MIcon name="workspace_premium" :size="12" class="text-[#059669] dark:text-[#34d399]" />
                <span>贡献者</span>
              </span>
            </span>
          </div>

          <!-- 互动与管理操作行 -->
          <div class="flex flex-wrap items-center justify-between gap-1">
            <div class="flex flex-wrap items-center gap-0.5">
              <MTooltip :text="`点赞 (${item.like_count})`" placement="top">
                <MButton
                  variant="text"
                  size="xs"
                  :icon="item.liked_by_me ? 'favorite' : 'favorite_border'"
                  :icon-filled="Boolean(item.liked_by_me)"
                  :tone="item.liked_by_me ? 'error' : 'neutral'"
                  :aria-label="`点赞 (${item.like_count})`"
                  class="!px-2 !gap-1 tabular-nums"
                  @click="handleToggleLike(item)"
                >
                  {{ item.like_count ?? 0 }}
                </MButton>
              </MTooltip>
              <MTooltip :text="`评论 (${item.comment_count})`" placement="top">
                <MButton
                  variant="text"
                  size="xs"
                  icon="chat_bubble_outline"
                  tone="neutral"
                  :aria-label="`评论 (${item.comment_count})`"
                  class="!px-2 !gap-1 tabular-nums"
                  @click="openComments(item)"
                >
                  {{ item.comment_count ?? 0 }}
                </MButton>
              </MTooltip>
              <MTooltip :text="`收藏 (${item.favorite_count})`" placement="top">
                <MButton
                  variant="text"
                  size="xs"
                  :icon="item.favorited_by_me ? 'bookmark' : 'bookmark_border'"
                  :icon-filled="Boolean(item.favorited_by_me)"
                  :tone="item.favorited_by_me ? 'favorite' : 'neutral'"
                  :aria-label="`收藏 (${item.favorite_count})`"
                  class="!px-2 !gap-1 tabular-nums"
                  @click="handleToggleFavorite(item)"
                >
                  {{ item.favorite_count ?? 0 }}
                </MButton>
              </MTooltip>
              <MTooltip :text="`分享 (${item.share_count})`" placement="top">
                <MButton
                  variant="text"
                  size="xs"
                  icon="share"
                  tone="neutral"
                  :aria-label="`分享 (${item.share_count})`"
                  class="!px-2 !gap-1 tabular-nums"
                  @click="openMaterialShare(item)"
                >
                  {{ item.share_count ?? 0 }}
                </MButton>
              </MTooltip>
            </div>

            <div class="flex shrink-0 items-center gap-0.5">
              <MTooltip
                v-if="canManageOutdated(item)"
                :text="
                  item.outdated_feedback_count
                    ? `管理过时标记（${item.outdated_feedback_count} 条反馈待核实）`
                    : item.is_outdated
                      ? '管理过时标记（当前已标记过时）'
                      : '标记或管理过时状态'
                "
                placement="top"
              >
                <MIconButton
                  icon="history"
                  size="xs"
                  :variant="item.is_outdated || item.outdated_feedback_count ? 'tonal' : 'standard'"
                  aria-label="管理资料过时状态"
                  @click="openOutdatedDialog(item)"
                />
              </MTooltip>
              <MTooltip
                v-else-if="auth.canUpload"
                :text="item.outdated_feedback_by_me ? '已提交过时反馈' : '反馈该资料可能已过时'"
                placement="top"
              >
                <MIconButton
                  icon="history"
                  size="xs"
                  :variant="item.outdated_feedback_by_me ? 'tonal' : 'standard'"
                  aria-label="反馈资料可能已过时"
                  @click="openOutdatedDialog(item)"
                />
              </MTooltip>
              <MTooltip v-if="canManageOutdated(item)" text="编辑资料信息" placement="top">
                <MIconButton
                  icon="edit"
                  size="xs"
                  aria-label="编辑资料信息"
                  @click="catalog.loadMajors(); editingMaterial = item"
                />
              </MTooltip>
              <MTooltip v-if="isOwner(item)" text="删除资料" placement="top">
                <MIconButton
                  icon="delete_outline"
                  size="xs"
                  tone="error"
                  aria-label="删除资料"
                  @click="deleting = item"
                />
              </MTooltip>
              <MTooltip v-else text="举报资料" placement="top">
                <MIconButton
                  icon="flag"
                  size="xs"
                  tone="error"
                  aria-label="举报资料"
                  @click="handleReport(item)"
                />
              </MTooltip>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-end gap-1.5">
            <MButton
              v-if="canPreviewExt(item.file_ext)"
              variant="tonal"
              size="s"
              icon="visibility"
              @click="handlePreview(item)"
            >
              预览
            </MButton>
            <MButton
              variant="tonal"
              size="s"
              icon="description"
              @click="openMaterialDetail(item)"
            >
              查看详情
            </MButton>
            <MButton
              variant="filled"
              size="s"
              icon="download"
              :loading="downloadingId === item.id"
              @click="handleDownload(item)"
            >
              {{ auth.isLoggedIn ? '下载资料' : '登录后下载' }}
            </MButton>
          </div>
        </div>
          </MCard>
        </div>
      </div>
    </div>

    <InfiniteScrollFooter
      v-if="!loading && !loadError && materials.length > 0"
      ref="footerRef"
      :has-more="hasMore"
      :loading-more="loadingMore"
      :has-items="materials.length > 0"
      :error="loadMoreError"
      done-text="已加载全部资料"
      @retry="loadMoreMaterials"
    />

    <ReportDialog
      :material="reporting"
      @close="reporting = null"
      @submitted="snackbar.show('举报已提交，管理员将尽快核查处理')"
    />

    <DeleteMaterialDialog
      :material="deleting"
      @close="deleting = null"
    />

    <EditMaterialDialog
      :material="editingMaterial"
      :majors="catalog.majors"
      @close="editingMaterial = null"
      @updated="handleMaterialEdited"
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

    <LinkCourseDialog
      v-model:open="linkCourseOpen"
      :target-major="activeMajorObj"
      :default-grade="grade"
      @linked="onCourseLinked"
    />
  </div>
</template>

<style scoped>
.featured-author-home-label {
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

:root[data-theme='dark'] .featured-author-home-label {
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
  .featured-author-home-label {
    border-color: CanvasText;
    background: Canvas;
    color: CanvasText;
  }
}
</style>

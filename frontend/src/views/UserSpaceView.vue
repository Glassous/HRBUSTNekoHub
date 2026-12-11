<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, ApiError, resolveApiUrl } from '../api/client'
import DynamicCard from '../components/DynamicCard.vue'
import ReportDialog from '../components/ReportDialog.vue'
import ShareDialog from '../components/ShareDialog.vue'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MDialog,
  MEmptyState,
  MIcon,
  MIconButton,
  MList,
  MListItem,
  MLoadingIndicator,
  MSegmentedButton,
  MSelect,
  MStatusPill,
  MTag,
  MTextField,
  useSnackbar,
  type IconName,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import { useCatalogStore } from '../stores/catalog'
import type {
  CollectionSummary,
  DynamicPostItem,
  FavoriteCommentItem,
  Material,
  PublicUserSpaceData,
  UserFollowItem,
} from '../types'
import { downloadMaterialDirect } from '../utils/download'
import { canPreviewExt, formatBytes, formatDateTime, gradeLabel } from '../utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

type SpaceTab = 'uploads' | 'collections' | 'dynamics' | 'likes' | 'favorites' | 'follows'

function parseInitialTab(): SpaceTab {
  const t = route.query.tab
  if (
    t === 'collections' ||
    t === 'dynamics' ||
    t === 'likes' ||
    t === 'favorites' ||
    t === 'follows' ||
    t === 'uploads'
  ) {
    return t
  }
  return 'uploads'
}

const targetUserId = computed(() => {
  const n = Number(route.params.id)
  return Number.isInteger(n) && n > 0 ? n : 0
})

const activeTab = ref<SpaceTab>(parseInitialTab())
const likesSubTab = ref<'materials' | 'comments'>('materials')
const favoritesSubTab = ref<'materials' | 'comments'>('materials')
const followsSubTab = ref<'following' | 'followers'>('following')

const spaceData = ref<PublicUserSpaceData | null>(null)
const spaceLoading = ref(true)
const spaceError = ref('')
const spacePrivate = ref(false)
const followBusy = ref(false)
const shareOpen = ref(false)

const materials = ref<Material[]>([])
const materialsLoaded = ref(false)
const materialsLoading = ref(false)
const uploadsPrivateError = ref(false)
const uploadSearch = ref('')
const uploadCollectionFilter = ref<string>('all')

const collections = ref<CollectionSummary[]>([])
const collectionsLoaded = ref(false)
const collectionsLoading = ref(false)
const collectionsPrivateError = ref(false)

const likedMaterials = ref<Material[]>([])
const likedComments = ref<FavoriteCommentItem[]>([])
const likesLoaded = ref(false)
const likesLoading = ref(false)
const likesPrivateError = ref(false)

const favoritedMaterials = ref<Material[]>([])
const favoritedComments = ref<FavoriteCommentItem[]>([])
const favoritesLoaded = ref(false)
const favoritesLoading = ref(false)
const favoritesPrivateError = ref(false)

const followingList = ref<UserFollowItem[]>([])
const followersList = ref<UserFollowItem[]>([])
const followsLoaded = ref(false)
const followsLoading = ref(false)
const followingPrivateError = ref(false)
const followersPrivateError = ref(false)
const listFollowBusyId = ref<number | null>(null)
const downloadingId = ref<number | null>(null)

const dynamics = ref<DynamicPostItem[]>([])
const dynamicsLoaded = ref(false)
const dynamicsLoading = ref(false)
const dynamicsPrivateError = ref(false)
const deletingDynamicId = ref<number | null>(null)
const deletingDynamicBusy = ref(false)
const reportingDynamic = ref<DynamicPostItem | null>(null)
const sharingDynamic = ref<DynamicPostItem | null>(null)

const dynamicShareUrl = computed(() =>
  sharingDynamic.value
    ? `${window.location.origin}${window.location.pathname}#/dynamics?dynamic=${sharingDynamic.value.id}`
    : '',
)

const shareUrl = computed(() =>
  targetUserId.value
    ? `${window.location.origin}${window.location.pathname}#/users/${targetUserId.value}`
    : '',
)

interface NavSectionItem {
  id: SpaceTab
  label: string
  icon: IconName
  count: number
}

const navSections = computed<NavSectionItem[]>(() => {
  const s = spaceData.value
  if (!s) return []
  const items: NavSectionItem[] = [
    { id: 'uploads', label: '上传资料', icon: 'upload_file', count: s.stats.upload_count },
    { id: 'collections', label: 'TA 的合集', icon: 'collections_bookmark', count: s.stats.collection_count },
    { id: 'dynamics', label: 'TA 的动态', icon: 'dynamic_feed', count: s.stats.dynamic_count ?? 0 },
  ]
  if (s.privacy.show_likes || s.is_self) {
    items.push({
      id: 'likes',
      label: 'TA 的点赞',
      icon: 'favorite',
      count: likesLoaded.value ? likedMaterials.value.length + likedComments.value.length : 0,
    })
  }
  if (s.privacy.show_favorites || s.is_self) {
    items.push({
      id: 'favorites',
      label: 'TA 的收藏',
      icon: 'bookmark',
      count: favoritesLoaded.value ? favoritedMaterials.value.length + favoritedComments.value.length : 0,
    })
  }
  items.push({
    id: 'follows',
    label: '关注与粉丝',
    icon: 'group',
    count: s.stats.following_count + s.stats.follower_count,
  })
  return items
})

const uploadFilterOptions = computed(() => [
  { value: 'all', label: `全部上传 (${materials.value.length})` },
  ...collections.value.map((col) => ({
    value: String(col.id),
    label: `${col.title} (${col.item_count})`,
  })),
])

const filteredUploads = computed(() => {
  let list = materials.value
  if (uploadCollectionFilter.value !== 'all') {
    const colId = Number(uploadCollectionFilter.value)
    const col = collections.value.find((c) => c.id === colId)
    if (col) {
      const idSet = new Set(col.material_ids)
      list = list.filter((m) => idSet.has(m.id))
    }
  }
  const q = uploadSearch.value.trim().toLowerCase()
  if (q) {
    list = list.filter(
      (m) =>
        m.title.toLowerCase().includes(q) ||
        m.course_name.toLowerCase().includes(q) ||
        m.file_name.toLowerCase().includes(q),
    )
  }
  return list
})

function syncTopbarState() {
  const s = spaceData.value
  if (!s) {
    catalog.viewingSpace = null
    return
  }
  catalog.viewingSpace = {
    userId: s.user.id,
    nickname: s.user.nickname,
    avatarUrl: s.user.avatar_url,
    badge: s.user.badge,
    badgeLabel: s.user.badge_label,
    role: s.user.role,
    majorName: s.user.major_name,
    isSelf: s.is_self,
    isFollowing: s.is_following,
    followBusy: followBusy.value,
    onToggleFollow: handleToggleFollow,
    onShareSpace: () => {
      shareOpen.value = true
    },
  }
}

function resetTabCaches() {
  materials.value = []
  materialsLoaded.value = false
  uploadsPrivateError.value = false
  collections.value = []
  collectionsLoaded.value = false
  collectionsPrivateError.value = false
  likedMaterials.value = []
  likedComments.value = []
  likesLoaded.value = false
  likesPrivateError.value = false
  favoritedMaterials.value = []
  favoritedComments.value = []
  favoritesLoaded.value = false
  favoritesPrivateError.value = false
  followingList.value = []
  followersList.value = []
  followsLoaded.value = false
  followingPrivateError.value = false
  followersPrivateError.value = false
  uploadSearch.value = ''
  uploadCollectionFilter.value = 'all'
  dynamics.value = []
  dynamicsLoaded.value = false
  dynamicsPrivateError.value = false
}

async function loadSpaceOverview() {
  if (!targetUserId.value) {
    spaceError.value = '无效的用户 ID'
    spaceLoading.value = false
    catalog.viewingSpace = null
    return
  }

  spaceLoading.value = true
  spaceError.value = ''
  spacePrivate.value = false
  spaceData.value = null
  resetTabCaches()

  try {
    const res = await apiRequest<PublicUserSpaceData>(`/api/users/${targetUserId.value}/space`)
    spaceData.value = res
    document.title = `${res.user.nickname} 的空间 · 理工猫咖`
    syncTopbarState()
    await ensureTabLoaded(activeTab.value)
  } catch (e) {
    catalog.viewingSpace = null
    if (e instanceof ApiError && e.status === 403) {
      spacePrivate.value = true
      spaceError.value = e.message || '该用户已关闭个人主页访问'
    } else {
      spaceError.value = (e as Error).message || '加载用户主页失败'
    }
  } finally {
    spaceLoading.value = false
  }
}

async function ensureTabLoaded(tab: SpaceTab) {
  if (!spaceData.value) return
  const uid = spaceData.value.user.id

  if (tab === 'uploads') {
    if (!materialsLoaded.value) {
      const canUploads = spaceData.value.privacy.show_uploads || spaceData.value.is_self
      const canCollections = spaceData.value.privacy.show_collections || spaceData.value.is_self
      if (!canUploads) {
        uploadsPrivateError.value = true
        materialsLoaded.value = true
        return
      }
      materialsLoading.value = true
      uploadsPrivateError.value = false
      try {
        const [matRes, colRes] = await Promise.all([
          apiRequest<{ items: Material[] }>(`/api/users/${uid}/materials`),
          collectionsLoaded.value || !canCollections
            ? Promise.resolve({ items: collections.value })
            : apiRequest<{ items: CollectionSummary[] }>(`/api/users/${uid}/collections`),
        ])
        materials.value = matRes.items
        materialsLoaded.value = true
        if (!collectionsLoaded.value && canCollections) {
          collections.value = colRes.items
          collectionsLoaded.value = true
        }
      } catch (e) {
        if (e instanceof ApiError && e.status === 403) {
          uploadsPrivateError.value = true
          materialsLoaded.value = true
        } else {
          snackbar.error((e as Error).message || '获取上传资料失败')
        }
      } finally {
        materialsLoading.value = false
      }
    }
    return
  }

  if (tab === 'collections') {
    if (!collectionsLoaded.value) {
      if (!spaceData.value.privacy.show_collections && !spaceData.value.is_self) {
        collectionsPrivateError.value = true
        collectionsLoaded.value = true
        return
      }
      collectionsLoading.value = true
      collectionsPrivateError.value = false
      try {
        const res = await apiRequest<{ items: CollectionSummary[] }>(`/api/users/${uid}/collections`)
        collections.value = res.items
        collectionsLoaded.value = true
      } catch (e) {
        if (e instanceof ApiError && e.status === 403) {
          collectionsPrivateError.value = true
          collectionsLoaded.value = true
        } else {
          snackbar.error((e as Error).message || '获取合集列表失败')
        }
      } finally {
        collectionsLoading.value = false
      }
    }
    return
  }

  if (tab === 'dynamics') {
    if (!dynamicsLoaded.value) {
      if (!spaceData.value?.privacy.show_dynamics && !spaceData.value?.is_self) {
        dynamicsPrivateError.value = true
        dynamicsLoaded.value = true
        return
      }
      dynamicsLoading.value = true
      dynamicsPrivateError.value = false
      try {
        const res = await apiRequest<{ items: DynamicPostItem[] }>(`/api/users/${uid}/dynamics`)
        dynamics.value = res.items
        dynamicsLoaded.value = true
      } catch (e) {
        if (e instanceof ApiError && e.status === 403) {
          dynamicsPrivateError.value = true
        } else {
          snackbar.error((e as Error).message || '获取用户动态失败')
        }
      } finally {
        dynamicsLoading.value = false
      }
    }
    return
  }

  if (tab === 'likes') {
    if (!likesLoaded.value) {
      if (!spaceData.value.privacy.show_likes && !spaceData.value.is_self) {
        likesPrivateError.value = true
        likesLoaded.value = true
        return
      }
      likesLoading.value = true
      likesPrivateError.value = false
      try {
        const res = await apiRequest<{ materials: Material[]; comments: FavoriteCommentItem[] }>(
          `/api/users/${uid}/likes`,
        )
        likedMaterials.value = res.materials
        likedComments.value = res.comments
        likesLoaded.value = true
      } catch (e) {
        if (e instanceof ApiError && e.status === 403) {
          likesPrivateError.value = true
          likesLoaded.value = true
        } else {
          snackbar.error((e as Error).message || '获取点赞记录失败')
        }
      } finally {
        likesLoading.value = false
      }
    }
    return
  }

  if (tab === 'favorites') {
    if (!favoritesLoaded.value) {
      if (!spaceData.value.privacy.show_favorites && !spaceData.value.is_self) {
        favoritesPrivateError.value = true
        favoritesLoaded.value = true
        return
      }
      favoritesLoading.value = true
      favoritesPrivateError.value = false
      try {
        const res = await apiRequest<{ materials: Material[]; comments: FavoriteCommentItem[] }>(
          `/api/users/${uid}/favorites`,
        )
        favoritedMaterials.value = res.materials
        favoritedComments.value = res.comments
        favoritesLoaded.value = true
      } catch (e) {
        if (e instanceof ApiError && e.status === 403) {
          favoritesPrivateError.value = true
          favoritesLoaded.value = true
        } else {
          snackbar.error((e as Error).message || '获取收藏记录失败')
        }
      } finally {
        favoritesLoading.value = false
      }
    }
    return
  }

  if (tab === 'follows') {
    if (!followsLoaded.value) {
      const canFollowing = spaceData.value.privacy.show_following || spaceData.value.is_self
      const canFollowers = spaceData.value.privacy.show_followers || spaceData.value.is_self
      followingPrivateError.value = !canFollowing
      followersPrivateError.value = !canFollowers
      if (!canFollowing && !canFollowers) {
        followsLoaded.value = true
        return
      }
      followsLoading.value = true
      try {
        const [followingRes, followersRes] = await Promise.all([
          canFollowing
            ? apiRequest<{ items: UserFollowItem[] }>(`/api/users/${uid}/following`).catch((e) => {
                if (e instanceof ApiError && e.status === 403) {
                  followingPrivateError.value = true
                  return { items: [] as UserFollowItem[] }
                }
                throw e
              })
            : Promise.resolve({ items: [] as UserFollowItem[] }),
          canFollowers
            ? apiRequest<{ items: UserFollowItem[] }>(`/api/users/${uid}/followers`).catch((e) => {
                if (e instanceof ApiError && e.status === 403) {
                  followersPrivateError.value = true
                  return { items: [] as UserFollowItem[] }
                }
                throw e
              })
            : Promise.resolve({ items: [] as UserFollowItem[] }),
        ])
        followingList.value = followingRes.items
        followersList.value = followersRes.items
        followsLoaded.value = true
      } catch (e) {
        snackbar.error((e as Error).message || '获取关注列表失败')
      } finally {
        followsLoading.value = false
      }
    }
  }
}

async function handleToggleFollow() {
  if (!spaceData.value || spaceData.value.is_self || followBusy.value) return
  if (!auth.isLoggedIn) {
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  followBusy.value = true
  syncTopbarState()
  try {
    const res = await apiRequest<{ following: boolean; follower_count: number }>(
      `/api/users/${spaceData.value.user.id}/follow`,
      { method: 'POST' },
    )
    spaceData.value.is_following = res.following
    spaceData.value.stats.follower_count = res.follower_count
    snackbar.show(res.following ? `已关注 ${spaceData.value.user.nickname}` : '已取消关注')
    if (followsLoaded.value) {
      followsLoaded.value = false
      if (activeTab.value === 'follows') {
        await ensureTabLoaded('follows')
      }
    }
  } catch (e) {
    snackbar.error((e as Error).message || '操作关注状态失败')
  } finally {
    followBusy.value = false
    syncTopbarState()
  }
}

async function handleToggleFollowInList(item: UserFollowItem) {
  if (item.is_self || listFollowBusyId.value === item.id) return
  if (!auth.isLoggedIn) {
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  listFollowBusyId.value = item.id
  try {
    const res = await apiRequest<{ following: boolean }>(`/api/users/${item.id}/follow`, {
      method: 'POST',
    })
    for (const list of [followingList.value, followersList.value]) {
      const target = list.find((u) => u.id === item.id)
      if (target) target.is_following = res.following
    }
    snackbar.show(res.following ? `已关注 ${item.nickname}` : '已取消关注')
  } catch (e) {
    snackbar.error((e as Error).message || '操作失败')
  } finally {
    listFollowBusyId.value = null
  }
}

async function handleDownload(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再下载资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  if (downloadingId.value === item.id) return
  downloadingId.value = item.id
  try {
    await downloadMaterialDirect(item.id)
    item.download_count += 1
  } catch (e) {
    snackbar.error((e as Error).message || '下载失败，请稍后重试')
  } finally {
    downloadingId.value = null
  }
}

function handlePreview(item: Material) {
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再预览资料')
    router.push({ path: '/auth', query: { redirect: route.fullPath } })
    return
  }
  catalog.openPreview(item)
}

function viewCollectionInUploads(col: CollectionSummary) {
  uploadCollectionFilter.value = String(col.id)
  activeTab.value = 'uploads'
}

function navigateToUser(userId?: number) {
  if (!userId || userId === targetUserId.value) return
  router.push(`/users/${userId}`)
}

function onDynamicUpdated(updated: DynamicPostItem) {
  dynamics.value = dynamics.value.map((d) => (d.id === updated.id ? updated : d))
}

watch(
  () => catalog.lastDynamicCommentDelta.seq,
  () => {
    const { dynamicId, delta } = catalog.lastDynamicCommentDelta
    if (!dynamicId || !delta) return
    dynamics.value = dynamics.value.map((d) =>
      d.id === dynamicId ? { ...d, comment_count: Math.max(0, (d.comment_count || 0) + delta) } : d,
    )
  },
)

async function confirmDeleteDynamic() {
  if (!deletingDynamicId.value || deletingDynamicBusy.value) return
  deletingDynamicBusy.value = true
  try {
    await apiRequest(`/api/dynamics/${deletingDynamicId.value}`, { method: 'DELETE' })
    dynamics.value = dynamics.value.filter((d) => d.id !== deletingDynamicId.value)
    if (spaceData.value && spaceData.value.stats.dynamic_count !== undefined) {
      spaceData.value.stats.dynamic_count = Math.max(0, spaceData.value.stats.dynamic_count - 1)
    }
    deletingDynamicId.value = null
    snackbar.show('动态已删除')
  } catch (e) {
    snackbar.error((e as Error).message || '删除动态失败')
  } finally {
    deletingDynamicBusy.value = false
  }
}

watch(activeTab, (tab) => {
  ensureTabLoaded(tab)
})

watch(targetUserId, () => {
  activeTab.value = parseInitialTab()
  loadSpaceOverview()
}, { immediate: true })

onUnmounted(() => {
  catalog.viewingSpace = null
})
</script>

<template>
  <div class="w-full px-4 py-5 sm:px-6 lg:px-8">
    <!-- 加载中 -->
    <div v-if="spaceLoading" class="flex flex-col items-center justify-center gap-3 py-24">
      <MLoadingIndicator contained :size="48" label="正在加载用户空间..." />
      <p class="typescale-body-sm text-on-surface-variant">正在加载该用户的个人空间...</p>
    </div>

    <!-- 主页关闭或不存在 -->
    <MCard v-else-if="spaceError || !spaceData" variant="outlined" padding="lg" bare-mobile class="mx-auto max-w-xl">
      <MEmptyState
        :icon="spacePrivate ? 'lock' : 'person_off'"
        :title="spacePrivate ? '该用户已关闭个人主页' : '无法查看该用户空间'"
        :description="spaceError || '用户不存在或暂不可访问'"
      >
        <template #actions>
          <div class="flex flex-wrap items-center justify-center gap-2">
            <span class="sm:hidden">
              <MIconButton
                icon="arrow_back"
                size="s"
                aria-label="返回上一页"
                @click="router.back()"
              />
            </span>
            <span class="hidden sm:inline-flex">
              <MButton variant="tonal" icon="arrow_back" @click="router.back()">返回上一页</MButton>
            </span>
            <MButton variant="filled" icon="home" @click="router.push('/')">回到资料目录</MButton>
          </div>
        </template>
      </MEmptyState>
    </MCard>

    <!-- 左右分栏工作区（充分利用全屏宽度，左侧名片与导航固定，右侧工作区切换） -->
    <div
      v-else
      class="grid grid-cols-1 gap-5 md:grid-cols-[260px_minmax(0,1fr)] lg:grid-cols-[300px_minmax(0,1fr)] md:items-start"
    >
      <!-- 左侧固定名片 + 空间导航栏 -->
      <aside aria-label="用户主页名片与导航" class="space-y-4 md:sticky md:top-20">
        <MCard variant="elevated" padding="md">
          <div class="flex items-start gap-3.5">
            <MAvatar
              :src="resolveApiUrl(spaceData.user.avatar_url)"
              :name="spaceData.user.nickname"
              size="l"
              class="shrink-0"
            />
            <div class="min-w-0 flex-1 space-y-1.5">
              <div class="flex max-w-full items-start gap-1.5">
                <h2 class="min-w-0 break-words typescale-title-md font-semibold leading-snug text-on-surface">
                  {{ spaceData.user.nickname }}
                </h2>
                <MStatusPill
                  icon-only
                  class="mt-0.5 shrink-0"
                  :badge="spaceData.user.badge"
                  :label="spaceData.user.badge_label"
                  :role="spaceData.user.role"
                />
              </div>
              <div class="flex flex-wrap items-center gap-1">
                <span
                  v-if="spaceData.user.is_contributor && spaceData.user.role !== 'admin'"
                  class="contributor-badge-pill inline-flex items-center gap-1 rounded-full px-2 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
                >
                  <MIcon name="workspace_premium" :size="14" class="text-[#059669] dark:text-[#34d399]" />
                  <span>贡献者</span>
                </span>
                <MTag
                  v-if="spaceData.user.major_name"
                  :label="spaceData.user.major_name"
                  tone="secondary"
                  icon="school"
                />
                <MTag
                  v-if="spaceData.user.grade"
                  :label="gradeLabel(spaceData.user.grade)"
                  tone="neutral"
                />
                <MTag
                  v-if="spaceData.user.role === 'admin'"
                  label="管理员"
                  tone="primary"
                  icon="verified_user"
                />
                <MTag
                  v-else
                  :label="spaceData.stats.badge.label"
                  tone="primary"
                  icon="workspace_premium"
                />
              </div>
            </div>
          </div>

          <p
            v-if="spaceData.user.role !== 'admin' && spaceData.stats.badge.hint"
            class="mt-3 typescale-body-sm text-on-surface-variant"
          >
            {{ spaceData.stats.badge.hint }}
          </p>
          <p class="mt-1 typescale-label-sm text-on-surface-variant/80">
            加入于 {{ formatDateTime(spaceData.user.created_at).slice(0, 10) }} · 累计获赞 {{ spaceData.stats.total_likes }} · 下载 {{ spaceData.stats.total_downloads }}
          </p>

          <div class="mt-3.5 grid grid-cols-2 gap-2 text-center">
            <button
              type="button"
              class="cursor-pointer rounded-xl bg-surface-container-low px-2.5 py-2 transition-colors hover:bg-surface-container"
              @click="activeTab = 'uploads'"
            >
              <p class="typescale-title-md tabular-nums font-semibold text-on-surface">{{ spaceData.stats.upload_count }}</p>
              <p class="typescale-label-sm text-on-surface-variant">上传资料</p>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl bg-surface-container-low px-2.5 py-2 transition-colors hover:bg-surface-container"
              @click="activeTab = 'collections'"
            >
              <p class="typescale-title-md tabular-nums font-semibold text-on-surface">{{ spaceData.stats.collection_count }}</p>
              <p class="typescale-label-sm text-on-surface-variant">创建合集</p>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl bg-surface-container-low px-2.5 py-2 transition-colors hover:bg-surface-container"
              @click="activeTab = 'follows'; followsSubTab = 'followers'"
            >
              <p class="typescale-title-md tabular-nums font-semibold text-on-surface">{{ spaceData.stats.follower_count }}</p>
              <p class="typescale-label-sm text-on-surface-variant">粉丝</p>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl bg-surface-container-low px-2.5 py-2 transition-colors hover:bg-surface-container"
              @click="activeTab = 'follows'; followsSubTab = 'following'"
            >
              <p class="typescale-title-md tabular-nums font-semibold text-on-surface">{{ spaceData.stats.following_count }}</p>
              <p class="typescale-label-sm text-on-surface-variant">关注</p>
            </button>
          </div>

          <div class="mt-3 flex gap-2">
            <MButton
              v-if="spaceData.is_self"
              variant="filled"
              size="s"
              icon="bookmarks"
              class="flex-1"
              @click="router.push('/space')"
            >
              管理空间
            </MButton>
            <MButton
              v-else
              :variant="spaceData.is_following ? 'tonal' : 'filled'"
              size="s"
              :icon="spaceData.is_following ? 'check' : 'person_add'"
              :loading="followBusy"
              class="flex-1"
              @click="handleToggleFollow"
            >
              {{ spaceData.is_following ? '已关注' : '关注 TA' }}
            </MButton>
            <MButton
              variant="tonal"
              size="s"
              icon="share"
              @click="shareOpen = true"
            >
              分享
            </MButton>
          </div>
        </MCard>

        <nav aria-label="空间内容分类">
          <MCard variant="outlined" padding="sm">
            <div class="flex gap-1 overflow-x-auto pb-1 md:flex-col md:overflow-visible md:pb-0">
              <button
                v-for="item in navSections"
                :key="item.id"
                type="button"
                :aria-current="activeTab === item.id ? 'page' : undefined"
                :class="[
                  'flex shrink-0 cursor-pointer items-center gap-2.5 rounded-2xl px-3 py-2.5 text-left transition-colors spring-effects-fast',
                  activeTab === item.id
                    ? 'bg-secondary-container font-medium text-on-secondary-container'
                    : 'text-on-surface-variant hover:bg-on-surface/8 hover:text-on-surface',
                ]"
                @click="activeTab = item.id"
              >
                <MIcon
                  :name="item.icon"
                  :size="18"
                  :filled="activeTab === item.id || item.id === 'likes' || item.id === 'favorites'"
                  :class="[
                    'shrink-0',
                    item.id === 'favorites'
                      ? 'text-[#D99B1E] dark:text-[#FFD24C]'
                      : item.id === 'likes'
                        ? 'text-error'
                        : '',
                  ]"
                />
                <span class="whitespace-nowrap typescale-label-lg md:min-w-0 md:flex-1 md:truncate">
                  {{ item.label }}
                </span>
                <span
                  v-if="item.count > 0 || item.id === 'uploads' || item.id === 'collections' || item.id === 'follows'"
                  class="shrink-0 rounded-full bg-surface-container-highest px-2 py-0.5 typescale-label-sm tabular-nums text-on-surface-variant"
                >
                  {{ item.count }}
                </span>
              </button>
            </div>
          </MCard>
        </nav>
      </aside>

      <!-- 右侧主工作区 -->
      <section class="min-w-0 space-y-4">
        <MBanner
          v-if="spaceData.is_self && !spaceData.privacy.allow_space_view"
          tone="warning"
          title="你已关闭对外主页访问"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span>当前仅你本人可预览此页面，其他用户无法访问你的个人主页。</span>
            <MButton
              variant="tonal"
              size="xs"
              icon="shield_person"
              @click="router.push({ path: '/profile', query: { tab: 'privacy' } })"
            >
              前往隐私设置
            </MButton>
          </div>
        </MBanner>

        <!-- 1. 上传资料 -->
        <MCard v-if="activeTab === 'uploads'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <div class="flex items-center gap-2">
              <h2 class="typescale-title-md font-medium text-on-surface">上传资料</h2>
              <span class="rounded-full bg-secondary-container/80 px-2.5 py-0.5 typescale-label-sm tabular-nums text-on-secondary-container">
                共 {{ filteredUploads.length }} 份
              </span>
            </div>
            <div class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center">
              <div class="w-full sm:w-48">
                <MSelect
                  v-model="uploadCollectionFilter"
                  :options="uploadFilterOptions"
                  searchable
                  search-placeholder="筛选合集..."
                  aria-label="按合集筛选上传列表"
                />
              </div>
              <div class="w-full sm:w-64">
                <MTextField
                  v-model="uploadSearch"
                  leading-icon="search"
                  placeholder="搜索标题、课程或文件名..."
                />
              </div>
            </div>
          </div>

          <div v-if="materialsLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载上传资料..." />
          </div>

          <MEmptyState
            v-else-if="uploadsPrivateError"
            icon="lock"
            title="对方未公开上传资料列表"
            :description="`该用户已上传 ${spaceData.stats.upload_count} 份资料，但关闭了列表详情对外展示。`"
          />

          <MEmptyState
            v-else-if="filteredUploads.length === 0"
            icon="folder_open"
            title="暂无公开上传资料"
            :description="uploadSearch || uploadCollectionFilter !== 'all' ? '没有符合筛选条件的资料' : '该用户暂未上传公开资料'"
          />

          <div v-else class="grid grid-cols-1 gap-3 p-4 xl:grid-cols-2">
            <MCard
              v-for="item in filteredUploads"
              :key="item.id"
              variant="filled"
              padding="md"
              class="flex flex-col justify-between gap-3"
            >
              <div class="min-w-0 space-y-2">
                <div class="flex flex-wrap items-start justify-between gap-2">
                  <div class="flex min-w-0 flex-1 items-center gap-1.5">
                    <MTag v-if="item.is_featured" label="精选" tone="warning" icon="workspace_premium" />
                    <MTag v-if="item.is_outdated" label="已过时" tone="warning" icon="history" />
                    <h3 class="truncate typescale-title-sm font-semibold text-on-surface" :title="item.title">
                      {{ item.title }}
                    </h3>
                  </div>
                  <span class="shrink-0 rounded-full bg-surface-container-highest px-2 py-0.5 typescale-label-sm text-on-surface-variant">
                    {{ item.file_ext.toUpperCase().replace(/^\./, '') }} · {{ formatBytes(item.file_size) }}
                  </span>
                </div>

                <div class="flex flex-wrap items-center gap-1.5">
                  <MTag :label="item.major_name" tone="secondary" />
                  <MTag :label="gradeLabel(item.grade)" tone="neutral" />
                  <MTag :label="item.course_name" tone="primary" />
                  <MTag
                    v-for="col in item.collections"
                    :key="col.id"
                    :label="`合集 · ${col.title}`"
                    tone="tertiary"
                  />
                </div>

                <p v-if="item.description" class="line-clamp-2 typescale-body-sm text-on-surface-variant">
                  {{ item.description }}
                </p>
              </div>

              <div class="flex flex-wrap items-center justify-between gap-2 border-t border-outline-variant/40 pt-2.5">
                <span class="typescale-label-sm tabular-nums text-on-surface-variant">
                  {{ item.download_count }} 下载 · {{ item.like_count }} 赞 · {{ item.comment_count }} 评论
                </span>
                <div class="flex shrink-0 items-center gap-1">
                  <MButton
                    variant="text"
                    size="xs"
                    icon="open_in_new"
                    @click="router.push({ path: '/', query: { material: String(item.id) } })"
                  >
                    详情
                  </MButton>
                  <MButton
                    v-if="canPreviewExt(item.file_ext)"
                    variant="text"
                    size="xs"
                    icon="visibility"
                    @click="handlePreview(item)"
                  >
                    预览
                  </MButton>
                  <MButton
                    variant="tonal"
                    size="xs"
                    icon="download"
                    :loading="downloadingId === item.id"
                    @click="handleDownload(item)"
                  >
                    下载
                  </MButton>
                </div>
              </div>
            </MCard>
          </div>
        </MCard>

        <!-- 2. TA 的合集 -->
        <MCard v-else-if="activeTab === 'collections'" variant="outlined" padding="none" bare-mobile>
          <div class="flex items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <div class="flex items-center gap-2">
              <h2 class="typescale-title-md font-medium text-on-surface">TA 的合集</h2>
              <span class="rounded-full bg-secondary-container/80 px-2.5 py-0.5 typescale-label-sm tabular-nums text-on-secondary-container">
                共 {{ collections.length }} 个
              </span>
            </div>
          </div>

          <div v-if="collectionsLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载合集..." />
          </div>

          <MEmptyState
            v-else-if="collectionsPrivateError"
            icon="lock"
            title="对方未公开合集列表"
            :description="`该用户已创建 ${spaceData.stats.collection_count} 个合集，但关闭了合集详情对外展示。`"
          />

          <MEmptyState
            v-else-if="collections.length === 0"
            icon="collections_bookmark"
            title="暂无公开合集"
            description="该用户暂未创建任何资料合集"
          />

          <div v-else class="grid grid-cols-1 gap-4 p-4 md:grid-cols-2 2xl:grid-cols-3">
            <MCard
              v-for="col in collections"
              :key="col.id"
              variant="filled"
              padding="md"
              class="flex flex-col justify-between gap-3"
            >
              <div class="space-y-1.5">
                <div class="flex items-start justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-2">
                    <MIcon name="collections_bookmark" :size="20" class="shrink-0 text-primary" />
                    <h3 class="truncate typescale-title-md font-semibold text-on-surface">
                      {{ col.title }}
                    </h3>
                  </div>
                  <MTag :label="`${col.item_count} 份资料`" tone="tertiary" />
                </div>
                <p v-if="col.description" class="line-clamp-2 typescale-body-sm text-on-surface-variant">
                  {{ col.description }}
                </p>
                <p class="typescale-label-sm text-on-surface-variant">
                  累计 {{ col.total_downloads }} 次下载 · 更新于 {{ formatDateTime(col.updated_at).slice(0, 10) }}
                </p>
              </div>

              <div class="flex flex-wrap items-center justify-end gap-2 border-t border-outline-variant/40 pt-3">
                <MButton
                  variant="text"
                  size="xs"
                  icon="open_in_new"
                  @click="router.push({ path: '/', query: { collection: String(col.id) } })"
                >
                  在目录中打开
                </MButton>
                <MButton
                  variant="tonal"
                  size="xs"
                  icon="folder_open"
                  @click="viewCollectionInUploads(col)"
                >
                  查看合集内文件
                </MButton>
              </div>
            </MCard>
          </div>
        </MCard>

        <!-- 2b. TA 的动态 -->
        <MCard v-else-if="activeTab === 'dynamics'" variant="outlined" padding="none">
          <div class="flex items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <div class="flex items-center gap-2">
              <h2 class="typescale-title-md font-medium text-on-surface">TA 的动态</h2>
              <span class="rounded-full bg-secondary-container/80 px-2.5 py-0.5 typescale-label-sm tabular-nums text-on-secondary-container">
                共 {{ dynamics.length }} 条
              </span>
            </div>
            <MButton
              variant="text"
              size="xs"
              icon="dynamic_feed"
              @click="router.push('/dynamics')"
            >
              进入动态广场
            </MButton>
          </div>

          <div v-if="dynamicsLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载动态..." />
          </div>

          <MEmptyState
            v-else-if="dynamicsPrivateError"
            icon="lock"
            title="对方未公开校园动态"
            description="该用户在隐私设置中关闭了动态对外展示。"
          />

          <MEmptyState
            v-else-if="dynamics.length === 0"
            icon="dynamic_feed"
            title="暂无公开校园动态"
            description="该用户暂未发布校园动态"
          />

          <div v-else class="space-y-3 p-4">
            <DynamicCard
              v-for="dyn in dynamics"
              :key="dyn.id"
              :post="dyn"
              :clickable-author="false"
              @updated="onDynamicUpdated"
              @deleted="deletingDynamicId = $event"
              @share="sharingDynamic = $event"
              @report="reportingDynamic = $event"
              @open-comments="catalog.openDynamicComments($event)"
            />
          </div>
        </MCard>

        <!-- 3. TA 的点赞 -->
        <MCard v-else-if="activeTab === 'likes'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">
              TA 的点赞
              <MTag v-if="spaceData.is_self && !spaceData.privacy.show_likes" label="仅自己可见" tone="neutral" class="ml-2" />
            </h2>
            <MSegmentedButton
              v-if="!likesPrivateError"
              v-model="likesSubTab"
              :items="[
                { value: 'materials', label: `资料 (${likedMaterials.length})` },
                { value: 'comments', label: `评论 (${likedComments.length})` },
              ]"
              density="compact"
            />
          </div>

          <div v-if="likesLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载点赞记录..." />
          </div>

          <MEmptyState
            v-else-if="likesPrivateError"
            icon="lock"
            title="点赞记录未公开"
            description="该用户未开启对外展示点赞记录"
          />

          <template v-else-if="likesSubTab === 'materials'">
            <MEmptyState
              v-if="likedMaterials.length === 0"
              icon="favorite_border"
              title="暂无点赞的资料"
              description="该用户还没有点赞过公开资料"
            />
            <MList v-else divided>
              <MListItem
                v-for="item in likedMaterials"
                :key="item.id"
                :lines="2"
              >
                <template #leading>
                  <MIcon name="favorite" :size="24" filled class="text-error" />
                </template>
                <div class="flex flex-wrap items-center gap-2">
                  <MTag v-if="item.is_featured" label="精选" tone="warning" icon="workspace_premium" />
                  <MTag v-if="item.is_outdated" label="已过时" tone="warning" icon="history" />
                  <span class="truncate">{{ item.title }}</span>
                </div>
                <template #supporting>
                  {{ item.major_name }} · {{ gradeLabel(item.grade) }} · {{ item.course_name }} ·
                  {{ formatBytes(item.file_size) }} · 上传者：
                  <button
                    type="button"
                    class="cursor-pointer font-medium text-primary hover:underline"
                    @click="navigateToUser(item.uploader_id)"
                  >
                    {{ item.uploader_nickname }}
                  </button>
                </template>
                <template #trailing>
                  <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                    <MButton
                      variant="text"
                      size="xs"
                      icon="open_in_new"
                      @click="router.push({ path: '/', query: { material: String(item.id) } })"
                    >
                      查看评论
                    </MButton>
                    <MButton
                      variant="tonal"
                      size="xs"
                      icon="download"
                      :loading="downloadingId === item.id"
                      @click="handleDownload(item)"
                    >
                      下载
                    </MButton>
                  </div>
                </template>
              </MListItem>
            </MList>
          </template>

          <template v-else>
            <MEmptyState
              v-if="likedComments.length === 0"
              icon="favorite_border"
              title="暂无点赞的评论"
              description="该用户还没有点赞过评论"
            />
            <MList v-else divided>
              <MListItem
                v-for="cmt in likedComments"
                :key="cmt.id"
                :lines="3"
                leading-icon="chat_bubble_outline"
              >
                <span class="truncate">{{ cmt.content }}</span>
                <template #supporting>
                  来自《{{ cmt.material_title }}》 ·
                  <button
                    type="button"
                    class="cursor-pointer font-medium text-primary hover:underline"
                    @click="navigateToUser(cmt.user_id)"
                  >
                    {{ cmt.user_nickname }}
                  </button>
                  · {{ cmt.like_count }} 赞 · {{ formatDateTime(cmt.created_at) }}
                </template>
                <template #trailing>
                  <MButton
                    variant="tonal"
                    size="xs"
                    icon="open_in_new"
                    @click="router.push({ path: '/', query: { material: String(cmt.material_id), comment: String(cmt.id) } })"
                  >
                    跳转定位
                  </MButton>
                </template>
              </MListItem>
            </MList>
          </template>
        </MCard>

        <!-- 4. TA 的收藏 -->
        <MCard v-else-if="activeTab === 'favorites'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">
              TA 的收藏
              <MTag v-if="spaceData.is_self && !spaceData.privacy.show_favorites" label="仅自己可见" tone="neutral" class="ml-2" />
            </h2>
            <MSegmentedButton
              v-if="!favoritesPrivateError"
              v-model="favoritesSubTab"
              :items="[
                { value: 'materials', label: `资料 (${favoritedMaterials.length})` },
                { value: 'comments', label: `评论 (${favoritedComments.length})` },
              ]"
              density="compact"
            />
          </div>

          <div v-if="favoritesLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载收藏记录..." />
          </div>

          <MEmptyState
            v-else-if="favoritesPrivateError"
            icon="lock"
            title="收藏记录未公开"
            description="该用户未开启对外展示收藏记录"
          />

          <template v-else-if="favoritesSubTab === 'materials'">
            <MEmptyState
              v-if="favoritedMaterials.length === 0"
              icon="bookmark_border"
              title="暂无收藏的资料"
              description="该用户还没有收藏过公开资料"
            />
            <MList v-else divided>
              <MListItem
                v-for="item in favoritedMaterials"
                :key="item.id"
                :lines="2"
              >
                <template #leading>
                  <MIcon name="bookmark" :size="24" filled class="text-[#D99B1E] dark:text-[#FFD24C]" />
                </template>
                <div class="flex flex-wrap items-center gap-2">
                  <MTag v-if="item.is_featured" label="精选" tone="warning" icon="workspace_premium" />
                  <MTag v-if="item.is_outdated" label="已过时" tone="warning" icon="history" />
                  <span class="truncate">{{ item.title }}</span>
                </div>
                <template #supporting>
                  {{ item.major_name }} · {{ gradeLabel(item.grade) }} · {{ item.course_name }} ·
                  {{ formatBytes(item.file_size) }} · 上传者：
                  <button
                    type="button"
                    class="cursor-pointer font-medium text-primary hover:underline"
                    @click="navigateToUser(item.uploader_id)"
                  >
                    {{ item.uploader_nickname }}
                  </button>
                </template>
                <template #trailing>
                  <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                    <MButton
                      variant="text"
                      size="xs"
                      icon="open_in_new"
                      @click="router.push({ path: '/', query: { material: String(item.id) } })"
                    >
                      查看评论
                    </MButton>
                    <MButton
                      variant="tonal"
                      size="xs"
                      icon="download"
                      :loading="downloadingId === item.id"
                      @click="handleDownload(item)"
                    >
                      下载
                    </MButton>
                  </div>
                </template>
              </MListItem>
            </MList>
          </template>

          <template v-else>
            <MEmptyState
              v-if="favoritedComments.length === 0"
              icon="bookmark_border"
              title="暂无收藏的评论"
              description="该用户还没有收藏过评论"
            />
            <MList v-else divided>
              <MListItem
                v-for="cmt in favoritedComments"
                :key="cmt.id"
                :lines="3"
                leading-icon="chat_bubble_outline"
              >
                <span class="truncate">{{ cmt.content }}</span>
                <template #supporting>
                  来自《{{ cmt.material_title }}》 ·
                  <button
                    type="button"
                    class="cursor-pointer font-medium text-primary hover:underline"
                    @click="navigateToUser(cmt.user_id)"
                  >
                    {{ cmt.user_nickname }}
                  </button>
                  · {{ cmt.favorite_count }} 收藏 · {{ formatDateTime(cmt.created_at) }}
                </template>
                <template #trailing>
                  <MButton
                    variant="tonal"
                    size="xs"
                    icon="open_in_new"
                    @click="router.push({ path: '/', query: { material: String(cmt.material_id), comment: String(cmt.id) } })"
                  >
                    跳转定位
                  </MButton>
                </template>
              </MListItem>
            </MList>
          </template>
        </MCard>

        <!-- 5. 关注与粉丝 -->
        <MCard v-else variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">关注与粉丝</h2>
            <MSegmentedButton
              v-model="followsSubTab"
              :items="[
                { value: 'following', label: `TA 关注的 (${spaceData.stats.following_count})` },
                { value: 'followers', label: `关注 TA 的 (${spaceData.stats.follower_count})` },
              ]"
              density="compact"
            />
          </div>

          <div v-if="followsLoading" class="flex justify-center py-16">
            <MLoadingIndicator contained :size="40" label="正在加载关注列表..." />
          </div>

          <template v-else>
            <MEmptyState
              v-if="followsSubTab === 'following' ? followingPrivateError : followersPrivateError"
              icon="lock"
              :title="followsSubTab === 'following' ? '对方未公开关注列表' : '对方未公开粉丝列表'"
              :description="
                followsSubTab === 'following'
                  ? `该用户当前关注 ${spaceData.stats.following_count} 人，但关闭了关注列表对外展示。`
                  : `该用户当前有 ${spaceData.stats.follower_count} 位粉丝，但关闭了粉丝列表对外展示。`
              "
            />

            <MEmptyState
              v-else-if="(followsSubTab === 'following' ? followingList : followersList).length === 0"
              icon="group"
              :title="followsSubTab === 'following' ? '暂未关注任何人' : '暂无粉丝'"
              :description="followsSubTab === 'following' ? '该用户还没有关注其他同学' : '成为 TA 的第一个粉丝吧'"
            />

            <MList v-else divided>
              <MListItem
                v-for="u in (followsSubTab === 'following' ? followingList : followersList)"
                :key="u.id"
                :lines="2"
              >
                <template #leading>
                  <button
                    type="button"
                    class="cursor-pointer rounded-full transition-opacity hover:opacity-85"
                    @click="navigateToUser(u.id)"
                  >
                    <MAvatar :src="resolveApiUrl(u.avatar_url)" :name="u.nickname" size="m" />
                  </button>
                </template>

                <div class="flex flex-wrap items-center gap-1.5">
                  <button
                    type="button"
                    class="cursor-pointer truncate font-medium text-on-surface hover:text-primary hover:underline"
                    @click="navigateToUser(u.id)"
                  >
                    {{ u.nickname }}
                  </button>
                  <MStatusPill
                    icon-only
                    :badge="u.badge"
                    :label="u.badge_label"
                    :role="u.role"
                  />
                </div>

                <template #supporting>
                  <span v-if="u.major_name">{{ u.major_name }}</span>
                  <span v-else>未设置专业</span>
                  <template v-if="u.grade"> · {{ gradeLabel(u.grade) }}</template>
                  · 关注于 {{ formatDateTime(u.followed_at).slice(0, 10) }}
                </template>

                <template #trailing>
                  <div class="flex shrink-0 items-center gap-1.5">
                    <MButton
                      variant="text"
                      size="xs"
                      icon="person"
                      @click="navigateToUser(u.id)"
                    >
                      查看主页
                    </MButton>
                    <MButton
                      v-if="!u.is_self"
                      :variant="u.is_following ? 'tonal' : 'filled'"
                      size="xs"
                      :icon="u.is_following ? 'check' : 'person_add'"
                      :loading="listFollowBusyId === u.id"
                      @click="handleToggleFollowInList(u)"
                    >
                      {{ u.is_following ? '已关注' : '关注' }}
                    </MButton>
                  </div>
                </template>
              </MListItem>
            </MList>
          </template>
        </MCard>
      </section>
    </div>

    <ShareDialog
      v-if="spaceData"
      v-model:open="shareOpen"
      :title="`${spaceData.user.nickname} 的个人空间`"
      :url="shareUrl"
    />

    <ShareDialog
      :open="Boolean(sharingDynamic)"
      :title="sharingDynamic ? `@${sharingDynamic.user_nickname} 的校园动态` : ''"
      :subtitle="sharingDynamic?.course_name || sharingDynamic?.major_name || undefined"
      :url="dynamicShareUrl"
      :share-api-path="sharingDynamic ? `/api/dynamics/${sharingDynamic.id}/share` : ''"
      @update:open="!$event && (sharingDynamic = null)"
      @shared="sharingDynamic && onDynamicUpdated({ ...sharingDynamic, share_count: $event })"
    />

    <ReportDialog
      :dynamic="reportingDynamic"
      @close="reportingDynamic = null"
      @submitted="snackbar.show('举报已提交，管理员将尽快核查处理')"
    />

    <MDialog
      :open="deletingDynamicId !== null"
      size="sm"
      title="删除动态"
      icon="delete_outline"
      @update:open="!$event && (deletingDynamicId = null)"
    >
      <p class="typescale-body-md text-on-surface-variant">
        确定删除这条校园动态吗？删除后将不再对外展示。
      </p>
      <template #actions>
        <MButton variant="text" :disabled="deletingDynamicBusy" @click="deletingDynamicId = null">取消</MButton>
        <MButton variant="filled" tone="error" :loading="deletingDynamicBusy" @click="confirmDeleteDynamic">
          确认删除
        </MButton>
      </template>
    </MDialog>
  </div>
</template>

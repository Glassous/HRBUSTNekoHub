<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import CourseSharingDialog from '../components/CourseSharingDialog.vue'
import DeleteMaterialDialog from '../components/DeleteMaterialDialog.vue'
import DynamicCard from '../components/DynamicCard.vue'
import EditMaterialDialog from '../components/EditMaterialDialog.vue'
import OutdatedDialog from '../components/OutdatedDialog.vue'
import ShareDialog from '../components/ShareDialog.vue'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MCheckbox,
  MDialog,
  MEmptyState,
  MIcon,
  MList,
  MListItem,
  MLoadingIndicator,
  MSegmentedButton,
  MSelect,
  MStatusPill,
  MTag,
  MTextarea,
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
  UserFollowItem,
  UserStats,
} from '../types'
import { downloadMaterialDirect } from '../utils/download'
import { canPreviewExt, formatBytes, formatDateTime, gradeLabel } from '../utils/format'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

type SpaceSection = 'uploads' | 'collections' | 'dynamics' | 'likes' | 'favorites' | 'follows'

function parseInitialSection(): SpaceSection {
  const s = route.query.tab
  if (
    s === 'collections' ||
    s === 'dynamics' ||
    s === 'likes' ||
    s === 'favorites' ||
    s === 'follows' ||
    s === 'uploads'
  ) {
    return s
  }
  return 'uploads'
}

const activeSection = ref<SpaceSection>(parseInitialSection())
const likesSubTab = ref<'materials' | 'comments'>('materials')
const followsSubTab = ref<'following' | 'followers'>('following')

const myMaterials = ref<Material[]>([])
const myCollections = ref<CollectionSummary[]>([])
const activeFolderId = ref<number | null>(null)
const collectionParentForNew = ref<number | null>(null)
const moveCollectionTarget = ref<CollectionSummary | null>(null)
const moveParentChoice = ref<number>(0)
const movingCollection = ref(false)
const collectionById = computed(() => new Map(myCollections.value.map((col) => [col.id, col])))
const childFolderCounts = computed(() => {
  const counts = new Map<number, number>()
  for (const col of myCollections.value) {
    if (col.parent_id != null) counts.set(col.parent_id, (counts.get(col.parent_id) ?? 0) + 1)
  }
  return counts
})
const activeFolder = computed(() => activeFolderId.value == null ? null : collectionById.value.get(activeFolderId.value) ?? null)
const visibleFolders = computed(() => myCollections.value.filter((col) => (col.parent_id ?? null) === (activeFolder.value?.id ?? null)))
function collectionPath(current: CollectionSummary | null) {
  const path: CollectionSummary[] = []
  const seen = new Set<number>()
  let cursor = current
  while (cursor && !seen.has(cursor.id)) {
    path.unshift(cursor)
    seen.add(cursor.id)
    cursor = cursor.parent_id == null ? null : collectionById.value.get(cursor.parent_id) ?? null
  }
  return path
}
const folderBreadcrumbs = computed(() => collectionPath(activeFolder.value))
function collectionPathLabel(col: CollectionSummary) {
  return collectionPath(col).map((part) => part.title).join(' / ')
}
const activeFolderFiles = computed(() => {
  const ids = new Set(activeFolder.value?.material_ids ?? [])
  return myMaterials.value.filter((mat) => ids.has(mat.id))
})
function canSelectCollectionParent(candidate: CollectionSummary) {
  let cursor: CollectionSummary | null = candidate
  const seen = new Set<number>()
  while (cursor) {
    if (cursor.id === moveCollectionTarget.value?.id || seen.has(cursor.id)) return false
    seen.add(cursor.id)
    cursor = cursor.parent_id == null ? null : collectionById.value.get(cursor.parent_id) ?? null
  }
  return candidate.status !== 'hidden'
}
function onMoveDialogOpenChanged(open: boolean) {
  if (!open && !movingCollection.value) moveCollectionTarget.value = null
}
async function moveCollection() {
  const target = moveCollectionTarget.value
  if (!target || movingCollection.value) return
  movingCollection.value = true
  try {
    await apiRequest(`/api/my/collections/${target.id}/parent`, {
      method: 'PATCH',
      body: JSON.stringify({ parent_id: Number(moveParentChoice.value) }),
    })
    moveCollectionTarget.value = null
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
    snackbar.show('合集已移动')
  } catch (e) {
    snackbar.error((e as Error).message || '移动合集失败')
  } finally {
    movingCollection.value = false
  }
}

const myDynamics = ref<DynamicPostItem[]>([])
const myLikedMaterials = ref<Material[]>([])
const myLikedComments = ref<FavoriteCommentItem[]>([])
const myFavorites = ref<Material[]>([])
const myFollowing = ref<UserFollowItem[]>([])
const myFollowers = ref<UserFollowItem[]>([])
const followToggleBusyId = ref<number | null>(null)
const myStats = ref<UserStats | null>(null)

const loading = ref(false)
const loadError = ref('')
const downloadingId = ref<number | null>(null)
const deleteTarget = ref<Material | null>(null)
const editTarget = ref<Material | null>(null)
const outdatedTarget = ref<Material | null>(null)
const deletingDynamicId = ref<number | null>(null)
const deletingDynamicBusy = ref(false)
const sharingDynamic = ref<DynamicPostItem | null>(null)
const dynamicShareUrl = computed(() =>
  sharingDynamic.value
    ? `${window.location.origin}${window.location.pathname}#/dynamics?dynamic=${sharingDynamic.value.id}`
    : '',
)
const sharingTarget = ref<{ courseName: string; courseId?: number; majorId: number } | null>(null)

function openPreview(item: Material) {
  catalog.openPreview(item)
}

function openCourseSharing(item: Material) {
  if (!item.major_id || item.category === 'major') return
  catalog.loadMajors()
  sharingTarget.value = {
    courseName: item.course_name,
    courseId: item.course_id,
    majorId: item.major_id,
  }
}

// 上传列表筛选与批量选择状态
const uploadSearch = ref('')
const uploadCollectionFilter = ref<string>('all')
const selectedUploadIds = ref<number[]>([])

// 合集弹窗状态
const collectionDialogOpen = ref(false)
const editingCollection = ref<CollectionSummary | null>(null)
const colFormTitle = ref('')
const colFormDesc = ref('')
const savingCollection = ref(false)
const colFormError = ref('')

// 批量加入合集弹窗
const batchAddDialogOpen = ref(false)
const batchTargetCollectionId = ref<number | ''>('')
const batchNewColTitle = ref('')
const batchNewColDesc = ref('')
const batchCreateNewMode = ref(false)
const batchSubmitting = ref(false)

// 批量移出合集弹窗
const batchRemoveDialogOpen = ref(false)
const batchRemoveCollectionId = ref<number | ''>('')

// 管理单个合集内容弹窗
const manageCollection = ref<CollectionSummary | null>(null)
const manageSelectedIds = ref<number[]>([])
const manageAddingMaterialIds = ref<number[]>([])
const manageAddMode = ref(false)
const manageBusy = ref(false)

// 解散合集确认弹窗
const deleteCollectionTarget = ref<CollectionSummary | null>(null)
const deletingCollection = ref(false)

const navSections = computed((): Array<{
  id: SpaceSection
  label: string
  icon: IconName
  count: number
}> => [
  { id: 'uploads' as const, label: '我的上传', icon: 'upload_file', count: myMaterials.value.length },
  { id: 'collections' as const, label: '我的合集', icon: 'collections_bookmark', count: myCollections.value.length },
  { id: 'dynamics' as const, label: '我的动态', icon: 'dynamic_feed', count: myDynamics.value.length },
  {
    id: 'likes' as const,
    label: '我的点赞',
    icon: 'favorite',
    count: myLikedMaterials.value.length + myLikedComments.value.length,
  },
  { id: 'favorites' as const, label: '我的收藏', icon: 'bookmark', count: myFavorites.value.length },
  {
    id: 'follows' as const,
    label: '关注与粉丝',
    icon: 'group',
    count: myFollowing.value.length + myFollowers.value.length,
  },
])

const uploadFilterOptions = computed(() => [
  { value: 'all', label: '全部上传' },
  { value: 'uncollected', label: '未归入合集' },
  ...myCollections.value.map((col) => ({
    value: String(col.id),
    label: col.title,
    hint: `${col.total_item_count} 份`,
  })),
])

const filteredUploads = computed(() => {
  const q = uploadSearch.value.trim().toLowerCase()
  return myMaterials.value.filter((item) => {
    if (uploadCollectionFilter.value === 'uncollected') {
      if (item.collections && item.collections.length > 0) return false
    } else if (uploadCollectionFilter.value !== 'all') {
      const targetColId = Number(uploadCollectionFilter.value)
      if (!item.collections?.some((c) => c.id === targetColId)) return false
    }
    if (q) {
      const hitTitle = item.title.toLowerCase().includes(q)
      const hitCourse = item.course_name.toLowerCase().includes(q)
      const hitFile = item.file_name.toLowerCase().includes(q)
      if (!hitTitle && !hitCourse && !hitFile) return false
    }
    return true
  })
})

const filteredUploadIds = computed(() => filteredUploads.value.map((m) => m.id))
const allFilteredSelected = computed(
  () =>
    filteredUploadIds.value.length > 0 &&
    filteredUploadIds.value.every((id) => selectedUploadIds.value.includes(id)),
)
const someFilteredSelected = computed(
  () =>
    !allFilteredSelected.value &&
    filteredUploadIds.value.some((id) => selectedUploadIds.value.includes(id)),
)

function toggleSelectAllFiltered(checked: boolean) {
  if (checked) {
    const merged = new Set([...selectedUploadIds.value, ...filteredUploadIds.value])
    selectedUploadIds.value = Array.from(merged)
  } else {
    const filterSet = new Set(filteredUploadIds.value)
    selectedUploadIds.value = selectedUploadIds.value.filter((id) => !filterSet.has(id))
  }
}

function toggleSelectUpload(id: number, checked: boolean) {
  if (checked) {
    if (!selectedUploadIds.value.includes(id)) {
      selectedUploadIds.value = [...selectedUploadIds.value, id]
    }
  } else {
    selectedUploadIds.value = selectedUploadIds.value.filter((item) => item !== id)
  }
}

const removableCollectionsForSelection = computed(() => {
  const selSet = new Set(selectedUploadIds.value)
  return myCollections.value.filter((col) =>
    col.material_ids.some((mid) => selSet.has(mid)),
  )
})

const manageCollectionMaterials = computed(() => {
  if (!manageCollection.value) return []
  const idSet = new Set(manageCollection.value.material_ids)
  return myMaterials.value.filter((m) => idSet.has(m.id))
})

const manageAvailableToAdd = computed(() => {
  if (!manageCollection.value) return []
  const idSet = new Set(manageCollection.value.material_ids)
  return myMaterials.value.filter((m) => !idSet.has(m.id))
})

watch(activeSection, (next) => {
  if (route.query.tab !== next) {
    router.replace({ query: { ...route.query, tab: next } })
  }
})

watch(
  () => route.query.tab,
  (tab) => {
    if (tab === 'collections' || tab === 'likes' || tab === 'favorites' || tab === 'follows' || tab === 'uploads') {
      activeSection.value = tab
    }
  },
)

async function handleToggleFollowInMySpace(u: UserFollowItem) {
  if (followToggleBusyId.value === u.id) return
  followToggleBusyId.value = u.id
  try {
    const res = await apiRequest<{ following: boolean }>(`/api/users/${u.id}/follow`, {
      method: 'POST',
    })
    snackbar.show(res.following ? `已关注 ${u.nickname}` : `已取消关注 ${u.nickname}`)
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '操作失败')
  } finally {
    followToggleBusyId.value = null
  }
}

async function loadSpaceData() {
  if (!auth.isLoggedIn || !auth.user) {
    myMaterials.value = []
    myCollections.value = []
    myDynamics.value = []
    myLikedMaterials.value = []
    myLikedComments.value = []
    myFavorites.value = []
    myFollowing.value = []
    myFollowers.value = []
    myStats.value = null
    loading.value = false
    loadError.value = ''
    return
  }

  loading.value = true
  loadError.value = ''
  try {
    const uid = auth.user.id
    const [matsRes, colsRes, dynRes, likedMatsRes, likedCmtsRes, favMatsRes, statsRes, followingRes, followersRes] =
      await Promise.all([
        apiRequest<{ items: Material[] }>('/api/my/materials'),
        apiRequest<{ items: CollectionSummary[] }>('/api/my/collections'),
        apiRequest<{ items: DynamicPostItem[] }>('/api/my/dynamics'),
        apiRequest<{ items: Material[] }>('/api/my/likes'),
        apiRequest<{ items: FavoriteCommentItem[] }>('/api/my/liked-comments'),
        apiRequest<{ items: Material[] }>('/api/my/favorites'),
        apiRequest<UserStats>('/api/my/stats'),
        apiRequest<{ items: UserFollowItem[] }>(`/api/users/${uid}/following`),
        apiRequest<{ items: UserFollowItem[] }>(`/api/users/${uid}/followers`),
      ])
    myMaterials.value = matsRes.items
    myCollections.value = colsRes.items
    myDynamics.value = dynRes.items
    myLikedMaterials.value = likedMatsRes.items
    myLikedComments.value = likedCmtsRes.items
    myFavorites.value = favMatsRes.items
    myStats.value = statsRes
    myFollowing.value = followingRes.items
    myFollowers.value = followersRes.items

    const validIds = new Set(matsRes.items.map((m) => m.id))
    selectedUploadIds.value = selectedUploadIds.value.filter((id) => validIds.has(id))

    if (manageCollection.value) {
      manageCollection.value = colsRes.items.find((c) => c.id === manageCollection.value!.id) ?? null
    }
  } catch (e) {
    loadError.value = (e as Error).message || '加载个人空间失败'
  } finally {
    loading.value = false
  }
}

async function handleDownload(item: Material) {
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

async function handleUnlikeMaterial(item: Material) {
  try {
    await apiRequest(`/api/materials/${item.id}/like`, { method: 'POST' })
    myLikedMaterials.value = myLikedMaterials.value.filter((m) => m.id !== item.id)
    snackbar.show('已取消点赞')
  } catch (e) {
    snackbar.error((e as Error).message || '取消点赞失败')
  }
}

async function handleUnfavoriteMaterial(item: Material) {
  try {
    await apiRequest(`/api/materials/${item.id}/favorite`, { method: 'POST' })
    myFavorites.value = myFavorites.value.filter((m) => m.id !== item.id)
    snackbar.show('已取消收藏')
  } catch (e) {
    snackbar.error((e as Error).message || '取消收藏失败')
  }
}

function onMaterialDeleted(deletedId: number) {
  myMaterials.value = myMaterials.value.filter((item) => item.id !== deletedId)
  selectedUploadIds.value = selectedUploadIds.value.filter((id) => id !== deletedId)
  loadSpaceData()
}

function handleOutdatedUpdated(payload: Partial<Material> & { id: number }) {
  myMaterials.value = myMaterials.value.map((m) => (m.id === payload.id ? { ...m, ...payload } : m))
  if (catalog.previewMaterial?.id === payload.id) {
    catalog.previewMaterial = { ...catalog.previewMaterial, ...payload }
  }
}

function onMaterialEdited(updated: Material) {
  myMaterials.value = myMaterials.value.map((m) => (m.id === updated.id ? updated : m))
  if (catalog.previewMaterial?.id === updated.id) {
    catalog.previewMaterial = updated
  }
  loadSpaceData()
}

function onDynamicUpdated(updated: DynamicPostItem) {
  myDynamics.value = myDynamics.value.map((d) => (d.id === updated.id ? updated : d))
}

watch(
  () => catalog.lastDynamicCommentDelta.seq,
  () => {
    const { dynamicId, delta } = catalog.lastDynamicCommentDelta
    if (!dynamicId || !delta) return
    myDynamics.value = myDynamics.value.map((d) =>
      d.id === dynamicId ? { ...d, comment_count: Math.max(0, (d.comment_count || 0) + delta) } : d,
    )
  },
)

async function confirmDeleteDynamic() {
  if (!deletingDynamicId.value || deletingDynamicBusy.value) return
  deletingDynamicBusy.value = true
  try {
    await apiRequest(`/api/dynamics/${deletingDynamicId.value}`, { method: 'DELETE' })
    myDynamics.value = myDynamics.value.filter((d) => d.id !== deletingDynamicId.value)
    deletingDynamicId.value = null
    snackbar.show('动态已删除')
  } catch (e) {
    snackbar.error((e as Error).message || '删除动态失败')
  } finally {
    deletingDynamicBusy.value = false
  }
}

/* ---------------------------------------------------------- 合集创建与编辑 */
function openCreateCollection() {
  collectionParentForNew.value = activeSection.value === 'collections' ? activeFolder.value?.id ?? null : null
  editingCollection.value = null
  colFormTitle.value = ''
  colFormDesc.value = ''
  colFormError.value = ''
  collectionDialogOpen.value = true
}

function openEditCollection(col: CollectionSummary) {
  editingCollection.value = col
  colFormTitle.value = col.title
  colFormDesc.value = col.description || ''
  colFormError.value = ''
  collectionDialogOpen.value = true
}

async function submitCollectionForm() {
  const title = colFormTitle.value.trim()
  if (title.length < 2) {
    colFormError.value = '合集名称至少需要 2 个字符'
    return
  }
  savingCollection.value = true
  colFormError.value = ''
  try {
    if (editingCollection.value) {
      await apiRequest(`/api/my/collections/${editingCollection.value.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ title, description: colFormDesc.value.trim() }),
      })
      snackbar.show('合集已更新')
    } else {
      await apiRequest('/api/my/collections', {
        method: 'POST',
        body: JSON.stringify({ title, description: colFormDesc.value.trim(), parent_id: collectionParentForNew.value }),
      })
      snackbar.show('合集已创建')
    }
    collectionDialogOpen.value = false
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    colFormError.value = (e as Error).message || '保存合集失败'
  } finally {
    savingCollection.value = false
  }
}

async function confirmDeleteCollection() {
  if (!deleteCollectionTarget.value || deletingCollection.value) return
  deletingCollection.value = true
  try {
    await apiRequest(`/api/my/collections/${deleteCollectionTarget.value.id}`, {
      method: 'DELETE',
    })
    if (uploadCollectionFilter.value === String(deleteCollectionTarget.value.id)) {
      uploadCollectionFilter.value = 'all'
    }
    deleteCollectionTarget.value = null
    snackbar.show('合集已解散，原资料文件已保留')
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '解散合集失败')
  } finally {
    deletingCollection.value = false
  }
}

/* ---------------------------------------------------------- 批量加入/移出合集 */
function openBatchAdd(singleMaterialId?: number) {
  if (singleMaterialId) {
    selectedUploadIds.value = [singleMaterialId]
  }
  if (selectedUploadIds.value.length === 0) return
  batchTargetCollectionId.value = myCollections.value[0]?.id ?? ''
  batchCreateNewMode.value = myCollections.value.length === 0
  batchNewColTitle.value = ''
  batchNewColDesc.value = ''
  batchAddDialogOpen.value = true
}

async function submitBatchAddToCollection() {
  if (selectedUploadIds.value.length === 0 || batchSubmitting.value) return
  batchSubmitting.value = true
  try {
    if (batchCreateNewMode.value) {
      const title = batchNewColTitle.value.trim()
      if (title.length < 2) {
        snackbar.error('合集名称至少需要 2 个字符')
        batchSubmitting.value = false
        return
      }
      const res = await apiRequest<{ item: CollectionSummary }>('/api/my/collections', {
        method: 'POST',
        body: JSON.stringify({
          title,
          description: batchNewColDesc.value.trim(),
          material_ids: selectedUploadIds.value,
        }),
      })
      snackbar.show(`已新建合集「${res.item.title}」并加入 ${res.item.material_ids.length} 份资料`)
    } else {
      const colId = Number(batchTargetCollectionId.value)
      if (!colId) {
        snackbar.error('请选择目标合集')
        batchSubmitting.value = false
        return
      }
      const res = await apiRequest<{ added: number; skipped: number }>(
        `/api/my/collections/${colId}/items`,
        {
          method: 'POST',
          body: JSON.stringify({ material_ids: selectedUploadIds.value }),
        },
      )
      snackbar.show(
        res.skipped > 0
          ? `已加入 ${res.added} 份资料（跳过 ${res.skipped} 份已在合集中的资料）`
          : `已成功加入 ${res.added} 份资料到合集`,
      )
    }
    batchAddDialogOpen.value = false
    selectedUploadIds.value = []
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '加入合集失败')
  } finally {
    batchSubmitting.value = false
  }
}

function openBatchRemove() {
  if (removableCollectionsForSelection.value.length === 0) {
    snackbar.show('所选资料暂未加入任何合集')
    return
  }
  batchRemoveCollectionId.value = removableCollectionsForSelection.value[0]!.id
  batchRemoveDialogOpen.value = true
}

async function submitBatchRemoveFromCollection() {
  const colId = Number(batchRemoveCollectionId.value)
  if (!colId || selectedUploadIds.value.length === 0 || batchSubmitting.value) return
  batchSubmitting.value = true
  try {
    const res = await apiRequest<{ removed: number }>(
      `/api/my/collections/${colId}/items/remove`,
      {
        method: 'POST',
        body: JSON.stringify({ material_ids: selectedUploadIds.value }),
      },
    )
    batchRemoveDialogOpen.value = false
    selectedUploadIds.value = []
    snackbar.show(`已从合集移出 ${res.removed} 份资料`)
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '移出合集失败')
  } finally {
    batchSubmitting.value = false
  }
}

/* ---------------------------------------------------------- 管理单个合集明细 */
function openManageCollection(col: CollectionSummary) {
  manageCollection.value = col
  manageSelectedIds.value = []
  manageAddingMaterialIds.value = []
  manageAddMode.value = false
}

function toggleManageSelect(id: number, checked: boolean) {
  if (checked) {
    if (!manageSelectedIds.value.includes(id)) manageSelectedIds.value = [...manageSelectedIds.value, id]
  } else {
    manageSelectedIds.value = manageSelectedIds.value.filter((x) => x !== id)
  }
}

function toggleManageAddPick(id: number, checked: boolean) {
  if (checked) {
    if (!manageAddingMaterialIds.value.includes(id)) {
      manageAddingMaterialIds.value = [...manageAddingMaterialIds.value, id]
    }
  } else {
    manageAddingMaterialIds.value = manageAddingMaterialIds.value.filter((x) => x !== id)
  }
}

async function removeFromManagedCollection(ids: number[]) {
  if (!manageCollection.value || ids.length === 0 || manageBusy.value) return
  manageBusy.value = true
  try {
    const res = await apiRequest<{ removed: number }>(
      `/api/my/collections/${manageCollection.value.id}/items/remove`,
      {
        method: 'POST',
        body: JSON.stringify({ material_ids: ids }),
      },
    )
    manageSelectedIds.value = []
    snackbar.show(`已从合集移出 ${res.removed} 份资料`)
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '移出合集失败')
  } finally {
    manageBusy.value = false
  }
}

async function addToManagedCollection() {
  if (!manageCollection.value || manageAddingMaterialIds.value.length === 0 || manageBusy.value) return
  manageBusy.value = true
  try {
    const res = await apiRequest<{ added: number }>(
      `/api/my/collections/${manageCollection.value.id}/items`,
      {
        method: 'POST',
        body: JSON.stringify({ material_ids: manageAddingMaterialIds.value }),
      },
    )
    manageAddingMaterialIds.value = []
    manageAddMode.value = false
    snackbar.show(`已加入 ${res.added} 份资料`)
    catalog.notifyCollectionsChanged()
    await loadSpaceData()
  } catch (e) {
    snackbar.error((e as Error).message || '加入合集失败')
  } finally {
    manageBusy.value = false
  }
}

watch(
  () => auth.isLoggedIn,
  () => {
    loadSpaceData()
  },
)

watch(
  () => [catalog.uploadSeq, catalog.collectionSeq],
  () => {
    loadSpaceData()
  },
)

onMounted(() => {
  catalog.loadMajors()
  loadSpaceData()
})
</script>

<template>
  <div class="w-full px-4 py-5 sm:px-6 lg:px-8">
    <MCard v-if="!auth.isLoggedIn" variant="outlined" padding="lg" bare-mobile>
      <MEmptyState
        icon="bookmarks"
        title="登录后进入个人空间"
        description="在这里集中管理你上传的资料、整理学习合集，以及查看赞过和收藏的资料与评论"
      >
        <template #actions>
          <MButton
            variant="filled"
            icon="login"
            @click="router.push({ path: '/auth', query: { redirect: '/space' } })"
          >
            前往登录 / 注册
          </MButton>
        </template>
      </MEmptyState>
    </MCard>

    <div
      v-else-if="auth.user"
      class="grid grid-cols-1 gap-5 md:grid-cols-[240px_minmax(0,1fr)] lg:grid-cols-[280px_minmax(0,1fr)] md:items-start"
    >
      <!-- 左侧：空间摘要 + 分区导航 -->
      <aside aria-label="个人空间导航" class="space-y-4 md:sticky md:top-20">
        <MCard variant="elevated" padding="md">
          <div class="flex items-start gap-3.5">
            <MAvatar
              :src="resolveApiUrl(auth.user.avatar_url)"
              :name="auth.user.nickname"
              size="l"
              class="shrink-0"
            />
            <div class="min-w-0 flex-1 space-y-1.5">
              <div class="flex max-w-full items-start gap-1.5">
                <h2 class="min-w-0 break-words typescale-title-md font-semibold leading-snug text-on-surface">
                  {{ auth.user.nickname }}的空间
                </h2>
                <MStatusPill
                  icon-only
                  class="mt-0.5 shrink-0"
                  :badge="auth.user.badge"
                  :label="auth.user.badge_label"
                  :role="auth.user.role"
                />
              </div>
              <div class="flex flex-wrap items-center gap-1.5">
                <MTag
                  v-if="auth.user.major_name"
                  :label="auth.user.major_name"
                  tone="secondary"
                  icon="school"
                />
                <MTag
                  v-if="auth.isAdmin"
                  label="管理员"
                  tone="primary"
                  icon="verified_user"
                />
                <MTag v-else-if="myStats" :label="myStats.badge.label" tone="primary" />
              </div>
            </div>
          </div>

          <div class="mt-4 grid grid-cols-2 gap-2 text-center">
            <div class="rounded-xl bg-surface-container-low px-2.5 py-2">
              <p class="typescale-title-md tabular-nums text-on-surface">{{ myMaterials.length }}</p>
              <p class="typescale-label-sm text-on-surface-variant">我的上传</p>
            </div>
            <div class="rounded-xl bg-surface-container-low px-2.5 py-2">
              <p class="typescale-title-md tabular-nums text-on-surface">{{ myCollections.length }}</p>
              <p class="typescale-label-sm text-on-surface-variant">我的合集</p>
            </div>
            <div class="rounded-xl bg-surface-container-low px-2.5 py-2">
              <p class="typescale-title-md tabular-nums text-on-surface">
                {{ myLikedMaterials.length + myLikedComments.length }}
              </p>
              <p class="typescale-label-sm text-on-surface-variant">点赞记录</p>
            </div>
            <div class="rounded-xl bg-surface-container-low px-2.5 py-2">
              <p class="typescale-title-md tabular-nums text-on-surface">
                {{ myFavorites.length }}
              </p>
              <p class="typescale-label-sm text-on-surface-variant">收藏记录</p>
            </div>
          </div>

          <div class="mt-3 flex flex-wrap gap-2">
            <MButton
              variant="tonal"
              size="xs"
              icon="open_in_new"
              class="flex-1"
              @click="router.push(`/users/${auth.user.id}`)"
            >
              公开主页
            </MButton>
            <MButton
              variant="text"
              size="xs"
              icon="shield_person"
              class="flex-1"
              @click="router.push({ path: '/profile', query: { tab: 'privacy' } })"
            >
              隐私设置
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
                :aria-current="activeSection === item.id ? 'page' : undefined"
                :class="[
                  'flex shrink-0 cursor-pointer items-center gap-2.5 rounded-2xl px-3 py-2.5 text-left transition-colors spring-effects-fast',
                  activeSection === item.id
                    ? 'bg-secondary-container font-medium text-on-secondary-container'
                    : 'text-on-surface-variant hover:bg-on-surface/8 hover:text-on-surface',
                ]"
                @click="activeSection = item.id"
              >
                <MIcon
                  :name="item.icon"
                  :size="18"
                  :filled="activeSection === item.id || item.id === 'likes' || item.id === 'favorites'"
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
                <span class="shrink-0 rounded-full bg-surface-container-highest px-2 py-0.5 typescale-label-sm tabular-nums text-on-surface-variant">
                  {{ item.count }}
                </span>
              </button>
            </div>
          </MCard>
        </nav>
      </aside>

      <!-- 右侧内容面板 -->
      <section class="min-w-0 space-y-4">
        <div v-if="loading && myMaterials.length === 0" class="flex flex-col items-center justify-center py-20 gap-3">
          <MLoadingIndicator contained :size="48" label="正在加载个人空间..." />
          <p class="typescale-body-sm text-on-surface-variant">正在加载你的个人空间数据...</p>
        </div>

        <MBanner v-else-if="loadError" tone="error" title="加载个人空间失败">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <span>{{ loadError }}</span>
            <MButton variant="tonal" size="xs" @click="loadSpaceData">重新加载</MButton>
          </div>
        </MBanner>

        <!-- 1. 我的上传（支持合集管理与批量选择） -->
        <MCard v-else-if="activeSection === 'uploads'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-4">
            <div>
              <h2 class="typescale-title-md font-medium text-on-surface">我的上传</h2>
              <p class="mt-0.5 typescale-body-sm text-on-surface-variant">
                勾选多份资料可批量加入或移出合集，轻松归档课程资源
              </p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <MButton variant="tonal" size="s" icon="create_new_folder" @click="openCreateCollection">
                新建合集
              </MButton>
              <MButton variant="filled" size="s" icon="upload" @click="catalog.requestUpload()">
                上传资料
              </MButton>
            </div>
          </div>

          <div class="flex flex-col gap-3 border-b border-outline-variant/40 bg-surface-container-low/50 px-5 py-3 sm:flex-row sm:items-center">
            <div class="w-full sm:w-56">
              <MSelect
                v-model="uploadCollectionFilter"
                :options="uploadFilterOptions"
                searchable
                search-placeholder="筛选合集..."
                aria-label="按合集筛选上传列表"
              />
            </div>
            <div class="min-w-0 flex-1">
              <MTextField
                v-model="uploadSearch"
                leading-icon="search"
                placeholder="搜索已上传的标题、课程或文件名..."
              />
            </div>
          </div>

          <!-- 批量选择工具条 -->
          <div
            v-if="filteredUploads.length > 0"
            :class="[
              'flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/40 px-5 py-2.5 transition-colors spring-effects-fast',
              selectedUploadIds.length > 0 ? 'bg-primary-container/50' : 'bg-surface',
            ]"
          >
            <MCheckbox
              :model-value="allFilteredSelected"
              :indeterminate="someFilteredSelected"
              @update:model-value="toggleSelectAllFiltered"
            >
              <span class="typescale-label-lg text-on-surface">
                {{
                  selectedUploadIds.length > 0
                    ? `已选择 ${selectedUploadIds.length} 份资料`
                    : `全选当前列表 (${filteredUploads.length})`
                }}
              </span>
            </MCheckbox>

            <div v-if="selectedUploadIds.length > 0" class="flex flex-wrap items-center gap-2">
              <MButton variant="filled" size="xs" icon="create_new_folder" @click="openBatchAdd()">
                批量加入合集
              </MButton>
              <MButton
                variant="tonal"
                size="xs"
                icon="folder_off"
                :disabled="removableCollectionsForSelection.length === 0"
                @click="openBatchRemove"
              >
                批量移出合集
              </MButton>
              <MButton variant="text" size="xs" @click="selectedUploadIds = []">
                取消选择
              </MButton>
            </div>
          </div>

          <MEmptyState
            v-if="filteredUploads.length === 0"
            icon="upload_file"
            :title="myMaterials.length === 0 ? '暂无上传记录' : '没有符合条件的上传资料'"
            :description="myMaterials.length === 0 ? '点击上方「上传资料」即可分享你的学习资料' : '试试切换合集筛选或清空搜索关键词'"
          />

          <ul v-else role="list" class="divide-y divide-outline-variant/40">
            <li
              v-for="item in filteredUploads"
              :key="item.id"
              :class="[
                'flex flex-col gap-3 px-5 py-3.5 transition-colors spring-effects-fast sm:flex-row sm:items-center sm:justify-between',
                selectedUploadIds.includes(item.id) ? 'bg-secondary-container/30' : 'hover:bg-on-surface/4',
              ]"
            >
              <div class="flex min-w-0 flex-1 items-start gap-3">
                <MCheckbox
                  :model-value="selectedUploadIds.includes(item.id)"
                  :aria-label="`选择 ${item.title}`"
                  @update:model-value="toggleSelectUpload(item.id, $event)"
                />
                <div class="min-w-0 flex-1 space-y-1">
                  <div class="flex flex-wrap items-center gap-2">
                    <MTag :label="(item.file_ext || 'file').toUpperCase()" tone="primary" />
                    <MTag v-if="item.is_outdated" label="已过时" tone="warning" icon="history" />
                    <MTag v-if="item.status === 'pending'" label="未完成上传" tone="warning" />
                    <MTag v-if="item.status === 'hidden'" label="仅自己可见 · 已被临时隐藏" tone="warning" icon="visibility_off" />
                    <MTag
                      v-if="item.outdated_feedback_count"
                      :label="`${item.outdated_feedback_count} 条过时反馈待核实`"
                      tone="warning"
                    />
                    <span class="truncate typescale-title-sm text-on-surface">{{ item.title }}</span>
                  </div>
                  <p v-if="item.status === 'hidden' && item.hidden_reason" class="typescale-body-sm text-warning">
                    隐藏原因：{{ item.hidden_reason }}
                  </p>
                  <p class="typescale-body-sm text-on-surface-variant">
                    {{ item.major_name }} · {{ gradeLabel(item.grade) }} · {{ item.course_name }} ·
                    {{ formatBytes(item.file_size) }} · {{ item.download_count }} 次下载 ·
                    {{ item.like_count }} 赞 · {{ formatDateTime(item.created_at) }}
                  </p>
                  <div v-if="item.collections && item.collections.length > 0" class="flex flex-wrap gap-1.5 pt-0.5">
                    <MTag
                      v-for="col in item.collections"
                      :key="col.id"
                      :label="col.title"
                      tone="tertiary"
                      icon="collections_bookmark"
                    />
                  </div>
                </div>
              </div>

              <div class="flex shrink-0 flex-wrap items-center justify-end gap-1.5 pl-8 sm:pl-0">
                <MButton
                  v-if="item.status === 'active'"
                  variant="tonal"
                  size="xs"
                  icon="edit"
                  @click="catalog.loadMajors(); editTarget = item"
                >
                  编辑
                </MButton>
                <MButton
                  v-if="item.status !== 'pending'"
                  :variant="item.is_outdated || item.outdated_feedback_count ? 'tonal' : 'text'"
                  size="xs"
                  icon="history"
                  @click="outdatedTarget = item"
                >
                  过时标记
                </MButton>
                <MButton
                  v-if="item.status !== 'pending' && auth.canUpload"
                  variant="tonal"
                  size="xs"
                  icon="school"
                  @click="openCourseSharing(item)"
                >
                  共享专业
                </MButton>
                <MButton
                  variant="tonal"
                  size="xs"
                  icon="create_new_folder"
                  @click="openBatchAdd(item.id)"
                >
                  加入合集
                </MButton>
                <MButton
                  v-if="item.status !== 'pending' && canPreviewExt(item.file_ext)"
                  variant="text"
                  size="xs"
                  icon="visibility"
                  @click="openPreview(item)"
                >
                  预览
                </MButton>
                <MButton
                  v-if="item.status !== 'pending'"
                  variant="text"
                  size="xs"
                  icon="download"
                  :loading="downloadingId === item.id"
                  @click="handleDownload(item)"
                >
                  下载
                </MButton>
                <MButton
                  variant="text"
                  size="xs"
                  tone="error"
                  icon="delete"
                  @click="deleteTarget = item"
                >
                  删除
                </MButton>
              </div>
            </li>
          </ul>
        </MCard>

        <!-- 2. 我的合集 -->
        <div v-else-if="activeSection === 'collections'" class="space-y-4">
          <MCard variant="outlined" padding="md" bare-mobile>
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h2 class="typescale-title-md font-medium text-on-surface">我的合集</h2>
                <p class="mt-0.5 typescale-body-sm text-on-surface-variant">
                  按学期、课程整理：每个合集可以包含下级合集和资料。
                </p>
              </div>
              <MButton v-if="activeFolder?.status !== 'hidden'" variant="filled" size="s" icon="add" @click="openCreateCollection">
                {{ activeFolder ? '新建子合集' : '新建合集' }}
              </MButton>
            </div>
            <nav class="mt-3 flex flex-wrap items-center gap-1" aria-label="合集路径">
              <MButton variant="text" size="xs" icon="home" :disabled="!activeFolder" @click="activeFolderId = null">
                顶层
              </MButton>
              <template v-for="folder in folderBreadcrumbs" :key="folder.id">
                <MIcon name="chevron_right" :size="16" aria-hidden="true" />
                <MButton variant="text" size="xs" :disabled="folder.id === activeFolder?.id" @click="activeFolderId = folder.id">
                  {{ folder.title }}
                </MButton>
              </template>
            </nav>
          </MCard>

          <MCard v-if="activeFolder" variant="outlined" padding="md">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <h3 class="typescale-title-md text-on-surface">当前合集资料（{{ activeFolderFiles.length }}）</h3>
              <MButton variant="tonal" size="xs" @click="openManageCollection(activeFolder)">管理资料</MButton>
            </div>
            <ul v-if="activeFolderFiles.length" class="mt-2 space-y-1">
              <li v-for="file in activeFolderFiles" :key="file.id">
                <MButton v-if="file.status === 'active'" variant="text" size="xs"
                  @click="router.push({ path: '/', query: { material: String(file.id) } })">{{ file.title }}</MButton>
                <span v-else class="typescale-body-sm text-on-surface-variant">{{ file.title }} · 尚未公开</span>
              </li>
            </ul>
            <p v-else class="mt-2 typescale-body-sm text-on-surface-variant">当前层没有直接加入的资料。</p>
          </MCard>

          <MCard v-if="visibleFolders.length === 0" variant="outlined" padding="lg">
            <MEmptyState
              icon="collections_bookmark"
              :title="activeFolder ? '没有子合集' : '还没有创建合集'"
              :description="activeFolder ? '可在当前合集下面按课程或主题继续整理。' : '可以先按学期创建合集，再整理课程资料。'"
            >
              <template #actions>
                <MButton v-if="activeFolder?.status !== 'hidden'" variant="filled" icon="add" @click="openCreateCollection">
                  {{ activeFolder ? '新建子合集' : '创建第一个合集' }}
                </MButton>
              </template>
            </MEmptyState>
          </MCard>

          <div
            v-else
            class="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,320px),1fr))]"
          >
            <MCard
              v-for="col in visibleFolders"
              :key="col.id"
              variant="outlined"
              class="flex flex-col justify-between gap-4"
            >
              <div class="space-y-2">
                <div class="flex items-start justify-between gap-2">
                  <div class="flex min-w-0 items-center gap-2">
                    <MIcon name="collections_bookmark" :size="20" class="shrink-0 text-primary" />
                    <h3 class="truncate typescale-title-md text-on-surface">{{ col.title }}</h3>
                  </div>
                  <div class="flex shrink-0 flex-wrap items-center gap-1.5">
                    <MTag v-if="childFolderCounts.get(col.id)"
                      :label="`${childFolderCounts.get(col.id)} 个子合集`" tone="secondary" />
                    <MTag v-if="col.status === 'hidden'" label="仅自己可见 · 已被临时隐藏" tone="warning" />
                    <MTag :label="`${col.item_count} 份资料`" tone="primary" />
                  </div>
                </div>
                <p v-if="col.status === 'hidden' && col.hidden_reason" class="typescale-body-sm text-warning">
                  隐藏原因：{{ col.hidden_reason }}
                </p>
                <p v-if="col.description" class="line-clamp-2 typescale-body-sm text-on-surface-variant">
                  {{ col.description }}
                </p>
                <p class="typescale-label-sm text-on-surface-variant">
                  累计 {{ col.total_downloads }} 次下载 · 更新于 {{ formatDateTime(col.updated_at) }}
                </p>
              </div>

              <div class="flex flex-wrap items-center justify-end gap-1.5 border-t border-outline-variant/40 pt-3">
                <MButton
                  variant="tonal"
                  size="xs"
                  icon="folder_open"
                  @click="activeFolderId = col.id"
                >
                  打开合集
                </MButton>
                <MButton
                  variant="text"
                  size="xs"
                  icon="open_in_new"
                  @click="router.push({ path: '/', query: { collection: String(col.id) } })"
                >
                  目录查看
                </MButton>
                <MButton v-if="col.status !== 'hidden'" variant="text" size="xs"
                  @click="moveParentChoice = col.parent_id ?? 0; moveCollectionTarget = col">
                  移动
                </MButton>
                <MButton variant="text" size="xs" icon="edit" @click="openEditCollection(col)">
                  编辑
                </MButton>
                <MButton
                  variant="text"
                  size="xs"
                  tone="error"
                  icon="delete"
                  :disabled="childFolderCounts.has(col.id)"
                  @click="deleteCollectionTarget = col"
                >
                  解散
                </MButton>
              </div>
            </MCard>
          </div>
        </div>

        <!-- 2b. 我的动态 -->
        <MCard v-else-if="activeSection === 'dynamics'" variant="outlined" padding="none">
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">
              我的动态（{{ myDynamics.length }}）
            </h2>
            <MButton
              variant="filled"
              size="xs"
              icon="edit"
              @click="router.push('/dynamics/new')"
            >
              发布新动态
            </MButton>
          </div>

          <MEmptyState
            v-if="myDynamics.length === 0"
            icon="dynamic_feed"
            title="暂无校园动态"
            description="在「校园动态」广场发布经验分享、寻资料或课程答疑后，会展示在这里"
          />

          <div v-else class="space-y-3 p-4">
            <DynamicCard
              v-for="dyn in myDynamics"
              :key="dyn.id"
              :post="dyn"
              @updated="onDynamicUpdated"
              @deleted="deletingDynamicId = $event"
              @share="sharingDynamic = $event"
              @open-comments="catalog.openDynamicComments($event)"
            />
          </div>
        </MCard>

        <!-- 3. 我的点赞（资料 + 评论） -->
        <MCard v-else-if="activeSection === 'likes'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">我的点赞</h2>
            <MSegmentedButton
              v-model="likesSubTab"
              :items="[
                { value: 'materials', label: `资料 (${myLikedMaterials.length})` },
                { value: 'comments', label: `评论 (${myLikedComments.length})` },
              ]"
              density="compact"
              aria-label="点赞内容类型"
            />
          </div>

          <template v-if="likesSubTab === 'materials'">
            <MEmptyState
              v-if="myLikedMaterials.length === 0"
              icon="favorite_border"
              title="暂无点赞的资料"
              description="在资料目录中点击爱心按钮点赞优质资料后，会显示在这里"
            />

            <MList v-else divided>
              <MListItem
                v-for="item in myLikedMaterials"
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
                    @click="router.push(`/users/${item.uploader_id}`)"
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
                      详情
                    </MButton>
                    <MButton
                      v-if="canPreviewExt(item.file_ext)"
                      variant="text"
                      size="xs"
                      icon="visibility"
                      @click="openPreview(item)"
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
                    <MButton
                      variant="text"
                      size="xs"
                      tone="error"
                      icon="heart_broken"
                      @click="handleUnlikeMaterial(item)"
                    >
                      取消赞
                    </MButton>
                  </div>
                </template>
              </MListItem>
            </MList>
          </template>

          <template v-else>
            <MEmptyState
              v-if="myLikedComments.length === 0"
              icon="favorite_border"
              title="暂无点赞的评论"
              description="在资料评论区点击点赞图标，即可在这里查看你赞过的评论"
            />

            <MList v-else divided>
              <MListItem
                v-for="cmt in myLikedComments"
                :key="cmt.id"
                :lines="3"
                leading-icon="chat_bubble_outline"
              >
                <span class="truncate">{{ cmt.content }}</span>

                <template #supporting>
                  来自《{{ cmt.material_title }}》 ·
                  <button
                    v-if="cmt.user_id"
                    type="button"
                    class="cursor-pointer font-medium text-primary hover:underline"
                    @click="router.push(`/users/${cmt.user_id}`)"
                  >
                    {{ cmt.user_nickname }}
                  </button>
                  <template v-else>{{ cmt.user_nickname }}</template>
                  · {{ cmt.like_count }} 赞 ·
                  {{ formatDateTime(cmt.created_at) }}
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

        <!-- 4. 我的收藏（资料） -->
        <MCard v-else-if="activeSection === 'favorites'" variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">
              我的收藏（{{ myFavorites.length }}）
            </h2>
          </div>

          <MEmptyState
            v-if="myFavorites.length === 0"
            icon="bookmark_border"
            title="暂无收藏的资料"
            description="在资料目录中点击收藏按钮，即可将常用资料保存到这里"
          />

          <MList v-else divided>
            <MListItem
              v-for="item in myFavorites"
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
                  @click="router.push(`/users/${item.uploader_id}`)"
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
                    v-if="canPreviewExt(item.file_ext)"
                    variant="text"
                    size="xs"
                    icon="visibility"
                    @click="openPreview(item)"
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
                  <MButton
                    variant="text"
                    size="xs"
                    tone="error"
                    icon="bookmark_remove"
                    @click="handleUnfavoriteMaterial(item)"
                  >
                    取消收藏
                  </MButton>
                </div>
              </template>
            </MListItem>
          </MList>
        </MCard>

        <!-- 5. 关注与粉丝 -->
        <MCard v-else variant="outlined" padding="none" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-outline-variant/50 px-5 py-3.5">
            <h2 class="typescale-title-md font-medium text-on-surface">关注与粉丝</h2>
            <MSegmentedButton
              v-model="followsSubTab"
              :items="[
                { value: 'following', label: `我的关注 (${myFollowing.length})` },
                { value: 'followers', label: `我的粉丝 (${myFollowers.length})` },
              ]"
              density="compact"
            />
          </div>

          <MEmptyState
            v-if="(followsSubTab === 'following' ? myFollowing : myFollowers).length === 0"
            icon="group"
            :title="followsSubTab === 'following' ? '暂未关注任何人' : '暂无粉丝'"
            :description="followsSubTab === 'following' ? '在资料列表或评论区点击用户头像/昵称即可进入主页并关注' : '分享优质学习资料，吸引更多同学关注你'"
          />

          <MList v-else divided>
            <MListItem
              v-for="u in (followsSubTab === 'following' ? myFollowing : myFollowers)"
              :key="u.id"
              :lines="2"
            >
              <template #leading>
                <button
                  type="button"
                  class="cursor-pointer rounded-full transition-opacity hover:opacity-85"
                  @click="router.push(`/users/${u.id}`)"
                >
                  <MAvatar :src="resolveApiUrl(u.avatar_url)" :name="u.nickname" size="m" />
                </button>
              </template>

              <div class="flex flex-wrap items-center gap-1.5">
                <button
                  type="button"
                  class="cursor-pointer truncate font-medium text-on-surface hover:text-primary hover:underline"
                  @click="router.push(`/users/${u.id}`)"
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
                    @click="router.push(`/users/${u.id}`)"
                  >
                    查看主页
                  </MButton>
                  <MButton
                    :variant="u.is_following ? 'tonal' : 'filled'"
                    size="xs"
                    :icon="u.is_following ? 'check' : 'person_add'"
                    :loading="followToggleBusyId === u.id"
                    @click="handleToggleFollowInMySpace(u)"
                  >
                    {{ u.is_following ? '已关注' : '关注' }}
                  </MButton>
                </div>
              </template>
            </MListItem>
          </MList>
        </MCard>
      </section>
    </div>

    <!-- 新建 / 编辑合集弹窗 -->
    <MDialog
      v-model:open="collectionDialogOpen"
      size="sm"
      :title="editingCollection ? '编辑合集信息' : '新建学习合集'"
      icon="collections_bookmark"
    >
      <div class="space-y-4">
        <p v-if="!editingCollection && collectionParentForNew != null" class="typescale-body-sm text-on-surface-variant">
          新建位置：{{ activeFolder ? collectionPathLabel(activeFolder) : '上级合集' }}
        </p>
        <MTextField
          v-model="colFormTitle"
          label="合集名称"
          required
          :maxlength="80"
          placeholder="如：数据结构全套课件与实验"
        />
        <MTextarea
          v-model="colFormDesc"
          label="合集简介（可选）"
          :rows="3"
          :maxlength="500"
          placeholder="说明合集适用范围、老师或版本"
        />
        <MBanner v-if="colFormError" tone="error">{{ colFormError }}</MBanner>
      </div>
      <template #actions>
        <MButton variant="text" :disabled="savingCollection" @click="collectionDialogOpen = false">
          取消
        </MButton>
        <MButton variant="filled" :loading="savingCollection" @click="submitCollectionForm">
          {{ editingCollection ? '保存修改' : '创建合集' }}
        </MButton>
      </template>
    </MDialog>

    <MDialog :open="!!moveCollectionTarget" size="sm" title="移动合集"
      @update:open="onMoveDialogOpenChanged">
      <p class="mb-3 typescale-body-sm text-on-surface-variant">
        将「{{ moveCollectionTarget?.title }}」和它的子合集移到新的上级，资料不会被重新上传。
      </p>
      <MSelect v-model="moveParentChoice" label="目标上级"
        :options="[{ value: 0, label: '顶层' }, ...myCollections.filter(canSelectCollectionParent).map((c) => ({ value: c.id, label: collectionPathLabel(c) }))]" />
      <template #actions>
        <MButton variant="text" :disabled="movingCollection" @click="moveCollectionTarget = null">取消</MButton>
        <MButton variant="filled" :loading="movingCollection" @click="moveCollection">移动</MButton>
      </template>
    </MDialog>

    <!-- 批量加入合集弹窗 -->
    <MDialog
      v-model:open="batchAddDialogOpen"
      size="sm"
      :title="`将 ${selectedUploadIds.length} 份资料加入合集`"
      icon="create_new_folder"
    >
      <div class="space-y-4">
        <MSegmentedButton
          :model-value="batchCreateNewMode ? 'new' : 'existing'"
          :items="[
            { value: 'existing', label: '选择已有合集', disabled: myCollections.length === 0 },
            { value: 'new', label: '新建合集' },
          ]"
          density="compact"
          @update:model-value="batchCreateNewMode = $event === 'new'"
        />

        <MSelect
          v-if="!batchCreateNewMode"
          v-model="batchTargetCollectionId"
          label="目标合集"
          searchable
          search-placeholder="搜索我的合集..."
          :options="myCollections.map((c) => ({ value: c.id, label: collectionPathLabel(c), hint: `${c.total_item_count} 份` }))"
        />

        <div v-else class="space-y-3">
          <MTextField
            v-model="batchNewColTitle"
            label="新合集名称"
            required
            :maxlength="80"
            placeholder="如：2026期末复习合集"
          />
          <MTextarea
            v-model="batchNewColDesc"
            label="合集简介（可选）"
            :rows="2"
            :maxlength="500"
            placeholder="可选填写简介"
          />
        </div>
      </div>
      <template #actions>
        <MButton variant="text" :disabled="batchSubmitting" @click="batchAddDialogOpen = false">
          取消
        </MButton>
        <MButton variant="filled" :loading="batchSubmitting" @click="submitBatchAddToCollection">
          确认加入
        </MButton>
      </template>
    </MDialog>

    <!-- 批量移出合集弹窗 -->
    <MDialog
      v-model:open="batchRemoveDialogOpen"
      size="sm"
      :title="`将 ${selectedUploadIds.length} 份资料移出合集`"
      icon="folder_off"
    >
      <div class="space-y-3">
        <p class="typescale-body-sm text-on-surface-variant">
          仅从合集分组中移出，已上传的文件不会受到影响。
        </p>
        <MSelect
          v-model="batchRemoveCollectionId"
          label="选择要移出的合集"
          :options="removableCollectionsForSelection.map((c) => ({ value: c.id, label: c.title, hint: `${c.total_item_count} 份` }))"
        />
      </div>
      <template #actions>
        <MButton variant="text" :disabled="batchSubmitting" @click="batchRemoveDialogOpen = false">
          取消
        </MButton>
        <MButton variant="filled" tone="error" :loading="batchSubmitting" @click="submitBatchRemoveFromCollection">
          确认移出
        </MButton>
      </template>
    </MDialog>

    <!-- 管理单个合集内资料弹窗 -->
    <MDialog
      :open="!!manageCollection"
      size="lg"
      :title="manageCollection ? `管理合集 · ${manageCollection.title}` : '管理合集'"
      icon="collections_bookmark"
      @update:open="!$event && (manageCollection = null)"
    >
      <div v-if="manageCollection" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="typescale-body-sm text-on-surface-variant">
            当前共收录 {{ manageCollectionMaterials.length }} 份资料
          </p>
          <div class="flex flex-wrap items-center gap-2">
            <MButton
              v-if="manageSelectedIds.length > 0"
              variant="tonal"
              size="xs"
              tone="error"
              icon="folder_off"
              :loading="manageBusy"
              @click="removeFromManagedCollection(manageSelectedIds)"
            >
              移出已选 ({{ manageSelectedIds.length }})
            </MButton>
            <MButton
              variant="tonal"
              size="xs"
              :icon="manageAddMode ? 'arrow_back' : 'add'"
              @click="manageAddMode = !manageAddMode; manageAddingMaterialIds = []"
            >
              <span class="hidden sm:inline">{{ manageAddMode ? '返回合集内容' : '从我的上传添加' }}</span>
              <span class="sm:hidden">{{ manageAddMode ? '返回' : '添加资料' }}</span>
            </MButton>
          </div>
        </div>

        <template v-if="manageAddMode">
          <MEmptyState
            v-if="manageAvailableToAdd.length === 0"
            icon="check_circle"
            title="没有更多可添加的资料"
            description="你上传的所有资料均已在此合集中"
          />
          <ul v-else class="max-h-72 divide-y divide-outline-variant/40 overflow-y-auto overscroll-contain rounded-xl border border-outline-variant/60">
            <li
              v-for="mat in manageAvailableToAdd"
              :key="mat.id"
              class="flex items-center gap-3 px-3.5 py-2.5"
            >
              <MCheckbox
                :model-value="manageAddingMaterialIds.includes(mat.id)"
                @update:model-value="toggleManageAddPick(mat.id, $event)"
              />
              <div class="min-w-0 flex-1">
                <p class="truncate typescale-body-md text-on-surface">{{ mat.title }}</p>
                <p class="truncate typescale-label-sm text-on-surface-variant">
                  {{ mat.course_name }} · {{ formatBytes(mat.file_size) }}
                </p>
              </div>
            </li>
          </ul>
          <div v-if="manageAvailableToAdd.length > 0" class="flex justify-end">
            <MButton
              variant="filled"
              size="s"
              :disabled="manageAddingMaterialIds.length === 0"
              :loading="manageBusy"
              @click="addToManagedCollection"
            >
              添加已选 ({{ manageAddingMaterialIds.length }})
            </MButton>
          </div>
        </template>

        <template v-else>
          <MEmptyState
            v-if="manageCollectionMaterials.length === 0"
            icon="folder_open"
            title="合集内暂无资料"
            description="点击右上角「从我的上传添加」将资料归入此合集"
          />
          <ul v-else class="max-h-80 divide-y divide-outline-variant/40 overflow-y-auto overscroll-contain rounded-xl border border-outline-variant/60">
            <li
              v-for="mat in manageCollectionMaterials"
              :key="mat.id"
              class="flex items-center justify-between gap-3 px-3.5 py-2.5"
            >
              <div class="flex min-w-0 flex-1 items-center gap-3">
                <MCheckbox
                  :model-value="manageSelectedIds.includes(mat.id)"
                  @update:model-value="toggleManageSelect(mat.id, $event)"
                />
                <div class="min-w-0 flex-1">
                  <p class="truncate typescale-body-md text-on-surface">{{ mat.title }}</p>
                  <p class="truncate typescale-label-sm text-on-surface-variant">
                    {{ mat.course_name }} · {{ formatBytes(mat.file_size) }} · {{ mat.download_count }} 次下载
                  </p>
                </div>
              </div>
              <MButton
                variant="text"
                size="xs"
                tone="error"
                :loading="manageBusy"
                @click="removeFromManagedCollection([mat.id])"
              >
                移出
              </MButton>
            </li>
          </ul>
        </template>
      </div>
      <template #actions>
        <MButton variant="text" @click="manageCollection = null">关闭</MButton>
      </template>
    </MDialog>

    <!-- 解散合集确认弹窗 -->
    <MDialog
      :open="!!deleteCollectionTarget"
      size="sm"
      title="确认解散合集"
      icon="delete"
      @update:open="!$event && (deleteCollectionTarget = null)"
    >
      <p v-if="deleteCollectionTarget" class="typescale-body-md text-on-surface">
        确定要解散合集 <strong class="font-medium">{{ deleteCollectionTarget.title }}</strong> 吗？
        合集解散后，原先上传的文件记录与云端文件均会完整保留。
      </p>
      <template #actions>
        <MButton variant="text" :disabled="deletingCollection" @click="deleteCollectionTarget = null">
          取消
        </MButton>
        <MButton variant="filled" tone="error" :loading="deletingCollection" @click="confirmDeleteCollection">
          确认解散
        </MButton>
      </template>
    </MDialog>

    <DeleteMaterialDialog
      :material="deleteTarget"
      @close="deleteTarget = null"
      @deleted="onMaterialDeleted"
    />

    <EditMaterialDialog
      :material="editTarget"
      :majors="catalog.majors"
      @close="editTarget = null"
      @updated="onMaterialEdited"
    />

    <OutdatedDialog
      :material="outdatedTarget"
      mode="manage"
      @close="outdatedTarget = null"
      @updated="handleOutdatedUpdated"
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

    <CourseSharingDialog
      :open="!!sharingTarget"
      :course-name="sharingTarget?.courseName || ''"
      :course-id="sharingTarget?.courseId"
      :anchor-major-id="sharingTarget?.majorId"
      :majors="catalog.majors"
      @update:open="!$event && (sharingTarget = null)"
      @updated="catalog.notifyUploaded(); loadSpaceData()"
    />
  </div>
</template>

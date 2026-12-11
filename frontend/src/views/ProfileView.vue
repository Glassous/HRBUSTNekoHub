<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import AboutSection from '../components/AboutSection.vue'
import AgentUploadCard from '../components/AgentUploadCard.vue'
import AvatarCropDialog from '../components/AvatarCropDialog.vue'
import CampusVerificationCard from '../components/CampusVerificationCard.vue'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MChip,
  MDialog,
  MEmptyState,
  MIcon,
  MIconButton,
  MLoadingIndicator,
  MSegmentedButton,
  MSelect,
  MStatusPill,
  MSwitch,
  MTag,
  MTextarea,
  type IconName,
  MTextField,
  resolveReportStatus,
  useSnackbar,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import { useCatalogStore } from '../stores/catalog'
import type { MyReportItem, User, UserStats } from '../types'
import {
  USER_GRADES,
  filterMajorsByCollege,
  listColleges,
  studentSelectableMajors,
} from '../utils/catalog'
import { formatBytes, formatDateTime, gradeLabel } from '../utils/format'
import {
  compressAvatarImage,
  validateAvatarSourceFile,
  type AvatarCropRect,
} from '../utils/imageCompress'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const catalog = useCatalogStore()
const snackbar = useSnackbar()

const myStats = ref<UserStats | null>(null)
type ProfileSection = 'overview' | 'verify' | 'profile' | 'privacy' | 'appeals' | 'security' | 'about'

const VALID_SECTIONS = new Set<ProfileSection>([
  'overview',
  'verify',
  'profile',
  'privacy',
  'appeals',
  'security',
  'about',
])

function parseSection(raw: unknown): ProfileSection | null {
  if (typeof raw === 'string' && VALID_SECTIONS.has(raw as ProfileSection)) {
    return raw as ProfileSection
  }
  return null
}

const isSectionRoute = computed(() => route.name === 'profile-section')

const activeSection = computed<ProfileSection>(() => {
  if (isSectionRoute.value) {
    return parseSection(route.params.section) ?? 'overview'
  }
  return parseSection(route.query.tab) ?? 'overview'
})

function selectSection(section: ProfileSection) {
  router.push({ name: 'profile-section', params: { section } })
}

function handleLogout() {
  auth.logout()
  snackbar.show('已退出登录')
  router.push('/')
}

watch(
  () => [route.name, route.query.tab] as const,
  ([name, tab]) => {
    if (name !== 'profile') return
    const parsed = parseSection(tab)
    if (!parsed) return
    const nextQuery = { ...route.query }
    delete nextQuery.tab
    router.replace({ name: 'profile-section', params: { section: parsed }, query: nextQuery })
  },
  { immediate: true },
)

// 被举报与申诉状态
const myReports = ref<MyReportItem[]>([])
const reportsLoading = ref(false)
const reportsError = ref('')
const appealTypeFilter = ref<'all' | 'material' | 'comment' | 'dynamic'>('all')
const appealTarget = ref<MyReportItem | null>(null)
const appealTag = ref('内容合规无误')
const appealDetail = ref('')
const appealSubmitting = ref(false)
const appealFormError = ref('')

const APPEAL_TAG_PRESETS = [
  '内容合规无误',
  '误判申诉',
  '已有合法授权',
  '已核实无违规',
  '恶意举报',
  '其他申诉说明',
]

const REPORT_REASON_LABELS: Record<string, string> = {
  mismatch: '内容与标题/专业不符',
  copyright: '侵权或未经授权转载',
  abuse: '人身攻击、辱骂或不友善言论',
  misleading: '误导信息或虚假内容',
  spam: '广告、引流或垃圾/刷屏内容',
  illegal: '违法违规或不良内容',
  other: '其他问题',
}

const APPEAL_STATUS_META: Record<string, { label: string; tone: 'warning' | 'success' | 'error' | 'neutral' }> = {
  pending: { label: '申诉待审', tone: 'warning' },
  approved: { label: '申诉通过', tone: 'success' },
  rejected: { label: '申诉驳回', tone: 'error' },
}

const actionableReportsCount = computed(() =>
  myReports.value.filter((item) => item.status === 'pending' || item.appeal_status === 'pending').length,
)

const filteredMyReports = computed(() => {
  if (appealTypeFilter.value === 'all') return myReports.value
  return myReports.value.filter((item) => item.target_type === appealTypeFilter.value)
})

const navSections = computed((): Array<{
  id: ProfileSection
  label: string
  icon: IconName
  badge?: string
}> => [
  { id: 'overview' as const, label: '账号概览', icon: 'person' },
  {
    id: 'verify' as const,
    label: '校园身份认证',
    icon: 'verified',
    badge: auth.user && !auth.user.is_verified ? '待认证' : undefined,
  },
  { id: 'profile' as const, label: '个人资料设置', icon: 'edit' },
  { id: 'privacy' as const, label: '空间隐私设置', icon: 'shield_person' },
  {
    id: 'appeals' as const,
    label: '被举报申诉',
    icon: 'flag',
    badge: actionableReportsCount.value > 0 ? String(actionableReportsCount.value) : undefined,
  },
  { id: 'security' as const, label: '账号安全与密码', icon: 'lock' },
  { id: 'about' as const, label: '关于', icon: 'info' },
])

// 个人设置表单状态
const editNickname = ref('')
const selectedCollege = ref('')
const editMajorId = ref<number | null>(null)
const editGrade = ref<number>(1)
const savingProfile = ref(false)
const profileError = ref('')

// 空间隐私设置状态
const allowSpaceView = ref(auth.user?.allow_space_view ?? true)
const showUploads = ref(auth.user?.show_uploads ?? true)
const showCollections = ref(auth.user?.show_collections ?? true)
const showLikes = ref(auth.user?.show_likes ?? false)
const showFavorites = ref(auth.user?.show_favorites ?? false)
const showDynamics = ref(auth.user?.show_dynamics ?? true)
const showFollowing = ref(auth.user?.show_following ?? true)
const showFollowers = ref(auth.user?.show_followers ?? true)
const savingPrivacy = ref(false)

watch(
  () => auth.user,
  (u) => {
    if (!u) return
    allowSpaceView.value = u.allow_space_view ?? true
    showUploads.value = u.show_uploads ?? true
    showCollections.value = u.show_collections ?? true
    showLikes.value = u.show_likes ?? false
    showFavorites.value = u.show_favorites ?? false
    showDynamics.value = u.show_dynamics ?? true
    showFollowing.value = u.show_following ?? true
    showFollowers.value = u.show_followers ?? true
  },
  { immediate: true },
)

async function saveSpacePrivacy(patch: {
  allow_space_view?: boolean
  show_uploads?: boolean
  show_collections?: boolean
  show_likes?: boolean
  show_favorites?: boolean
  show_dynamics?: boolean
  show_following?: boolean
  show_followers?: boolean
}) {
  if (savingPrivacy.value) return
  savingPrivacy.value = true
  try {
    const res = await apiRequest<{ message: string; user: User }>('/api/auth/space-privacy', {
      method: 'PATCH',
      body: JSON.stringify(patch),
    })
    auth.user = res.user
    snackbar.show(res.message || '空间隐私设置已保存')
  } catch (e) {
    if (auth.user) {
      allowSpaceView.value = auth.user.allow_space_view ?? true
      showUploads.value = auth.user.show_uploads ?? true
      showCollections.value = auth.user.show_collections ?? true
      showLikes.value = auth.user.show_likes ?? false
      showFavorites.value = auth.user.show_favorites ?? false
      showDynamics.value = auth.user.show_dynamics ?? true
      showFollowing.value = auth.user.show_following ?? true
      showFollowers.value = auth.user.show_followers ?? true
    }
    snackbar.error((e as Error).message || '保存空间隐私设置失败')
  } finally {
    savingPrivacy.value = false
  }
}

// 头像上传与裁剪状态
const avatarInput = ref<HTMLInputElement | null>(null)
const cropDialogOpen = ref(false)
const pendingAvatarFile = ref<File | null>(null)
const uploadingAvatar = ref(false)
const removingAvatar = ref(false)

// 安全设置 / 重置密码状态
const passwordMode = ref<'change' | 'reset'>('change')
const passwordModeOptions = [
  { value: 'change', label: '原密码修改' },
  { value: 'reset', label: '邮箱验证码重置' },
]
const currentPassword = ref('')
const newPassword = ref('')
const confirmNewPassword = ref('')
const resetCode = ref('')
const showCurrentPw = ref(false)
const showNewPw = ref(false)
const showConfirmNewPw = ref(false)
const savingPassword = ref(false)
const sendingResetCode = ref(false)
const resetCooldown = ref(0)
const passwordError = ref('')
const passwordInfo = ref('')
let resetTimer: number | undefined

onUnmounted(() => {
  if (resetTimer) clearInterval(resetTimer)
})

function triggerAvatarPicker() {
  avatarInput.value?.click()
}

function handleAvatarSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const rawFile = input.files?.[0]
  input.value = ''
  if (!rawFile) return

  try {
    validateAvatarSourceFile(rawFile)
    pendingAvatarFile.value = rawFile
    cropDialogOpen.value = true
  } catch (e) {
    snackbar.error((e as Error).message || '不支持该头像图片')
  }
}

async function handleAvatarCropConfirmed(crop: AvatarCropRect) {
  const rawFile = pendingAvatarFile.value
  if (!rawFile) return

  uploadingAvatar.value = true
  try {
    const { file, originalSize, compressedSize, wasCompressed } = await compressAvatarImage(rawFile, { crop })

    const presign = await apiRequest<{
      upload_url: string
      bucket_id: string
      storage_key: string
    }>('/api/auth/avatar/presign', {
      method: 'POST',
      body: JSON.stringify({
        file_name: file.name,
        file_size: file.size,
        content_type: file.type,
      }),
    })

    const putRes = await fetch(presign.upload_url, {
      method: 'PUT',
      headers: { 'Content-Type': file.type },
      body: file,
    })
    if (!putRes.ok) {
      throw new Error(`上传头像至存储失败 (${putRes.status})`)
    }

    const confirmed = await apiRequest<{ message: string; user: User }>('/api/auth/avatar/confirm', {
      method: 'POST',
      body: JSON.stringify({
        bucket_id: presign.bucket_id,
        storage_key: presign.storage_key,
      }),
    })
    auth.setUser(confirmed.user)
    cropDialogOpen.value = false
    pendingAvatarFile.value = null
    if (wasCompressed) {
      snackbar.show(`头像已裁剪压缩并更新（${formatBytes(originalSize)} → ${formatBytes(compressedSize)}）`)
    } else {
      snackbar.show(confirmed.message || '头像已更新')
    }
  } catch (e) {
    snackbar.error((e as Error).message || '头像上传失败')
  } finally {
    uploadingAvatar.value = false
  }
}

async function removeAvatar() {
  removingAvatar.value = true
  try {
    const res = await apiRequest<{ message: string; user: User }>('/api/auth/avatar', {
      method: 'DELETE',
    })
    auth.setUser(res.user)
    snackbar.show(res.message || '已移除头像')
  } catch (e) {
    snackbar.error((e as Error).message || '移除头像失败')
  } finally {
    removingAvatar.value = false
  }
}

function startResetCooldown() {
  resetCooldown.value = 60
  if (resetTimer) clearInterval(resetTimer)
  resetTimer = window.setInterval(() => {
    resetCooldown.value -= 1
    if (resetCooldown.value <= 0) {
      clearInterval(resetTimer)
      resetTimer = undefined
    }
  }, 1000)
}

async function sendProfileResetCode() {
  if (!auth.user?.email) return
  sendingResetCode.value = true
  passwordError.value = ''
  passwordInfo.value = ''
  try {
    const res = await apiRequest<{ message: string }>('/api/auth/password/send-reset-code', {
      method: 'POST',
      body: JSON.stringify({ email: auth.user.email }),
    })
    passwordInfo.value = res.message
    startResetCooldown()
  } catch (e) {
    passwordError.value = (e as Error).message || '发送验证码失败'
  } finally {
    sendingResetCode.value = false
  }
}

async function submitPasswordUpdate() {
  if (newPassword.value.length < 6 || newPassword.value.length > 72) {
    passwordError.value = '新密码长度需在 6 到 72 位之间'
    return
  }
  if (newPassword.value !== confirmNewPassword.value) {
    passwordError.value = '两次输入的新密码不一致'
    return
  }

  savingPassword.value = true
  passwordError.value = ''
  passwordInfo.value = ''
  try {
    if (passwordMode.value === 'change') {
      const res = await apiRequest<{ message: string }>('/api/auth/password/change', {
        method: 'POST',
        body: JSON.stringify({
          current_password: currentPassword.value,
          new_password: newPassword.value,
          confirm_password: confirmNewPassword.value,
        }),
      })
      snackbar.show(res.message || '密码已更新')
    } else {
      if (!auth.user?.email) return
      const res = await apiRequest<{ message: string }>('/api/auth/password/reset', {
        method: 'POST',
        body: JSON.stringify({
          email: auth.user.email,
          code: resetCode.value.trim(),
          new_password: newPassword.value,
          confirm_password: confirmNewPassword.value,
        }),
      })
      snackbar.show(res.message || '密码已重置')
    }
    currentPassword.value = ''
    newPassword.value = ''
    confirmNewPassword.value = ''
    resetCode.value = ''
  } catch (e) {
    passwordError.value = (e as Error).message || '更新密码失败'
  } finally {
    savingPassword.value = false
  }
}

const selectableMajors = computed(() => studentSelectableMajors(catalog.majors))
const colleges = computed(() => listColleges(selectableMajors.value))
const collegeOptions = computed(() => colleges.value.map((college) => ({ value: college, label: college })))
const filteredMajors = computed(() => filterMajorsByCollege(selectableMajors.value, selectedCollege.value))
const majorOptions = computed(() =>
  filteredMajors.value.map((major) => ({
    value: major.id,
    label: major.name,
    hint: selectedCollege.value ? undefined : major.college,
  })),
)

const isProfileDirty = computed(() => {
  const user = auth.user
  if (!user) return false
  return (
    editNickname.value.trim() !== user.nickname ||
    (editMajorId.value ?? 0) !== (user.major_id ?? 0) ||
    editGrade.value !== (user.grade || 0)
  )
})

function syncAcademicFromUser() {
  const user = auth.user
  if (!user) return
  const userMajor = user.major_id ? catalog.majors.find((m) => m.id === user.major_id) : undefined
  if (userMajor) {
    selectedCollege.value = userMajor.college
    editMajorId.value = userMajor.id
  } else {
    selectedCollege.value = ''
    editMajorId.value = null
  }
  editGrade.value = user.grade && user.grade >= 1 && user.grade <= 5 ? user.grade : 1
}

function onCollegeSelected(value: string | number) {
  const nextCollege = String(value || '')
  selectedCollege.value = nextCollege
  if (editMajorId.value !== null) {
    const current = selectableMajors.value.find((m) => m.id === editMajorId.value)
    if (!current || (nextCollege && current.college !== nextCollege)) {
      editMajorId.value = null
    }
  }
}

function onMajorSelected(value: string | number) {
  const id = Number(value)
  if (!id) {
    editMajorId.value = null
    return
  }
  editMajorId.value = id
  const matched = selectableMajors.value.find((m) => m.id === id)
  if (matched && selectedCollege.value !== matched.college) {
    selectedCollege.value = matched.college
  }
}

function syncSettingsFromUser() {
  const user = auth.user
  if (!user) return
  editNickname.value = user.nickname
  profileError.value = ''
  syncAcademicFromUser()
}

watch(
  () => auth.user,
  () => {
    syncSettingsFromUser()
  },
  { immediate: true },
)

watch(selectableMajors, () => {
  if (editMajorId.value === null && auth.user?.major_id) {
    syncAcademicFromUser()
  }
})

const statusLabel = computed(() => {
  if (!auth.user) return '未登录'
  if (auth.user.badge_label) return auth.user.badge_label
  return auth.user.is_verified ? '已认证' : '未认证'
})

const userAcademicSummary = computed(() => {
  const user = auth.user
  if (!user) return ''
  if (!user.college && !user.major_name) return '尚未设置学院、专业与年级'
  const gradeText = user.grade && user.grade >= 1 && user.grade <= 5 ? gradeLabel(user.grade) : '未设置年级'
  return `${[user.college, user.major_name].filter(Boolean).join(' · ')} · ${gradeText}`
})

async function loadMyStats() {
  if (!auth.isLoggedIn) {
    myStats.value = null
    return
  }
  try {
    myStats.value = await apiRequest<UserStats>('/api/my/stats')
  } catch {
    myStats.value = null
  }
}

async function loadMyReports() {
  if (!auth.isLoggedIn) {
    myReports.value = []
    reportsError.value = ''
    return
  }
  reportsLoading.value = true
  reportsError.value = ''
  try {
    const res = await apiRequest<{ items: MyReportItem[] }>('/api/my/reports')
    myReports.value = res.items
  } catch (e) {
    reportsError.value = (e as Error).message || '加载被举报记录失败'
  } finally {
    reportsLoading.value = false
  }
}

function openAppealDialog(item: MyReportItem) {
  appealTarget.value = item
  appealTag.value = item.appeal_tag || APPEAL_TAG_PRESETS[0]!
  appealDetail.value = item.appeal_detail || ''
  appealFormError.value = ''
}

async function submitAppeal() {
  if (!appealTarget.value) return
  const tag = appealTag.value.trim()
  const detail = appealDetail.value.trim()
  if (tag.length < 2 || tag.length > 32) {
    appealFormError.value = '申诉标签长度需在 2 到 32 个字符之间'
    return
  }
  if (detail.length < 5 || detail.length > 1000) {
    appealFormError.value = '申诉内容需至少 5 个字符，方便管理员核查'
    return
  }
  appealSubmitting.value = true
  appealFormError.value = ''
  try {
    const res = await apiRequest<{ message: string; item: MyReportItem }>(
      `/api/my/reports/${appealTarget.value.id}/appeal`,
      {
        method: 'POST',
        body: JSON.stringify({ appeal_tag: tag, appeal_detail: detail }),
      },
    )
    const idx = myReports.value.findIndex((r) => r.id === res.item.id)
    if (idx >= 0) myReports.value.splice(idx, 1, res.item)
    else await loadMyReports()
    appealTarget.value = null
    snackbar.show(res.message)
  } catch (e) {
    appealFormError.value = (e as Error).message || '提交申诉失败'
  } finally {
    appealSubmitting.value = false
  }
}

async function saveProfile() {
  if (!editMajorId.value) {
    profileError.value = '请选择所在学院与专业'
    return
  }
  savingProfile.value = true
  profileError.value = ''
  try {
    const res = await apiRequest<{ message: string; user: User }>('/api/auth/profile', {
      method: 'PATCH',
      body: JSON.stringify({
        nickname: editNickname.value.trim(),
        major_id: editMajorId.value,
        grade: editGrade.value,
      }),
    })
    auth.setUser(res.user)
    catalog.syncUserCollege(res.user.college)
    snackbar.show(res.message || '个人设置已保存')
  } catch (e) {
    profileError.value = (e as Error).message || '保存个人设置失败'
  } finally {
    savingProfile.value = false
  }
}

watch(
  () => auth.isLoggedIn,
  () => {
    loadMyStats()
    loadMyReports()
  },
)

watch(
  () => catalog.uploadSeq,
  () => {
    loadMyStats()
    loadMyReports()
  },
)

onMounted(async () => {
  await Promise.all([catalog.loadMajors(), loadMyStats(), loadMyReports()])
  syncSettingsFromUser()
})
</script>

<template>
  <div class="w-full px-4 py-5 sm:px-6 lg:px-8">
    <template v-if="!auth.isLoggedIn && activeSection === 'about'">
      <div class="mx-auto max-w-4xl space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="sm:hidden">
            <MIconButton
              icon="arrow_back"
              size="s"
              aria-label="返回"
              @click="router.push('/profile')"
            />
          </span>
          <span class="hidden sm:inline-flex">
            <MButton
              variant="tonal"
              size="s"
              icon="arrow_back"
              @click="router.push('/profile')"
            >
              返回登录提示
            </MButton>
          </span>
          <MButton
            variant="filled"
            size="s"
            icon="login"
            @click="router.push({ path: '/auth', query: { redirect: '/profile' } })"
          >
            前往登录 / 注册
          </MButton>
        </div>
        <AboutSection />
      </div>
    </template>

    <MCard v-else-if="!auth.isLoggedIn" variant="outlined" padding="lg" bare-mobile>
      <MEmptyState
        icon="person"
        title="登录后查看设置"
        description="登录或注册账号后，即可查看你的账号认证状态、个人资料设置与安全配置"
      >
        <template #actions>
          <MButton
            variant="filled"
            icon="login"
            @click="router.push({ path: '/auth', query: { redirect: '/profile' } })"
          >
            前往登录 / 注册
          </MButton>
          <MButton
            variant="tonal"
            icon="info"
            @click="selectSection('about')"
          >
            关于与开源许可
          </MButton>
        </template>
      </MEmptyState>
    </MCard>

    <div
      v-else-if="auth.user"
      class="grid grid-cols-1 gap-5 md:grid-cols-[240px_minmax(0,1fr)] lg:grid-cols-[280px_minmax(0,1fr)] md:items-start"
    >
      <!-- 左侧：用户摘要 + 导航列表（移动端二级页面仅显示设置列表，进入三级子页后隐藏） -->
      <aside
        aria-label="个人资料导航"
        :class="['space-y-4 md:sticky md:top-20', isSectionRoute ? 'hidden md:block' : 'block']"
      >
        <MCard variant="elevated" padding="md" class="!shadow-none">
          <div class="flex items-center gap-3.5">
            <MAvatar
              :src="resolveApiUrl(auth.user.avatar_url)"
              :name="auth.user.nickname"
              size="l"
            />

            <div class="min-w-0 flex-1 space-y-1">
              <h2 class="truncate typescale-title-md font-semibold text-on-surface">
                {{ auth.user.nickname }}
              </h2>
              <div class="flex flex-wrap items-center gap-1.5">
                <MStatusPill
                  :badge="auth.user.badge"
                  :label="auth.user.badge_label"
                  :role="auth.user.role"
                />
                <MStatusPill
                  v-if="auth.user.is_contributor && auth.user.badge !== 'contributor' && auth.user.role !== 'admin'"
                  badge="contributor"
                  label="贡献者"
                />
              </div>
              <p class="truncate typescale-body-sm text-on-surface-variant">
                {{ auth.user.email }}
              </p>
            </div>
          </div>
        </MCard>

        <nav aria-label="设置与记录分类">
          <!-- 移动端二级页面：手机设置风格列表 -->
          <MCard variant="outlined" padding="none" class="overflow-hidden md:hidden">
            <div class="divide-y divide-outline-variant/40">
              <button
                v-for="item in navSections"
                :key="item.id"
                type="button"
                class="flex w-full cursor-pointer items-center gap-3.5 px-4 py-3.5 text-left transition-colors hover:bg-on-surface/5 active:bg-on-surface/10"
                @click="selectSection(item.id)"
              >
                <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-surface-container-high text-primary">
                  <MIcon :name="item.icon" :size="20" />
                </span>
                <span class="min-w-0 flex-1 truncate typescale-body-lg text-on-surface">
                  {{ item.label }}
                </span>
                <span
                  v-if="item.badge"
                  class="shrink-0 rounded-full bg-warning-container px-2 py-0.5 typescale-label-sm text-on-warning-container"
                >
                  {{ item.badge }}
                </span>
                <MIcon name="chevron_right" :size="20" class="shrink-0 text-on-surface-variant" />
              </button>
            </div>
          </MCard>

          <!-- PC 端侧栏导航（保持原样） -->
          <MCard variant="outlined" padding="sm" class="hidden md:block">
            <div class="flex flex-col gap-1">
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
                @click="selectSection(item.id)"
              >
                <MIcon
                  :name="item.icon"
                  :size="18"
                  :filled="activeSection === item.id"
                  class="shrink-0"
                />
                <span class="min-w-0 flex-1 truncate typescale-label-lg">
                  {{ item.label }}
                </span>
                <span
                  v-if="item.badge"
                  class="shrink-0 rounded-full bg-warning-container px-2 py-0.5 typescale-label-sm text-on-warning-container"
                >
                  {{ item.badge }}
                </span>
              </button>
            </div>
          </MCard>
        </nav>

        <!-- 响应式（移动端）：退出登录移至设置列表底部 -->
        <div class="md:hidden">
          <MButton
            variant="outlined"
            tone="error"
            icon="logout"
            block
            @click="handleLogout"
          >
            退出登录
          </MButton>
        </div>
      </aside>

      <!-- 右侧：当前选中的具体设置或记录面板（移动端仅在三级子页显示） -->
      <section :class="['min-w-0 space-y-4', isSectionRoute ? 'block' : 'hidden md:block']">
        <!-- 1. 账号概览 -->
        <template v-if="activeSection === 'overview'">
          <MCard variant="outlined" padding="lg" bare-mobile>
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div class="space-y-1">
                <h2 class="typescale-title-lg text-on-surface">账号概览</h2>
                <p class="typescale-body-sm text-on-surface-variant">
                  {{ userAcademicSummary }} · 注册于 {{ formatDateTime(auth.user.created_at) }}
                </p>
              </div>
              <MButton variant="tonal" size="s" icon="bookmarks" @click="router.push('/space')">
                前往个人空间
              </MButton>
            </div>

            <div class="mt-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div class="rounded-2xl bg-surface-container-low px-4 py-3">
                <p class="typescale-body-sm text-on-surface-variant">已上传资料</p>
                <p class="mt-1 typescale-title-lg tabular-nums text-on-surface">
                  {{ myStats?.upload_count ?? 0 }} 份
                </p>
              </div>
              <div class="rounded-2xl bg-surface-container-low px-4 py-3">
                <p class="typescale-body-sm text-on-surface-variant">累计被下载</p>
                <p class="mt-1 typescale-title-lg tabular-nums text-on-surface">
                  {{ myStats?.total_downloads ?? 0 }} 次
                </p>
              </div>
              <div class="rounded-2xl bg-surface-container-low px-4 py-3">
                <p class="typescale-body-sm text-on-surface-variant">当前状态</p>
                <p class="mt-1 typescale-title-lg text-on-surface">
                  {{ statusLabel }}
                </p>
              </div>
            </div>

            <MBanner
              v-if="auth.user.is_banned"
              tone="error"
              class="mt-4"
              title="账号处于禁言状态"
            >
              无法上传新资料或新增专业/课程，但仍可正常下载资料，历史上传记录亦会保留。
            </MBanner>

            <MBanner
              v-else-if="!auth.user.is_verified"
              tone="warning"
              class="mt-4"
              title="账号尚未完成校园认证"
            >
              <div class="flex flex-wrap items-center justify-between gap-2">
                <span>你可以正常下载全站资料；完成校园身份认证后即可上传分享资料。</span>
                <MButton variant="tonal" size="xs" @click="selectSection('verify')">
                  去认证
                </MButton>
              </div>
            </MBanner>
          </MCard>

          <MCard v-if="myStats" variant="outlined" padding="lg" bare-mobile>
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div>
                <div class="flex items-center gap-2">
                  <h3 class="typescale-title-md text-on-surface">个人贡献与激励徽章</h3>
                  <MTag :label="auth.isAdmin ? '管理员' : myStats.badge.label" tone="primary" />
                </div>
                <p v-if="!auth.isAdmin && myStats.badge.hint" class="mt-1 typescale-body-sm text-on-surface-variant">
                  {{ myStats.badge.hint }}
                </p>
              </div>
            </div>

            <div class="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-4 text-center">
              <div class="rounded-2xl bg-surface-container-low px-3 py-2.5">
                <div class="typescale-title-lg tabular-nums text-on-surface">{{ myStats.upload_count }}</div>
                <div class="typescale-label-sm text-on-surface-variant">累计上传</div>
              </div>
              <div class="rounded-2xl bg-surface-container-low px-3 py-2.5">
                <div class="typescale-title-lg tabular-nums text-on-surface">{{ myStats.total_downloads }}</div>
                <div class="typescale-label-sm text-on-surface-variant">总下载量</div>
              </div>
              <div class="rounded-2xl bg-surface-container-low px-3 py-2.5">
                <div class="typescale-title-lg tabular-nums text-on-surface">{{ myStats.total_likes }}</div>
                <div class="typescale-label-sm text-on-surface-variant">累计获赞</div>
              </div>
              <div class="rounded-2xl bg-surface-container-low px-3 py-2.5">
                <div class="typescale-title-lg tabular-nums text-on-surface">{{ myStats.total_favorites }}</div>
                <div class="typescale-label-sm text-on-surface-variant">被收藏数</div>
              </div>
            </div>
          </MCard>

          <AgentUploadCard :key="auth.user.id" />
        </template>

        <!-- 2. 校园身份认证 -->
        <CampusVerificationCard v-else-if="activeSection === 'verify'" />

        <!-- 3. 个人资料设置 -->
        <MCard v-else-if="activeSection === 'profile'" variant="outlined" padding="lg" bare-mobile>
          <div class="space-y-1">
            <h2 id="profile-settings-heading" class="typescale-title-lg text-on-surface">个人设置</h2>
            <p class="typescale-body-sm text-on-surface-variant">
              设置的学院、专业与年级将自动用于上传表单默认值，并在首页侧栏目录自动展开对应专业。
            </p>
          </div>

          <MBanner
            v-if="!auth.user.major_id"
            tone="warning"
            class="mt-4"
            title="尚未绑定专业与年级"
          >
            请补充你所在的学院、专业和年级，方便快速上传与浏览资料。
          </MBanner>

          <div class="mt-5 flex flex-col gap-3.5 rounded-2xl bg-surface-container-low p-4 sm:flex-row sm:flex-wrap sm:items-center sm:gap-4">
            <div class="flex min-w-0 flex-1 items-center gap-3.5">
              <MAvatar
                :src="resolveApiUrl(auth.user.avatar_url)"
                :name="auth.user.nickname"
                size="l"
                class="shrink-0"
              />
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-label-lg text-on-surface">个人头像</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  支持 PNG、JPG 或 WebP 格式（原图 20MB 以内），上传前可截取 1:1 区域并自动压缩
                </p>
              </div>
            </div>
            <input
              ref="avatarInput"
              type="file"
              accept="image/png,image/jpeg,image/webp"
              class="hidden"
              @change="handleAvatarSelected"
            />
            <div class="flex flex-wrap items-center gap-2 sm:shrink-0">
              <MButton
                variant="tonal"
                size="s"
                :loading="uploadingAvatar"
                @click="triggerAvatarPicker"
              >
                {{ auth.user.avatar_url ? '更换头像' : '上传头像' }}
              </MButton>
              <MButton
                v-if="auth.user.avatar_url"
                variant="text"
                size="s"
                tone="error"
                :loading="removingAvatar"
                @click="removeAvatar"
              >
                移除
              </MButton>
            </div>
          </div>

          <form aria-labelledby="profile-settings-heading" class="mt-5 space-y-4" @submit.prevent="saveProfile">
            <MTextField
              v-model="editNickname"
              label="展示昵称"
              name="nickname"
              autocomplete="name"
              required
              :minlength="2"
              :maxlength="20"
              placeholder="2 到 20 个字符"
            />

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <MSelect
                :model-value="selectedCollege"
                label="所在学院"
                name="college"
                placeholder="请选择所在学院"
                searchable
                search-placeholder="搜索学院..."
                required
                :options="collegeOptions"
                :empty-text="catalog.majorsLoading ? '加载学院中...' : '暂无学院数据'"
                @update:model-value="onCollegeSelected"
              />
              <MSelect
                :model-value="editMajorId"
                label="所属专业"
                name="major_id"
                placeholder="请选择所属专业"
                searchable
                search-placeholder="搜索专业名称..."
                required
                :options="majorOptions"
                :empty-text="catalog.majorsLoading ? '加载专业中...' : '暂无专业数据'"
                @update:model-value="onMajorSelected"
              />
            </div>

            <div class="space-y-2">
              <span class="typescale-label-lg text-on-surface">
                当前年级<span class="ml-0.5 text-error" aria-hidden="true">*</span>
              </span>
              <MSegmentedButton
                v-model="editGrade"
                :items="[...USER_GRADES]"
                density="compact"
                aria-label="当前年级"
              />
            </div>

            <MBanner v-if="profileError" tone="error">{{ profileError }}</MBanner>

            <div class="flex flex-wrap items-center justify-end gap-2 pt-1">
              <MButton
                v-if="isProfileDirty"
                variant="text"
                :disabled="savingProfile"
                @click="syncSettingsFromUser"
              >
                还原修改
              </MButton>
              <MButton
                type="submit"
                variant="filled"
                icon="save"
                :loading="savingProfile"
              >
                保存个人设置
              </MButton>
            </div>
          </form>
        </MCard>

        <!-- 3.5 空间隐私设置 -->
        <MCard v-else-if="activeSection === 'privacy'" variant="outlined" padding="lg" bare-mobile class="space-y-5">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 class="typescale-title-lg font-medium text-on-surface">个人空间隐私设置</h2>
              <p class="mt-0.5 typescale-body-sm text-on-surface-variant">
                控制其他用户能否访问你的对外个人主页，以及是否公开点赞与收藏记录
              </p>
            </div>
            <MButton
              v-if="auth.user"
              variant="tonal"
              size="s"
              icon="open_in_new"
              @click="router.push(`/users/${auth.user.id}`)"
            >
              预览对外主页
            </MButton>
          </div>

          <div class="divide-y divide-outline-variant/40 rounded-2xl border border-outline-variant/50 bg-surface-container-low/40">
            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">允许他人查看我的个人主页</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  关闭后，其他用户点击你的头像或昵称时将被拦截，完全无法进入你的对外个人主页
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="allowSpaceView"
                :disabled="savingPrivacy"
                aria-label="允许他人查看我的个人主页"
                @update:model-value="
                  (v) => {
                    allowSpaceView = v
                    saveSpacePrivacy({ allow_space_view: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的点赞记录（资料与评论）</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认仅自己可见；开启后，访问你主页的用户可查看你点赞过的资料与评论
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showLikes"
                :disabled="savingPrivacy"
                aria-label="公开我的点赞记录"
                @update:model-value="
                  (v) => {
                    showLikes = v
                    saveSpacePrivacy({ show_likes: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的收藏记录（资料与评论）</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认仅自己可见；开启后，访问你主页的用户可查看你收藏过的资料与评论
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showFavorites"
                :disabled="savingPrivacy"
                aria-label="公开我的收藏记录"
                @update:model-value="
                  (v) => {
                    showFavorites = v
                    saveSpacePrivacy({ show_favorites: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的校园动态</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认开启；关闭后，其他用户访问你的个人主页时将无法查看你发布的动态
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showDynamics"
                :disabled="savingPrivacy"
                aria-label="公开我的校园动态"
                @update:model-value="
                  (v) => {
                    showDynamics = v
                    saveSpacePrivacy({ show_dynamics: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的上传资料列表</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认开启；关闭后，其他用户在你的个人主页仅可看到上传数量，无法查看资料列表
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showUploads"
                :disabled="savingPrivacy"
                aria-label="公开我的上传资料列表"
                @update:model-value="
                  (v) => {
                    showUploads = v
                    saveSpacePrivacy({ show_uploads: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的合集列表</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认开启；关闭后，其他用户在你的个人主页仅可看到合集数量，无法查看合集详情
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showCollections"
                :disabled="savingPrivacy"
                aria-label="公开我的合集列表"
                @update:model-value="
                  (v) => {
                    showCollections = v
                    saveSpacePrivacy({ show_collections: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的关注列表</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认开启；关闭后，其他用户仅可看到你的关注人数，无法查看关注详情
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showFollowing"
                :disabled="savingPrivacy"
                aria-label="公开我的关注列表"
                @update:model-value="
                  (v) => {
                    showFollowing = v
                    saveSpacePrivacy({ show_following: v })
                  }
                "
              />
            </div>

            <div class="flex items-center justify-between gap-3 px-4 py-3.5 sm:gap-4 sm:px-5 sm:py-4">
              <div class="min-w-0 flex-1 space-y-1">
                <p class="typescale-title-sm font-medium text-on-surface">公开我的粉丝列表</p>
                <p class="typescale-body-sm text-on-surface-variant">
                  默认开启；关闭后，其他用户仅可看到你的粉丝人数，无法查看粉丝详情
                </p>
              </div>
              <MSwitch
                class="shrink-0"
                :model-value="showFollowers"
                :disabled="savingPrivacy"
                aria-label="公开我的粉丝列表"
                @update:model-value="
                  (v) => {
                    showFollowers = v
                    saveSpacePrivacy({ show_followers: v })
                  }
                "
              />
            </div>
          </div>

          <MBanner v-if="!allowSpaceView" tone="warning" title="对外主页访问已关闭">
            当前除你自己外，任何用户都无法访问你的个人主页；你仍可在「个人空间」中管理自己的上传与合集。
          </MBanner>
        </MCard>

        <!-- 4. 被举报申诉（资料 + 评论） -->
        <template v-else-if="activeSection === 'appeals'">
          <MCard variant="outlined" padding="lg" bare-mobile class="space-y-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h2 class="typescale-title-lg text-on-surface">被举报记录与申诉</h2>
                <p class="mt-0.5 typescale-body-sm text-on-surface-variant">
                  查看你的文件或评论收到的举报记录；若存在误判或已核实合规，可附加申诉标签与说明，管理员审核时将同步查看。
                </p>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <MSegmentedButton
                  v-model="appealTypeFilter"
                  :items="[
                    { value: 'all', label: `全部 (${myReports.length})` },
                    { value: 'material', label: `文件 (${myReports.filter((r) => r.target_type === 'material').length})` },
                    { value: 'comment', label: `评论 (${myReports.filter((r) => r.target_type === 'comment').length})` },
                    { value: 'dynamic', label: `动态 (${myReports.filter((r) => r.target_type === 'dynamic').length})` },
                  ]"
                  density="compact"
                  aria-label="被举报类型筛选"
                />
                <MButton variant="text" size="s" icon="refresh" :loading="reportsLoading" @click="loadMyReports">
                  刷新
                </MButton>
              </div>
            </div>

            <MBanner v-if="reportsError" tone="error" title="加载失败">
              {{ reportsError }}
            </MBanner>

            <div v-else-if="reportsLoading && myReports.length === 0" class="flex flex-col items-center py-12 gap-2">
              <MLoadingIndicator :size="40" label="加载举报记录中" />
              <p class="typescale-body-sm text-on-surface-variant">正在加载被举报记录...</p>
            </div>

            <MEmptyState
              v-else-if="filteredMyReports.length === 0"
              icon="verified"
              title="暂无被举报记录"
              description="你上传的文件、发表的评论与校园动态目前没有任何举报记录"
            />

            <div v-else class="space-y-3">
              <div
                v-for="rep in filteredMyReports"
                :key="rep.id"
                class="space-y-2.5 rounded-2xl border border-outline-variant/60 bg-surface-container-low p-4"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <MTag
                      :label="rep.target_type === 'comment' ? '评论被举报' : rep.target_type === 'dynamic' ? '动态被举报' : '文件被举报'"
                      :tone="rep.target_type === 'comment' ? 'tertiary' : rep.target_type === 'dynamic' ? 'secondary' : 'primary'"
                    />
                    <MStatusPill :meta="resolveReportStatus(rep.status)" />
                    <MTag
                      v-if="rep.appeal_status && APPEAL_STATUS_META[rep.appeal_status]"
                      :label="APPEAL_STATUS_META[rep.appeal_status]!.label"
                      :tone="APPEAL_STATUS_META[rep.appeal_status]!.tone"
                    />
                  </div>
                  <span class="typescale-label-sm text-on-surface-variant">
                    {{ formatDateTime(rep.created_at) }}
                  </span>
                </div>

                <div class="rounded-xl bg-surface-container px-3 py-2.5">
                  <template v-if="rep.target_type === 'comment'">
                    <p class="whitespace-pre-wrap break-words typescale-body-md text-on-surface">
                      {{ rep.comment_content || `评论 #${rep.comment_id}` }}
                    </p>
                    <p class="mt-1 typescale-body-sm text-on-surface-variant">
                      所在资料：{{ rep.material_title || `#${rep.material_id}` }}
                      <template v-if="rep.material_course"> · {{ rep.material_course }}</template>
                    </p>
                  </template>
                  <template v-else-if="rep.target_type === 'dynamic'">
                    <p class="whitespace-pre-wrap break-words typescale-body-md text-on-surface">
                      {{ rep.dynamic_content || `动态 #${rep.dynamic_id}` }}
                    </p>
                    <p class="mt-1 typescale-body-sm text-on-surface-variant">
                      来自校园动态 #{{ rep.dynamic_id }}
                    </p>
                  </template>
                  <template v-else>
                    <p class="typescale-title-sm text-on-surface">
                      {{ rep.material_title || `资料 #${rep.material_id}` }}
                    </p>
                    <p class="mt-0.5 typescale-body-sm text-on-surface-variant">
                      {{ [rep.material_major, rep.material_course].filter(Boolean).join(' · ') }}
                    </p>
                  </template>
                </div>

                <div class="space-y-1 typescale-body-sm text-on-surface-variant">
                  <p>
                    <span class="font-medium text-on-surface">举报原因：</span>
                    {{ REPORT_REASON_LABELS[rep.reason_type] ?? rep.reason_type }}
                    <template v-if="rep.detail">（{{ rep.detail }}）</template>
                  </p>
                  <p v-if="rep.admin_note">
                    <span class="font-medium text-on-surface">处理意见：</span>
                    {{ rep.admin_note }}
                  </p>
                </div>

                <div
                  v-if="rep.appeal_tag || rep.appeal_detail"
                  class="space-y-1 rounded-xl border border-primary/35 bg-primary-container/20 px-3 py-2.5 typescale-body-sm"
                >
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-medium text-on-surface">我的申诉：</span>
                    <MTag v-if="rep.appeal_tag" :label="rep.appeal_tag" tone="secondary" />
                  </div>
                  <p class="whitespace-pre-wrap break-words text-on-surface">
                    {{ rep.appeal_detail }}
                  </p>
                  <p v-if="rep.appeal_note" class="text-on-surface-variant">
                    管理员复核回复：{{ rep.appeal_note }}
                  </p>
                </div>

                <div v-if="rep.can_appeal" class="flex justify-end">
                  <MButton
                    variant="tonal"
                    size="s"
                    icon="edit"
                    @click="openAppealDialog(rep)"
                  >
                    {{ rep.appeal_status === 'pending' ? '修改申诉' : '发起申诉' }}
                  </MButton>
                </div>
              </div>
            </div>
          </MCard>

          <MDialog
            :open="!!appealTarget"
            title="提交被举报申诉"
            icon="flag"
            @update:open="!$event && (appealTarget = null)"
          >
            <div v-if="appealTarget" class="space-y-4">
              <div class="rounded-xl bg-surface-container-low p-3.5 typescale-body-sm">
                <p class="font-medium text-on-surface">
                  {{
                    appealTarget.target_type === 'comment'
                      ? '被举报评论'
                      : appealTarget.target_type === 'dynamic'
                        ? '被举报动态'
                        : '被举报文件'
                  }}：
                  {{
                    appealTarget.target_type === 'comment'
                      ? (appealTarget.comment_content || `#${appealTarget.comment_id}`)
                      : appealTarget.target_type === 'dynamic'
                        ? (appealTarget.dynamic_content || `动态 #${appealTarget.dynamic_id}`)
                        : (appealTarget.material_title || `#${appealTarget.material_id}`)
                  }}
                </p>
                <p class="mt-1 text-on-surface-variant">
                  举报原因：{{ REPORT_REASON_LABELS[appealTarget.reason_type] ?? appealTarget.reason_type }}
                </p>
              </div>

              <div class="space-y-2">
                <span class="block typescale-label-lg text-on-surface">选择申诉标签</span>
                <div class="flex flex-wrap gap-1.5">
                  <MChip
                    v-for="tag in APPEAL_TAG_PRESETS"
                    :key="tag"
                    variant="filter"
                    :label="tag"
                    :selected="appealTag === tag"
                    @update:selected="appealTag = tag"
                  />
                </div>
                <MTextField
                  v-model="appealTag"
                  label="或自定义申诉标签"
                  placeholder="2 到 32 个字符，如：内容合规无误"
                  :maxlength="32"
                />
              </div>

              <MTextarea
                v-model="appealDetail"
                label="申诉详细说明"
                :rows="4"
                required
                placeholder="请说明理由、来源或依据（至少 5 个字符），管理员审核举报时将直接查看..."
              />

              <MBanner v-if="appealFormError" tone="error">{{ appealFormError }}</MBanner>
            </div>

            <template #actions>
              <MButton variant="text" @click="appealTarget = null">取消</MButton>
              <MButton variant="filled" icon="check" :loading="appealSubmitting" @click="submitAppeal">
                提交申诉
              </MButton>
            </template>
          </MDialog>
        </template>

        <!-- 5. 账号安全与密码 -->
        <MCard v-else-if="activeSection === 'security'" variant="outlined" padding="lg" bare-mobile>
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="space-y-1">
              <h2 id="password-settings-heading" class="typescale-title-lg text-on-surface">账号安全 · 修改密码</h2>
              <p class="typescale-body-sm text-on-surface-variant">
                支持通过原密码修改，或使用当前绑定邮箱验证码直接重置密码。
              </p>
            </div>
            <MSegmentedButton
              v-model="passwordMode"
              :items="passwordModeOptions"
              density="compact"
              aria-label="修改密码方式"
            />
          </div>

          <form aria-labelledby="password-settings-heading" class="mt-5 space-y-4" @submit.prevent="submitPasswordUpdate">
            <MTextField
              v-if="passwordMode === 'change'"
              v-model="currentPassword"
              label="当前密码"
              :type="showCurrentPw ? 'text' : 'password'"
              name="current-password"
              autocomplete="current-password"
              required
            >
              <template #trailing>
                <MIconButton
                  :icon="showCurrentPw ? 'visibility_off' : 'visibility'"
                  size="s"
                  :aria-label="showCurrentPw ? '隐藏密码' : '显示密码'"
                  @click="showCurrentPw = !showCurrentPw"
                />
              </template>
            </MTextField>

            <div v-else class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <MTextField
                :model-value="auth.user.email"
                label="绑定邮箱"
                type="email"
                disabled
              >
                <template #trailing>
                  <MButton
                    variant="tonal"
                    size="s"
                    :disabled="sendingResetCode || resetCooldown > 0"
                    @click="sendProfileResetCode"
                  >
                    {{ resetCooldown > 0 ? `${resetCooldown}s` : sendingResetCode ? '发送中' : '发验证码' }}
                  </MButton>
                </template>
              </MTextField>

              <MTextField
                v-model="resetCode"
                label="邮箱验证码"
                name="profile-reset-code"
                inputmode="numeric"
                autocomplete="one-time-code"
                required
                :maxlength="6"
                placeholder="6 位数字验证码"
              />
            </div>

            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <MTextField
                v-model="newPassword"
                label="新密码"
                :type="showNewPw ? 'text' : 'password'"
                name="profile-new-password"
                autocomplete="new-password"
                required
                :minlength="6"
                supporting-text="至少 6 位"
              >
                <template #trailing>
                  <MIconButton
                    :icon="showNewPw ? 'visibility_off' : 'visibility'"
                    size="s"
                    :aria-label="showNewPw ? '隐藏密码' : '显示密码'"
                    @click="showNewPw = !showNewPw"
                  />
                </template>
              </MTextField>

              <MTextField
                v-model="confirmNewPassword"
                label="确认新密码"
                :type="showConfirmNewPw ? 'text' : 'password'"
                name="profile-confirm-new-password"
                autocomplete="new-password"
                required
                :minlength="6"
                placeholder="请再次输入新密码"
              >
                <template #trailing>
                  <MIconButton
                    :icon="showConfirmNewPw ? 'visibility_off' : 'visibility'"
                    size="s"
                    :aria-label="showConfirmNewPw ? '隐藏密码' : '显示密码'"
                    @click="showConfirmNewPw = !showConfirmNewPw"
                  />
                </template>
              </MTextField>
            </div>

            <MBanner v-if="passwordInfo" tone="success">{{ passwordInfo }}</MBanner>
            <MBanner v-if="passwordError" tone="error">{{ passwordError }}</MBanner>

            <div class="flex justify-end">
              <MButton
                type="submit"
                variant="filled"
                icon="lock_reset"
                :loading="savingPassword"
              >
                {{ passwordMode === 'change' ? '更新密码' : '重置密码' }}
              </MButton>
            </div>
          </form>
        </MCard>

        <!-- 6. 关于与开源许可 -->
        <AboutSection v-else-if="activeSection === 'about'" />
      </section>
    </div>

    <AvatarCropDialog
      :open="cropDialogOpen"
      :file="pendingAvatarFile"
      :uploading="uploadingAvatar"
      @update:open="
        (open) => {
          cropDialogOpen = open
          if (!open && !uploadingAvatar) pendingAvatarFile = null
        }
      "
      @confirm="handleAvatarCropConfirmed"
    />
  </div>
</template>

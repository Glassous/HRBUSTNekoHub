<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  listUsers,
  sendAdminNotification,
  setUserBanned,
  setUserContributor,
  setUserFeaturedAuthor,
  setUserVerified,
} from '../api/admin'
import { usePagedList } from '../composables/usePagedList'
import {
  MBanner,
  MButton,
  MCheckbox,
  MDataTable,
  MDataTableToolbar,
  MDialog,
  MPagination,
  MSearchBar,
  MSegmentedButton,
  MStatusPill,
  MTextarea,
  MTextField,
  useDebouncedFn,
  useSnackbar,
  type MDataTableColumn,
} from '../m3'
import { useAdminAuthStore } from '../stores/auth'
import type { User } from '../types'
import { formatDateTime } from '../utils/format'

const snackbar = useSnackbar()
const auth = useAdminAuthStore()

type UserFilter = 'all' | 'featured_author' | 'contributor'
const filterMode = ref<UserFilter>('all')
const filterOptions = [
  { value: 'all', label: '全部用户' },
  { value: 'featured_author', label: '精选作者' },
  { value: 'contributor', label: '贡献者' },
]

const list = usePagedList<User>(listUsers, {
  extraParams: () => ({
    featured_author: filterMode.value === 'featured_author' ? 'true' : '',
    contributor: filterMode.value === 'contributor' ? 'true' : '',
  }),
  onError: (error) => snackbar.error((error as Error).message || '加载用户列表失败'),
})

const search = ref('')
const debouncedSearch = useDebouncedFn(() => list.setQuery(search.value), 300)

function switchFilter(next: UserFilter) {
  filterMode.value = next
  list.setPage(1)
}

const confirm = ref<{
  open: boolean
  user: User | null
  kind: 'verify' | 'ban' | 'featured_author' | 'contributor'
  submitting: boolean
  studentId: string
  exempt: boolean
  formError: string
}>({
  open: false,
  user: null,
  kind: 'verify',
  submitting: false,
  studentId: '',
  exempt: false,
  formError: '',
})

const dialogTitle = computed(() => {
  const user = confirm.value.user
  if (confirm.value.kind === 'verify') {
    return user?.is_verified ? '撤销认证' : '授予认证'
  }
  if (confirm.value.kind === 'featured_author') {
    return user?.is_featured_author ? '取消精选作者' : '设为精选作者'
  }
  if (confirm.value.kind === 'contributor') {
    return user?.is_contributor ? '取消贡献者' : '设为贡献者'
  }
  return user?.is_banned ? '解除禁言' : '禁言封号'
})

const dialogIcon = computed(() => {
  if (confirm.value.kind === 'verify') return 'verified'
  if (confirm.value.kind === 'featured_author') return 'auto_awesome'
  if (confirm.value.kind === 'contributor') return 'workspace_premium'
  return 'block'
})

const columns: MDataTableColumn[] = [
  { key: 'nickname', label: '用户', sortable: true },
  { key: 'role', label: '角色' },
  { key: 'badge_label', label: '当前徽章' },
  { key: 'created_at', label: '注册时间', sortable: true, width: '168px' },
]

function verificationHint(user: User): string {
  if (!user.is_verified) return ''
  switch (user.verification_method) {
    case 'edu_email':
      return '校内邮箱 · 已绑学号'
    case 'sso':
      return '统一认证 · 已绑学号'
    case 'manual':
      return user.student_id_bound ? '人工核验 · 已绑学号' : '人工核验 · 无学号特批'
    default:
      return user.student_id_bound ? '已绑学号' : '历史特批认证'
  }
}

function ask(user: User, kind: 'verify' | 'ban' | 'featured_author' | 'contributor') {
  confirm.value = {
    open: true,
    user,
    kind,
    submitting: false,
    studentId: '',
    exempt: user.role === 'admin',
    formError: '',
  }
}

async function submit() {
  const target = confirm.value.user
  if (!target) return
  confirm.value.formError = ''

  if (confirm.value.kind === 'verify' && !target.is_verified) {
    if (!confirm.value.exempt && !confirm.value.studentId.trim()) {
      confirm.value.formError = '请填写学号以绑定校园身份，或勾选无学号特批'
      return
    }
  }

  confirm.value.submitting = true
  try {
    if (confirm.value.kind === 'verify') {
      if (target.is_verified) {
        const res = await setUserVerified(target.id, { is_verified: false })
        snackbar.show(res.message || '已撤销认证')
      } else {
        const res = await setUserVerified(target.id, {
          is_verified: true,
          student_id: confirm.value.exempt ? '' : confirm.value.studentId.trim(),
          exempt: confirm.value.exempt,
        })
        snackbar.show(res.message || '已授予认证徽章')
      }
    } else if (confirm.value.kind === 'featured_author') {
      const next = !target.is_featured_author
      const res = await setUserFeaturedAuthor(target.id, next)
      snackbar.show(res.message || (next ? '已设为精选作者' : '已取消精选作者'))
    } else if (confirm.value.kind === 'contributor') {
      const next = !target.is_contributor
      const res = await setUserContributor(target.id, next)
      snackbar.show(res.message || (next ? '已设为贡献者' : '已取消贡献者'))
    } else {
      await setUserBanned(target.id, !target.is_banned)
      snackbar.show(target.is_banned ? '已解除禁言' : '已禁言（保留下载与历史资料）')
    }
    confirm.value.open = false
    await list.refresh()
  } catch (error) {
    const msg = (error as Error).message || '操作失败'
    if (
      confirm.value.kind === 'verify' ||
      confirm.value.kind === 'featured_author' ||
      confirm.value.kind === 'contributor'
    ) {
      confirm.value.formError = msg
    } else {
      snackbar.error(msg)
    }
  } finally {
    confirm.value.submitting = false
  }
}

onMounted(() => list.load())

const noticeDialog = ref<{
  open: boolean
  user: User | null
  title: string
  content: string
  sending: boolean
  error: string
}>({
  open: false,
  user: null,
  title: '',
  content: '',
  sending: false,
  error: '',
})

function openNoticeDialog(user: User) {
  noticeDialog.value = {
    open: true,
    user,
    title: '',
    content: '',
    sending: false,
    error: '',
  }
}

async function submitQuickNotice() {
  const target = noticeDialog.value.user
  if (!target) return
  if (!noticeDialog.value.title.trim() || !noticeDialog.value.content.trim()) {
    noticeDialog.value.error = '请填写站内信标题与正文'
    return
  }
  noticeDialog.value.sending = true
  noticeDialog.value.error = ''
  try {
    await sendAdminNotification({
      recipient_ids: [target.id],
      title: noticeDialog.value.title.trim(),
      content: noticeDialog.value.content.trim(),
    })
    snackbar.show(`已向 ${target.nickname} 发送官方站内信`)
    noticeDialog.value.open = false
  } catch (err) {
    noticeDialog.value.error = (err as Error).message || '发送失败'
  } finally {
    noticeDialog.value.sending = false
  }
}
</script>

<template>
  <div class="space-y-4">
    <MDataTableToolbar title="用户认证与禁言" :count="list.total.value">
      <template #filters>
        <MSegmentedButton
          :model-value="filterMode"
          :items="filterOptions"
          density="compact"
          aria-label="用户筛选视图"
          @update:model-value="switchFilter($event as UserFilter)"
        />
        <MSearchBar
          v-model="search"
          class="h-10 w-full sm:w-80"
          placeholder="搜索用户邮箱或昵称..."
          @update:model-value="debouncedSearch.run()"
          @submit="list.setQuery($event)"
        />
      </template>
    </MDataTableToolbar>

    <MDataTable
      :rows="list.items.value"
      :columns="columns"
      :loading="list.loading.value"
      :sort-by="list.sortBy.value"
      :sort-order="list.order.value"
      empty-title="暂无用户"
      aria-label="用户列表"
      @sort="list.setSort($event.key, $event.order)"
    >
      <template #cell-nickname="{ row }">
        <div class="font-medium text-on-surface">{{ row.nickname }}</div>
        <div class="typescale-body-sm text-on-surface-variant">{{ row.email }}</div>
      </template>

      <template #cell-role="{ row }">
        <span class="typescale-body-md">{{ row.role === 'admin' ? '管理员' : '普通用户' }}</span>
      </template>

      <template #cell-badge_label="{ row }">
        <div class="flex flex-col items-start gap-1">
          <MStatusPill :badge="row.badge" :label="row.badge_label" />
          <span v-if="verificationHint(row as User)" class="typescale-label-sm text-on-surface-variant">
            {{ verificationHint(row as User) }}
          </span>
        </div>
      </template>

      <template #cell-created_at="{ row }">{{ formatDateTime(row.created_at) }}</template>

      <template #row-actions="{ row }">
        <div class="flex justify-end gap-1">
          <MButton
            v-if="row.is_verified && row.role !== 'admin'"
            variant="text"
            size="s"
            :tone="row.is_featured_author ? 'neutral' : 'primary'"
            :icon="row.is_featured_author ? 'close' : 'auto_awesome'"
            :disabled="Boolean(row.is_banned)"
            :title="row.is_banned ? '已封禁账号无法操作精选作者' : undefined"
            @click="ask(row as User, 'featured_author')"
          >
            {{ row.is_featured_author ? '取消精选作者' : '设为精选作者' }}
          </MButton>
          <MButton
            v-if="row.is_verified && row.role !== 'admin'"
            variant="text"
            size="s"
            :tone="row.is_contributor ? 'neutral' : 'primary'"
            :icon="row.is_contributor ? 'close' : 'workspace_premium'"
            :disabled="Boolean(row.is_banned)"
            :title="row.is_banned ? '已封禁账号无法操作贡献者' : undefined"
            @click="ask(row as User, 'contributor')"
          >
            {{ row.is_contributor ? '取消贡献者' : '设为贡献者' }}
          </MButton>
          <MButton
            variant="text"
            size="s"
            :icon="row.is_verified ? 'remove_moderator' : 'verified'"
            :disabled="Boolean(row.is_banned)"
            :title="row.is_banned ? '已封禁账号认证状态与学号已锁定' : undefined"
            @click="ask(row as User, 'verify')"
          >
            {{ row.is_verified ? (row.is_banned ? '封禁锁定' : '撤销认证') : '手动认证' }}
          </MButton>
          <MButton
            variant="text"
            size="s"
            icon="mail"
            @click="openNoticeDialog(row as User)"
          >
            发站内信
          </MButton>
          <MButton
            v-if="row.role !== 'admin'"
            variant="text"
            size="s"
            :tone="row.is_banned ? 'primary' : 'error'"
            :icon="row.is_banned ? 'lock_open' : 'block'"
            @click="ask(row as User, 'ban')"
          >
            {{ row.is_banned ? '解除禁言' : '禁言封号' }}
          </MButton>
        </div>
      </template>
    </MDataTable>

    <MPagination
      v-if="list.pageCount.value > 1"
      :page="list.page.value"
      :page-count="list.pageCount.value"
      @update:page="list.setPage($event)"
    />

    <MDialog
      v-model:open="confirm.open"
      :title="dialogTitle"
      :icon="dialogIcon"
    >
      <div v-if="confirm.user" class="space-y-4">
        <p>
          确认对 <strong>{{ confirm.user.nickname }}</strong>（{{ confirm.user.email }}）执行
          <template v-if="confirm.kind === 'verify'">
            {{ confirm.user.is_verified ? '撤销认证徽章（将清除未封禁账号绑定的学号摘要并收回上传权限）' : '授予校园认证徽章（解锁上传权限）' }}
          </template>
          <template v-else-if="confirm.kind === 'featured_author'">
            {{ confirm.user.is_featured_author ? '取消精选作者称号（将恢复为普通认证徽章）' : '设为精选作者（将授予彩虹配色认证图标并在主页列表卡片展示“精选作者”）' }}
          </template>
          <template v-else-if="confirm.kind === 'contributor'">
            {{ confirm.user.is_contributor ? '取消贡献者标签（将恢复为普通认证徽章）' : '设为贡献者（将在个人主页与资料卡片展示“贡献者”专属标签）' }}
          </template>
          <template v-else>
            {{ confirm.user.is_banned ? '解除禁言（恢复上传权限）' : '禁言（无法上传，仍可下载；已绑定学号将保持锁定）' }}
          </template>
          ？
        </p>

        <template v-if="confirm.kind === 'verify' && !confirm.user.is_verified">
          <MTextField
            v-model="confirm.studentId"
            label="绑定学号"
            placeholder="8~16 位数字或字母，如 2023010101"
            supporting-text="将通过统一认证链路计算加盐哈希并全局查重，数据库不保存明文学号"
            :disabled="confirm.exempt"
            :required="!confirm.exempt"
          />

          <MCheckbox
            v-model="confirm.exempt"
            label="无学号特批"
            supporting-text="仅限非在校教师、特殊贡献者或管理员账号使用"
          />
        </template>

        <MBanner v-if="confirm.formError" tone="error">{{ confirm.formError }}</MBanner>
      </div>

      <template #actions>
        <MButton variant="text" @click="confirm.open = false">取消</MButton>
        <MButton
          variant="filled"
          :tone="confirm.kind === 'ban' && !confirm.user?.is_banned ? 'error' : 'primary'"
          :loading="confirm.submitting"
          @click="submit"
        >
          确认
        </MButton>
      </template>
    </MDialog>

    <MDialog
      v-model:open="noticeDialog.open"
      :title="`发送站内信给 ${noticeDialog.user?.nickname || ''}`"
      icon="mail"
    >
      <div class="space-y-3">
        <MTextField
          v-model="noticeDialog.title"
          label="通知标题"
          placeholder="请输入站内信标题"
          :maxlength="160"
        />
        <MTextarea
          v-model="noticeDialog.content"
          label="通知正文"
          placeholder="请输入单向官方通知内容（用户不可回复）"
          :rows="4"
        />
        <MBanner v-if="noticeDialog.error" tone="error">{{ noticeDialog.error }}</MBanner>
      </div>
      <template #actions>
        <MButton variant="text" @click="noticeDialog.open = false">取消</MButton>
        <MButton
          variant="filled"
          icon="send"
          :loading="noticeDialog.sending"
          @click="submitQuickNotice"
        >
          发送
        </MButton>
      </template>
    </MDialog>
  </div>
</template>

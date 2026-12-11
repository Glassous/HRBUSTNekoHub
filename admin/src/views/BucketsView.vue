<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  checkAllBuckets,
  checkBucket,
  createBucket,
  deleteBucket,
  listBuckets,
  recalculateBucket,
  updateBucket,
} from '../api/admin'
import {
  MBanner,
  MButton,
  MCard,
  MDialog,
  MEmptyState,
  MProgressLinear,
  MSkeleton,
  MSwitch,
  MTag,
  MTextField,
  useSnackbar,
} from '../m3'
import type { BucketCheckResult, StorageBucket } from '../types'
import { formatBytes, formatDateTime } from '../utils/format'

const snackbar = useSnackbar()

const buckets = ref<StorageBucket[]>([])
const loading = ref(true)
const addOpen = ref(false)
const submitting = ref(false)
const checkingAll = ref(false)
const checkingId = ref<string | null>(null)
const editTarget = ref<StorageBucket | null>(null)
const deleteTarget = ref<StorageBucket | null>(null)
const deleting = ref(false)

const unavailableCount = computed(
  () => buckets.value.filter((b) => b.last_check_ok === false).length,
)

const newBucket = ref({
  id: '',
  name: '',
  endpoint: '',
  region: 'auto',
  bucket: '',
  access_key_id: '',
  secret_access_key: '',
  force_path_style: false,
  quota_gb: 9.5,
})

const editForm = ref({
  name: '',
  endpoint: '',
  region: 'auto',
  bucket: '',
  access_key_id: '',
  secret_access_key: '',
  force_path_style: false,
  enabled: true,
  quota_gb: 9.5,
})

function percent(bucket: StorageBucket) {
  return Math.min(100, Math.round((bucket.used_bytes / Math.max(1, bucket.quota_bytes)) * 100))
}

async function load() {
  loading.value = true
  try {
    const res = await listBuckets()
    buckets.value = res.items
  } catch (error) {
    snackbar.error((error as Error).message || '加载存储池失败')
  } finally {
    loading.value = false
  }
}

async function toggle(bucket: StorageBucket) {
  try {
    await updateBucket(bucket.id, { enabled: !bucket.enabled })
    snackbar.show(bucket.enabled ? `已停用 ${bucket.name}` : `已启用 ${bucket.name}`)
    await load()
  } catch (error) {
    snackbar.error((error as Error).message || '更新失败')
  }
}

async function recalculate(bucket: StorageBucket) {
  try {
    await recalculateBucket(bucket.id)
    snackbar.show('已重新统计存储桶容量')
    await load()
  } catch (error) {
    snackbar.error((error as Error).message || '统计失败')
  }
}

function applyCheckResult(bucket: StorageBucket, result: BucketCheckResult) {
  bucket.last_check_at = result.checked_at
  bucket.last_check_ok = result.available
  bucket.last_check_latency_ms = result.latency_ms
  bucket.last_check_error = result.error || ''
}

async function runCheckOne(bucket: StorageBucket) {
  checkingId.value = bucket.id
  try {
    const res = await checkBucket(bucket.id)
    applyCheckResult(bucket, res.item)
    if (res.item.available) {
      snackbar.show(`${bucket.name} 可用（${res.item.latency_ms}ms）`)
    } else {
      snackbar.error(`${bucket.name} 不可用：${res.item.error || '连接失败'}`)
    }
  } catch (error) {
    snackbar.error((error as Error).message || '检测失败')
  } finally {
    checkingId.value = null
  }
}

async function runCheckAll() {
  checkingAll.value = true
  try {
    const res = await checkAllBuckets()
    const byId = new Map(res.items.map((item) => [item.bucket_id, item]))
    for (const bucket of buckets.value) {
      const item = byId.get(bucket.id)
      if (item) {
        applyCheckResult(bucket, item)
      }
    }
    if (res.total === 0) {
      snackbar.show('暂无可检测的存储桶')
    } else if (res.unavailable === 0) {
      snackbar.show(`全部 ${res.total} 个存储桶均可用`)
    } else {
      snackbar.error(`检测完成：${res.available} 个可用，${res.unavailable} 个不可用`)
    }
  } catch (error) {
    snackbar.error((error as Error).message || '一键检测失败')
  } finally {
    checkingAll.value = false
  }
}

function openEdit(bucket: StorageBucket) {
  editTarget.value = bucket
  editForm.value = {
    name: bucket.name,
    endpoint: bucket.endpoint,
    region: bucket.region || 'auto',
    bucket: bucket.bucket,
    access_key_id: bucket.access_key_id,
    secret_access_key: '',
    force_path_style: Boolean(bucket.force_path_style),
    enabled: Boolean(bucket.enabled),
    quota_gb: Number((bucket.quota_bytes / 1024 ** 3).toFixed(2)),
  }
}

async function submitEdit() {
  if (!editTarget.value) return
  submitting.value = true
  try {
    await updateBucket(editTarget.value.id, {
      name: editForm.value.name.trim(),
      endpoint: editForm.value.endpoint.trim(),
      region: editForm.value.region.trim() || 'auto',
      bucket: editForm.value.bucket.trim(),
      access_key_id: editForm.value.access_key_id.trim(),
      secret_access_key: editForm.value.secret_access_key.trim() || undefined,
      force_path_style: editForm.value.force_path_style,
      enabled: editForm.value.enabled,
      quota_bytes: Math.round(editForm.value.quota_gb * 1024 ** 3),
    })
    snackbar.show('已更新存储桶配置')
    editTarget.value = null
    await load()
  } catch (error) {
    snackbar.error((error as Error).message || '更新失败')
  } finally {
    submitting.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await deleteBucket(deleteTarget.value.id)
    snackbar.show(`已删除存储桶 ${deleteTarget.value.name}`)
    deleteTarget.value = null
    await load()
  } catch (error) {
    snackbar.error((error as Error).message || '删除失败')
  } finally {
    deleting.value = false
  }
}

async function submitAdd() {
  submitting.value = true
  try {
    await createBucket({
      ...newBucket.value,
      quota_bytes: Math.round(newBucket.value.quota_gb * 1024 ** 3),
    })
    snackbar.show('新存储桶已加入号池')
    addOpen.value = false
    newBucket.value = {
      id: '',
      name: '',
      endpoint: '',
      region: 'auto',
      bucket: '',
      access_key_id: '',
      secret_access_key: '',
      force_path_style: false,
      quota_gb: 9.5,
    }
    await load()
  } catch (error) {
    snackbar.error((error as Error).message || '添加失败')
  } finally {
    submitting.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="max-w-2xl">
        <h2 class="typescale-title-lg text-on-surface">R2 多号池</h2>
        <p class="mt-1 typescale-body-md text-on-surface-variant">
          支持挂载多个同学的 10GB Cloudflare R2 存储桶，上传时自动选择剩余空间最充足的启用节点。
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <MButton
          variant="tonal"
          icon="verified_user"
          :loading="checkingAll"
          :disabled="loading || buckets.length === 0"
          @click="runCheckAll"
        >
          一键检测
        </MButton>
        <MButton variant="filled" icon="add" @click="addOpen = true">添加存储桶</MButton>
      </div>
    </div>

    <MBanner v-if="!loading && unavailableCount > 0" tone="error" icon="warning">
      当前有 {{ unavailableCount }} 个存储桶可用性检测失败，请检查密钥、Endpoint 或网络连通性。
    </MBanner>

    <div v-if="loading" class="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,320px),1fr))]">
      <MCard v-for="index in 2" :key="index" variant="outlined">
        <MSkeleton variant="text" :lines="4" />
      </MCard>
    </div>

    <MEmptyState
      v-else-if="buckets.length === 0"
      icon="database"
      title="尚未配置任何存储桶"
      description="可以在 .env 的 S3_POOL_JSON 里配置，或点击右上角添加"
    >
      <template #actions>
        <MButton variant="filled" icon="add" @click="addOpen = true">添加存储桶</MButton>
      </template>
    </MEmptyState>

    <div v-else class="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,320px),1fr))]">
      <MCard v-for="bucket in buckets" :key="bucket.id" variant="outlined" class="space-y-3">
        <div class="flex items-start justify-between gap-3">
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <span class="typescale-title-md text-on-surface">{{ bucket.name }}</span>
              <MTag :label="bucket.id" tone="neutral" />
              <MTag
                v-if="bucket.last_check_ok === true"
                :label="`可用 · ${bucket.last_check_latency_ms ?? 0}ms`"
                tone="success"
                icon="check_circle"
              />
              <MTag
                v-else-if="bucket.last_check_ok === false"
                label="不可用"
                tone="error"
                icon="error"
              />
              <MTag v-else label="未检测" tone="neutral" />
            </div>
            <p class="mt-1 truncate typescale-body-sm text-on-surface-variant">
              {{ bucket.bucket }} · {{ bucket.endpoint }}
            </p>
          </div>
          <MSwitch
            :model-value="bucket.enabled"
            :aria-label="`启用 ${bucket.name}`"
            @update:model-value="toggle(bucket)"
          />
        </div>

        <div class="space-y-1">
          <div class="flex justify-between typescale-body-sm text-on-surface-variant">
            <span>已用 {{ formatBytes(bucket.used_bytes) }}</span>
            <span>配额 {{ formatBytes(bucket.quota_bytes) }}</span>
          </div>
          <MProgressLinear :value="percent(bucket)" :aria-label="`${bucket.name} 容量使用`" />
        </div>

        <div v-if="bucket.last_check_at" class="space-y-1.5 typescale-body-sm">
          <p class="text-on-surface-variant">
            上次检测 {{ formatDateTime(bucket.last_check_at) }}
          </p>
          <div
            v-if="bucket.last_check_ok === false && bucket.last_check_error"
            class="rounded-md bg-error-container/60 p-2.5 text-xs leading-relaxed break-all text-on-error-container"
          >
            {{ bucket.last_check_error }}
          </div>
        </div>

        <div class="flex flex-wrap justify-end gap-1">
          <MButton
            variant="text"
            size="s"
            icon="verified_user"
            :loading="checkingId === bucket.id"
            :disabled="checkingAll"
            @click="runCheckOne(bucket)"
          >
            检测
          </MButton>
          <MButton variant="text" size="s" icon="edit" @click="openEdit(bucket)">编辑</MButton>
          <MButton variant="text" size="s" icon="refresh" @click="recalculate(bucket)">
            重新校准
          </MButton>
          <MButton
            variant="text"
            size="s"
            tone="error"
            icon="delete"
            @click="deleteTarget = bucket"
          >
            删除
          </MButton>
        </div>
      </MCard>
    </div>

    <MDialog v-model:open="addOpen" size="lg" title="接入新的 R2 / S3 存储桶" icon="database">
      <form id="add-bucket-form" class="space-y-4" @submit.prevent="submitAdd">
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <MTextField v-model="newBucket.id" label="唯一 ID" required placeholder="如 r2-friend-1" />
          <MTextField v-model="newBucket.name" label="备注名称" required placeholder="如 小王的 10G 桶" />
          <MTextField
            v-model.number="newBucket.quota_gb"
            label="配额（GB）"
            type="number"
            required
            supporting-text="R2 免费额度约 9.5GB"
          />
          <MTextField v-model="newBucket.bucket" label="Bucket 名称" required />
        </div>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <MTextField v-model="newBucket.endpoint" label="Endpoint" required placeholder="https://<ACC>.r2.cloudflarestorage.com" />
          <MTextField v-model="newBucket.region" label="Region" placeholder="auto" />
        </div>
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <MTextField v-model="newBucket.access_key_id" label="Access Key ID" required />
          <MTextField
            v-model="newBucket.secret_access_key"
            label="Secret Access Key"
            type="password"
            required
          />
        </div>
        <MSwitch
          v-model="newBucket.force_path_style"
          label="启用 Path Style（自建 MinIO / 兼容存储可开启，R2 通常关闭）"
        />
        <MBanner tone="neutral" icon="lock">
          密钥只会保存在服务端，前端不会回显 Secret Access Key。
        </MBanner>
      </form>

      <template #actions>
        <MButton variant="text" @click="addOpen = false">取消</MButton>
        <MButton type="submit" form="add-bucket-form" variant="filled" :loading="submitting">
          保存并启用
        </MButton>
      </template>
    </MDialog>

    <MDialog
      :open="!!editTarget"
      size="lg"
      title="编辑存储桶"
      icon="edit"
      @update:open="editTarget = null"
    >
      <form id="edit-bucket-form" class="space-y-4" @submit.prevent="submitEdit">
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <MTextField
            :model-value="editTarget?.id || ''"
            label="唯一 ID"
            disabled
            supporting-text="已被资料记录引用，创建后不可修改"
          />
          <MTextField v-model="editForm.name" label="备注名称" required />
          <MTextField
            v-model.number="editForm.quota_gb"
            label="配额（GB）"
            type="number"
            step="any"
            required
          />
          <MTextField v-model="editForm.bucket" label="Bucket 名称" required />
          <MTextField
            v-model="editForm.endpoint"
            label="Endpoint"
            required
            placeholder="https://<ACC>.r2.cloudflarestorage.com"
          />
          <MTextField v-model="editForm.region" label="Region" placeholder="auto" />
          <MTextField v-model="editForm.access_key_id" label="Access Key ID" required />
          <MTextField
            v-model="editForm.secret_access_key"
            label="Secret Access Key"
            type="password"
            placeholder="留空则保持原密钥不变"
          />
        </div>
        <div class="flex flex-wrap gap-6">
          <MSwitch v-model="editForm.enabled" label="启用该存储桶" />
          <MSwitch v-model="editForm.force_path_style" label="启用 Path Style" />
        </div>
        <MBanner tone="neutral" icon="lock">
          修改连接信息或密钥后，上次可用性检测状态会自动重置，保存后可点击「检测」重新验证。
        </MBanner>
      </form>

      <template #actions>
        <MButton variant="text" @click="editTarget = null">取消</MButton>
        <MButton type="submit" form="edit-bucket-form" variant="filled" :loading="submitting">
          保存
        </MButton>
      </template>
    </MDialog>

    <MDialog
      :open="!!deleteTarget"
      title="删除存储桶"
      icon="delete"
      @update:open="deleteTarget = null"
    >
      <div v-if="deleteTarget" class="space-y-3">
        <p>
          确认从存储池移除 <strong>{{ deleteTarget.name }}</strong>（<code>{{ deleteTarget.id }}</code>）吗？
        </p>
        <MBanner tone="warning" icon="warning">
          仅当该存储桶下没有未删除的资料或用户头像时才允许删除；若仍有文件，请先停用该存储桶。
        </MBanner>
      </div>

      <template #actions>
        <MButton variant="text" @click="deleteTarget = null">取消</MButton>
        <MButton variant="filled" tone="error" :loading="deleting" @click="confirmDelete">
          确认删除
        </MButton>
      </template>
    </MDialog>
  </div>
</template>

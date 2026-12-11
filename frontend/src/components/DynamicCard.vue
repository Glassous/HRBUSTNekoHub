<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { apiRequest, resolveApiUrl } from '../api/client'
import {
  MAvatar,
  MBanner,
  MButton,
  MCard,
  MIcon,
  MIconButton,
  MStatusPill,
  MTag,
  MTooltip,
  useSnackbar,
} from '../m3'
import { useAuthStore } from '../stores/auth'
import type { DynamicPostItem } from '../types'
import { formatBytes, formatDateTime } from '../utils/format'

const props = withDefaults(
  defineProps<{
    post: DynamicPostItem
    highlighted?: boolean
    clickableAuthor?: boolean
    clickableCard?: boolean
  }>(),
  {
    highlighted: false,
    clickableAuthor: true,
    clickableCard: false,
  },
)

const emit = defineEmits<{
  updated: [post: DynamicPostItem]
  deleted: [id: number]
  share: [post: DynamicPostItem]
  report: [post: DynamicPostItem]
  openComments: [post: DynamicPostItem]
  select: [post: DynamicPostItem]
}>()

const router = useRouter()
const auth = useAuthStore()
const snackbar = useSnackbar()

const likeBusy = ref(false)

const isOwnerOrAdmin = computed(
  () => Boolean(auth.user && (auth.user.id === props.post.user_id || auth.isAdmin)),
)
const isActive = computed(() => props.post.status === 'active')

function openAuthorProfile() {
  if (!props.clickableAuthor || !props.post.user_id) return
  router.push(`/users/${props.post.user_id}`)
}

function openMaterialDetail() {
  if (!props.post.material || !props.post.material.available) return
  router.push({ path: '/', query: { material: String(props.post.material.id) } })
}

async function handleToggleLike() {
  if (!isActive.value || likeBusy.value) return
  if (!auth.isLoggedIn) {
    snackbar.show('请先登录后再点赞')
    router.push({ path: '/auth', query: { redirect: router.currentRoute.value.fullPath } })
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

</script>

<template>
  <MCard
    :id="`dynamic-${post.id}`"
    :variant="highlighted ? 'elevated' : 'outlined'"
    padding="md"
    :class="[
      'space-y-3 transition-shadow',
      highlighted ? 'border-primary ring-2 ring-primary/50 bg-primary-container/10' : '',
      clickableCard ? 'cursor-pointer hover:border-primary/50' : '',
    ]"
    @click="clickableCard && emit('select', post)"
  >
    <!-- 顶部作者与状态栏 -->
    <div class="flex items-start justify-between gap-3">
      <div class="flex min-w-0 items-center gap-2.5">
        <button
          type="button"
          :class="[
            'shrink-0 rounded-full transition-opacity',
            clickableAuthor ? 'cursor-pointer hover:opacity-85' : 'cursor-default',
          ]"
          @click.stop="openAuthorProfile"
        >
          <MAvatar :src="resolveApiUrl(post.user_avatar_url)" :name="post.user_nickname" size="m" />
        </button>

        <div class="min-w-0">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              :class="[
                'truncate typescale-title-sm font-semibold text-on-surface',
                clickableAuthor ? 'cursor-pointer hover:text-primary hover:underline' : 'cursor-default',
              ]"
              @click.stop="openAuthorProfile"
            >
              {{ post.user_nickname }}
            </button>
            <MStatusPill
              icon-only
              :badge="post.user_badge_kind"
              :label="post.user_badge"
              :role="post.user_role"
            />
            <span
              v-if="(post.user_is_contributor || post.user_badge_kind === 'contributor') && post.user_role !== 'admin'"
              class="contributor-badge-pill inline-flex items-center gap-0.5 rounded-full px-1.5 py-0.5 typescale-label-sm font-medium whitespace-nowrap"
            >
              <MIcon name="workspace_premium" :size="12" class="text-[#059669] dark:text-[#34d399]" />
              <span>贡献者</span>
            </span>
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
            @click.stop="emit('deleted', post.id)"
          />
        </MTooltip>
        <MTooltip v-else-if="isActive" text="举报动态" placement="top">
          <MIconButton
            icon="flag"
            size="xs"
            aria-label="举报动态"
            @click.stop="emit('report', post)"
          />
        </MTooltip>
      </div>
    </div>

    <!-- 临时隐藏横幅（仅作者本人或管理员在管理流可见） -->
    <MBanner
      v-if="post.status === 'hidden'"
      tone="warning"
      :title="post.moderation_source === 'admin_manual' ? '当前仅自己可见 · 管理员临时隐藏' : '当前仅自己可见 · 审核中'"
    >
      {{ post.hidden_reason || '该动态当前已暂停对其他用户公开展示，如需恢复可联系管理员或前往账号安全申诉。' }}
    </MBanner>

    <!-- 正文 -->
    <p class="whitespace-pre-wrap break-words typescale-body-lg text-on-surface leading-relaxed">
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

      <MButton
        variant="tonal"
        size="xs"
        icon="open_in_new"
        @click.stop="openMaterialDetail"
      >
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

    <!-- 底部互动栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2 border-t border-outline-variant/40 pt-2.5">
      <div class="flex items-center gap-1">
        <MButton
          :variant="post.liked_by_me ? 'tonal' : 'text'"
          size="xs"
          :tone="post.liked_by_me ? 'error' : undefined"
          icon="favorite"
          :loading="likeBusy"
          :disabled="!isActive"
          @click.stop="handleToggleLike"
        >
          {{ post.like_count || 0 }}
        </MButton>

        <MButton
          variant="text"
          size="xs"
          icon="chat_bubble_outline"
          :disabled="!isActive"
          @click.stop="emit('openComments', post)"
        >
          评论 ({{ post.comment_count || 0 }})
        </MButton>

        <MButton
          variant="text"
          size="xs"
          icon="share"
          :disabled="!isActive"
          @click.stop="emit('share', post)"
        >
          分享 ({{ post.share_count || 0 }})
        </MButton>
      </div>
    </div>
  </MCard>
</template>

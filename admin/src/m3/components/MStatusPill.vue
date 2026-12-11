<script setup lang="ts">
import { computed, useId } from 'vue'
import { resolveBadge, type BadgeMeta } from '../badges'
import { resolveIconPaths, type IconName } from '../icons'
import { TONE_ACCENT, TONE_CONTAINER } from '../tones'
import MIcon from './MIcon.vue'

/**
 * 状态胶囊：默认用于用户徽章（传入后端 badge 枚举 + badge_label）。
 * 当 role === 'admin' 或 isAdmin 为 true 时，渲染专属金标认证；
 * 当 badge === 'featured_author' 时，渲染精选作者彩虹渐变认证图标。
 * 也可直接传 meta（举报状态、资料状态等）。
 */
const props = withDefaults(
  defineProps<{
    badge?: string | null
    label?: string | null
    role?: string | null
    isAdmin?: boolean
    iconOnly?: boolean
    meta?: BadgeMeta | { label: string; icon: IconName; tone: BadgeMeta['tone'] } | null
  }>(),
  { isAdmin: false, iconOnly: false },
)

const isGoldAdmin = computed(() => props.isAdmin || props.role === 'admin')
const badgeMeta = computed(() => (props.meta ? null : resolveBadge(props.badge, props.label)))
const resolved = computed(() => props.meta ?? badgeMeta.value!)
const isFeaturedAuthor = computed(
  () => !isGoldAdmin.value && badgeMeta.value?.kind === 'featured_author',
)
const isContributor = computed(
  () => !isGoldAdmin.value && badgeMeta.value?.kind === 'contributor',
)
const verifiedPaths = computed(() => resolveIconPaths('verified', true))
const contributorPaths = computed(() => resolveIconPaths('workspace_premium', true))
const rainbowGradId = `m3-rainbow-verified-${useId()}`
const contributorGradId = `m3-contributor-medal-${useId()}`
</script>

<template>
  <span
    v-if="isGoldAdmin"
    title="金标管理员"
    aria-label="金标管理员"
    class="inline-flex shrink-0 items-center justify-center text-[#D99B1E] dark:text-[#FFD24C]"
  >
    <MIcon name="verified" :size="18" :filled="true" />
  </span>
  <span
    v-else-if="isFeaturedAuthor"
    :title="resolved.label"
    :aria-label="iconOnly ? resolved.label : undefined"
    :role="iconOnly ? 'img' : undefined"
    :class="
      iconOnly
        ? 'inline-flex shrink-0 items-center justify-center'
        : 'featured-author-pill inline-flex items-center gap-1 rounded-full border px-2.5 py-1 typescale-label-md whitespace-nowrap'
    "
  >
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      :width="iconOnly ? 18 : 16"
      :height="iconOnly ? 18 : 16"
      :class="
        iconOnly
          ? 'rainbow-verified-svg inline-block h-[18px] w-[18px] shrink-0 select-none'
          : 'rainbow-verified-svg inline-block h-4 w-4 shrink-0 select-none'
      "
      aria-hidden="true"
      focusable="false"
    >
      <defs>
        <linearGradient
          :id="rainbowGradId"
          x1="2"
          y1="2"
          x2="22"
          y2="22"
          gradientUnits="userSpaceOnUse"
        >
          <stop offset="0%" class="rainbow-stop-1" />
          <stop offset="25%" class="rainbow-stop-2" />
          <stop offset="50%" class="rainbow-stop-3" />
          <stop offset="75%" class="rainbow-stop-4" />
          <stop offset="100%" class="rainbow-stop-5" />
        </linearGradient>
      </defs>
      <path
        v-for="(d, idx) in verifiedPaths"
        :key="idx"
        :d="d"
        :fill="`url(#${rainbowGradId})`"
      />
    </svg>
    <span v-if="!iconOnly">{{ resolved.label }}</span>
  </span>
  <span
    v-else-if="isContributor"
    :title="resolved.label"
    :aria-label="iconOnly ? resolved.label : undefined"
    :role="iconOnly ? 'img' : undefined"
    :class="
      iconOnly
        ? 'inline-flex shrink-0 items-center justify-center'
        : 'contributor-pill inline-flex items-center gap-1 rounded-full border px-2.5 py-1 typescale-label-md font-medium whitespace-nowrap'
    "
  >
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      :width="iconOnly ? 18 : 16"
      :height="iconOnly ? 18 : 16"
      :class="
        iconOnly
          ? 'contributor-medal-svg inline-block h-[18px] w-[18px] shrink-0 select-none'
          : 'contributor-medal-svg inline-block h-4 w-4 shrink-0 select-none'
      "
      aria-hidden="true"
      focusable="false"
    >
      <defs>
        <linearGradient
          :id="contributorGradId"
          x1="3"
          y1="2"
          x2="21"
          y2="22"
          gradientUnits="userSpaceOnUse"
        >
          <stop offset="0%" class="contributor-stop-1" />
          <stop offset="50%" class="contributor-stop-2" />
          <stop offset="100%" class="contributor-stop-3" />
        </linearGradient>
      </defs>
      <path
        v-for="(d, idx) in contributorPaths"
        :key="idx"
        :d="d"
        :fill="`url(#${contributorGradId})`"
      />
    </svg>
    <span v-if="!iconOnly">{{ resolved.label }}</span>
  </span>
  <span
    v-else-if="iconOnly"
    :title="resolved.label"
    :aria-label="resolved.label"
    :class="[
      'inline-flex shrink-0 items-center justify-center',
      TONE_ACCENT[resolved.tone],
    ]"
  >
    <MIcon :name="resolved.icon" :size="18" :filled="true" />
  </span>
  <span
    v-else
    :class="[
      'inline-flex items-center gap-1 rounded-full px-2.5 py-1 typescale-label-md whitespace-nowrap',
      TONE_CONTAINER[resolved.tone],
    ]"
  >
    <MIcon :name="resolved.icon" :size="16" :filled="true" />
    <span>{{ resolved.label }}</span>
  </span>
</template>

<style scoped>
.rainbow-stop-1 {
  stop-color: #e11d48;
}
.rainbow-stop-2 {
  stop-color: #ea580c;
}
.rainbow-stop-3 {
  stop-color: #059669;
}
.rainbow-stop-4 {
  stop-color: #0284c7;
}
.rainbow-stop-5 {
  stop-color: #7c3aed;
}

:root[data-theme='dark'] .rainbow-stop-1 {
  stop-color: #fb7185;
}
:root[data-theme='dark'] .rainbow-stop-2 {
  stop-color: #fbbf24;
}
:root[data-theme='dark'] .rainbow-stop-3 {
  stop-color: #34d399;
}
:root[data-theme='dark'] .rainbow-stop-4 {
  stop-color: #38bdf8;
}
:root[data-theme='dark'] .rainbow-stop-5 {
  stop-color: #c084fc;
}

.featured-author-pill {
  border-color: rgb(124 58 237 / 0.28);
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

:root[data-theme='dark'] .featured-author-pill {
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

.contributor-stop-1 {
  stop-color: #059669;
}
.contributor-stop-2 {
  stop-color: #0d9488;
}
.contributor-stop-3 {
  stop-color: #0284c7;
}

:root[data-theme='dark'] .contributor-stop-1 {
  stop-color: #34d399;
}
:root[data-theme='dark'] .contributor-stop-2 {
  stop-color: #2dd4bf;
}
:root[data-theme='dark'] .contributor-stop-3 {
  stop-color: #38bdf8;
}

.contributor-pill {
  border-color: rgb(13 148 136 / 0.34);
  background: linear-gradient(
    120deg,
    rgb(5 150 105 / 0.12) 0%,
    rgb(13 148 136 / 0.12) 50%,
    rgb(2 132 199 / 0.12) 100%
  );
  color: #065f46;
}

:root[data-theme='dark'] .contributor-pill {
  border-color: rgb(45 212 191 / 0.36);
  background: linear-gradient(
    120deg,
    rgb(52 211 153 / 0.16) 0%,
    rgb(45 212 191 / 0.16) 50%,
    rgb(56 189 248 / 0.16) 100%
  );
  color: #a7f3d0;
}

.gold-admin-badge {
  border-color: #d99b1e;
  background: linear-gradient(135deg, #fff7d1 0%, #ffe082 52%, #ffd043 100%);
  color: #5c3a00;
  box-shadow: 0 1px 3px rgb(217 155 30 / 0.22);
}

:root[data-theme='dark'] .gold-admin-badge {
  border-color: #c9971c;
  background: linear-gradient(135deg, #473300 0%, #664900 100%);
  color: #ffe38a;
  box-shadow: 0 1px 4px rgb(0 0 0 / 0.35);
}

@media (forced-colors: active) {
  .rainbow-verified-svg path,
  .contributor-medal-svg path {
    fill: CanvasText;
  }

  .featured-author-pill,
  .contributor-pill,
  .gold-admin-badge {
    border-color: CanvasText;
    background: Canvas;
    color: CanvasText;
  }
}
</style>

<script setup lang="ts">
import { computed, useSlots } from 'vue'

// 设置卡统一外壳：标题、说明、状态胶囊位、正文与就近操作区。
const props = withDefaults(defineProps<{
  /** 卡片锚点 id，旧链接与滚动高亮据此定位 */
  id?: string
  title: string
  desc?: string
  /** danger 用于账号安全等破坏性区域，弱警示边框区分层级 */
  tone?: 'default' | 'danger'
  /** 顶栏右侧状态胶囊文案，如「即时生效」「环境变量托管」 */
  badge?: string
  /** 底栏左侧状态：saving/saved/error 就近反馈 */
  state?: 'idle' | 'saving' | 'saved' | 'error'
  /** 底栏左侧出错或成功文案 */
  message?: string
  /** 有未保存修改时显示圆点提醒 */
  dirty?: boolean
}>(), {
  id: '',
  desc: '',
  tone: 'default',
  badge: '',
  state: 'idle',
  message: '',
  dirty: false,
})

const slots = useSlots()
const hasFooter = computed(() => slots.actions !== undefined)
const titleId = computed(() => (props.id === '' ? undefined : props.id + '-title'))
</script>

<template>
  <section
    :id="id || undefined"
    class="scroll-mt-36 rounded-2xl bg-surface shadow-[0_1px_0_0_rgba(27,26,23,0.05)]"
    style="scroll-margin-top: var(--settings-anchor, 9rem)"
    :class="tone === 'danger' ? 'ring-1 ring-danger/20' : ''"
    :aria-labelledby="titleId"
  >
    <div class="flex flex-wrap items-start justify-between gap-3 border-b border-line/60 px-5 py-4">
      <div class="min-w-0">
        <h3 :id="titleId" class="text-base font-semibold text-ink">{{ title }}</h3>
        <p v-if="desc" class="mt-0.5 text-xs text-muted">{{ desc }}</p>
      </div>
      <div class="flex shrink-0 flex-wrap items-center gap-2">
        <span
          v-if="badge"
          class="rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted"
        >{{ badge }}</span>
        <slot name="header" />
      </div>
    </div>

    <div class="space-y-4 px-5 py-4">
      <slot />
    </div>

    <div
      v-if="hasFooter"
      class="flex flex-wrap items-center justify-between gap-3 border-t border-line/60 bg-canvas/40 px-5 py-3"
    >
      <div class="min-w-0 text-xs" aria-live="polite">
        <span v-if="state === 'error'" class="text-danger">{{ message }}</span>
        <span v-else-if="state === 'saving'" class="text-muted">{{ message || '保存中…' }}</span>
        <span v-else-if="state === 'saved'" class="text-accent">{{ message || '已保存' }}</span>
        <span v-else-if="dirty" class="inline-flex items-center gap-1.5 text-muted">
          <span class="h-1.5 w-1.5 rounded-full bg-brand" aria-hidden="true"></span>有未保存修改
        </span>
        <slot v-else name="hint" />
      </div>
      <div class="flex shrink-0 flex-wrap items-center gap-2">
        <slot name="actions" />
      </div>
    </div>
  </section>
</template>

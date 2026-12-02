<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { installFocusTrap } from '../../utils/focus-trap.ts'

// 导入阶段的缩略图闸门：遮罩不可点关闭、没有 ×、屏蔽 ESC。
// 只有保留项的小图全部就绪后才进入编辑详情；失败不阻塞，列文件名后可重试、移除或取消。
const props = defineProps<{
  open: boolean
  /** reading 读取/解包，thumbs 生成中，failed 有失败项等待处置 */
  phase: 'reading' | 'thumbs' | 'failed'
  total: number
  done: number
  /** 失败项的文件名与原因，最多列出前若干项，其余给出总数 */
  failures: { name: string; reason: string }[]
  /** 读取阶段遇到的可提示问题（首帧失败、跳过非媒体等） */
  problems?: string[]
}>()
const emit = defineEmits<{
  (event: 'retry'): void
  (event: 'remove-failed'): void
  (event: 'continue-failed'): void
  (event: 'cancel'): void
}>()

const root = ref<HTMLElement | null>(null)
let release: (() => void) | null = null

function uninstall(): void {
  if (release !== null) {
    release()
    release = null
  }
}

watch(
  () => props.open,
  (open) => {
    uninstall()
    if (!open) return
    void nextTick(() => {
      if (root.value !== null) release = installFocusTrap(root.value, { closable: () => false })
    })
  },
  { immediate: true },
)

onBeforeUnmount(uninstall)

const percent = () => (props.total <= 0 ? 0 : Math.min(100, Math.round((props.done / props.total) * 100)))
</script>

<template>
  <div v-if="open" class="fixed inset-0 z-[60] flex items-center justify-center bg-ink/55 p-4 backdrop-blur-[2px]">
    <div
      ref="root"
      class="w-full max-w-[420px] rounded-2xl bg-surface p-5 shadow-2xl"
      role="dialog"
      aria-modal="true"
      aria-labelledby="thumb-dialog-title"
    >
      <div class="flex items-start gap-3">
        <span
          class="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-brand-soft text-brand-strong"
          aria-hidden="true"
        >
          <svg v-if="phase !== 'failed'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" class="h-5 w-5">
            <rect x="3.5" y="5" width="17" height="14" rx="2.5" />
            <path d="M3.5 15l4.5-4 4 3.5 3-2.5 5.5 4" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" class="h-5 w-5">
            <path d="M12 7.5v5.5M12 16.5v.5" stroke-linecap="round" />
            <circle cx="12" cy="12" r="8.5" />
          </svg>
        </span>
        <div class="min-w-0 flex-1">
          <h2 id="thumb-dialog-title" class="text-base font-semibold">
            <template v-if="phase === 'reading'">正在读取文件</template>
            <template v-else-if="phase === 'thumbs'">正在生成缩略图</template>
            <template v-else>
              {{ failures.length }} 项缩略图生成失败
            </template>
          </h2>
          <p class="mt-1 text-xs leading-relaxed text-muted">
            <template v-if="phase === 'reading'">正在解包并识别媒体，清单确定后开始生成小图。</template>
            <template v-else-if="phase === 'thumbs'">逐张生成低保真小图，全部就绪后进入编辑详情。</template>
            <template v-else>这些文件没能生成小图，原因见下方；可重试、移除，或带占位先进入编辑。</template>
          </p>
        </div>
        <p v-if="phase === 'thumbs'" class="tnum shrink-0 text-sm font-medium">{{ done }} / {{ total }}</p>
      </div>

      <div v-if="phase !== 'failed'" class="mt-4 h-2 overflow-hidden rounded-full bg-line/60" role="progressbar" :aria-valuenow="percent()" aria-valuemin="0" aria-valuemax="100">
        <div class="h-full rounded-full bg-brand transition-[width] duration-200" :style="{ width: percent() + '%' }" />
      </div>

      <ul v-if="phase === 'failed' && failures.length > 0" class="mt-4 max-h-40 space-y-1 overflow-y-auto rounded-xl bg-canvas px-3 py-2">
        <li v-for="item in failures.slice(0, 12)" :key="item.name" class="min-w-0 text-xs text-muted">
          <p class="truncate" :title="item.name">{{ item.name }}</p>
          <p class="truncate text-[11px] text-muted/80" :title="item.reason">{{ item.reason }}</p>
        </li>
        <li v-if="failures.length > 12" class="text-xs text-muted">…等共 {{ failures.length }} 项</li>
      </ul>
      <p v-if="problems && problems.length > 0" class="mt-3 text-xs leading-relaxed text-muted">{{ problems.join('；') }}</p>

      <div class="mt-5 flex flex-wrap items-center justify-end gap-2">
        <template v-if="phase === 'failed'">
          <button type="button" class="h-10 rounded-xl px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink" @click="emit('cancel')">
            取消本次导入
          </button>
          <button type="button" class="h-10 rounded-xl border border-line px-3 text-xs font-medium text-muted transition hover:border-ink/25 hover:text-ink" @click="emit('remove-failed')">
            移除失败项后继续
          </button>
          <button type="button" class="h-10 rounded-xl border border-line px-3 text-xs font-medium text-ink transition hover:bg-canvas" @click="emit('retry')">
            重试失败项
          </button>
          <button type="button" class="h-10 rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong" @click="emit('continue-failed')">
            带占位继续
          </button>
        </template>
        <button v-else type="button" class="h-10 rounded-xl px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink" @click="emit('cancel')">
          取消本次导入
        </button>
      </div>
    </div>
  </div>
</template>

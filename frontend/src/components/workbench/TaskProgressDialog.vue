<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import TaskStageBar from '../tasks/TaskStageBar.vue'
import type { StageView } from '../../utils/stages.ts'
import type { ServerProgress } from '../../api/posts.ts'
import { installFocusTrap } from '../../utils/focus-trap.ts'
import { canContinueSubmit, failureHeading, failureWarning, type SubmitFailureKind } from '../../utils/submit-failure.ts'

// 提交后的任务进度弹窗：压缩与上传期间不可关闭，遮罩点击与 ESC 都被拦截，
// 入队成功后提示「可以关闭此页面」，失败则解除遮罩并保留重试入口。
const props = defineProps<{
  open: boolean
  /** working 压缩/上传中，done 已入队，failed 本轮中断 */
  state: 'working' | 'done' | 'failed'
  /** 当前阶段用于警示条与标题：compressing / uploading / queuing */
  phase: 'compressing' | 'uploading' | 'queuing'
  /** 一行进度说明 */
  note: string
  /** 0–100 的总进度 */
  percent: number
  stages: StageView[]
  progress?: ServerProgress | null
  /** 允许在弹窗内暂停/继续，暂停只在任务已建立后出现 */
  canPause?: boolean
  controlBusy?: boolean
  /** 失败原因分类；只有 stopped 表示任务真的被停止 */
  failure?: SubmitFailureKind
}>()
const emit = defineEmits<{
  (event: 'pause'): void
  (event: 'resume'): void
  (event: 'close'): void
  (event: 'continue-submit'): void
}>()

const root = ref<HTMLElement | null>(null)
let release: (() => void) | null = null

function uninstall(): void {
  if (release !== null) {
    release()
    release = null
  }
}

const closable = computed(() => props.state !== 'working')

watch(
  () => props.open,
  (open) => {
    uninstall()
    if (!open) return
    void nextTick(() => {
      if (root.value !== null) {
        release = installFocusTrap(root.value, {
          closable: () => closable.value,
          onEscape: () => emit('close'),
        })
      }
    })
  },
  { immediate: true },
)

onBeforeUnmount(uninstall)

const heading = computed(() => {
  if (props.state === 'done') return '已进入上传队列'
  if (props.state === 'failed') return failureHeading(props.failure ?? 'upload')
  return '任务进行中'
})

const canContinue = computed(() => props.state === 'failed' && canContinueSubmit(props.failure ?? 'upload'))

const warn = computed(() => {
  if (props.state === 'done') return '可以关闭此页面，同步与发布会继续在服务端运行。'
  if (props.state === 'failed') return failureWarning(props.failure ?? 'upload')
  if (props.phase === 'compressing') return '压缩任务进行中，请勿关闭页面。'
  if (props.phase === 'uploading') return '上传任务进行中，请勿关闭页面。'
  return '正在提交任务，请勿关闭页面。'
})

const paused = computed(() => (props.progress?.control_state ?? 'running') !== 'running')
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-[60] flex items-center justify-center bg-ink/55 p-4 backdrop-blur-[2px]"
    @click.self="closable && emit('close')"
  >
    <div
      ref="root"
      class="w-full max-w-[460px] rounded-2xl bg-surface p-5 shadow-2xl"
      role="dialog"
      aria-modal="true"
      aria-labelledby="submit-dialog-title"
    >
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0">
          <h2 id="submit-dialog-title" class="text-base font-semibold">{{ heading }}</h2>
          <p class="mt-1 text-xs leading-relaxed text-muted">{{ note }}</p>
        </div>
        <p class="tnum shrink-0 text-sm font-medium">{{ percent }}%</p>
      </div>

      <div class="mt-3 h-2 overflow-hidden rounded-full bg-line/60" role="progressbar" :aria-valuenow="percent" aria-valuemin="0" aria-valuemax="100">
        <div
          class="h-full rounded-full transition-[width] duration-300"
          :class="state === 'failed' ? 'bg-danger' : state === 'done' ? 'bg-accent' : 'bg-brand'"
          :style="{ width: Math.max(2, percent) + '%' }"
        />
      </div>

      <div
        class="mt-4 rounded-xl px-3.5 py-2.5 text-xs leading-relaxed"
        :class="
          state === 'done'
            ? 'bg-accent-soft text-accent'
            : state === 'failed'
              ? 'bg-danger-soft text-danger'
              : 'bg-brand-soft text-brand-strong'
        "
        role="status"
      >
        {{ warn }}
      </div>

      <div v-if="stages.length > 0" class="mt-4">
        <TaskStageBar :stages="stages" />
      </div>

      <div class="mt-5 flex flex-wrap items-center justify-end gap-2">
        <template v-if="state === 'working'">
          <span class="mr-auto text-[11px] text-muted">请保持本页在前台，关闭会丢失本轮进度</span>
          <button
            v-if="canPause && !paused"
            type="button"
            class="h-10 rounded-xl border border-line px-3.5 text-xs font-medium text-muted transition hover:border-ink/25 hover:text-ink disabled:opacity-60"
            :disabled="controlBusy"
            @click="emit('pause')"
          >
            {{ controlBusy ? '处理中…' : '暂停任务' }}
          </button>
          <button
            v-else-if="canPause"
            type="button"
            class="h-10 rounded-xl border border-brand/30 bg-brand-soft px-3.5 text-xs font-medium text-brand-strong transition disabled:opacity-60"
            :disabled="controlBusy"
            @click="emit('resume')"
          >
            {{ controlBusy ? '处理中…' : '继续任务' }}
          </button>
        </template>
        <template v-else>
          <button
            type="button"
            class="h-10 rounded-xl px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink"
            @click="emit('close')"
          >
            关闭
          </button>
          <button
            v-if="canContinue"
            type="button"
            class="h-10 rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong"
            @click="emit('continue-submit')"
          >
            继续上传
          </button>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { TagCount } from '../../api/gallery.ts'
import { fitTagCount } from '../../utils/tag-fit.ts'

// 标签筛选条：单行按实际宽度自适应，已选优先、其次按现有顺序，放不下的收进「全部标签」。
// 工具栏不出现横向滚动条；被收起的标签不在工具栏渲染，因此自然退出键盘焦点顺序，面板内仍可操作。
const props = defineProps<{ tags: TagCount[]; selected: string[] }>()
const emit = defineEmits<{
  (event: 'toggle', name: string): void
  (event: 'clear'): void
}>()

const open = ref(false)
const query = ref('')
const panel = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
// rowEl 是标签单行容器（测量可用宽度），measureEl 是隐藏的量宽层。
const rowEl = ref<HTMLElement | null>(null)
const measureEl = ref<HTMLElement | null>(null)

const selectedTags = computed(() => props.selected)

interface RowItem {
  name: string
  selected: boolean
  count: number
}

const countOf = (name: string): number => props.tags.find((tag) => tag.name === name)?.count ?? 0

// 已选优先，其次按现有顺序；两段一起参与单行适配。
const allItems = computed<RowItem[]>(() => {
  const chosen: RowItem[] = props.selected.map((name) => ({ name, selected: true, count: countOf(name) }))
  const rest: RowItem[] = props.tags
    .filter((tag) => !props.selected.includes(tag.name))
    .map((tag) => ({ name: tag.name, selected: false, count: tag.count }))
  return [...chosen, ...rest]
})

// 初始给一个大值，量宽完成后回落到实际能放下的枚数。
const visibleCount = ref(9999)
const visibleItems = computed(() => allItems.value.slice(0, visibleCount.value))

function recompute(): void {
  const row = rowEl.value
  const measure = measureEl.value
  if (row === null || measure === null) return
  const available = row.clientWidth
  const widths = Array.from(measure.children).map((el) => (el as HTMLElement).getBoundingClientRect().width)
  // 留 2px 余量，避免亚像素四舍五入后压到边缘出现滚动。
  visibleCount.value = fitTagCount(widths, Math.max(0, available - 2))
}

let observer: ResizeObserver | undefined
onMounted(() => {
  if (typeof ResizeObserver === 'function' && rowEl.value !== null) {
    observer = new ResizeObserver(() => recompute())
    observer.observe(rowEl.value)
  }
  void nextTick(recompute)
})
watch(allItems, () => void nextTick(recompute))
onBeforeUnmount(() => {
  observer?.disconnect()
})

const panelTags = computed(() => {
  const keyword = query.value.trim().toLowerCase()
  if (keyword === '') return props.tags
  return props.tags.filter((tag) => tag.name.toLowerCase().includes(keyword))
})

function toggle(name: string): void {
  emit('toggle', name)
}

function clearAll(): void {
  emit('clear')
}

async function openPanel(): Promise<void> {
  open.value = true
  query.value = ''
  await nextTick()
  searchInput.value?.focus()
}

function closePanel(): void {
  open.value = false
  query.value = ''
  trigger.value?.focus()
}

function onDocumentPointer(event: PointerEvent): void {
  if (!open.value) return
  const target = event.target as Node | null
  if (target === null) return
  if (panel.value?.contains(target) || trigger.value?.contains(target)) return
  closePanel()
}

function onDocumentKey(event: KeyboardEvent): void {
  if (open.value && event.key === 'Escape') {
    event.preventDefault()
    closePanel()
  }
}

watch(open, (value) => {
  if (value) {
    document.addEventListener('pointerdown', onDocumentPointer)
    document.addEventListener('keydown', onDocumentKey)
  } else {
    document.removeEventListener('pointerdown', onDocumentPointer)
    document.removeEventListener('keydown', onDocumentKey)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointer)
  document.removeEventListener('keydown', onDocumentKey)
})
</script>

<template>
  <div v-if="props.tags.length > 0" class="relative min-w-0">
    <!-- 隐藏量宽层：与工具栏同款标签样式，仅用于测量每个标签的实际宽度。 -->
    <div ref="measureEl" aria-hidden="true" class="pointer-events-none invisible absolute left-0 top-0 flex gap-2 whitespace-nowrap">
      <template v-for="item in allItems" :key="'m-' + item.name">
        <span
          v-if="item.selected"
          class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-accent bg-accent-fill px-2.5 text-xs font-medium text-white"
        >
          #{{ item.name }}
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="h-3 w-3 shrink-0" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
          </svg>
        </span>
        <span
          v-else
          class="inline-flex h-9 items-center gap-1 rounded-lg border border-line bg-surface px-2.5 text-xs font-medium text-muted"
        >
          <span class="tnum text-muted">#</span>{{ item.name
          }}<span class="tnum rounded bg-canvas px-1.5 py-0.5 text-xs text-muted">{{ item.count }}</span>
        </span>
      </template>
    </div>

    <div class="flex min-w-0 items-center gap-2 pb-1">
      <span class="hidden shrink-0 text-xs text-muted sm:inline">标签</span>

      <!-- 单行不滚动：只渲染能放下的项，其余只出现在「全部标签」面板。 -->
      <div ref="rowEl" class="flex min-w-0 flex-1 flex-nowrap items-center gap-2 overflow-hidden">
        <template v-for="item in visibleItems" :key="item.name">
          <button
            v-if="item.selected"
            type="button"
            class="inline-flex h-11 min-w-0 max-w-full shrink-0 items-center"
            :aria-label="'移除标签 ' + item.name"
            @click="toggle(item.name)"
          >
            <span class="inline-flex h-9 min-w-0 max-w-full items-center gap-1.5 rounded-lg border border-accent bg-accent-fill px-2.5 text-xs font-medium text-white transition motion-safe:active:scale-[0.97]">
              #{{ item.name }}
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="h-3 w-3 shrink-0" aria-hidden="true">
                <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
              </svg>
            </span>
          </button>
          <button
            v-else
            type="button"
            class="inline-flex h-11 min-w-0 max-w-full shrink-0 items-center"
            @click="toggle(item.name)"
          >
            <span class="inline-flex h-9 min-w-0 max-w-full items-center gap-1 rounded-lg border border-line bg-surface px-2.5 text-xs font-medium text-muted transition hover:border-brand/40 hover:bg-brand-soft/60 hover:text-ink motion-safe:active:scale-[0.97]">
              <span class="tnum text-muted">#</span>{{ item.name
              }}<span class="tnum rounded bg-canvas px-1.5 py-0.5 text-xs text-muted">{{ item.count }}</span>
            </span>
          </button>
        </template>
      </div>

      <button
        ref="trigger"
        type="button"
        class="inline-flex h-11 shrink-0 items-center"
        :aria-expanded="open"
        aria-haspopup="dialog"
        @click="open ? closePanel() : openPanel()"
      >
        <span class="inline-flex h-9 items-center gap-1.5 rounded-lg border border-dashed border-line px-2.5 text-xs font-medium text-muted transition hover:border-brand/40 hover:text-ink">
          全部标签
          <span class="tnum rounded bg-canvas px-1.5 py-0.5 text-xs">{{ props.tags.length }}</span>
        </span>
      </button>

      <button
        v-if="selectedTags.length > 0"
        type="button"
        class="h-11 shrink-0 rounded-lg px-2 text-xs font-medium text-danger underline-offset-4 hover:underline"
        @click="clearAll"
      >
        清除标签
      </button>
    </div>

    <div
      v-if="open"
      ref="panel"
      role="dialog"
      aria-label="全部标签"
      class="fixed inset-x-3 bottom-3 z-40 max-h-[70vh] overflow-auto rounded-2xl bg-surface p-4 shadow-[0_1px_0_0_rgba(27,26,23,0.05),0_28px_60px_-30px_rgba(27,26,23,0.4)] sm:absolute sm:inset-x-auto sm:bottom-auto sm:right-0 sm:top-full sm:mt-2 sm:w-[520px]"
    >
      <div class="flex items-center justify-between gap-3">
        <p class="text-sm font-semibold">全部标签 <span class="tnum text-xs font-normal text-muted">{{ props.tags.length }}</span></p>
        <button
          type="button"
          class="inline-flex h-9 w-9 items-center justify-center rounded-lg text-muted transition hover:bg-canvas hover:text-ink"
          aria-label="关闭标签面板"
          @click="closePanel"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="h-4 w-4" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
          </svg>
        </button>
      </div>

      <label class="mt-3 block">
        <span class="sr-only">搜索标签</span>
        <input
          ref="searchInput"
          v-model="query"
          type="search"
          placeholder="搜索标签…"
          class="h-11 w-full rounded-xl border border-line bg-canvas px-3.5 text-sm outline-none transition focus:border-ink/40 focus:bg-surface"
        />
      </label>

      <div v-if="selectedTags.length > 0" class="mt-3 flex flex-wrap items-center gap-1.5">
        <span class="text-xs text-muted">已选</span>
        <button
          v-for="name in selectedTags"
          :key="'pick-' + name"
          type="button"
          class="inline-flex min-w-0 max-w-full items-center gap-1 rounded-lg bg-accent-soft px-2.5 py-1 text-xs font-medium text-accent [overflow-wrap:anywhere]"
          :aria-label="'取消 ' + name"
          @click="toggle(name)"
        >
          #{{ name }}
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="h-3 w-3" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
          </svg>
        </button>
        <button type="button" class="px-1 text-xs font-medium text-danger hover:underline" @click="clearAll">清空</button>
      </div>

      <div class="mt-3 flex flex-wrap gap-2">
        <button
          v-for="tag in panelTags"
          :key="'panel-' + tag.name"
          type="button"
          class="inline-flex h-9 min-w-0 max-w-full items-center gap-1 rounded-lg border px-3 text-xs font-medium transition [overflow-wrap:anywhere]"
          :class="
            selectedTags.includes(tag.name)
              ? 'border-accent bg-accent-fill text-white'
              : 'border-line bg-canvas text-muted hover:border-brand/40 hover:text-ink'
          "
          :aria-pressed="selectedTags.includes(tag.name)"
          @click="toggle(tag.name)"
        >
          #{{ tag.name }}
          <span class="tnum px-1 text-xs" :class="selectedTags.includes(tag.name) ? 'text-white/80' : 'text-muted'">{{ tag.count }}</span>
        </button>
        <p v-if="panelTags.length === 0" class="py-4 text-sm text-muted">没有匹配的标签</p>
      </div>
    </div>
  </div>
</template>

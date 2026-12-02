<script setup lang="ts">
import { ref, watch } from 'vue'
import { formatBytes } from '../../utils/image.ts'
import { compressTriggerLabel, evaluateMedia, formatDuration, limitLabelFor } from '../../utils/media.ts'
import type { UploadMode } from '../../utils/image.ts'
import type { UploadStatus } from '../../utils/upload.ts'
import type { WorkbenchTile } from '../../utils/workbench.ts'

// 图片列表：支持拖拽重排、点选封面、剔除单张。
const props = defineProps<{
  items: WorkbenchTile[]
  coverId: string
  /** 各序号的上传状态，未出现表示待上传 */
  statuses?: Record<number, UploadStatus>
  disabled?: boolean
  /** 封面按钮单独开关：任务恢复或上传中仍可换封面，只有提交压缩期间禁用 */
  coverDisabled?: boolean
  mode: UploadMode
  autoCompress: boolean
  /** 全局防社死：开启时小图默认模糊，点按某一项临时揭开 */
  blurred?: boolean
}>()

// 网格里临时揭开的项：切页、重新导入或关闭开关后清零。
const revealed = ref<Set<string>>(new Set())

function toggleReveal(item: WorkbenchTile): void {
  if (props.blurred !== true) return
  if (revealed.value.has(item.id)) revealed.value.delete(item.id)
  else revealed.value.add(item.id)
}

function blurredOf(item: WorkbenchTile): boolean {
  return props.blurred === true && !revealed.value.has(item.id)
}

// 重新开启防社死时清空临时揭开记录：否则此前揭开过的项会一直露着。
watch(
  () => props.blurred,
  (on) => {
    if (on) revealed.value.clear()
  },
)

const STATUS_TEXT: Record<UploadStatus, string> = {
  pending: '待上传',
  uploading: '上传中',
  uploaded: '已传至服务器',
  stored: '已存入频道',
  failed: '上传失败',
}

const STATUS_CLASS: Record<UploadStatus, string> = {
  pending: 'bg-ink/60 text-white',
  uploading: 'bg-brand text-brand-ink',
  uploaded: 'bg-accent text-white',
  stored: 'bg-accent-soft text-accent',
  failed: 'bg-danger text-white',
}

// badgeOf 按当前模式与自动压缩开关实时判定合规状态。
function badgeOf(item: WorkbenchTile): { state: string; label: string } {
  return evaluateMedia(
    {
      kind: item.kind ?? 'image',
      size: item.sourceSize ?? item.size,
      compressed: item.compressedFrom !== undefined,
      animated: item.animated,
      animatedKind: item.animatedKind,
      failed: item.compressFailed,
      keptOriginal: item.keptOriginal,
    },
    props.mode,
    props.autoCompress,
  )
}

const BADGE_CLASS: Record<string, string> = {
  ok: 'bg-accent-soft text-accent',
  compressed: 'bg-accent text-white',
  kept: 'bg-canvas text-muted',
  pending: 'bg-warn-soft text-warn',
  blocked: 'bg-danger text-white',
}

function statusOf(sortOrder: number): UploadStatus {
  return props.statuses?.[sortOrder] ?? 'pending'
}
const emit = defineEmits<{
  (event: 'select-cover', id: string): void
  (event: 'remove', id: string): void
  (event: 'move', payload: { from: number; to: number }): void
  (event: 'preview', id: string): void
  (event: 'retry-thumb', id: string): void
  (event: 'thumb-error', id: string): void
}>()

const dragIndex = ref(-1)
const overIndex = ref(-1)

function onDragStart(index: number): void {
  if (props.disabled) return
  dragIndex.value = index
}

function onDragOver(index: number): void {
  if (props.disabled || dragIndex.value < 0) return
  overIndex.value = index
}

function onDrop(index: number): void {
  if (props.disabled) return
  const from = dragIndex.value
  dragIndex.value = -1
  overIndex.value = -1
  if (from < 0 || from === index) return
  emit('move', { from, to: index })
}

function onDragEnd(): void {
  dragIndex.value = -1
  overIndex.value = -1
}

function moveBy(index: number, delta: number): void {
  const target = index + delta
  if (target < 0 || target >= props.items.length) return
  emit('move', { from: index, to: target })
}
</script>

<template>
  <ul class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
    <li
      v-for="(item, index) in props.items"
      :key="item.id"
      :id="`tile-${item.id}`"
      class="group relative overflow-hidden rounded-2xl bg-surface shadow-[0_1px_0_0_rgba(27,26,23,0.06)] transition"
      :class="[
        item.id === props.coverId ? 'border-brand ring-1 ring-brand/30' : 'border-line',
        badgeOf(item).state === 'blocked' ? 'ring-1 ring-danger/45' : '',
        overIndex === index ? 'border-brand' : '',
      ]"
      :draggable="!props.disabled"
      @dragstart="onDragStart(index)"
      @dragover.prevent="onDragOver(index)"
      @drop.prevent="onDrop(index)"
      @dragend="onDragEnd"
    >
      <div class="relative aspect-[4/3] overflow-hidden bg-canvas">
        <template v-if="item.thumbUrl !== ''">
          <img
            :src="item.thumbUrl"
            :alt="item.name"
            class="h-full w-full object-cover transition"
            :class="[item.kind === 'video' ? 'cursor-pointer' : 'cursor-zoom-in', blurredOf(item) ? 'scale-125 blur-[6px]' : '']"
            decoding="async"
            loading="lazy"
            @error="emit('thumb-error', item.id)"
            @click="item.kind === 'video' ? emit('preview', item.id) : toggleReveal(item)"
          />
        </template>
        <div v-else-if="item.thumbFailed" class="flex h-full w-full flex-col items-center justify-center gap-1 px-2 text-center text-[11px] leading-tight text-muted" :title="item.thumbError">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" class="h-5 w-5" aria-hidden="true">
            <rect x="3.5" y="5" width="17" height="14" rx="2.5" />
            <path d="M3.5 15l4.5-4 4 3.5 3-2.5 5.5 4" stroke-linecap="round" stroke-linejoin="round" />
            <path d="m4 4 16 16" stroke-linecap="round" />
          </svg>
          <span>{{ item.missingSource ? '原件缺失' : '缩略图生成失败' }}</span>
          <span v-if="!item.missingSource && item.thumbError" class="line-clamp-2 px-1 text-[10px] text-muted/80">{{ item.thumbError }}</span>
          <button
            v-if="item.missingSource !== true"
            type="button"
            class="h-7 rounded-md border border-line px-2 text-[11px] font-medium text-ink transition hover:bg-canvas"
            @click.stop="emit('retry-thumb', item.id)"
          >
            重试
          </button>
        </div>
        <div v-else class="flex h-full w-full items-center justify-center text-muted" aria-label="缩略图生成中">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" class="h-6 w-6 animate-pulse" aria-hidden="true">
            <rect x="3.5" y="5" width="17" height="14" rx="2.5" />
            <path d="M3.5 15l4.5-4 4 3.5 3-2.5 5.5 4" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
        </div>
        <span class="tnum absolute left-2 top-2 rounded bg-ink/70 px-1.5 py-0.5 text-xs font-medium text-white">{{
          index + 1
        }}</span>
        <span
          v-if="item.id === props.coverId"
          class="absolute right-2 top-2 rounded bg-brand px-1.5 py-0.5 text-xs font-medium text-brand-ink"
          >封面</span
        >
        <span
          v-if="item.kind === 'video'"
          class="tnum absolute bottom-2 right-2 rounded bg-ink/75 px-1.5 py-0.5 text-[11px] font-medium text-white"
          >{{ item.duration ? `▶ ${formatDuration(item.duration)}` : '▶ MP4' }}</span
        >
        <span
          class="absolute bottom-2 left-2 rounded px-1.5 py-0.5 text-xs font-medium"
          :class="STATUS_CLASS[statusOf(item.sortOrder)]"
          >{{ STATUS_TEXT[statusOf(item.sortOrder)] }}</span
        >
      </div>

      <div class="px-2 py-2">
        <p class="truncate text-xs font-medium" :title="item.name">{{ item.name }}</p>
        <p class="tnum mt-0.5 text-xs text-muted">
          <template v-if="item.compressedFrom">
            {{ formatBytes(item.compressedFrom) }} → {{ formatBytes(item.size) }}
          </template>
          <template v-else>
            {{ formatBytes(item.size) }}<span v-if="item.kind === 'video' && item.duration"> · {{ formatDuration(item.duration) }}</span>
          </template>
        </p>
        <span
          class="mt-1 inline-block rounded px-1.5 py-0.5 text-[11px] font-medium"
          :class="BADGE_CLASS[badgeOf(item).state]"
          :title="`${badgeOf(item).label}（${limitLabelFor(props.mode)} 上限，超 ${compressTriggerLabel(props.mode)} 自动压缩，动图保留原样）`"
          >{{ badgeOf(item).label }}</span
        >
      </div>

      <div class="flex items-center justify-between gap-1 border-t border-line px-1.5 py-1.5">
        <div class="flex items-center gap-0.5">
          <button
            type="button"
            class="h-7 w-7 rounded text-xs text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-40"
            :disabled="props.disabled || index === 0"
            :aria-label="`前移 ${item.name}`"
            @click="moveBy(index, -1)"
          >
            ←
          </button>
          <button
            type="button"
            class="h-7 w-7 rounded text-xs text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-40"
            :disabled="props.disabled || index === props.items.length - 1"
            :aria-label="`后移 ${item.name}`"
            @click="moveBy(index, 1)"
          >
            →
          </button>
        </div>
        <div class="flex items-center gap-0.5">
          <button
            type="button"
            class="h-7 rounded px-1.5 text-xs font-medium text-muted transition hover:bg-canvas hover:text-brand-strong disabled:opacity-40"
            :disabled="(props.coverDisabled ?? props.disabled) || item.id === props.coverId"
            :aria-label="`将 ${item.name} 设为封面`"
            @click="emit('select-cover', item.id)"
          >
            设为封面
          </button>
          <button
            type="button"
            class="h-7 w-7 rounded text-muted transition hover:bg-danger-soft hover:text-danger disabled:opacity-40"
            :disabled="props.disabled"
            :aria-label="`移除 ${item.name}`"
            @click="emit('remove', item.id)"
          >
            ×
          </button>
        </div>
      </div>
    </li>
  </ul>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import AppHeader from '../components/AppHeader.vue'
import MetaPanel from '../components/workbench/MetaPanel.vue'
import { ApiError } from '../api/client.ts'
import { commitPost, createPost, fetchProgress, reorderImages, updateDraftMeta, uploadImage, uploadThumb } from '../api/posts.ts'
import { splitTags, type PostMeta } from '../utils/meta.ts'
import { makeCoverFromMedia } from '../utils/cover.ts'
import { TOUCH_REVEAL_MS } from '../utils/gallery.ts'
import { renderThumb, THUMB_MAX_PIXELS } from '../utils/thumbs.ts'
import {
  COMPRESS_TARGET_BYTES,
  COMPRESS_TARGET_DOCUMENT,
  DOCUMENT_LIMIT_BYTES,
  PHOTO_LIMIT_BYTES,
  compressFallback,
  compressImage,
  evaluateMedia,
  isAnimatedImage,
  keepOriginalAfterCompress,
  photoDimensionProblem,
  readImageSize,
} from '../utils/media.ts'
import { blurEnabled } from '../utils/blur.ts'
import { clearDraft, draftState, hasDraft } from '../stores/draft.ts'

const router = useRouter()
// embedded=true 时作为 /posts/:id 的草稿编辑区域内嵌渲染，隐藏自带页头与外层整页背景。
const props = defineProps<{ embedded?: boolean }>()

// 草稿页承接导入后的编辑：元信息、排序、封面、画质，确认后建任务并补传原件。
const meta = computed<PostMeta>({
  get: () => ({
    title: draftState.meta.title,
    description: draftState.meta.description,
    tags: splitTags(draftState.meta.tags),
    author: draftState.meta.authorName,
    downloadUrl: draftState.meta.downloadUrl,
    processMethod: draftState.meta.processMethod,
  }),
  set: (value) => {
    draftState.meta.title = value.title
    draftState.meta.description = value.description
    draftState.meta.tags = value.tags.join(',')
    draftState.meta.authorName = value.author
    draftState.meta.downloadUrl = value.downloadUrl
    draftState.meta.processMethod = value.processMethod
  },
})

const mode = computed<'photo' | 'document'>({
  get: () => draftState.meta.uploadMode,
  set: (value) => {
    draftState.meta.uploadMode = value
  },
})

const intent = computed<'' | 'auto'>({
  get: () => draftState.meta.publishIntent,
  set: (value) => {
    draftState.meta.publishIntent = value
  },
})

const totalBytes = computed(() => draftState.images.reduce((sum, image) => sum + image.size, 0))
const megabytes = computed(() => (totalBytes.value / (1 << 20)).toFixed(1))
const coverIndex = computed(() => {
  const index = draftState.images.findIndex((image) => image.key === draftState.meta.coverKey)
  return index >= 0 ? index : 0
})

// 缩略图对象地址按 key 建立，离开页面或替换草稿时逐个释放，避免草稿预览失效。
const thumbUrls = ref<Record<string, string>>({})
const revealed = ref(new Set<string>())

// 追加媒体：暂停/草稿阶段向草稿追加图片或视频，提交时按 key 只补新增项。
const addInput = ref<HTMLInputElement | null>(null)
function openAdd(): void { addInput.value?.click() }
async function onAddMedia(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  for (const file of files) {
    const kind = file.type.startsWith('video/') ? 'video' : 'image'
    let thumbBlob: Blob | undefined
    if (kind === 'image') {
      try { thumbBlob = await renderThumb(file, THUMB_MAX_PIXELS) } catch { thumbBlob = undefined }
    }
    const key = (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function')
      ? crypto.randomUUID()
      : `k-${String(Date.now())}-${Math.random().toString(36).slice(2)}`
    draftState.images.push({ key, file, thumbBlob, kind, name: file.name, size: file.size })
  }
}

function buildThumbUrls(): void {
  for (const url of Object.values(thumbUrls.value)) URL.revokeObjectURL(url)
  const next: Record<string, string> = {}
  for (const image of draftState.images) {
    if (image.thumbBlob !== undefined) next[image.key] = URL.createObjectURL(image.thumbBlob)
  }
  thumbUrls.value = next
}

watch(() => draftState.images.map((image) => image.key).join(','), buildThumbUrls, { immediate: true })
onBeforeUnmount(() => {
  for (const url of Object.values(thumbUrls.value)) URL.revokeObjectURL(url)
  thumbUrls.value = {}
  for (const timer of maskTimers.values()) window.clearTimeout(timer)
  maskTimers.clear()
})

function thumbOf(key: string): string {
  return thumbUrls.value[key] ?? ''
}

function masked(key: string): boolean {
  return blurEnabled.value && !revealed.value.has(key)
}

const maskTimers = new Map<string, number>()

// toggleMask 单张揭开；再点或超时自动回遮，离开页面时清掉所有计时器。
function toggleMask(key: string): void {
  const timer = maskTimers.get(key)
  if (timer !== undefined) window.clearTimeout(timer)
  if (revealed.value.has(key)) {
    revealed.value = new Set([...revealed.value].filter((item) => item !== key))
    maskTimers.delete(key)
    return
  }
  revealed.value = new Set(revealed.value).add(key)
  maskTimers.set(key, window.setTimeout(() => {
    revealed.value = new Set([...revealed.value].filter((item) => item !== key))
    maskTimers.delete(key)
  }, TOUCH_REVEAL_MS))
}

// thumbOf 返回已生成的小图地址；空串表示还没生成好，渲染重试占位。
async function retryThumb(key: string): Promise<void> {
  const image = draftState.images.find((item) => item.key === key)
  if (image === undefined || busy.value) return
  try {
    // 沿用全站同一套缩略图生成：限尺寸、限字节，产出 WebP 小图。
    image.thumbBlob = await renderThumb(image.file, THUMB_MAX_PIXELS)
    buildThumbUrls()
  } catch {
    error.value = '小图生成失败，可移除这一张后重试'
  }
}

const busy = ref(false)
const error = ref('')
const notice = ref('')
const progress = ref({ done: 0, total: 0 })

function moveImage(index: number, offset: number): void {
  const target = index + offset
  if (target < 0 || target >= draftState.images.length) return
  const list = draftState.images
  ;[list[index], list[target]] = [list[target], list[index]]
}

function removeImage(index: number): void {
  draftState.images.splice(index, 1)
  if (draftState.images.length === 0) draftState.restorable = false
}

function chooseCover(key: string): void {
  draftState.meta.coverKey = key
}

async function publish(): Promise<void> {
  if (busy.value) return
  error.value = ''
  notice.value = ''
  if (!hasDraft()) {
    error.value = '还没有可发布的草稿，请先到导入页选择图片'
    return
  }
  if (draftState.meta.title.trim() === '') {
    error.value = '请填写标题'
    return
  }

  busy.value = true
  progress.value = { done: 0, total: draftState.images.length }
  // 已有私有草稿帖时复用它，避免在详情页提交时再建一帖。
  let postID = draftState.postId
  try {
    // 草稿直提与工作台共享同一套压缩策略：动图保留、关闭自动压缩则不压。
    const mode = draftState.meta.uploadMode === 'document' ? 'document' : 'photo'
    const autoCompress = draftState.meta.autoCompress !== false
    const limit = mode === 'document' ? DOCUMENT_LIMIT_BYTES : PHOTO_LIMIT_BYTES
    const target = mode === 'document' ? COMPRESS_TARGET_DOCUMENT : COMPRESS_TARGET_BYTES
    const payloads: { file: Blob; mime: string }[] = []
    for (const image of draftState.images) {
      let file: Blob = image.file
      let mime = image.file.type
      if (image.kind !== 'video') {
        const animated = await isAnimatedImage(image.file, image.name)
        const animatedKind = animated ? (image.name.toLowerCase().endsWith('.gif') ? 'gif' as const : 'other' as const) : undefined
        // 静态图再按 Telegram photo 尺寸规则校验：超限时开启自动压缩会等比缩放到合规。
        // 只有 photo 模式才受 Telegram sendPhoto 尺寸限制；document 走原图文件不受此限。
        const dimensionProblem = (animated || mode !== 'photo') ? '' : photoDimensionProblem(await readImageSize(image.file).catch(() => null))
        const verdict = evaluateMedia(
          { kind: 'image', size: image.size, compressed: false, animated, animatedKind, dimensionProblem },
          mode,
          autoCompress,
        )
        if (verdict.state === 'blocked') {
          error.value = `${image.name}：${verdict.label}，请换图或调整画质`
          busy.value = false
          return
        }
        if (verdict.state === 'pending') {
          try {
            const result = await compressImage(file, target)
            // 尺寸超限时必须采用压缩产物，不能保留仍不合规的原件。
            if (!keepOriginalAfterCompress(image.size, result.toSize, limit) || dimensionProblem !== '') {
              file = result.blob
              mime = result.blob.type || 'image/webp'
            }
          } catch {
            // 尺寸超限的原图即使压缩失败也不能放行（document 模式不受尺寸限制，dimensionProblem 为空）。
            if (dimensionProblem !== '' || compressFallback(image.size, limit) === 'block') {
              error.value = `${image.name} 压缩失败且尺寸/体积不合规，请换图后重试`
              busy.value = false
              return
            }
          }
        }
      }
      payloads.push({ file, mime })
    }

    const chosen = draftState.images[coverIndex.value]
    // 封面必须提交 Base64 data URL：这里按导入的原件重新生成一次 400px 缩略图。
    const cover = chosen !== undefined ? await makeCoverFromMedia(chosen.file) : null
    if (postID <= 0) {
      const created = await createPost({
        title: draftState.meta.title.trim(),
        description: draftState.meta.description,
        author_name: draftState.meta.authorName.trim(),
        download_url: draftState.meta.downloadUrl.trim(),
        process_method: draftState.meta.processMethod.trim(),
        upload_mode: draftState.meta.uploadMode,
        image_count: draftState.images.length,
        item_keys: draftState.images.map((image) => image.key),
        cover_thumbnail: cover !== null ? cover.dataUrl : '',
        cover_sort_order: chosen !== undefined ? coverIndex.value + 1 : 0,
        publish_intent: draftState.meta.publishIntent === 'auto' ? 'auto' : undefined,
        // 与工作台同口径：进入压缩阶段的项数即压缩计数，历史任务不受影响。
        compressed_count: draftState.images.length,
        tags: splitTags(draftState.meta.tags),
      })
      postID = created.id
    }
    // 草稿阶段把标题/说明/作者/画质/标签/封面完整写回服务端：预建草稿后补全的元信息不能只留在内存。
    const coverChosen = draftState.images[coverIndex.value]
    const coverShot = coverChosen !== undefined ? await makeCoverFromMedia(coverChosen.file) : null
    await updateDraftMeta(postID, {
      title: draftState.meta.title.trim(),
      description: draftState.meta.description,
      author_name: draftState.meta.authorName.trim(),
      download_url: draftState.meta.downloadUrl.trim(),
      process_method: draftState.meta.processMethod.trim(),
      upload_mode: draftState.meta.uploadMode,
      tags: splitTags(draftState.meta.tags),
      cover_sort_order: coverIndex.value + 1,
      cover_thumbnail: coverShot !== null ? coverShot.dataUrl : '',
    })
    // 先读服务端进度：既用于按 key 跳过已接收项，也提供当前 upload_round 供重排复核（避免旧轮重排）。
    const doneKeys = new Set<string>()
    let serverRound = 0
    try {
      const serverProgress = await fetchProgress(postID)
      serverRound = serverProgress.upload_round
      for (const item of serverProgress.images) {
        const key = item.item_key ?? ''
        if (key !== '' && (item.status === 'uploaded' || item.status === 'stored')) doneKeys.add(key)
      }
    } catch {
      // 读不到进度时按全量上传兜底。
    }
    // 编辑后按有序 key 清单同步服务端条目（增删/排序），带当前轮次复核，并取新上传轮次。
    let uploadRound = 0
    try {
      const reordered = await reorderImages(postID, draftState.images.map((image) => image.key), coverIndex.value + 1, serverRound)
      uploadRound = reordered.upload_round
    } catch {
      uploadRound = 0
    }
    for (const [index, image] of draftState.images.entries()) {
      const payload = payloads[index]
      if (image.key !== '' && doneKeys.has(image.key)) {
        progress.value = { done: index + 1, total: draftState.images.length }
        continue
      }
      const uploaded = await uploadImage(postID, index + 1, payload.file, payload.mime, uploadRound, undefined, image.key)
      // 小图在导入时已生成，随原件一起回存；失败只当缓存缺失，不影响存图与发布。
      if (image.thumbBlob !== undefined && uploaded.media_version !== '') {
        await uploadThumb(postID, index + 1, uploaded.media_version, image.thumbBlob).catch(() => undefined)
      }
      progress.value = { done: index + 1, total: draftState.images.length }
    }
    // 详情页选择发布方式后，提交时写入最终意图（仅存图传空串）。
    await commitPost(postID, draftState.meta.publishIntent === 'auto' ? 'auto' : '', uploadRound)
    notice.value = '已提交，正在后台存图与发布'
    clearDraft()
    if (props.embedded) {
      // 内嵌在 /posts/:id 时，提交后回到同一详情页看真实进度。
      await router.replace(`/posts/${String(postID)}`)
    } else {
      await router.push({ name: 'tasks' })
    }
  } catch (cause) {
    error.value = cause instanceof ApiError
      ? cause.message
      : postID > 0
        ? `已建任务 #${String(postID)}，上传中断，可到任务页续传`
        : '提交失败，请稍后重试'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div :class="props.embedded ? '' : 'min-h-dvh bg-canvas text-ink'">
    <AppHeader v-if="!props.embedded" />
    <main class="mx-auto w-full max-w-[1120px] px-4 pb-16 sm:px-6" :class="props.embedded ? 'pt-2' : 'pt-8'">
      <div class="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold tracking-tight">草稿</h1>
          <p class="mt-1 text-sm text-muted">补齐元信息、调整顺序与封面，确认后一次性建任务并补传原件。</p>
        </div>
        <router-link
          to="/workbench"
          class="inline-flex h-10 items-center rounded-lg border border-line bg-surface px-4 text-sm text-muted transition hover:text-ink"
        >
          回到导入
        </router-link>
      </div>

      <template v-if="hasDraft()">
        <section class="mt-6">
          <MetaPanel
            v-model="meta"
            meta-text=""
            meta-source=""
            :disabled="busy"
            @error="(message: string) => (error = message)"
          />
        </section>

        <section class="mt-4 rounded-2xl bg-surface p-5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h2 class="text-sm font-semibold">已选媒体</h2>
              <p class="mt-1 text-xs text-muted">调整顺序与封面；序号即上传顺序。</p>
            </div>
            <div class="flex items-center gap-2">
              <span class="tnum text-xs text-muted">{{ draftState.images.length }} 项 · {{ megabytes }} MB</span>
              <button type="button" class="h-9 rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink" @click="openAdd">追加媒体</button>
              <input ref="addInput" type="file" accept="image/*,video/mp4,.mp4" multiple class="hidden" @change="onAddMedia" />
            </div>
          </div>

          <ul class="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-6">
            <li v-for="(image, index) in draftState.images" :key="image.key" class="min-w-0">
              <button
                type="button"
                class="relative block w-full overflow-hidden rounded-lg border border-line bg-canvas"
                :class="coverIndex === index ? 'ring-2 ring-brand' : ''"
                :aria-label="`第 ${index + 1} 张，点击${masked(image.key) ? '揭开' : '重新遮住'}`"
                @click="thumbOf(image.key) === '' ? retryThumb(image.key) : toggleMask(image.key)"
              >
                <img
                  v-if="thumbOf(image.key) !== ''"
                  :src="thumbOf(image.key)"
                  :alt="image.name"
                  class="aspect-square w-full object-cover transition"
                  :class="masked(image.key) ? 'scale-105 blur-xl' : 'blur-0'"
                />
                <span
                  v-if="thumbOf(image.key) === ''"
                  class="flex aspect-square w-full flex-col items-center justify-center gap-1 bg-canvas px-2 text-center text-[11px] leading-tight text-muted"
                >
                  <template v-if="image.kind === 'video'">视频待生成预览</template>
                  <template v-else>小图未生成，点按重试</template>
                </span>
                <span v-if="masked(image.key)" class="absolute inset-0 flex items-center justify-center bg-ink/10 text-ink/70">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-6 w-6" aria-hidden="true">
                    <path d="M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12 18 17.5 12 17.5 2.5 12 2.5 12Z" stroke-linecap="round" />
                    <circle cx="12" cy="12" r="2.6" />
                  </svg>
                </span>
                <span class="tnum absolute left-1.5 top-1.5 rounded bg-ink/70 px-1.5 py-0.5 text-[10px] font-medium text-surface">{{ index + 1 }}</span>
                <span v-if="coverIndex === index" class="absolute right-1.5 top-1.5 rounded bg-brand px-1.5 py-0.5 text-[10px] font-medium text-brand-ink">封面</span>
              </button>
              <div class="mt-1 grid grid-cols-2 gap-1 text-[11px] text-muted">
                <button type="button" class="h-8 rounded-lg border border-line disabled:opacity-40" :disabled="index === 0 || busy" @click="moveImage(index, -1)">前移</button>
                <button type="button" class="h-8 rounded-lg border border-line disabled:opacity-40" :disabled="index === draftState.images.length - 1 || busy" @click="moveImage(index, 1)">后移</button>
                <button type="button" class="h-8 rounded-lg border border-line" :disabled="busy || coverIndex === index" @click="chooseCover(image.key)">设为封面</button>
                <button type="button" class="h-8 rounded-lg border border-line text-danger" :disabled="busy" @click="removeImage(index)">移除</button>
              </div>
            </li>
          </ul>
        </section>

        <section class="mt-4 rounded-2xl bg-surface p-5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="block">
              <span class="text-xs font-medium text-muted">画质</span>
              <select v-model="mode" :disabled="busy" class="mt-1 h-11 w-full rounded-xl border border-line bg-canvas px-3 text-sm outline-none">
                <option value="photo">省流量（照片，单张 10MB 内）</option>
                <option value="document">原图（文档，单张 20MB 内）</option>
              </select>
            </label>
            <label class="block">
              <span class="text-xs font-medium text-muted">发布方式</span>
              <select v-model="intent" :disabled="busy" class="mt-1 h-11 w-full rounded-xl border border-line bg-canvas px-3 text-sm outline-none">
                <option value="">只存图，稍后手动发布</option>
                <option value="auto">存图完成后自动发布</option>
              </select>
            </label>
          </div>

          <div class="mt-4 flex flex-wrap items-center gap-3">
            <button
              type="button"
              class="inline-flex h-11 items-center rounded-xl bg-brand px-5 text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60"
              :disabled="busy"
              @click="publish"
            >
              {{ busy ? `提交中 ${String(progress.done)}/${String(progress.total)}` : '确认并开始上传' }}
            </button>
            <span v-if="notice !== ''" class="text-xs text-accent">{{ notice }}</span>
            <span v-if="error !== ''" class="text-xs text-danger">{{ error }}</span>
          </div>
        </section>
      </template>

      <section v-else class="mt-6 rounded-2xl border border-dashed border-line bg-surface px-6 py-12 text-center">
        <p class="text-sm font-medium">还没有草稿</p>
        <p class="mt-1 text-xs text-muted">先到导入页选择图片或压缩包，生成小图后会自动进入这里。</p>
        <router-link
          to="/workbench"
          class="mt-4 inline-flex h-10 items-center rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong"
        >
          去导入
        </router-link>
      </section>
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AppHeader from '../components/AppHeader.vue'
import DraftView from './DraftView.vue'
import { draftState } from '../stores/draft.ts'
import TaskStageBar from '../components/tasks/TaskStageBar.vue'
import {
  deletePost,
  fetchPostDetail,
  refreshPostViews,
  setPostDisabled,
  updatePost,
  type PostDetail,
} from '../api/gallery.ts'
import { applyEditDraft, changeCover, fetchMediaBlob, fetchProgress, getEditDraft, pauseTask, reorderImages, republishPost, resumeTask, restorePublishPost, saveEditDraft, stageEditDraft, thumbPath, uploadImage, uploadThumb, type ServerProgress } from '../api/posts.ts'
import { MEDIA_FETCH_TIMEOUT_MS, MediaReadTimeoutError, THUMB_DECODE_TIMEOUT_MS, THUMB_MAX_PIXELS, THUMB_SAVE_TIMEOUT_MS, ThumbQueue, renderThumb, withTimeout } from '../utils/thumbs.ts'
import { ThumbSaveTracker } from '../utils/thumb-retry.ts'
import { ApiError } from '../api/client.ts'
import { copyText } from '../utils/clipboard.ts'
import { formatPublishedAt, formatPublishedDate, imageShareUrl, postShareUrl, readShareTemplate, renderShareText, statusLabel } from '../utils/gallery.ts'
import { detailUploadModeLabel } from '../utils/media.ts'
import { blurEnabled } from '../utils/blur.ts'
import { splitTags } from '../utils/meta.ts'
import { stageInputOf, stageOverall, stageSummary, taskStages } from '../utils/stages.ts'

// 独立详情页：图集浏览与管理都在这里完成，工作台只保留新建与续传。
const route = useRoute()
const router = useRouter()

const postId = computed(() => Number(route.params.id))
// 从导入页建立的私有草稿绑定到当前帖时，详情页直接复用草稿编辑器渲染（左媒体网格+右元信息/画质/封面/发布方式）。
const draftBound = computed(() => draftState.postId > 0 && draftState.postId === postId.value && draftState.images.length > 0)
const detail = ref<PostDetail | null>(null)
const progress = ref<ServerProgress | null>(null)
const loading = ref(true)
const busy = ref('')
const error = ref('')
const notice = ref('')

// 编辑态与表单，保存时只提交这一份元信息。
const editing = ref(false)
const form = ref({ title: '', description: '', authorName: '', tagsText: '' })
const revealed = ref(new Set<number>())
const lightbox = ref<number | null>(null)
// 读取失败的缩略图按序号记下来，用占位块替代破图图标。
const failedThumbs = ref<Set<number>>(new Set())
// 本地回源生成的小图连同内容版本一起记下：版本对不上就不显示旧 blob。
interface LocalThumb {
  url: string
  version: string
}
const localThumbs = ref<Map<number, LocalThumb>>(new Map())
// 视频与超过 8MB 的原图不自动回源：等用户点开预览再取，避免打开详情就拉大文件。
const pendingPreview = ref<Set<number>>(new Set())
const THUMB_AUTO_REBUILD_BYTES = 8 << 20

// 统一的「帖子实例 + 加载批次」状态模型：
// epoch 在切帖与每次重新加载时自增；所有异步回写（详情、进度轮询、缩略图回存）
// 都先取发起时的批令牌，回写前用同一个 batchCurrent 校验「仍是同一帖、同一批次」，
// 切帖或刷新一律作废旧批次、取消在途、释放对象地址，不再在每处各加 if 判断。
let disposed = false
let epoch = 0
interface Batch {
  epoch: number
  postId: number
}
let activeBatch: Batch = { epoch: 0, postId: 0 }

function beginBatch(): Batch {
  epoch += 1
  activeBatch = { epoch, postId: postId.value }
  return activeBatch
}

function batchCurrent(batch: Batch): boolean {
  return !disposed && batch.epoch === epoch && batch.postId === postId.value
}

// 回源队列串行执行：同一时间最多一张原媒体在途，切帖或刷新即作废旧批次。
interface ThumbBatch {
  queue: ThumbQueue
  versions: Map<number, string>
  batch: Batch
}
let thumbBatch: ThumbBatch | null = null
// 回存成功或服务端已有小图时记录版本，用于淘汰后切回版本化地址。
const serverVersions = ref<Map<number, string>>(new Map())
// 已知服务端缩略图地址失效的序号：thumbSrc 不再回退到该地址，避免 404 反复触发回源。
const brokenThumbs = ref<Set<number>>(new Set())
// 回存失败计数按「图集+媒体版本」持久化，跨本地缓存淘汰保留，达上限不再回源。
const saveTracker = new ThumbSaveTracker()

function markThumbBroken(sortOrder: number): void {
  const next = new Set(brokenThumbs.value)
  next.add(sortOrder)
  brokenThumbs.value = next
}

function clearThumbBroken(sortOrder: number): void {
  if (!brokenThumbs.value.has(sortOrder)) return
  const next = new Set(brokenThumbs.value)
  next.delete(sortOrder)
  brokenThumbs.value = next
}

function autoRebuildable(image: { mime_type: string; file_size: number }): boolean {
  return !image.mime_type.startsWith('video/') && image.file_size <= THUMB_AUTO_REBUILD_BYTES
}

function markPendingPreview(sortOrder: number): void {
  const next = new Set(pendingPreview.value)
  next.add(sortOrder)
  pendingPreview.value = next
}

function markThumbFailed(sortOrder: number): void {
  const next = new Set(failedThumbs.value)
  next.add(sortOrder)
  failedThumbs.value = next
}

// disposeThumbs 让旧批次的在途请求与本地地址全部作废，切帖或刷新不会串图。
function disposeThumbs(): void {
  thumbBatch?.queue.dispose()
  thumbBatch = null
  for (const entry of localThumbs.value.values()) URL.revokeObjectURL(entry.url)
  localThumbs.value = new Map()
  serverVersions.value = new Map()
  brokenThumbs.value = new Set()
}

// loadThumbWithTimeouts 给取流、解码各自设硬时限：慢响应或卡住的解码都会及时放弃并释放队列。
async function loadThumbWithTimeouts(pinnedPostId: number, order: number, signal: AbortSignal): Promise<Blob> {
  const controller = new AbortController()
  const forward = () => controller.abort()
  signal.addEventListener('abort', forward)
  try {
    let timedOut = false
    let media: Blob
    const fetchTimer = window.setTimeout(() => {
      timedOut = true
      controller.abort()
    }, MEDIA_FETCH_TIMEOUT_MS)
    try {
      media = await fetchMediaBlob(pinnedPostId, order, controller.signal)
    } catch (cause) {
      if (timedOut) throw new MediaReadTimeoutError('fetch')
      throw cause
    } finally {
      window.clearTimeout(fetchTimer)
    }
    if (signal.aborted) throw new Error('已取消')
    // 解码用 withTimeout 真正到点拒绝：createImageBitmap 不认中断信号时也能让出队列。
    const decodeTimer = window.setTimeout(() => controller.abort(), THUMB_DECODE_TIMEOUT_MS)
    try {
      return await withTimeout(renderThumb(media, THUMB_MAX_PIXELS, controller.signal), THUMB_DECODE_TIMEOUT_MS, '解码超时')
    } catch (cause) {
      if (cause instanceof Error && cause.message === '解码超时') throw new MediaReadTimeoutError('decode')
      throw cause
    } finally {
      window.clearTimeout(decodeTimer)
    }
  } finally {
    signal.removeEventListener('abort', forward)
  }
}

// ensureBatch 按当前批次建串行队列；版本表随批次隔离，迟到结果不会写回新帖。
function ensureBatch(): ThumbBatch {
  if (thumbBatch !== null) return thumbBatch
  const batch = activeBatch
  const pinnedPostId = batch.postId
  if (pinnedPostId <= 0) throw new Error('图集编号无效')
  const versions = new Map<number, string>()
  const queue = new ThumbQueue(async (order, signal) => {
    if (!batchCurrent(batch)) throw new Error('已切换图集')
    const thumb = await loadThumbWithTimeouts(pinnedPostId, order, signal)
    const version = versions.get(order) ?? ''
    // 回存成功才登记版本化服务端地址；超时/切帖通过 AbortController 真正取消 PUT 并释放连接。
    if (version !== '' && batchCurrent(batch)) {
      const saveCtrl = new AbortController()
      const abortOnQueue = (): void => saveCtrl.abort()
      if (signal.aborted) saveCtrl.abort()
      else signal.addEventListener('abort', abortOnQueue, { once: true })
      try {
        await withTimeout(
          uploadThumb(pinnedPostId, order, version, thumb, saveCtrl.signal),
          THUMB_SAVE_TIMEOUT_MS,
          '回存超时',
        )
        if (batchCurrent(batch)) {
          serverVersions.value = new Map(serverVersions.value).set(order, version)
          saveTracker.clear(pinnedPostId, order, version)
          clearThumbBroken(order)
        }
      } catch {
        // 超时或真实失败：立即中止在途 PUT 释放连接；切帖导致的取消不计入失败次数。
        saveCtrl.abort()
        if (!signal.aborted) {
          saveTracker.recordFailure(pinnedPostId, order, version)
          if (batchCurrent(batch) && serverVersions.value.get(order) === version) {
            const m = new Map(serverVersions.value)
            m.delete(order)
            serverVersions.value = m
          }
        }
      } finally {
        signal.removeEventListener('abort', abortOnQueue)
      }
    }
    return thumb
  }, {
    limit: 24,
    maxAttempts: 2,
    onStore: (order) => {
      if (!batchCurrent(batch)) return
      const url = queue.get(order)
      if (url === '') return
      const version = versions.get(order) ?? ''
      const next = new Map(localThumbs.value)
      next.set(order, { url, version })
      localThumbs.value = next
      const failed = new Set(failedThumbs.value)
      failed.delete(order)
      failedThumbs.value = failed
      clearThumbBroken(order)
    },
    onFail: (order) => {
      if (!batchCurrent(batch)) return
      markThumbFailed(order)
    },
    onEvict: (order) => {
      if (!batchCurrent(batch)) return
      const next = new Map(localThumbs.value)
      next.delete(order)
      localThumbs.value = next
      // 没有服务端副本的项淘汰后不回退到 404 地址（否则会触发重复回源），直接标为不可读。
      if (!serverVersions.value.has(order)) markThumbFailed(order)
    },
  })
  thumbBatch = { queue, versions, batch }
  return thumbBatch
}

// scheduleThumbs 在详情读回后按序排队：已有小图的交给 <img>，缺失的走串行回源。
function scheduleThumbs(): void {
  const images = detail.value?.images ?? []
  if (images.length === 0) return
  const batch = ensureBatch()
  for (const image of images) {
    if (image.status !== 'stored') continue
    if (image.thumb_url !== '') {
      serverVersions.value = new Map(serverVersions.value).set(image.sort_order, image.media_version)
      continue
    }
    if (!autoRebuildable(image)) {
      markPendingPreview(image.sort_order)
      continue
    }
    if (image.media_version !== '') batch.versions.set(image.sort_order, image.media_version)
    batch.queue.request(image.sort_order)
  }
}

// onThumbError 处理服务端小图地址 404：清除该版本的服务端登记与失效地址，
// 按「图集+媒体版本」的失败计数决定是否回源，避免 507 + 404 反复下载原件。
function onThumbError(image: { sort_order: number; media_version: string; mime_type: string; file_size: number }): void {
  if (image.sort_order <= 0) return
  const order = image.sort_order
  if (serverVersions.value.has(order)) {
    const m = new Map(serverVersions.value)
    m.delete(order)
    serverVersions.value = m
  }
  // 记住该序号服务端地址已失效，thumbSrc 不再回退到这个 404 地址触发重复错误。
  markThumbBroken(order)
  const local = localThumbs.value.get(order)
  if (local !== undefined && local.version === image.media_version) {
    markThumbFailed(order)
    return
  }
  if (!autoRebuildable(image)) {
    markPendingPreview(order)
    return
  }
  // 回存失败已达上限：不再回源，标为不可读。
  if (saveTracker.gaveUp(postId.value, order, image.media_version)) {
    markThumbFailed(order)
    return
  }
  const batch = ensureBatch()
  if (image.media_version !== '') batch.versions.set(order, image.media_version)
  batch.queue.request(order)
}

// thumbSrc 按「本地同版本小图 → 版本化服务端地址 → 详情自带地址」优先；失效地址与旧版本 blob 都不显示。
function thumbSrc(image: { sort_order: number; media_version: string; thumb_url: string }): string {
  const local = localThumbs.value.get(image.sort_order)
  if (local !== undefined && local.version === image.media_version) return local.url
  // 已知服务端地址失效、本地又无可用小图：不再回退到 404 地址。
  if (brokenThumbs.value.has(image.sort_order)) return ''
  const version = serverVersions.value.get(image.sort_order) ?? ''
  if (version !== '' && version === image.media_version) {
    return `/api/posts/${String(postId.value)}/media/${String(image.sort_order)}/thumb?v=${encodeURIComponent(version)}`
  }
  return image.thumb_url !== '' ? thumbUrl(image) : ''
}

function mediaPath(order: number): string {
  return `/api/posts/${postId.value}/media/${order}`
}

const lightboxImage = computed(() =>
  detail.value === null || lightbox.value === null
    ? null
    : detail.value.images.find((image) => image.sort_order === lightbox.value) ?? null,
)
const lightboxIsVideo = computed(() => (lightboxImage.value?.mime_type ?? '').startsWith('video/'))

const confirmDelete = ref(false)

let pollTimer: ReturnType<typeof setInterval> | null = null

const badge = computed(() =>
  detail.value === null ? { label: '', tone: 'idle' } : statusLabel(detail.value.status, detail.value.publish_state, detail.value.disabled),
)

const shareUrl = computed(() => (detail.value === null ? '' : postShareUrl(detail.value)))

// 分享文案与画廊抽屉同源：本机模板 + 同一套占位符渲染，整帖不可分享时一并禁用。
const shareText = computed(() => {
  const post = detail.value
  if (post === null || shareUrl.value === '') return ''
  return renderShareText(readShareTemplate(window.localStorage), {
    title: post.title,
    description: post.description,
    url: shareUrl.value,
    count: post.image_count,
    tags: post.tags,
    published_at: formatPublishedDate(post.published_at),
  })
})

// 四阶段口径复用任务页的同一份判定，动态分母也一致。
const stages = computed(() => (progress.value === null ? [] : taskStages(stageInputOf(stageInputOfSource()))))
const overall = computed(() =>
  stageOverall(stages.value, {
    publishIntent: progress.value?.publish_intent ?? '',
    publishState: progress.value?.publish_state ?? '',
    hasCompressRecord: progress.value === null ? true : progress.value.compressed_count !== null && progress.value.compressed_count !== undefined,
  }),
)

function stageInputOfSource() {
  const state = progress.value
  if (state === null) {
    return { image_count: 0, status: '', publish_state: '', control_state: '', received_count: 0, channel_count: 0, compressed_count: null }
  }
  const received = state.images.filter((image) => ['uploaded', 'stored', 'failed'].includes(image.status)).length
  return {
    image_count: state.image_count,
    status: state.status,
    publish_intent: state.publish_intent ?? '',
    publish_state: state.publish_state,
    control_state: state.control_state,
    received_count: received,
    channel_count: state.stored_count,
    compressed_count: state.compressed_count ?? null,
  }
}

// publishSettled 判断本次任务的发布是否已经结束：自动发布必须已发布成功，
// 手动发布的任务只要没有等待或失败就算结束，避免同步已满但发布未完成时提前隐藏。
const publishSettled = computed(() => {
  const state = progress.value
  if (state === null) return false
  if (state.publish_intent === 'auto') return state.publish_state === 'published'
  return state.publish_state === '' || state.publish_state === 'idle' || state.publish_state === 'published'
})

// showProgress 在任务未完成、或自动发布仍在等待/失败时保留进度卡。
const showProgress = computed(() => {
  const state = progress.value
  if (state === null) return false
  if (activeTask.value) return true
  return !(overall.value >= 100 && publishSettled.value)
})

// activeTask 判断是否还有正在跑的任务：同步中（publishing）也要继续轮询，
// 否则只在首帧看到 publishing，页面不会再读到已发布结果。
const activeTask = computed(() => {
  const state = progress.value
  if (state === null) return false
  return ['uploading', 'queued', 'publishing'].includes(state.status)
    || ['pending', 'publishing'].includes(state.publish_state)
})

function messageOf(cause: unknown): string {
  if (cause instanceof ApiError) return cause.message
  return '网络异常，请稍后重试'
}

// resetPostState 切帖时复位全部逐帖状态：失败标记、遮罩、弹层与本地小图都不带到下一帖。
// 同时自增 epoch，让旧帖晚到的详情、进度与缩略图回写全部作废。
function resetPostState(): void {
  epoch += 1
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  detail.value = null
  progress.value = null
  loading.value = true
  error.value = ''
  notice.value = ''
  editing.value = false
  confirmDelete.value = false
  form.value = { title: '', description: '', authorName: '', tagsText: '' }
  revealed.value = new Set()
  lightbox.value = null
  failedThumbs.value = new Set()
  pendingPreview.value = new Set()
  disposeThumbs()
}

async function load(): Promise<void> {
  const targetId = postId.value
  // 重新加载（含同帖刷新）都开启新批次：旧详情、旧进度与旧小图一并作废，
  // 拿到新 media_version 时不会继续显示上一版的 blob。
  disposeThumbs()
  failedThumbs.value = new Set()
  pendingPreview.value = new Set()
  const batch = beginBatch()
  loading.value = true
  error.value = ''
  try {
    const [detailResult, progressResult] = await Promise.all([
      fetchPostDetail(targetId),
      fetchProgress(targetId).catch(() => null),
    ])
    // 切帖或又发起新一轮加载：旧详情与进度都丢弃，避免地址与内容错位。
    if (!batchCurrent(batch)) return
    detail.value = detailResult
    progress.value = progressResult
    form.value = {
      title: detailResult.title,
      description: detailResult.description,
      authorName: detailResult.author_name,
      tagsText: detailResult.tags.join('，'),
    }
    syncPolling()
  } catch (cause) {
    if (!batchCurrent(batch)) return
    error.value = messageOf(cause)
    detail.value = null
    progress.value = null
  } finally {
    if (batchCurrent(batch)) {
      loading.value = false
      scheduleThumbs()
      followAnchor()
    }
  }
}

// followAnchor 让任务页「查看图集」带来的 #progress 在内容渲染后再定位：
// 首帧只有加载占位，进度卡或媒体区要等详情读回来才存在。
function followAnchor(): void {
  const raw = window.location.hash.replace(/^#/, '')
  if (raw !== 'progress' && raw !== 'media') return
  void nextTick(() => {
    document.getElementById(raw)?.scrollIntoView({ block: 'start' })
  })
}

// reloadProgress 同样按批令牌回写：旧帖晚到的轮询不会显示到新帖。
async function reloadProgress(): Promise<void> {
  const batch = activeBatch
  const result = await fetchProgress(batch.postId).catch(() => null)
  if (!batchCurrent(batch)) return
  progress.value = result
  syncPolling()
}

function syncPolling(): void {
  const need = !disposed && activeTask.value
  if (need && pollTimer === null) pollTimer = setInterval(() => void reloadProgress(), 2000)
  if (!need && pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

async function run(label: string, action: () => Promise<void>): Promise<void> {
  if (busy.value !== '') return
  busy.value = label
  error.value = ''
  notice.value = ''
  try {
    await action()
  } catch (cause) {
    error.value = messageOf(cause)
  } finally {
    busy.value = ''
  }
}

function startEdit(): void {
  editing.value = true
}

function cancelEdit(): void {
  editing.value = false
  if (detail.value !== null) {
    form.value = {
      title: detail.value.title,
      description: detail.value.description,
      authorName: detail.value.author_name,
      tagsText: detail.value.tags.join('，'),
    }
  }
}

async function saveMeta(): Promise<void> {
  await run('save', async () => {
    await updatePost(postId.value, {
      title: form.value.title.trim(),
      description: form.value.description.trim(),
      author_name: form.value.authorName.trim(),
      tags: splitTags(form.value.tagsText),
    })
    editing.value = false
    notice.value = '信息已保存'
    await load()
  })
}

async function toggleDisabled(): Promise<void> {
  if (detail.value === null) return
  await run('toggle', async () => {
    await setPostDisabled(postId.value, !detail.value?.disabled)
    notice.value = detail.value?.disabled === true ? '已恢复公开' : '已撤回发布'
    await load()
  })
}

async function removePost(): Promise<void> {
  await run('delete', async () => {
    await deletePost(postId.value)
    await router.replace({ name: 'home' })
  })
}

async function setCover(sortOrder: number): Promise<void> {
  await run('cover-' + String(sortOrder), async () => {
    await changeCover(postId.value, sortOrder)
    notice.value = '封面已更新'
    await load()
  })
}

// continuePublish 发布修改：把当前版本重新同步到 Telegraph，保留原首页链接，幂等复用已建路径。
async function continuePublish(): Promise<void> {
  await run('publish', async () => {
    await republishPost(postId.value)
    notice.value = '已发布修改'
    await load()
  })
}

// restorePrevPublish 发布修改失败后恢复上一版：用服务端快照还原公开路径/地址。
async function restorePrevPublish(): Promise<void> {
  await run('restore', async () => {
    await restorePublishPost(postId.value)
    notice.value = '已恢复上一版'
    await load()
  })
}

// 已发布编辑态：对待提交版本做逐图增删排序；应用/恢复/发布共用 busy 状态门禁。
const editingBundle = ref(false)
const editList = ref<{ itemKey: string; shortCode: string; file?: File }[]>([])
const bundleAddInput = ref<HTMLInputElement | null>(null)
function openBundleAdd(): void { bundleAddInput.value?.click() }
function onBundleAdd(event: Event): void {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  files.forEach((file, i) => {
    const key = `pub-${String(Date.now())}-${i}-${Math.random().toString(36).slice(2, 8)}`
    editList.value.push({ itemKey: key, shortCode: '（待上传）', file })
  })
}

async function startEditBundle(): Promise<void> {
  const current = detail.value
  if (current === null) return
  const byKey = new Map<string, string>()
  for (const image of current.images) {
    if (image.item_key !== undefined && image.item_key !== '') byKey.set(image.item_key, image.short_code)
  }
  // 优先从服务端读待提交版本：刷新/关页后也能重建编辑态，不再依赖当前标签页内存草稿。
  const draft = await getEditDraft(postId.value)
  if (draft !== null && draft.keys.length > 0) {
    editList.value = draft.keys.map((key) => ({ itemKey: key, shortCode: byKey.get(key) ?? '（待上传）' }))
  } else {
    editList.value = current.images.map((image) => ({ itemKey: image.item_key ?? '', shortCode: image.short_code }))
  }
  editingBundle.value = true
}

function cancelEditBundle(): void {
  editingBundle.value = false
  editList.value = []
}

function moveEdit(index: number, delta: number): void {
  const to = index + delta
  if (to < 0 || to >= editList.value.length) return
  const arr = [...editList.value]
  const tmp = arr[index]
  arr[index] = arr[to]
  arr[to] = tmp
  editList.value = arr
}

function removeEdit(index: number): void {
  editList.value = editList.value.filter((_, i) => i !== index)
}

async function publishBundle(): Promise<void> {
  if (editList.value.length === 0) {
    notice.value = '至少保留一张图片'
    return
  }
  const current = detail.value
  if (current === null) return
  const isPublished = current.publish_state === 'published'
  await run('publish', async () => {
    await saveEditDraft(postId.value, {
      title: current.title,
      description: current.description ?? '',
      author_name: current.author_name ?? '',
      tags: current.tags ?? [],
      keys: editList.value.map((item) => item.itemKey),
      cover_sort_order: current.cover_sort_order ?? 0,
    })
    if (isPublished) {
      // 先暂存新增媒体的 pending 行并补传完成，再切公开版本：避免切版本后完成态拒绝上传新增项。
      const staged = await stageEditDraft(postId.value)
      let order = 0
      for (const item of editList.value) {
        order += 1
        if (item.file !== undefined) {
          await uploadImage(postId.value, order, item.file, item.file.type || 'image/jpeg', staged.upload_round, undefined, item.itemKey)
        }
      }
      await applyEditDraft(postId.value)
      await republishPost(postId.value)
      notice.value = '已发布修改'
    } else {
      // 普通草稿：走清单保存路径（按 key 重排/增删，不切公开版本、不要求全部已存图），不涉及 Telegraph。
      const progress = await fetchProgress(postId.value)
      await reorderImages(postId.value, editList.value.map((item) => item.itemKey), current.cover_sort_order ?? 0, progress.upload_round)
      notice.value = '草稿已更新'
    }
    editingBundle.value = false
    await load()
  })
}

// pauseAndEdit 让上传/同步中的任务先安全收尾再允许修改（暂停后只补缺项）。
async function pauseAndEdit(): Promise<void> {
  await run('pause', async () => {
    await pauseTask(postId.value)
    notice.value = '已暂停，可修改后再继续上传'
    await load()
  })
}

// resumeWork 恢复暂停任务，服务端会递增上传轮次并只补缺失项。
async function resumeWork(): Promise<void> {
  await run('resume', async () => {
    await resumeTask(postId.value)
    notice.value = '已继续，只补缺失项'
    await load()
  })
}

async function refreshViews(): Promise<void> {
  await run('views', async () => {
    const result = await refreshPostViews(postId.value)
    if (detail.value !== null) {
      detail.value = { ...detail.value, views_count: result.views_count, views_updated_at: result.views_updated_at }
    }
    notice.value = result.cached ? '浏览量为缓存值' : '浏览量已刷新'
  })
}

async function copyShareText(): Promise<void> {
  if (shareText.value === '') return
  const ok = await copyText(shareText.value)
  notice.value = ok ? '分享文案已复制' : '分享文案复制失败，请手动选择'
}

async function copy(text: string, what: string): Promise<void> {
  if (text === '') return
  const ok = await copyText(text)
  notice.value = ok ? `${what}已复制` : `${what}复制失败，请手动选择`
}

function thumbUrl(image: { sort_order: number; media_version: string }): string {
  return thumbPath(postId.value, image.sort_order, image.media_version || String(image.sort_order))
}

function imageLink(image: { short_code: string; status: string }): string {
  if (detail.value === null) return ''
  return imageShareUrl(detail.value, image, detail.value.public_base_url)
}

// 防社死开启时先盖住缩略图，点一下只揭开这一张。
function masked(sortOrder: number): boolean {
  return blurEnabled.value && !revealed.value.has(sortOrder)
}

function reveal(sortOrder: number): void {
  if (!masked(sortOrder)) return
  revealed.value = new Set(revealed.value).add(sortOrder)
}

function toggleReveal(sortOrder: number): void {
  const next = new Set(revealed.value)
  if (next.has(sortOrder)) next.delete(sortOrder)
  else next.add(sortOrder)
  revealed.value = next
}

function openLightbox(sortOrder: number): void {
  if (masked(sortOrder)) {
    reveal(sortOrder)
    return
  }
  lightbox.value = sortOrder
}

watch(postId, () => { resetPostState(); void load() })

onMounted(() => {
  void load()
})

onBeforeUnmount(() => {
  disposed = true
  disposeThumbs()
  if (pollTimer !== null) clearInterval(pollTimer)
})
</script>

<template>
  <DraftView v-if="draftBound" embedded />
  <div v-else class="min-h-full">
    <AppHeader />

    <main class="mx-auto w-full max-w-[1240px] px-5 py-6">
      <div class="flex flex-wrap items-center gap-3">
        <router-link
          :to="{ name: 'home' }"
          class="inline-flex h-11 items-center gap-1.5 rounded-lg px-2 text-sm text-muted transition hover:bg-canvas hover:text-ink sm:h-9"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" class="h-4 w-4" aria-hidden="true">
            <path d="M15 6l-6 6 6 6" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          返回图集
        </router-link>
        <h1 class="min-w-0 flex-1 truncate text-xl font-semibold sm:text-2xl">{{ detail?.title ?? '图集详情' }}</h1>
        <span
          v-if="detail !== null"
          class="shrink-0 whitespace-nowrap rounded-md px-2.5 py-1 text-xs font-medium"
          :class="{
            'bg-accent-soft text-accent': badge.tone === 'ok',
            'bg-brand-soft text-brand-strong': badge.tone === 'progress',
            'bg-danger-soft text-danger': badge.tone === 'error',
            'bg-canvas text-muted': badge.tone === 'idle',
          }"
        >
          {{ badge.label }}
        </span>
      </div>

      <p v-if="error !== ''" class="mt-3 text-xs text-danger">{{ error }}</p>
      <p v-else-if="notice !== ''" class="mt-3 text-xs text-accent">{{ notice }}</p>

      <div v-if="loading" class="mt-6 rounded-xl border border-line bg-surface px-6 py-16 text-center text-sm text-muted">正在读取详情…</div>

      <div v-else-if="detail !== null" class="mt-5 grid gap-5 lg:grid-cols-[minmax(0,1fr)_312px]">
        <section class="min-w-0">
          <div v-if="detail !== null && detail.publish_state === 'published'" class="mb-3 flex flex-wrap items-center gap-2 rounded-xl bg-canvas px-3 py-2">
            <span class="text-xs text-muted">已发布：修改通过「继续更新」同步到 Telegraph（保留原首页链接），失败可「恢复上一版」</span>
            <button type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="startEditBundle">编辑图集</button>
            <button type="button" class="inline-flex h-9 items-center rounded-lg bg-brand px-3 text-xs font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60" :disabled="busy !== ''" @click="continuePublish">继续更新</button>
            <button type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="restorePrevPublish">恢复上一版</button>
          </div>
          <div v-if="detail !== null && detail.status === 'uploading' && !editingBundle" class="mb-3 flex flex-wrap items-center gap-2 rounded-xl bg-canvas px-3 py-2">
            <span class="text-xs text-muted">草稿：可编辑增删排序并保存（从服务端待提交版本重建，刷新/关页可恢复）</span>
            <button type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="startEditBundle">编辑图集</button>
          </div>
          <div v-if="editingBundle && detail !== null" class="mb-3 rounded-xl bg-canvas p-3">
            <p class="text-xs text-muted">编辑待提交版本：逐图删除/排序，发布修改后才切为公开版本（不影响访客当前所见）</p>
            <ul class="mt-2 space-y-1">
              <li v-for="(item, index) in editList" :key="item.itemKey" class="flex items-center gap-2 text-sm">
                <span class="tnum w-6 shrink-0 text-muted">{{ index + 1 }}</span>
                <code class="min-w-0 flex-1 truncate text-xs text-muted">{{ item.shortCode }}</code>
                <button type="button" class="h-8 rounded-md border border-line px-2 text-xs disabled:opacity-40" :disabled="busy !== '' || index === 0" @click="moveEdit(index, -1)">上移</button>
                <button type="button" class="h-8 rounded-md border border-line px-2 text-xs disabled:opacity-40" :disabled="busy !== '' || index === editList.length - 1" @click="moveEdit(index, 1)">下移</button>
                <button type="button" class="h-8 rounded-md border border-danger/40 px-2 text-xs text-danger disabled:opacity-40" :disabled="busy !== ''" @click="removeEdit(index)">删除</button>
              </li>
            </ul>
            <div class="mt-2 flex flex-wrap gap-2">
              <button type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="openBundleAdd">追加图片</button>
              <input ref="bundleAddInput" type="file" accept="image/*" multiple class="hidden" @change="onBundleAdd" />
              <button type="button" class="inline-flex h-9 items-center rounded-lg bg-brand px-3 text-xs font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60" :disabled="busy !== ''" @click="publishBundle">发布修改</button>
              <button type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="cancelEditBundle">取消</button>
            </div>
          </div>
          <div v-if="showProgress" id="progress" class="mb-4 rounded-2xl bg-surface p-4 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <p class="text-sm font-medium">进度</p>
              <p class="tnum text-xs text-muted">总进度 {{ overall }}%</p>
            </div>
            <TaskStageBar v-if="stages.length > 0" class="mt-3" :stages="stages" />
            <p class="mt-2 text-xs text-muted">{{ stages.length > 0 ? stageSummary(stages) : '暂时读不到进度，稍后再看' }}</p>
            <p v-if="progress !== null && progress.publish_intent === 'auto' && progress.publish_state !== 'published' && progress.publish_state !== 'publishing' && progress.publish_state !== 'pending'" class="mt-1 text-xs text-muted">
              自动发布尚未完成{{ progress.publish_error ? '：' + progress.publish_error : '，完成后进度卡会消失' }}
            </p>
            <div v-if="progress !== null && ['uploading', 'queued', 'publishing'].includes(progress.status)" class="mt-2 flex flex-wrap items-center gap-2">
              <button v-if="progress.control_state !== 'paused'" type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== ''" @click="pauseAndEdit">暂停并修改</button>
              <button v-else type="button" class="inline-flex h-9 items-center rounded-lg bg-brand px-3 text-xs font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60" :disabled="busy !== ''" @click="resumeWork">继续上传</button>
              <p class="text-[11px] text-muted">上传/同步中先暂停再修改；已产生 Telegraph 页面时内容锁定，发布修改后才更新公开内容。</p>
            </div>
          </div>

          <div :id="showProgress ? 'media' : 'progress'" class="rounded-2xl bg-surface p-3 shadow-[0_1px_0_0_rgba(27,26,23,0.05)] sm:p-4">
            <div class="flex flex-wrap items-center justify-between gap-2 pb-3">
              <p class="text-sm font-medium">媒体 <span class="tnum text-xs text-muted">{{ detail.images.length }} 张</span></p>
              <p class="text-xs text-muted">点图预览，长按或点眼睛可单张揭开</p>
            </div>
            <ul class="grid grid-cols-2 gap-2.5 sm:grid-cols-3 xl:grid-cols-4">
              <li v-for="image in detail.images" :key="image.sort_order" class="min-w-0">
                <div class="group relative overflow-hidden rounded-lg border border-line bg-canvas">
                  <button type="button" class="relative block aspect-[3/2] w-full sm:aspect-[4/3]" :aria-label="`预览第 ${image.sort_order} 张`" @click="openLightbox(image.sort_order)">
                    <img
                      v-if="thumbSrc(image) !== '' && !failedThumbs.has(image.sort_order)"
                      :src="thumbSrc(image)"
                      :alt="`第 ${image.sort_order} 张`"
                      class="h-full w-full object-cover transition"
                      :class="masked(image.sort_order) ? 'scale-105 blur-xl' : 'blur-0'"
                      loading="lazy"
                      @error="onThumbError(image)"
                    />
                    <span
                      v-else-if="failedThumbs.has(image.sort_order)"
                      class="flex h-full w-full flex-col items-center justify-center gap-1 bg-canvas px-2 text-center text-[11px] leading-tight text-muted"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-5 w-5" aria-hidden="true">
                        <rect x="3" y="4" width="18" height="16" rx="2" />
                        <path d="m3 16 4.5-4.5L12 16l3-3 6 6" stroke-linecap="round" stroke-linejoin="round" />
                        <circle cx="8.5" cy="8.5" r="1.3" />
                      </svg>
                      第 {{ image.sort_order }} 张暂不可读
                    </span>
                    <span
                      v-else-if="pendingPreview.has(image.sort_order)"
                      class="flex h-full w-full flex-col items-center justify-center gap-1 bg-canvas px-2 text-center text-[11px] leading-tight text-muted"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-5 w-5" aria-hidden="true">
                        <path d="M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12 18 17.5 12 17.5 2.5 12 2.5 12Z" stroke-linecap="round" />
                        <circle cx="12" cy="12" r="2.6" />
                      </svg>
                      第 {{ image.sort_order }} 张 · 点开查看
                    </span>
                    <span
                      v-else
                      class="flex h-full w-full items-center justify-center bg-canvas px-2 text-center text-[11px] leading-tight text-muted"
                    >
                      第 {{ image.sort_order }} 张生成中…
                    </span>
                    <span v-if="masked(image.sort_order)" class="absolute inset-0 flex items-center justify-center bg-ink/10 text-ink/70">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-6 w-6" aria-hidden="true">
                        <path d="M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12 18 17.5 12 17.5 2.5 12 2.5 12Z" stroke-linecap="round" />
                        <circle cx="12" cy="12" r="2.6" />
                      </svg>
                    </span>
                    <span v-if="detail.cover_sort_order === image.sort_order" class="absolute left-1.5 top-1.5 rounded bg-brand px-1.5 py-0.5 text-[10px] font-medium text-brand-ink">封面</span>
                  </button>
                  <div class="flex min-h-11 items-center justify-between gap-1 border-t border-line/70 px-1.5 sm:min-h-0 sm:px-2 sm:py-1">
                    <span class="tnum text-[11px] text-muted">#{{ image.sort_order }}</span>
                    <div class="flex items-center gap-0.5">
                      <button type="button" class="inline-flex h-11 w-9 shrink-0 items-center justify-center rounded-md text-muted transition hover:bg-canvas hover:text-ink sm:h-7 sm:w-7" :aria-label="`揭开第 ${image.sort_order} 张`" @click="toggleReveal(image.sort_order)">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-4 w-4" aria-hidden="true">
                          <path d="M2.5 12S6 6.5 12 6.5 21.5 12 21.5 12 18 17.5 12 17.5 2.5 12 2.5 12Z" stroke-linecap="round" />
                          <circle cx="12" cy="12" r="2.6" />
                        </svg>
                      </button>
                      <button type="button" class="inline-flex h-11 w-9 shrink-0 items-center justify-center rounded-md text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-40 sm:h-7 sm:w-7" :disabled="imageLink(image) === ''" :aria-label="`复制第 ${image.sort_order} 张链接`" @click="copy(imageLink(image), '单图链接')">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" class="h-4 w-4" aria-hidden="true">
                          <rect x="9" y="9" width="11" height="11" rx="2" />
                          <path d="M5 15V6a2 2 0 0 1 2-2h8" stroke-linecap="round" />
                        </svg>
                      </button>
                      <button type="button" class="inline-flex h-11 shrink-0 items-center whitespace-nowrap rounded-md px-1 text-[11px] text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-40 sm:h-7 sm:px-1.5" :disabled="image.status !== 'stored' || busy !== ''" @click="setCover(image.sort_order)">
                        设为封面
                      </button>
                    </div>
                  </div>
                </div>
              </li>
            </ul>
            <p v-if="detail.images.length === 0" class="py-10 text-center text-sm text-muted">这条图集还没有图片</p>
          </div>

        </section>

        <aside class="min-w-0 lg:sticky lg:top-20 lg:self-start">
          <div class="rounded-2xl bg-surface p-4 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
            <div class="flex items-center justify-between gap-2">
              <p class="text-sm font-medium">信息</p>
              <button v-if="!editing" type="button" class="inline-flex h-9 items-center rounded-lg border border-line px-2.5 text-xs text-muted transition hover:bg-canvas hover:text-ink" @click="startEdit">编辑</button>
            </div>

            <template v-if="!editing">
              <dl class="mt-3 grid min-w-0 grid-cols-2 gap-2">
                <div class="rounded-xl bg-canvas px-3 py-2">
                  <dt class="text-[11px] text-muted">张数</dt>
                  <dd class="mt-0.5 tnum text-sm">{{ detail.image_count }}</dd>
                </div>
                <div class="rounded-xl bg-canvas px-3 py-2">
                  <dt class="text-[11px] text-muted">画质</dt>
                  <dd class="mt-0.5 text-sm">{{ detailUploadModeLabel(detail.upload_mode) }}</dd>
                </div>
                <div class="rounded-xl bg-canvas px-3 py-2">
                  <dt class="text-[11px] text-muted">浏览量</dt>
                  <dd class="mt-0.5 flex items-center justify-between gap-1">
                    <span class="tnum text-sm">{{ detail.views_count }}</span>
                    <button
                      type="button"
                      class="-m-2 inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-lg text-muted transition hover:bg-surface hover:text-ink disabled:opacity-50 sm:m-0 sm:h-7 sm:w-7"
                      :disabled="busy !== ''"
                      aria-label="刷新浏览量"
                      title="刷新浏览量"
                      @click="refreshViews"
                    >
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" class="h-4 w-4" :class="busy === 'views' ? 'animate-spin' : ''" aria-hidden="true">
                        <path d="M20 11a8 8 0 1 0-2.3 6.3" stroke-linecap="round" />
                        <path d="M20 5v6h-6" stroke-linecap="round" stroke-linejoin="round" />
                      </svg>
                    </button>
                  </dd>
                </div>
                <div class="rounded-xl bg-canvas px-3 py-2">
                  <dt class="text-[11px] text-muted">发布</dt>
                  <dd class="mt-0.5 text-sm">{{ formatPublishedAt(detail.published_at) || '未发布' }}</dd>
                </div>
              </dl>

              <dl class="mt-3 space-y-2 text-sm">
                <div class="flex items-start justify-between gap-3"><dt class="shrink-0 text-xs text-muted">创建</dt><dd class="text-right">{{ formatPublishedAt(detail.created_at) }}</dd></div>
                <div class="flex items-start justify-between gap-3"><dt class="shrink-0 text-xs text-muted">作者</dt><dd class="text-right">{{ detail.author_name === '' ? '—' : detail.author_name }}</dd></div>
                <div class="border-t border-line/70 pt-2">
                  <dt class="text-xs text-muted">标签</dt>
                  <dd class="mt-1 flex flex-wrap gap-1">
                    <span v-for="tag in detail.tags" :key="tag" class="rounded-md bg-canvas px-1.5 py-0.5 text-xs text-muted">#{{ tag }}</span>
                    <span v-if="detail.tags.length === 0" class="text-xs text-muted">无</span>
                  </dd>
                </div>
                <div class="border-t border-line/70 pt-2">
                  <dt class="text-xs text-muted">说明</dt>
                  <dd class="mt-1 min-w-0 [overflow-wrap:anywhere] break-words whitespace-pre-wrap text-xs leading-relaxed">
                    {{ detail.description === '' ? '暂无说明' : detail.description }}
                  </dd>
                </div>
              </dl>
            </template>

            <form v-else class="mt-3 space-y-2.5" @submit.prevent="saveMeta">
              <label class="block"><span class="text-xs text-muted">标题</span>
                <input v-model="form.title" class="mt-1 h-10 w-full rounded-lg border border-line bg-canvas px-3 text-sm outline-none focus:border-line-control" maxlength="120" />
              </label>
              <label class="block"><span class="text-xs text-muted">作者</span>
                <input v-model="form.authorName" class="mt-1 h-10 w-full rounded-lg border border-line bg-canvas px-3 text-sm outline-none focus:border-line-control" maxlength="40" />
              </label>
              <label class="block"><span class="text-xs text-muted">标签（用逗号分隔）</span>
                <input v-model="form.tagsText" class="mt-1 h-10 w-full rounded-lg border border-line bg-canvas px-3 text-sm outline-none focus:border-line-control" />
              </label>
              <label class="block"><span class="text-xs text-muted">说明</span>
                <textarea v-model="form.description" rows="4" class="mt-1 w-full rounded-lg border border-line bg-canvas px-3 py-2 text-sm outline-none focus:border-line-control"></textarea>
              </label>
              <div class="flex items-center gap-2 pt-1">
                <button type="submit" class="inline-flex h-10 items-center rounded-lg bg-brand px-3 text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60" :disabled="busy !== ''">保存更改</button>
                <button type="button" class="inline-flex h-10 items-center rounded-lg border border-line px-3 text-sm text-muted transition hover:bg-canvas hover:text-ink" @click="cancelEdit">放弃</button>
              </div>
            </form>
          </div>

          <div class="mt-3 rounded-2xl bg-surface p-4 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
            <p class="text-sm font-medium">分享</p>
            <div class="mt-2 flex items-center gap-2">
              <input :value="shareUrl === '' ? '尚未发布，暂无公开链接' : shareUrl" readonly class="h-9 min-w-0 flex-1 rounded-lg border border-line bg-canvas px-2.5 text-xs text-muted outline-none" aria-label="公开地址" />
              <button type="button" class="inline-flex h-9 shrink-0 items-center rounded-lg border border-line px-2.5 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-40" :disabled="shareUrl === ''" @click="copy(shareUrl, '分享链接')">复制地址</button>
            </div>
            <button
              type="button"
              class="mt-2 inline-flex h-9 w-full items-center justify-center rounded-lg bg-brand-soft px-3 text-xs font-medium text-brand-strong transition hover:brightness-95 disabled:opacity-40"
              :disabled="shareText === ''"
              @click="copyShareText"
            >
              复制分享文案
            </button>
            <p class="mt-1.5 text-[11px] leading-relaxed text-muted">{{ shareUrl === '' ? '发布完成、公开且未撤回后才能复制地址与文案。' : '文案按本机分享模板生成。' }}</p>
            <ul v-if="detail.telegraph_urls.length > 1" class="mt-2 space-y-1">
              <li v-for="(url, index) in detail.telegraph_urls" :key="url" class="flex items-center gap-2 text-xs text-muted">
                <span class="tnum shrink-0">第 {{ index + 1 }} 页</span>
                <span class="min-w-0 flex-1 truncate">{{ url }}</span>
                <button type="button" class="shrink-0 text-xs text-brand-strong hover:underline" @click="copy(url, '分页链接')">复制</button>
              </li>
            </ul>
          </div>

          <div class="mt-3 rounded-2xl bg-surface p-4 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
            <p class="text-sm font-medium">管理</p>
            <div class="mt-2 grid grid-cols-2 gap-2">
              <button type="button" class="inline-flex h-9 items-center justify-center rounded-lg border border-line px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-60" :disabled="busy !== '' || detail.pending_delete" @click="toggleDisabled">
                {{ detail.disabled ? '恢复公开' : '撤回发布' }}
              </button>
              <button type="button" class="inline-flex h-9 items-center justify-center rounded-lg border border-danger/40 px-3 text-xs font-medium text-danger transition hover:bg-danger-soft disabled:opacity-60" :disabled="busy !== ''" @click="confirmDelete = true">永久删除</button>
            </div>
          </div>
        </aside>
      </div>

      <div v-if="confirmDelete" class="fixed inset-0 z-40 flex items-center justify-center bg-ink/40 p-4" role="dialog" aria-modal="true" aria-label="确认永久删除">
        <div class="w-full max-w-sm rounded-xl border border-line bg-surface p-5">
          <p class="text-sm font-semibold">永久删除这条图集？</p>
          <p class="mt-2 text-xs text-muted">远端页面会先清空，成功后才移除本地记录，删除后无法恢复。</p>
          <div class="mt-4 flex justify-end gap-2">
            <button type="button" class="inline-flex h-10 items-center rounded-lg border border-line px-3 text-sm text-muted transition hover:bg-canvas hover:text-ink" @click="confirmDelete = false">取消</button>
            <button type="button" class="inline-flex h-10 items-center rounded-lg bg-danger px-3 text-sm font-medium text-white transition disabled:opacity-60" :disabled="busy !== ''" @click="removePost">确认删除</button>
          </div>
        </div>
      </div>

      <div v-if="lightbox !== null" class="fixed inset-0 z-40 flex items-center justify-center bg-ink/70 p-4" role="dialog" aria-modal="true" aria-label="媒体预览" @click.self="lightbox = null">
        <video
          v-if="lightboxIsVideo"
          :src="mediaPath(lightbox)"
          controls
          autoplay
          playsinline
          class="max-h-[86vh] max-w-full rounded-lg bg-ink object-contain"
        />
        <img v-else :src="mediaPath(lightbox)" :alt="`第 ${String(lightbox)} 张`" class="max-h-[86vh] max-w-full rounded-lg object-contain" />
        <button type="button" class="absolute right-4 top-4 inline-flex h-10 w-10 items-center justify-center rounded-lg bg-surface text-ink" aria-label="关闭预览" @click="lightbox = null">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" class="h-4 w-4" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" /></svg>
        </button>
      </div>
    </main>
  </div>
</template>

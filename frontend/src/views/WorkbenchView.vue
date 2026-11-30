<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import AppHeader from '../components/AppHeader.vue'
import BackToTop from '../components/BackToTop.vue'
import DropZone from '../components/workbench/DropZone.vue'
import ImageGrid from '../components/workbench/ImageGrid.vue'
import ModeSwitch from '../components/workbench/ModeSwitch.vue'
import MetaPanel from '../components/workbench/MetaPanel.vue'
import TaskProgressCard from '../components/tasks/TaskProgressCard.vue'
import {
  commitPost,
  createPost,
  fetchProgress,
  pauseTask,
  publishPost,
  resumeTask,
  retryPost,
  stopTask,
  uploadImage,
  uploadThumb,
  type ServerProgress,
} from '../api/posts.ts'
import { ApiError } from '../api/client.ts'
import { makeCover } from '../utils/cover.ts'
import { changeCover } from '../api/posts.ts'
import { THUMB_MAX_PIXELS, renderThumb } from '../utils/thumbs.ts'
import { LocalThumbScheduler } from '../utils/local-thumbs.ts'
import { LocalCompressScheduler } from '../utils/local-compress.ts'
import { createSerialQueue } from '../utils/serial.ts'
import { blurEnabled } from '../utils/blur.ts'
import {
  MAX_IMAGE_COUNT,
  extensionOf,
  baseName,
  formatBytes,
  isVideoName,
  limitForMode,
  mimeForName,
  type UploadMode,
} from '../utils/image.ts'
import {
  AUTO_COMPRESS_STORAGE_KEY,
  COMPRESS_TARGET_BYTES,
  COMPRESS_TARGET_DOCUMENT,
  DOCUMENT_LIMIT_BYTES,
  MAX_VIDEO_BYTES,
  PHOTO_LIMIT_BYTES,
  checkImportFile,
  compressFallback,
  compressImage,
  compressionGate,
  compressionSummary,
  evaluateMedia,
  extractVideoMeta,
  isAnimatedImage,
  keepOriginalAfterCompress,
  readAutoCompress,
  readImageSize,
  photoDimensionProblem,
  saveAutoCompress,
  selectionSummary,
  type CompressResult,
  type MediaEvaluation,
  type SelectionTally,
} from '../utils/media.ts'
import { isMetaFileName, pickMetaFileIndex, prefillFromMeta, type PostMeta } from '../utils/meta.ts'
import { sortByNaturalName } from '../utils/natural.ts'
import { isActiveStatus, publishActive } from '../utils/progress.ts'
import { stageSummary, taskStages } from '../utils/stages.ts'
import {
  browserStorage,
  clearTask,
  loadTask,
  loadTaskFor,
  updateSnapshotStrategy,
  matchSnapshotFiles,
  saveTask,
  type SnapshotFile,
  type StorageLike,
  type TaskSnapshot,
} from '../utils/task-store.ts'
import { stopAndDeletePost } from '../utils/stop-task.ts'
import { acceptedCount, initialStatuses, planUploadsByKey, type UploadStatus, runUploadPool } from '../utils/upload.ts'
import { effectiveUploadConcurrency, readUploadConcurrency } from '../utils/upload-pref.ts'
import { DEFAULT_META_FILENAMES } from '../utils/zip.ts'
import { cancelArchive, disposeArchiveWorker, imageBlob, unpackArchive } from '../utils/zip-client.ts'
import { fetchSettings } from '../api/settings.ts'
import { useRouter } from 'vue-router'
import { draftState, startDraft } from '../stores/draft.ts'
import {
  canLeaveResume,
  fallbackDefaults,
  loadWorkbenchInitialization,
  type WorkbenchDefaults,
} from '../utils/workbench-init.ts'
import {
  appendSelection,
  assignSortOrders,
  createId,
  discardBlocked,
  quotaUsed,
  moveItem,
  planUploadQueue,
  removeItem,
  freezeSubmitStrategy,
  selectCover,
  sortByName,
  submitBlocked,
  totalBytes,
  validatePublishInput,
  type WorkbenchTile,
} from '../utils/workbench.ts'

// 上传阶段：只有收尾后按钮才会重新可用。
import type { WorkbenchPhase } from '../utils/workbench.ts'

type Phase = WorkbenchPhase

const storage: StorageLike | null = browserStorage()
const route = useRoute()
// initSeq 给每次路由初始化编号：旧响应晚到时直接丢弃，不覆盖当前页面。
let initSeq = 0

const mode = ref<UploadMode>('photo')
// 自动压缩默认开启，选择会记住；只影响草稿，续传沿用建任务时的策略。
const autoCompress = ref(readAutoCompress(storage))
// 设置页保存的说明文件名与解析方式；读取失败时沿用内置默认值。
const metaNames = ref<string[]>([...DEFAULT_META_FILENAMES])
const metaParseMode = ref<'first-line' | 'key-value'>('first-line')
// rules 是本次工作台使用的默认规则；ready 之前文件入口保持关闭。
const rules = ref<WorkbenchDefaults>(fallbackDefaults())
const ready = ref(false)
let modeTouched = false
const tiles = ref<WorkbenchTile[]>([])
const coverId = ref('')
const working = ref(false)
// 提交锁覆盖「压缩 + 建任务 + 上传」整段，阻止双击与中途换策略。
const submitting = ref(false)
// publishAuto 决定主按钮的意图：自动发布或只存图集，默认按推荐自动发布。
const publishAuto = ref(true)
const primaryLabel = computed(() => (publishAuto.value ? '上传并发布' : '仅存图'))
const message = ref('')
const metaText = ref('')
const metaSource = ref('')
const coverPreview = ref('')
const coverDataUrl = ref('')
const coverBytes = ref(0)
// resumeUnsafe 表示当前是按任务编号打开、但本机没有该任务的可信文件清单。
// 此时只允许查看进度与控制，禁止选图、换序与补传。
const resumeUnsafe = ref(false)
// uploadAbort 结束本轮在途上传：暂停或停止任务时立即取消。
let uploadAbort: AbortController | null = null
const draft = ref<PostMeta>({ title: '', description: '', tags: [], author: '' })
const postId = ref(0)
const phase = ref<Phase>('idle')
const statuses = ref<Record<number, UploadStatus>>({})
const snapshot = ref<TaskSnapshot | null>(null)
// resumableHint 是本机存在可续传任务时的轻提示，只在空态展示，不阻断拖入。
const resumableHint = ref<TaskSnapshot | null>(null)
// 发布意图只按本次提交的局部参数下传，被拦下的提交不会改写上一轮的选择。
// compressDone 是本轮压缩已处理的项数，建任务时随请求上报，四阶段的第一段据此展示。
const compressDone = ref<number | null>(null)
const serverProgress = ref<ServerProgress | null>(null)
const retrying = ref(false)
const publishing = ref(false)
const pollIntervalMs = 2000
let pollTimer: number | undefined
// 视频预览：只在点击时创建对象 URL，关闭后立刻释放。
const previewTile = ref<WorkbenchTile | null>(null)
const previewUrl = ref('')
// 防社死模糊：封面预览与视频预览默认模糊，点按临时揭开，重新开启开关时复位。
const coverRevealed = ref(false)
const previewRevealed = ref(false)
const coverBlurred = computed(() => blurEnabled.value && !coverRevealed.value)
const previewBlurred = computed(() => blurEnabled.value && !previewRevealed.value)

// 开关重新开启的瞬间把两处临时揭开记录一起复位，避免切页后“漏光”。
watch(blurEnabled, (on) => {
  if (!on) return
  coverRevealed.value = false
  previewRevealed.value = false
})

function openPreview(id: string): void {
  const tile = tiles.value.find((item) => item.id === id)
  if (!tile || tile.kind !== 'video') return
  closePreview()
  previewTile.value = tile
  previewRevealed.value = false
  previewUrl.value = URL.createObjectURL(tile.blob)
}

function closePreview(): void {
  if (previewUrl.value !== '') URL.revokeObjectURL(previewUrl.value)
  previewUrl.value = ''
  previewTile.value = null
}

const imageCount = computed(() => tiles.value.length)
const totalSize = computed(() => totalBytes(tiles.value))
const coverTile = computed(() => tiles.value.find((tile) => tile.id === coverId.value))
const uploadedCount = computed(() => acceptedCount(statuses.value))
const busy = computed(() => discardBlocked(phase.value) || submitting.value)
const finished = computed(() => serverProgress.value?.status === 'completed')
// resuming 表示当前选中的文件与上次任务完全一致，可以直接补传。
const resuming = computed(() => {
  if (resumeUnsafe.value) return false
  if (postId.value > 0) {
    const current = snapshot.value
    if (!current) return false
    const local: SnapshotFile[] = snapshotFiles()
    return !('error' in matchSnapshotFiles(current.files, local))
  }
  const saved = snapshot.value
  if (!saved || tiles.value.length === 0) return false
  const local: SnapshotFile[] = snapshotFiles()
  return !('error' in matchSnapshotFiles(saved.files, local))
})
// 续传时沿用旧任务元数据，文件与任务不匹配时解锁，允许重新选择或放弃。
const locked = computed(
  () => resumeUnsafe.value || busy.value || (postId.value > 0 && tiles.value.length > 0 && resuming.value),
)
// 封面只跟压缩/建任务阶段互斥；上传开始后仍可更换封面。
const coverLocked = computed(() => submitting.value && phase.value !== 'uploading')
const viewingTask = computed(() => snapshot.value !== null && tiles.value.length === 0)
// receivedCount 与服务端口径一致：上传、入库与存频道失败都算服务端收到过。
const receivedCount = computed(() => {
  const progress = serverProgress.value
  if (progress === null) return uploadedCount.value
  let received = 0
  for (const image of progress.images) {
    if (image.status === 'uploaded' || image.status === 'stored' || image.status === 'failed') received += 1
  }
  return received
})

const channelCount = computed(() => {
  const progress = serverProgress.value
  if (progress !== null) return progress.stored_count
  let stored = 0
  for (const status of Object.values(statuses.value)) {
    if (status === 'stored') stored += 1
  }
  return stored
})

// stages 是四阶段唯一的数据来源：有服务端进度用它，否则用本轮的压缩与上传状态。
const stages = computed(() =>
  taskStages({
    imageCount: imageCount.value,
    // 草稿还没压缩时给 0（显示「等待」）；只有旧任务缺记录才给 null（显示「未记录」）。
    compressedCount: serverProgress.value
      ? serverProgress.value.compressed_count ?? null
      : compressDone.value ?? 0,
    receivedCount: receivedCount.value,
    channelCount: channelCount.value,
    publishState: serverProgress.value?.publish_state ?? 'idle',
    controlState: serverProgress.value?.control_state ?? 'running',
    status: serverProgress.value?.status ?? (phase.value === 'uploading' ? 'uploading' : phase.value === 'failed' ? 'failed' : 'idle'),
  }),
)

// showStages 只在压缩/提交开始后或已存在任务时显示进度卡，未开始时整块不占高度。
const showStages = computed(
  () => serverProgress.value !== null || phase.value !== 'idle' || submitting.value || compressDone.value !== null,
)

// newDraft 表示还没建任务：只有这种状态才需要选择发布意图。
const newDraft = computed(() => postId.value === 0 && serverProgress.value === null)

// submitLabel 按当前状态给出主按钮文案；新草稿默认「提交并发布」。
const submitLabel = computed(() => {
  if (busy.value) return '正在上传…'
  if (finished.value) return '已存入频道'
  if (serverProgress.value?.status === 'uploading') return '继续上传'
  return newDraft.value ? '提交并发布' : '提交存图'
})

// progressText 是右栏与移动底栏的一行概况，明细只在阶段条里呈现。
const progressText = computed(() => {
  if (phase.value === 'idle' && serverProgress.value === null) return ''
  return stageSummary(stages.value)
})

function onPreviewKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') closePreview()
}

// thumbQueue 让逐图小图串行生成：上传虽两路并行，解码仍只排一队，
// 避免同时把两张原图展开进内存，低配机器不会被解码峰值顶爆。
const thumbQueue = createSerialQueue()

// queueThumbQuietly 把一次生成排进串行队列，失败不会打断后续项。
function queueThumbQuietly(postId: number, sortOrder: number, tile: WorkbenchTile, version: string): void {
  void thumbQueue.push(() => storeThumbQuietly(postId, sortOrder, tile, version))
}

// storeThumbQuietly 在上传成功后顺手生成 512px 小图并回存；
// 任何失败都只当作缓存缺失，不影响存图与发布。
async function storeThumbQuietly(
  postId: number,
  sortOrder: number,
  tile: WorkbenchTile,
  version: string,
): Promise<void> {
  if (version === '') return
  try {
    // 复用导入时生成的小图；没有时才补一次解码。
    let thumb = tile.thumbBlob
    if (thumb === undefined) {
      const source = tile.kind === 'video' ? tile.posterBlob : tile.blob
      if (source === undefined) return
      thumb = await renderThumb(source, THUMB_MAX_PIXELS)
    }
    await uploadThumb(postId, sortOrder, version, thumb)
  } catch {
    // 留待打开抽屉时按需补齐
  }
}

onMounted(() => {
  window.addEventListener('keydown', onPreviewKeydown)
  void applyRoute(resumeIdFromRoute())
})

// 同页切换 ?resume=<id> 不会重新挂载组件，这里跟着路由重新初始化。
watch(
  () => route.query.resume,
  () => {
    if (route.name !== 'workbench') return
    void applyRoute(resumeIdFromRoute())
  },
)

// resumeIdFromRoute 只认正整数编号，其余一律按新建处理。
function resumeIdFromRoute(): number {
  const raw = Number(route.query.resume ?? '')
  return Number.isInteger(raw) && raw > 0 ? raw : 0
}

// resetForRoute 在进入另一个初始化之前清掉上一个页面的状态，
// 避免旧任务的文件、进度与轮询带到新路由上。
function resetForRoute(): void {
  stopPolling()
  // 切页或重新初始化时取消进行中的解压与上传，旧任务的在途请求不再继续。
  if (uploadAbort !== null) {
    uploadAbort.abort()
    uploadAbort = null
  }
  cancelArchive()
  closePreview()
  localThumbs.reset()
  localCompress.reset()
  releaseTiles(tiles.value)
  tiles.value = []
  coverId.value = ''
  invalidateCover()
  statuses.value = {}
  serverProgress.value = null
  snapshot.value = null
  resumableHint.value = null
  postId.value = 0
  phase.value = 'idle'
  resumeUnsafe.value = false
  compressDone.value = null
  metaText.value = ''
  metaSource.value = ''
  draft.value = { title: '', description: '', tags: [], author: '' }
  message.value = ''
  modeTouched = false
  // 只清本页展示，不动本机快照：离开或重新进入续传时提示还能回来。
  resetProgressView()
}

// applyRoute 先把设置与续传进度读完再开放文件入口，
// 避免用户先拖入 ZIP 或先重选原图时用到还没确定的规则。
async function applyRoute(targetID: number): Promise<void> {
  const seq = (initSeq += 1)
  ready.value = false
  resetForRoute()
  // 只有显式带 ?resume=<id> 才进入续传；默认保持干净新建态，不被上次任务阻断。
  const saved = targetID > 0 ? loadTaskFor(storage, targetID) : null
  if (saved) snapshot.value = saved
  // 本机有可续传任务时只给一条非阻断提示，不改变新建入口。
  resumableHint.value = targetID > 0 ? null : loadTask(storage)
  const init = await loadWorkbenchInitialization({
    loadSettings: fetchSettings,
    loadProgress: fetchProgress,
    snapshot: saved,
  })
  // 旧响应晚到时丢弃：期间可能已经切到另一个路由。
  if (seq !== initSeq) return
  rules.value = init.defaults
  metaNames.value = init.defaults.metaNames
  metaParseMode.value = init.defaults.parseMode
  if (init.resumeMode !== null) {
    mode.value = init.resumeMode
    modeTouched = true
  } else if (!modeTouched) {
    mode.value = init.defaults.defaultMode
  }
  if (saved && init.progress !== null) {
    hydrate(saved, init.progress)
  } else if (saved && init.progressMissing) {
    // 服务端明确回答该任务不存在时才丢弃快照，并保留其余可续传任务的提示。
    clearTask(storage, saved.postId)
    snapshot.value = null
    resetToDefaultMode()
    message.value = '上次任务已不存在，本机续传记录已清除'
    resumableHint.value = targetID > 0 ? null : loadTask(storage)
  } else if (saved) {
    // 网络失败不能清快照：保留续传信息，稍后重试仍可继续。
    snapshot.value = saved
    message.value = '网络异常，未能读取任务进度；续传信息已保留，可稍后刷新重试'
  }

  // 从任务列表直达但本机没有该任务清单：只查看进度与控制，禁止补传。
  if (saved === null && targetID > 0) {
    try {
      const progress = await fetchProgress(targetID)
      if (seq !== initSeq) return
      postId.value = progress.id
      serverProgress.value = progress
      applyServerProgress(progress)
      phase.value = progress.status === 'uploading' ? 'idle' : progress.status === 'failed' ? 'failed' : 'queued'
      resumeUnsafe.value = true
      message.value = '已载入该任务。此设备没有它的文件清单，只能查看进度和控制；请在原设备续传，或放弃该任务后重新建任务。'
    } catch (cause) {
      message.value =
        cause instanceof ApiError && cause.status === 404
          ? '该任务已不存在，可能已被删除'
          : '未能读取该任务，请回任务列表重试'
    }
  }
  ready.value = true
}

// resetToDefaultMode 回到本次设置的默认画质，用于退出续传或重新开始。
function resetToDefaultMode(): void {
  mode.value = rules.value.defaultMode
  modeTouched = false
}

// hydrate 用已读取的服务端进度恢复界面状态，避免重复请求。
function hydrate(saved: TaskSnapshot, progress: ServerProgress): void {
  postId.value = saved.postId
  // 开放导入前恢复该任务的压缩策略；画质模式以服务端记录为准。
  if (typeof saved.autoCompress === 'boolean') autoCompress.value = saved.autoCompress
  if (progress.upload_mode === 'photo' || progress.upload_mode === 'document') mode.value = progress.upload_mode
  applyServerProgress(progress)
  phase.value = progress.status === 'uploading' ? 'idle' : progress.status === 'failed' ? 'failed' : 'queued'
  if (isActiveStatus(progress.status)) {
    startPolling(saved.postId)
  }
  if (progress.status === 'completed') {
    message.value = '任务已存入频道'
  }
}

function pushError(text: string): void {
  message.value = text
}

// 附加字段用于视频与压缩结果，缺省时按普通图片处理。
interface TileExtra {
  kind?: 'image' | 'video'
  duration?: number
  sourceSize?: number
  compressedFrom?: number
  mime?: string
  posterBlob?: Blob
  sourceBlob?: Blob
  sourceMime?: string
  animated?: boolean
  animatedKind?: 'gif' | 'other'
}

function addTile(name: string, blob: Blob, size: number, extra: TileExtra = {}): WorkbenchTile {
  return {
    id: createId(),
    name,
    size,
    mime: extra.mime ?? mimeForName(name),
    blob,
    sortOrder: 0,
    previewUrl: '',
    thumbUrl: '',
    kind: extra.kind,
    duration: extra.duration,
    sourceSize: extra.sourceSize,
    compressedFrom: extra.compressedFrom,
    posterBlob: extra.posterBlob,
    sourceBlob: extra.sourceBlob,
    sourceMime: extra.sourceMime,
    animated: extra.animated,
    animatedKind: extra.animatedKind,
  }
}

// prepareTiles 只做轻量识别：读视频首帧、标记动图，压缩留到提交前逐图执行。
async function prepareTiles(
  entries: { name: string; blob: Blob }[],
  problems: string[] = [],
): Promise<WorkbenchTile[]> {
  const prepared: WorkbenchTile[] = []
  for (const entry of entries) {
    const label = baseName(entry.name)
    if (isVideoName(entry.name)) {
      const meta = await extractVideoMeta(entry.blob).catch(() => null)
      if (meta === null) problems.push(`${label} 首帧读取失败，已按占位加入`)
      prepared.push(
        addTile(label, entry.blob, entry.blob.size, {
          kind: 'video',
          duration: meta?.duration ?? 0,
          sourceSize: entry.blob.size,
          sourceBlob: entry.blob,
          sourceMime: 'video/mp4',
          posterBlob: meta?.poster ?? undefined,
        }),
      )
      continue
    }
    const animated = await isAnimatedImage(entry.blob, entry.name)
    prepared.push(
      addTile(label, entry.blob, entry.blob.size, {
        sourceSize: entry.blob.size,
        sourceBlob: entry.blob,
        sourceMime: mimeForName(entry.name) || entry.blob.type,
        animated,
        animatedKind: extensionOf(entry.name) === 'gif' ? 'gif' : 'other',
      }),
    )
  }
  return prepared
}

// resetToSource 回到原始文件：切换模式或开关后重新判定，不留不可逆降质。
function resetToSource(): void {
  bumpStrategy()
  tiles.value = tiles.value.map((tile) => ({
    ...tile,
    blob: tile.sourceBlob ?? tile.blob,
    size: tile.sourceSize ?? tile.size,
    mime: tile.sourceMime ?? tile.mime,
    compressedFrom: undefined,
    compressFailed: undefined,
    keptOriginal: undefined,
  }))
}

// restoreSource 用原图覆盖单张卡片：压缩无收益或失败但原图合规时保留原图。
function restoreSource(tile: WorkbenchTile): WorkbenchTile {
  return {
    ...tile,
    blob: tile.sourceBlob ?? tile.blob,
    size: tile.sourceSize ?? tile.size,
    mime: tile.sourceMime ?? tile.mime,
    compressedFrom: undefined,
    compressFailed: undefined,
    keptOriginal: true,
  }
}

// compressForSubmit 提交前把冻结策略下的压缩收口：返回阻塞原因与本轮压缩摘要。
// 压缩只由导入时就排队的同一条串行队列执行：这里先等它落地，再按真实状态判定，
// 不再另开一条循环，避免同一张原图被并行解码两次。
async function compressForSubmit(
  frozenMode: UploadMode,
  frozenCompress: boolean,
): Promise<{ problem: string; summary: string }> {
  const verdictFor = (tile: WorkbenchTile): MediaEvaluation =>
    evaluateMedia(
      {
        kind: tile.kind ?? 'image',
        size: tile.sourceSize ?? tile.size,
        // 已压过的项直接按结果判定，提交时不会再压一次。
        compressed: tile.compressedFrom !== undefined,
        animated: tile.animated,
        animatedKind: tile.animatedKind,
        failed: tile.compressFailed,
        keptOriginal: tile.keptOriginal,
      },
      frozenMode,
      frozenCompress,
    )

  // 后台压缩与网格小图共用这条队列：先等清空，避免提交与前一轮同时解码。
  await localCompress.idle()
  // 冻结策略下仍待压的项只补排队，由同一个调度器按稳定 ID 去重。
  for (const tile of tiles.value) {
    if (verdictFor(tile).state === 'pending' && !localCompress.has(tile.id)) {
      localCompress.request(tile.id)
    }
  }
  await localCompress.idle()

  // photo 模式额外按 Telegram sendPhoto 尺寸规则复核：宽高和 ≤10000、长宽比 ≤20:1。
  // 已压缩产物在 fitScale 内本就合规；这里主要兜住“小于压缩阈值/保留原图”等未过压缩的原件。
  if (frozenMode === 'photo') {
    for (const tile of tiles.value) {
      if ((tile.kind ?? 'image') === 'video' || tile.animated) continue
      const header = await readImageSize(tile.blob).catch(() => null)
      if (photoDimensionProblem(header) === '') continue
      if (!frozenCompress) {
        return { problem: `${tile.name} 尺寸超出 Telegram 照片上限（宽高和 ≤10000px、长宽比 ≤20:1），请裁剪或换图`, summary: '' }
      }
      try {
        const result = await compressImage(tile.blob, COMPRESS_TARGET_BYTES)
        tile.blob = result.blob
        tile.size = result.toSize
        tile.mime = result.blob.type || 'image/webp'
        tile.compressedFrom = result.fromSize
        tile.compressFailed = undefined
      } catch {
        return { problem: `${tile.name} 尺寸超出 Telegram 照片上限且压缩失败，请裁剪或换图`, summary: '' }
      }
    }
  }

  const blocked: WorkbenchTile[] = []
  const failed: WorkbenchTile[] = []
  const compressed: WorkbenchTile[] = []
  let kept = 0
  for (const tile of tiles.value) {
    const verdict = verdictFor(tile)
    if (verdict.state === 'blocked') blocked.push(tile)
    else if (tile.compressFailed) failed.push(tile)
    else if (tile.compressedFrom !== undefined) compressed.push(tile)
    else if (tile.keptOriginal) kept += 1
  }

  if (blocked.length > 0) {
    const first = blocked[0]
    document.getElementById(`tile-${first.id}`)?.scrollIntoView({ block: 'center', behavior: 'smooth' })
    return {
      problem: `有 ${blocked.length} 项超出当前模式上限且无法自动压缩，请调整模式、开启压缩或移除后再提交（已定位：${first.name}）`,
      summary: '',
    }
  }
  if (failed.length > 0) {
    const first = failed[0]
    document.getElementById(`tile-${first.id}`)?.scrollIntoView({ block: 'center', behavior: 'smooth' })
    return {
      problem: `${failed.map((tile) => tile.name).join('、')} 压缩失败：需压到上限内才能提交（已定位）`,
      summary: '',
    }
  }
  if (compressed.length === 0 && kept === 0) return { problem: '', summary: '' }

  const results: CompressResult[] = compressed.map((tile) => ({
    blob: tile.blob,
    width: 0,
    height: 0,
    fromSize: tile.compressedFrom ?? tile.size,
    toSize: tile.size,
  }))
  return { problem: '', summary: compressionSummary(results, kept) }
}

// snapshotFiles 按原文件名与原始体积生成续传快照，压缩不改变匹配依据。
function snapshotFiles(): SnapshotFile[] {
  return tiles.value.map((tile) => ({ name: tile.name, size: tile.sourceSize ?? tile.size, itemKey: tile.id }))
}

function releaseTiles(items: WorkbenchTile[]): void {
  for (const item of items) {
    if (item.previewUrl !== '') URL.revokeObjectURL(item.previewUrl)
    if (item.thumbUrl !== '') URL.revokeObjectURL(item.thumbUrl)
    item.thumbBlob = undefined
  }
}

// coverSeq 是封面代次：换选、清空或换任务都会自增，迟到的生成结果直接丢弃。
let coverSeq = 0
// coverOwnerId 记录当前缩略图属于哪张卡片，提交时用它确认缩略图与序号来自同一张。
const coverOwnerId = ref('')

function clearCover(): void {
  coverPreview.value = ''
  coverDataUrl.value = ''
  coverBytes.value = 0
  coverOwnerId.value = ''
}

// invalidateCover 作废进行中的封面生成并清空展示，用于清空、换批与切路由。
function invalidateCover(): void {
  coverSeq += 1
  clearCover()
}

// 重建封面缩略图：宽度 400px 的 WebP，同时用于列表展示与建任务请求体。
// 生成期间换选或清空时，旧结果不写回，避免缩略图与封面序号对不上。
async function refreshCover(): Promise<void> {
  const token = (coverSeq += 1)
  const tile = coverTile.value
  if (!tile) {
    clearCover()
    return
  }
  try {
    const cover = await makeCover(tile.posterBlob ?? tile.blob)
    if (token !== coverSeq || coverTile.value?.id !== tile.id) return
    coverPreview.value = cover.dataUrl
    coverDataUrl.value = cover.dataUrl
    coverBytes.value = cover.bytes
    coverOwnerId.value = tile.id
  } catch {
    if (token !== coverSeq) return
    clearCover()
    pushError('封面生成失败，可换一张图片试试')
  }
}

function applyTiles(next: WorkbenchTile[]): void {
  tiles.value = assignSortOrders(next)
  coverId.value = selectCover(tiles.value, coverId.value)
  // 导入后立刻排队生成网格小图并压好超阈值的静态图：整条队列同一时刻只解码一项。
  for (const tile of tiles.value) {
    queueLocalThumb(tile)
    queueLocalCompress(tile)
  }
}

// localThumbs 按稳定 ID 去重并校验回写：重排、删除、清空与离页都有确定的回收口径。
// 生成前与回写前各确认一次该项仍在列表里，迟到的结果不会挂回网格。
const localThumbs = new LocalThumbScheduler(thumbQueue, {
  isAlive: (id) => tiles.value.some((tile) => tile.id === id),
  render: async (id) => {
    const tile = tiles.value.find((item) => item.id === id)
    if (tile === undefined) throw new Error('该项已不在列表中')
    const source = tile.kind === 'video' ? (tile.posterBlob ?? tile.blob) : tile.blob
    return renderThumb(source, THUMB_MAX_PIXELS)
  },
  attach: (id, blob) => {
    const tile = tiles.value.find((item) => item.id === id)
    if (tile === undefined) return
    tile.thumbBlob = blob
    tile.thumbUrl = URL.createObjectURL(blob)
  },
})

// queueLocalThumb 生成网格用的 512px 小图；网格只挂这份小图，绝不挂原图 Blob。
// 失败保留静默占位，等抽屉按需补齐或重试。
function queueLocalThumb(tile: WorkbenchTile): void {
  if (tile.thumbUrl !== '' || tile.thumbBlob !== undefined) return
  localThumbs.request(tile.id)
}

// localCompress 在导入后就把超出阈值的静态图压好，提交时直接复用结果；
// 与缩略图共用同一条串行队列，同一时刻只有一张原图展开进内存。
const localCompress = new LocalCompressScheduler(thumbQueue, {
  isAlive: (id) => tiles.value.some((tile) => tile.id === id),
  run: async (id) => {
    await compressTile(id)
  },
})

// strategyVersion 记录画质与自动压缩开头的版本：压缩结果只回写给发起时的那一版策略。
let strategyVersion = 0

function bumpStrategy(): void {
  strategyVersion += 1
}

// compressTile 压缩一项并写回结果：无收益或失败但原图合规时保留原图。
// 发起时取定策略快照，回写前版本变了就丢弃，避免旧结果覆盖已还原的原图。
async function compressTile(id: string): Promise<void> {
  const find = (): WorkbenchTile | undefined => tiles.value.find((tile) => tile.id === id)
  const tile = find()
  if (tile === undefined) return
  const version = strategyVersion
  const strategyMode = mode.value
  const strategyCompress = autoCompress.value
  const verdict = evaluateMedia(
    {
      kind: tile.kind ?? 'image',
      size: tile.sourceSize ?? tile.size,
      compressed: false,
      animated: tile.animated,
      animatedKind: tile.animatedKind,
      failed: tile.compressFailed,
      keptOriginal: tile.keptOriginal,
    },
    strategyMode,
    strategyCompress,
  )
  if (verdict.state !== 'pending') return
  const limit = strategyMode === 'document' ? DOCUMENT_LIMIT_BYTES : PHOTO_LIMIT_BYTES
  const target = strategyMode === 'document' ? COMPRESS_TARGET_DOCUMENT : COMPRESS_TARGET_BYTES
  const source = tile.sourceBlob ?? tile.blob
  // 尺寸读不到就不解码：原图合规时保留，超上限留给提交前拦截。
  const gate = compressionGate(tile.sourceSize ?? tile.size, limit, await readImageSize(source).catch(() => null))
  if (version !== strategyVersion) return
  if (gate !== 'compress') {
    const current = find()
    if (current === undefined) return
    current.keptOriginal = gate === 'keep' ? true : undefined
    current.compressFailed = gate === 'block' ? true : undefined
    return
  }
  try {
    const result = await compressImage(source, target)
    // 压缩期间可能切了模式、关了开关或清空，回写前再确认策略版本与该项是否还在。
    const current = find()
    if (current === undefined || version !== strategyVersion) return
    if (keepOriginalAfterCompress(current.sourceSize ?? current.size, result.toSize, limit)) {
      current.keptOriginal = true
      current.compressFailed = undefined
      return
    }
    current.blob = result.blob
    current.size = result.toSize
    current.mime = result.blob.type || 'image/webp'
    current.compressedFrom = result.fromSize
    current.keptOriginal = undefined
    current.compressFailed = undefined
  } catch {
    const current = find()
    if (current === undefined || version !== strategyVersion) return
    if (compressFallback(current.sourceSize ?? current.size, limit) === 'keep') {
      current.keptOriginal = true
      current.compressFailed = undefined
    } else {
      current.compressFailed = true
    }
  }
}

// queueLocalCompress 只把「当前策略下确实需要压」的项排进队列，动图与视频不动。
function queueLocalCompress(tile: WorkbenchTile): void {
  const verdict = evaluateMedia(
    {
      kind: tile.kind ?? 'image',
      size: tile.sourceSize ?? tile.size,
      compressed: false,
      animated: tile.animated,
      animatedKind: tile.animatedKind,
      failed: tile.compressFailed,
      keptOriginal: tile.keptOriginal,
    },
    mode.value,
    autoCompress.value,
  )
  if (verdict.state !== 'pending') return
  if (tile.compressedFrom !== undefined) return
  localCompress.request(tile.id)
}

// restoreOrder 用名称与体积把本地文件放回上次任务的顺序；失败时给出提示。
function restoreOrder(): boolean {
  const saved = snapshot.value
  if (!saved) return true
  const local: SnapshotFile[] = snapshotFiles()
  const matched = matchSnapshotFiles(saved.files, local)
  if ('error' in matched) {
    pushError(`${matched.error}。可到任务页查看或结束这条任务`)
    return false
  }
  const byIndex = new Map(tiles.value.map((tile, index) => [index, tile]))
  const ordered = matched.order
    .map((index) => byIndex.get(index))
    .filter((tile): tile is WorkbenchTile => tile !== undefined)
  applyTiles(ordered)
  statuses.value = {}
  message.value = `已按上次任务的顺序恢复 ${ordered.length} 张，发布时会补传缺少的序号`
  return true
}

// 切换画质模式前先确认现有图片在新上限内，避免静默失效。
async function setMode(next: UploadMode): Promise<void> {
  if (next === mode.value || locked.value) return
  mode.value = next
  modeTouched = true
  // 模式只影响判定与提交时的压缩目标，草稿可自由切换并回到原图重新评估。
  resetToSource()
  localCompress.reset()
  for (const tile of tiles.value) queueLocalCompress(tile)
  announceStatus()
  void refreshCover()
}

function onAutoCompress(enabled: boolean): void {
  if (locked.value) return
  autoCompress.value = enabled
  saveAutoCompress(storage, enabled)
  resetToSource()
  localCompress.reset()
  for (const tile of tiles.value) queueLocalCompress(tile)
  announceStatus()
}

// announceStatus 用一条状态播报当前不满足与待压缩数量，颜色之外还有文字。
function announceStatus(): void {
  let blocked = 0
  let pending = 0
  for (const tile of tiles.value) {
    const verdict = evaluateMedia(
      {
        kind: tile.kind ?? 'image',
        size: tile.sourceSize ?? tile.size,
        compressed: tile.compressedFrom !== undefined,
        animated: tile.animated,
        animatedKind: tile.animatedKind,
        failed: tile.compressFailed,
        keptOriginal: tile.keptOriginal,
      },
      mode.value,
      autoCompress.value,
    )
    if (verdict.state === 'blocked') blocked += 1
    if (verdict.state === 'pending') pending += 1
  }
  if (blocked > 0) {
    message.value = `有 ${blocked} 项不满足当前模式上限，请开启自动压缩、切换模式或移除后再提交`
  } else if (pending > 0) {
    message.value = `有 ${pending} 项超过自动压缩触发值，提交时会尝试压缩`
  } else if (tiles.value.length > 0) {
    message.value = `全部 ${tiles.value.length} 项满足当前要求`
  }
}

async function onZip(file: File): Promise<void> {
  working.value = true
  message.value = '正在解压压缩包…'
  try {
    // 解压放到 Worker 里逐项展开：大包不会占住主线程，展开一项就交接成 Blob，
    // 客户端不再累积整包展开字节，内存峰值压在单张体积上。
    const entries: { name: string; blob: Blob }[] = []
    const result = await unpackArchive(
      file,
      {
        metaNames: metaNames.value,
        // photo 模式下允许更大的静态图进入压缩流程；视频始终按 20,000,000 字节。
        limits: {
          maxImageBytes: 50000000,
        },
      },
      (image) => {
        entries.push({
          name: image.name,
          blob: imageBlob(image, mimeForName(image.name) || 'application/octet-stream'),
        })
      },
    )
    message.value = ''
    if (!result.ok) {
      // 解压被取消（清空或离开）时不当作错误提示，避免把用户的主动操作报成失败。
      if (result.cancelled === true) {
        message.value = '已取消本次解压'
        return
      }
      pushError(result.error)
      return
    }
    if (entries.length > MAX_IMAGE_COUNT) {
      pushError(`单个帖子最多 ${MAX_IMAGE_COUNT} 张图片，请先精简压缩包`)
      return
    }
    releaseTiles(tiles.value)
    // 压缩包内同样统一预处理：视频读首帧、photo 模式超大静态图先压缩。
    const problems: string[] = []
    const next = await prepareTiles(entries, problems)
    if (problems.length > 0) pushError(problems.join('；'))
    metaText.value = result.metaText
    metaSource.value = result.metaText === '' ? '' : result.metaName
    applyTiles(next)
    restoreOrder()
    if (result.metaText !== '') {
      // 包内存在说明文件时自动预填，解析方式与手动重读一致，缺失字段仍可手动补充。
      draft.value = prefillFromMeta(result.metaText, metaParseMode.value)
    }
    if (result.metaError !== '') {
      message.value = result.metaError
    } else if (result.skipped > 0 && message.value === '') {
      message.value = `已忽略 ${result.skipped} 个非媒体文件`
    }
    void refreshCover()
  } catch {
    pushError('压缩包读取失败，请确认文件完整且没有加密')
  } finally {
    working.value = false
  }
}

async function onImages(files: File[], unread: string[] = []): Promise<void> {
  message.value = ''
  // 续传重选会整体替换旧选择，配额按新批次计算，避免旧列表占满 500 张上限。
  const replace = snapshot.value !== null && !resuming.value
  const base = quotaUsed(tiles.value.length, replace)
  const entries: { name: string; blob: Blob }[] = []
  // 文件夹/多图入口同样识别元信息文件：按设置里的文件名（大小写不敏感）匹配，
  // 多个候选按 metaNames 顺序取第一个命中的，解析交给与 ZIP 相同的 prefillFromMeta。
  const metaIndex = pickMetaFileIndex(files, metaNames.value)
  const metaFile = metaIndex >= 0 ? files[metaIndex] : null
  const tally: SelectionTally = { read: files.length + unread.length, added: 0, unread, skipped: [] }
  const skip = (label: string, name: string): void => {
    const group = tally.skipped.find((item) => item.label === label)
    if (group) group.names.push(name)
    else tally.skipped.push({ label, names: [name] })
  }
  // 元信息文件不计入「格式不支持」的跳过告警，也不计入读取数量。
  let metaSeen = 0
  working.value = true
  try {
    for (const file of files) {
      if (isMetaFileName(file.name, metaNames.value)) {
        metaSeen += 1
        continue
      }
      if (base + entries.length >= MAX_IMAGE_COUNT) {
        skip('超出 500 项上限', baseName(file.name))
        continue
      }
      const problem = checkImportFile({ name: file.name, size: file.size })
      if (problem) {
        const label = isVideoName(file.name)
          ? file.size > MAX_VIDEO_BYTES
            ? '超过 20MB'
            : '格式不支持'
          : file.size >= 50000000
            ? '超过 50MB'
            : '格式不支持'
        skip(label, baseName(file.name))
        continue
      }
      entries.push({ name: baseName(file.name), blob: file })
    }
    tally.read = Math.max(0, files.length - metaSeen + unread.length)
    if (entries.length === 0) {
      pushError(selectionSummary(tally))
      return
    }
    const problems: string[] = []
    const accepted = await prepareTiles(entries, problems)
    // 续传：按快照里的 item_key 精确复用条目身份，刷新/关页后重选同一批文件不会错图。
    if (snapshot.value !== null) {
      for (const tile of accepted) {
        const matched = snapshot.value.files.find(
          (file) => file.name === tile.name && file.size === (tile.sourceSize ?? tile.size),
        )
        if (matched !== undefined && matched.itemKey !== undefined && matched.itemKey !== '') {
          tile.id = matched.itemKey
        }
      }
    }
    tally.added = accepted.length
    if (accepted.length === 0) {
      pushError([selectionSummary(tally), ...problems].join('；'))
      return
    }
    // 文件夹与多图入口默认按文件名自然排序；续传时失配的旧选择整体替换掉。
    const sorted = sortByNaturalName(accepted, (tile) => tile.name)
    if (replace) {
      releaseTiles(tiles.value)
      coverId.value = ''
    }
    applyTiles(appendSelection(tiles.value, sorted, replace))
    restoreOrder()
    void refreshCover()
    // 命中元信息文件时按设置的模式预填，草稿页与一键提交沿用这份 draft。
    if (metaFile !== null) {
      try {
        const metaTextRaw = await metaFile.text()
        if (metaTextRaw.trim() !== '') {
          metaText.value = metaTextRaw
          metaSource.value = baseName(metaFile.name)
          draft.value = prefillFromMeta(metaTextRaw, metaParseMode.value)
        }
      } catch {
        // 读不到说明文件时只当没有元信息，不影响图片导入。
      }
    }
    const summary = selectionSummary(tally)
    const detail = [summary, ...problems].filter((text) => text !== '')
    if (detail.length > 0) message.value = detail.join('；')
  } finally {
    working.value = false
  }
}

function onMove(payload: { from: number; to: number }): void {
  if (locked.value) return
  applyTiles(moveItem(tiles.value, payload.from, payload.to))
  statuses.value = {}
}

function onRemove(id: string): void {
  if (locked.value) return
  const removed = tiles.value.find((tile) => tile.id === id)
  statuses.value = {}
  applyTiles(removeItem(tiles.value, id))
  if (removed) {
    if (removed.previewUrl !== '') URL.revokeObjectURL(removed.previewUrl)
    if (removed.thumbUrl !== '') URL.revokeObjectURL(removed.thumbUrl)
  }
  if (tiles.value.length === 0) {
    coverPreview.value = ''
    coverDataUrl.value = ''
    coverBytes.value = 0
  } else {
    void refreshCover()
  }
}

async function refreshServerProgress(target = postId.value, round = initSeq): Promise<void> {
  if (target === 0) return
  try {
    const progress = await fetchProgress(target)
    // 响应回来时可能已经切到别的任务：编号或轮次不一致就不写入。
    if (round !== initSeq || postId.value !== target) return
    applyServerProgress(progress)
  } catch {
    // 刷新失败保留当前展示，下一次轮询会再试。
  }
}

const controlBusy = ref(false)

async function runControl(action: 'pause' | 'resume' | 'stop'): Promise<void> {
  const target = postId.value
  if (target === 0 || controlBusy.value) return
  const round = initSeq
  controlBusy.value = true
  try {
    // 主动暂停或停止时先结束在途上传；服务端仍会复核轮次。
    if (action !== 'resume' && uploadAbort !== null) uploadAbort.abort()
    if (action === 'stop') {
      // 与任务页共用同一条可重试停止删除链路：stopTask→deletePost→清快照；失败抛出保留入口。
      if (!window.confirm('停止并删除图集，不可恢复。已保存的图集内容会一并删除。')) return
      await stopAndDeletePost(target)
      if (round === initSeq && postId.value === target) {
        phase.value = 'idle'
        message.value = '已停止并删除图集'
      }
      return
    }
    if (action === 'pause') await pauseTask(target)
    else await resumeTask(target)
    if (round !== initSeq || postId.value !== target) return
    await refreshServerProgress(target, round)
    if (round !== initSeq || postId.value !== target) return
    if (action === 'pause') {
      message.value = '任务已暂停，继续时只补未完成的项'
    } else {
      message.value = '任务已继续，可点「继续上传」补齐缺项'
    }
  } catch (error) {
    if (round === initSeq && postId.value === target) {
      pushError(error instanceof ApiError ? error.message : '任务操作失败，请稍后重试')
    }
  } finally {
    controlBusy.value = false
  }
}

// 换封面的选择代次与串行链：同一任务的写请求按选择顺序发送，后选一定覆盖先选。
let coverSelectSeq = 0
let coverJob: Promise<void> = Promise.resolve()

function onSelectCover(id: string): void {
  coverId.value = id
  void refreshCover()
  // 任务已创建时同步把新封面写给服务端；提交压缩期间先不改，避免与提交冲突。
  if (postId.value === 0 || coverLocked.value) return
  const tile = tiles.value.find((item) => item.id === id)
  if (tile === undefined) return
  const target = postId.value
  const round = initSeq
  const seq = (coverSelectSeq += 1)
  coverJob = coverJob
    .then(async () => {
      // 这一轮已经被后面的选择取代：不再发请求，新选择负责最终结果。
      if (seq !== coverSelectSeq) return
      try {
        const cover = await makeCover(tile.posterBlob ?? tile.blob)
        if (seq !== coverSelectSeq || round !== initSeq || postId.value !== target) return
        await changeCover(target, tile.sortOrder, cover.dataUrl)
        if (round !== initSeq || postId.value !== target) return
        // 服务端真实封面已经变了：即使这次选择随后被取代，也要记下当前值供后续回滚。
        if (serverProgress.value !== null) {
          serverProgress.value = { ...serverProgress.value, cover_sort_order: tile.sortOrder }
        }
        if (seq !== coverSelectSeq) return
        message.value = '封面已更新'
      } catch (error) {
        // 只有当前这次选择能回滚；被取代的旧操作不碰界面。
        if (seq !== coverSelectSeq || round !== initSeq || postId.value !== target) return
        const actual = serverProgress.value?.cover_sort_order ?? 0
        const fallback = tiles.value.find((item) => item.sortOrder === actual)
        coverId.value = fallback?.id ?? ''
        void refreshCover()
        pushError(error instanceof ApiError ? error.message : '更换封面失败，请稍后重试')
      }
    })
    .catch(() => {})
}

function onSortByName(): void {
  if (locked.value) return
  statuses.value = {}
  applyTiles(sortByName(tiles.value))
  void refreshCover()
}

function stopPolling(): void {
  if (pollTimer !== undefined) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

// 用服务端状态刷新图格标记，已存入频道与已传至服务器都视为完成。
function applyServerProgress(progress: ServerProgress): void {
  serverProgress.value = progress
  const next: Record<number, UploadStatus> = { ...statuses.value }
  for (const image of progress.images) {
    if (image.status === 'stored') {
      next[image.sort_order] = 'stored'
    } else if (image.status === 'uploaded') {
      next[image.sort_order] = 'uploaded'
    } else if (image.status === 'failed') {
      next[image.sort_order] = 'failed'
    } else {
      next[image.sort_order] = 'pending'
    }
  }
  statuses.value = next
}

async function refreshProgress(id: number, round = initSeq): Promise<void> {
  try {
    const progress = await fetchProgress(id)
    // 切换任务或路由后旧响应不再写回：编号与轮次都要对得上。
    if (round !== initSeq || postId.value !== id) return
    applyServerProgress(progress)
    // 存图完成后仍可能处于发布中，发布任务结束前继续轮询。
    if (!isActiveStatus(progress.status) && !publishActive(progress)) {
      stopPolling()
      if (progress.publish_state === 'published') {
        message.value = '已发布到 Telegraph，分享链接见下方'
      } else if (progress.publish_state === 'failed') {
        // 发布失败也用服务端落库的脱敏原因，不再只给通用提示。
        const publishReason = (progress.publish_error ?? '').trim()
        message.value = publishReason !== '' ? publishReason : 'Telegraph 发布失败，可重新发布'
      } else if (progress.status === 'completed') {
        message.value = '已存入频道'
      } else if (progress.status === 'failed') {
        // 直接用服务端落库的脱敏原因，不再只给一句笼统提示。
        const reason = (progress.error ?? '').trim()
        message.value = reason !== '' ? reason : '存图失败，请到任务页查看原因后重试'
      }
    }
  } catch {
    // 轮询失败时保持上次状态，下一轮继续
  }
}

// 轮询服务端进度，任务活跃期间每 2 秒刷新一次。
function startPolling(id: number): void {
  stopPolling()
  const round = initSeq
  void refreshProgress(id, round)
  pollTimer = window.setInterval(() => {
    void refreshProgress(id, round)
  }, pollIntervalMs)
}

// 管理员确认发布：开启图片访问并进入 Telegraph 发布队列。
async function publishToTelegraph(): Promise<void> {
  const target = postId.value
  if (publishing.value || target === 0) return
  const round = initSeq
  publishing.value = true
  message.value = ''
  try {
    await publishPost(target)
    if (round !== initSeq || postId.value !== target) return
    message.value = '已提交发布，正在生成 Telegraph 页面'
    startPolling(target)
  } catch (error) {
    if (round === initSeq && postId.value === target) {
      pushError(error instanceof ApiError ? error.message : '发布失败，请稍后重试')
    }
  } finally {
    publishing.value = false
  }
}

// 手动重试失败的图片，随后恢复轮询。
async function retryFailed(): Promise<void> {
  const target = postId.value
  if (retrying.value || target === 0) return
  const round = initSeq
  retrying.value = true
  message.value = ''
  try {
    const result = await retryPost(target)
    if (round !== initSeq || postId.value !== target) return
    phase.value = result.status === 'queued' ? 'queued' : 'failed'
    startPolling(target)
  } catch (error) {
    if (round === initSeq && postId.value === target) {
      pushError(error instanceof ApiError ? error.message : '重试失败，请稍后重试')
    }
  } finally {
    retrying.value = false
  }
}

// resetProgressView 只清本页的任务展示与轮询，不碰本机快照。
// 切路由与重新初始化都走这里，避免离开续传时把最近任务的提示一并删掉。
function resetProgressView(): void {
  postId.value = 0
  phase.value = 'idle'
  statuses.value = {}
  serverProgress.value = null
  message.value = ''
  stopPolling()
}

// resetProgress 清展示并在有明确任务编号时删除该任务的快照。
// 没有任务的新草稿不碰存储，避免把别的任务的续传入口一并抹掉。
function resetProgress(abandoned = snapshot.value?.postId): void {
  resetProgressView()
  if (abandoned !== undefined && abandoned > 0) clearTask(storage, abandoned)
}

// discardSnapshot 放弃上次任务的续传入口，允许直接开新任务。
function discardSnapshot(): void {
  // 压缩/上传进行中不能清任务，否则会丢掉正在使用的策略与快照。
  if (submitBlocked({ busy: busy.value, submitting: submitting.value })) return
  if (!canLeaveResume(ready.value, phase.value)) return
  const abandoned = snapshot.value?.postId ?? postId.value
  snapshot.value = null
  clearTask(storage, abandoned)
  stopPolling()
  postId.value = 0
  phase.value = 'idle'
  statuses.value = {}
  serverProgress.value = null
  resetToDefaultMode()
  message.value =
    tiles.value.length === 0
      ? '已放弃上次任务，可以重新选择图片'
      : '已放弃该任务，发布会创建新的任务'
}

function clearAll(): void {
  if (!ready.value) return
  // 换一批文件：作废在途生成、压缩与交接，迟到的结果不再挂回空网格或跳转草稿页。
  handoffSeq += 1
  if (working.value) cancelArchive()
  bumpStrategy()
  localThumbs.reset()
  localCompress.reset()
  releaseTiles(tiles.value)
  tiles.value = []
  coverId.value = ''
  invalidateCover()
  metaText.value = ''
  metaSource.value = ''
  draft.value = { title: '', description: '', tags: [], author: '' }
  compressDone.value = null
  // 先按当前任务编号清掉它自己的槽位，再放开引用；新草稿没有编号就不动存储。
  resetProgress(snapshot.value?.postId ?? (postId.value > 0 ? postId.value : undefined))
  snapshot.value = null
  resumableHint.value = loadTask(storage)
  resetToDefaultMode()
}

const router = useRouter()

// 继续编辑：把小图与当前元信息交给草稿页，后续补齐排序与封面再提交。
// handoffSeq 标记本批交接：离页或重新导入后递增，迟到的等待结果不再跳转。
let handoffSeq = 0
const handingOff = ref(false)

async function goDraft(): Promise<void> {
  if (tiles.value.length === 0) {
    pushError('请先选择图片或视频')
    return
  }
  if (handingOff.value) return
  handingOff.value = true
  const seq = (handoffSeq += 1)
  try {
    // 只等还在排队的项：失败项已从调度里移除，不会被当成「还在生成」空等。
    const deadline = Date.now() + 20_000
    while (localThumbs.size() > 0 && Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 120))
    }
    if (seq !== handoffSeq) return
  } finally {
    handingOff.value = false
  }
  const draftImages = tiles.value.map((tile) => {
    // 交接原始文件：工作台可能已按当前画质压过一份，草稿页须按最终画质重新决定传哪份，
    // 否则「省流量压成 WebP 后进草稿切回原图」会把压缩件当成原图上传。
    const source = tile.sourceBlob ?? tile.blob
    const sourceMime = tile.sourceMime ?? (tile.mime !== '' ? tile.mime : source.type)
    return {
      key: tile.id,
      file: new File([source], tile.name, { type: sourceMime }),
      thumbBlob: tile.thumbBlob,
      kind: (tile.kind === 'video' ? 'video' : 'image') as 'video' | 'image',
      name: tile.name,
      size: tile.sourceSize ?? tile.size,
    }
  })
  // 建立私有草稿帖（允许空标题、默认仅存图），随后同一标签页进入 /posts/:id 编辑与提交。
  const chosenTile = coverTile.value
  const chosenOrder = chosenTile?.sortOrder ?? 0
  const coverReady = chosenOrder > 0 && coverDataUrl.value !== '' && coverOwnerId.value === chosenTile?.id
  try {
    const created = await createPost({
      title: draft.value.title.trim(),
      description: draft.value.description,
      author_name: draft.value.author.trim(),
      upload_mode: mode.value === 'document' ? 'document' : 'photo',
      image_count: draftImages.length,
      cover_thumbnail: coverReady ? coverDataUrl.value : '',
      cover_sort_order: coverReady ? chosenOrder : 0,
      publish_intent: '',
      draft: true,
      item_keys: draftImages.map((item) => item.key),
      tags: draft.value.tags,
      compressed_count: compressDone.value ?? undefined,
    })
    startDraft(draftImages)
    draftState.postId = created.id
    draftState.meta = {
      title: draft.value.title,
      description: draft.value.description,
      authorName: draft.value.author,
      uploadMode: mode.value === 'document' ? 'document' : 'photo',
      autoCompress: autoCompress.value,
      publishIntent: '',
      tags: draft.value.tags.join(','),
      coverKey: '',
    }
    void router.push(`/posts/${String(created.id)}`)
  } catch {
    pushError('建立草稿失败，请稍后重试')
  }
}

// submitFromWorkbench 在工作台一步提交：按所选发布方式走现有提交锁与补传逻辑。
async function submitFromWorkbench(): Promise<void> {
  await publish(publishAuto.value ? 'auto' : 'manual')
}

// 建任务：已存在任务或上次未完成任务时复用，避免重复建帖。
async function ensureTask(intent: 'auto' | 'manual', routeRound = initSeq): Promise<number | null> {
  if (postId.value > 0) {
    const current = snapshot.value
    if (current) {
      const matched = matchSnapshotFiles(current.files, snapshotFiles())
      if ('error' in matched) {
        pushError(`${matched.error}。可到任务页查看或结束这条任务`)
        return null
      }
    }
    return postId.value
  }
  const saved = snapshot.value
  if (saved) {
    const matched = matchSnapshotFiles(saved.files, snapshotFiles())
    if (!('error' in matched)) {
      // 恢复已建任务的画质与压缩策略，避免续传混用新设置。
      postId.value = saved.postId
      if (saved.mode) mode.value = saved.mode
      if (typeof saved.autoCompress === 'boolean') autoCompress.value = saved.autoCompress
      return postId.value
    }
  }
  // 缩略图与序号必须来自同一张卡片：生成迟到或已换选时按无封面提交，不混用旧图。
  const chosen = coverTile.value
  const chosenOrder = chosen?.sortOrder ?? 0
  const coverReady = chosenOrder > 0 && coverDataUrl.value !== '' && coverOwnerId.value === chosen?.id
  const created = await createPost({
    title: draft.value.title.trim(),
    description: draft.value.description,
    author_name: draft.value.author.trim(),
    upload_mode: mode.value,
    image_count: tiles.value.length,
    cover_thumbnail: coverReady ? coverDataUrl.value : '',
    cover_sort_order: coverReady ? chosenOrder : 0,
    // 稳定条目身份清单，服务端据此预建 pending 行。
    item_keys: tiles.value.map((item) => item.id),
    // 压缩在浏览器侧一次性完成，建任务时把已处理项数一并上报。
    compressed_count: compressDone.value ?? undefined,
    // 只有新任务能选发布意图；续传沿用任务建好时的授权。
    publish_intent: intent === 'auto' ? 'auto' : undefined,
    tags: draft.value.tags,
  })
  // 建任务期间切走了：不要把旧任务编号与快照写进新页面。
  if (routeRound !== initSeq) return null
  postId.value = created.id
  // 快照按原始体积生成，后续压缩不改变续传身份；同时固化模式与压缩策略。
  const files = snapshotFiles()
  const next: TaskSnapshot = {
    postId: created.id,
    imageCount: files.length,
    files,
    createdAt: Date.now(),
    mode: mode.value,
    autoCompress: autoCompress.value,
  }
  snapshot.value = next
  saveTask(storage, next)
  return postId.value
}

// 发布：建任务 → 按服务端进度补传 → 提交入队，快照保留以便刷新后查看与重试。
// intent=auto 表示管理员在提交时明确选了「提交并发布」，服务端会持久化并在同步完成后自动入队。
async function publish(intent: 'auto' | 'manual' = 'manual'): Promise<void> {
  // 提交锁覆盖压缩与上传整段：双击、换模式、排序都不能插进来。
  // 压缩/上传进行中、正在追加文件或解包 ZIP 时都不接受新的提交。
  if (submitBlocked({ busy: busy.value, submitting: submitting.value }) || working.value) return
  message.value = ''
  if (tiles.value.length === 0) {
    pushError('请先选择图片或视频')
    return
  }
  if (snapshot.value && !resuming.value) {
    // 选错文件时先说明身份不符，避免被标题校验挡住真正的提示。
    pushError(`当前选择与该任务不一致，请重新选择同一批文件，或到任务页结束该任务后重新开始`)
    return
  }
  const chosenTile = coverTile.value
  const submitCoverReady = coverDataUrl.value !== '' && coverOwnerId.value === chosenTile?.id
  // 新建任务且已经选了封面时，缩略图必须就是这张；生成中或生成失败先提示，不混用旧图。
  if (newDraft.value && chosenTile !== undefined && !submitCoverReady) {
    pushError('封面缩略图还在生成或生成失败，请稍候重试；也可以先换一张封面再提交')
    return
  }
  const invalid = validatePublishInput({
    title: draft.value.title,
    coverReady: chosenTile === undefined || submitCoverReady,
    resuming: resuming.value,
  })
  if (invalid !== null) {
    pushError(invalid)
    return
  }

  if (postId.value > 0 && snapshot.value === null) {
    pushError('当前任务没有可信的本地文件清单，无法安全补传；请在原设备续传')
    return
  }
  if (serverProgress.value !== null && serverProgress.value.control_state !== 'running') {
    pushError(serverProgress.value.control_state === 'stopped' ? '任务已停止，不能再继续上传' : '任务已暂停，请先继续任务')
    return
  }

  submitting.value = true
  // 本轮轮次在压缩之前固定：压缩期间切走，后续上传与收尾都不再写回。
  const routeRound = initSeq
  try {
    const frozen = freezeSubmitStrategy(mode.value, autoCompress.value)
    const compression = await compressForSubmit(frozen.mode, frozen.autoCompress)
    if (routeRound !== initSeq) return
    if (compression.problem !== '') {
      pushError(compression.problem)
      return
    }
    if (compression.summary !== '') {
      message.value = compression.summary
    }
    compressDone.value = tiles.value.length

    phase.value = 'creating'
    await runUpload(intent, routeRound)
  } finally {
    submitting.value = false
  }
}

// runUpload 建任务并按服务端进度补传；由 publish 在提交锁内调用。
async function runUpload(intent: 'auto' | 'manual', routeRound = initSeq): Promise<void> {
  try {
    const id = await ensureTask(intent, routeRound)
    if (routeRound !== initSeq) return
    if (id === null) {
      // 文件与任务不匹配：恢复按钮状态，保留重新选择与放弃入口。
      phase.value = 'idle'
      return
    }

    const progress = await fetchProgress(id)
    if (routeRound !== initSeq || postId.value !== id) return
    statuses.value = initialStatuses(progress)
    if (progress.status !== 'uploading') {
      // 任务已进入队列或已结束，交给服务端继续处理，这里只展示进度。
      phase.value = progress.status === 'failed' ? 'failed' : 'queued'
      applyServerProgress(progress)
      startPolling(id)
      return
    }

    // 按稳定条目身份算缺项：已接收项复用，只补新增/替换/缺失；旧任务无 key 时自动回落按序号。
    const planned = planUploadsByKey(progress, tiles.value.map((item) => item.id))
    if ('error' in planned) {
      phase.value = 'idle'
      pushError(planned.error)
      return
    }

    // 上传一开始就展示服务端进度，暂停与停止入口在首轮传输中即可用。
    applyServerProgress(progress)
    phase.value = 'uploading'
    // 用开始上传时的列表生成队列，中途任何列表变化都不会影响已排定的请求。
    const queue = planUploadQueue(tiles.value.slice(), planned.plan.pending)
    // 受控并发：首错停止派发，已在途的请求收尾，全部成功才提交入队。
    const round = progress.upload_round
    uploadAbort = new AbortController()
    // 每轮开始时读取一次「同时上传数」，设置页调整后下一轮生效；
    // 再按服务端声明的上限收敛，避免多占一个必然排队的名额。
    const concurrency = effectiveUploadConcurrency(
      readUploadConcurrency(window.localStorage),
      rules.value.uploadConcurrency,
    )
    const failure = await runUploadPool(queue, concurrency, async (item) => {
      if (routeRound !== initSeq || postId.value !== id) return
      statuses.value = { ...statuses.value, [item.sortOrder]: 'uploading' }
      try {
        const uploaded = await uploadImage(id, item.sortOrder, item.tile.blob, item.tile.mime, round, uploadAbort?.signal, item.tile.id)
        if (routeRound !== initSeq || postId.value !== id) return
        statuses.value = { ...statuses.value, [item.sortOrder]: 'uploaded' }
        // 小图失败不影响存图与发布：服务端缺这份时抽屉会按需补。生成与回存走串行队列。
        queueThumbQuietly(id, item.sortOrder, item.tile, uploaded.media_version)
      } catch (error) {
        // 切换任务后旧的失败结果不能写到新任务的状态上。
        if (routeRound === initSeq && postId.value === id) {
          statuses.value = { ...statuses.value, [item.sortOrder]: 'failed' }
        }
        throw error
      }
    })
    if (routeRound !== initSeq) return
    if (failure !== null) {
      const item = queue[failure.index]
      if (uploadAbort?.signal.aborted === true) {
        // 用户主动暂停或停止：清掉本轮控制器，按服务端状态恢复全部图片项。
        // 但如果这一轮已经被切走，恢复动作属于新任务，旧任务不再写状态。
        if (uploadAbort !== null) uploadAbort = null
        if (routeRound !== initSeq || postId.value !== id) return
        await refreshServerProgress(id, routeRound)
        if (routeRound !== initSeq || postId.value !== id) return
        const restored: Record<number, UploadStatus> = {}
        for (const tile of tiles.value) restored[tile.sortOrder] = 'pending'
        for (const image of serverProgress.value?.images ?? []) {
          if (image.status === 'uploaded') restored[image.sort_order] = 'uploaded'
          else if (image.status === 'stored') restored[image.sort_order] = 'stored'
        }
        statuses.value = restored
        phase.value = 'idle'
        return
      }
      phase.value = 'failed'
      const reason = failure.error instanceof ApiError ? failure.error.message : '网络中断或超时'
      pushError(`第 ${failure.index + 1}/${queue.length} 项 ${item.tile.name} 上传失败：${reason}；已停止本轮，点「继续上传」只补未完成的项`)
      return
    }

    const committed = await commitPost(id, undefined, round)
    if (routeRound !== initSeq || postId.value !== id) return
    phase.value = committed.status === 'queued' ? 'queued' : 'failed'
    if (committed.missing && committed.missing.length > 0) {
      pushError('还有图片未上传完整，请继续上传')
      phase.value = 'idle'
      return
    }
    // 只更新当前任务自己的快照：最近任务可能是别的编号，不能把本轮策略写进去。
    const own = updateSnapshotStrategy(storage, id, mode.value, autoCompress.value)
    if (own !== null && snapshot.value?.postId === id) snapshot.value = own
    startPolling(id)
  } catch (error) {
    phase.value = 'idle'
    pushError(error instanceof ApiError ? error.message : '发布失败，请稍后重试')
  }
}

onBeforeUnmount(() => {
  handoffSeq += 1
  window.removeEventListener('keydown', onPreviewKeydown)
  stopPolling()
  closePreview()
  localThumbs.dispose()
  localCompress.dispose()
  disposeArchiveWorker()
  releaseTiles(tiles.value)
})
</script>

<template>
  <div class="min-h-full">
    <AppHeader />

    <main class="mx-auto w-full max-w-[1120px] px-5 py-6">
      <p v-if="message" class="mb-4 rounded-2xl bg-surface px-3.5 py-2.5 text-sm text-muted shadow-[0_1px_0_0_rgba(27,26,23,0.05)]" role="status">
        {{ message }}
      </p>

      <div v-if="tiles.length === 0 && serverProgress" class="mx-auto mb-4 w-full max-w-[720px]">
        <TaskProgressCard
          :stages="stages"
          :progress="serverProgress"
          :retrying="retrying"
          :publishing="publishing"
          :control-busy="controlBusy"
          @retry="retryFailed"
          @publish="publishToTelegraph"
          @pause="runControl('pause')"
          @resume="runControl('resume')"
          @stop="runControl('stop')"
        />
      </div>

      <div v-if="tiles.length === 0" class="mx-auto w-full max-w-[720px]">
        <DropZone :disabled="!ready || working || locked" @zip="onZip" @images="onImages" @error="pushError">
          <ModeSwitch layout="stack" :mode="mode" :auto-compress="autoCompress" :disabled="!ready || locked" @select="setMode" @toggle-compress="onAutoCompress" />
        </DropZone>
        <p v-if="!ready" class="mt-3 text-center text-sm text-muted">正在读取设置与续传信息…</p>
        <p v-else-if="working" class="mt-3 text-center text-sm text-muted">正在解压压缩包…</p>
      </div>

      <template v-else>
        <div class="lg:grid lg:grid-cols-[minmax(0,1fr)_300px] lg:items-start lg:gap-5">
          <div class="min-w-0 space-y-4">
            <TaskProgressCard
              v-if="showStages"
              :stages="stages"
              :progress="serverProgress"
              :retrying="retrying"
              :publishing="publishing"
              :control-busy="controlBusy"
              @retry="retryFailed"
              @publish="publishToTelegraph"
              @pause="runControl('pause')"
              @resume="runControl('resume')"
              @stop="runControl('stop')"
            />

            <MetaPanel
              class="lg:hidden"
              v-model="draft"
              :meta-text="metaText"
              :meta-source="metaSource"
              :parse-default="metaParseMode"
              :disabled="locked"
              @error="pushError"
            />

            <div class="flex flex-wrap items-end justify-between gap-3">
              <div class="min-w-0">
                <h2 class="text-base font-semibold tracking-tight">已选媒体</h2>
                <p class="mt-1 text-xs text-muted">拖拽或用箭头调整顺序，序号即上传顺序，点选封面用于列表展示。</p>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <span class="tnum text-xs text-muted">{{ imageCount }} 项 · {{ formatBytes(totalSize) }}</span>
                <button
                  type="button"
                  class="inline-flex h-11 items-center rounded-xl px-3.5 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
                  :disabled="locked"
                  @click="onSortByName"
                >
                  按文件名排序
                </button>
                <button
                  v-if="!locked"
                  type="button"
                  class="inline-flex h-11 items-center rounded-xl border border-line px-3.5 text-xs font-medium text-muted transition hover:border-ink/25 hover:bg-canvas hover:text-ink"
                  @click="clearAll"
                >
                  清空
                </button>
              </div>
            </div>

            <div class="rounded-2xl bg-surface px-3 py-3 shadow-[0_1px_0_0_rgba(27,26,23,0.05)] lg:hidden">
              <ModeSwitch :mode="mode" :auto-compress="autoCompress" :disabled="!ready || locked" @select="setMode" @toggle-compress="onAutoCompress" />
              <div class="mt-3 border-t border-line pt-3">
                <p class="text-xs font-medium text-muted">发布方式</p>
                <div class="mt-1.5 grid grid-cols-2 gap-1.5" role="group" aria-label="发布方式">
                  <button
                    type="button"
                    class="h-10 rounded-lg border px-2 text-xs font-medium transition"
                    :class="publishAuto ? 'border-brand bg-brand-soft text-ink' : 'border-line bg-surface text-muted hover:bg-canvas'"
                    :aria-pressed="publishAuto"
                    :disabled="postId > 0 || submitting"
                    @click="publishAuto = true"
                  >
                    上传后自动发布
                  </button>
                  <button
                    type="button"
                    class="h-10 rounded-lg border px-2 text-xs font-medium transition"
                    :class="!publishAuto ? 'border-brand bg-brand-soft text-ink' : 'border-line bg-surface text-muted hover:bg-canvas'"
                    :aria-pressed="!publishAuto"
                    :disabled="postId > 0 || submitting"
                    @click="publishAuto = false"
                  >
                    仅存图集
                  </button>
                </div>
              </div>
            </div>

            <ImageGrid
              :blurred="blurEnabled"
              :items="tiles"
              :mode="mode"
              :auto-compress="autoCompress"
              :cover-id="coverId"
              :statuses="statuses"
              :disabled="working || locked"
              :cover-disabled="coverLocked"
              @move="onMove"
              @remove="onRemove"
              @select-cover="onSelectCover"
              @preview="openPreview"
            />

            <DropZone compact :disabled="working || locked" @zip="onZip" @images="onImages" @error="pushError" />
          </div>

          <aside class="hidden lg:sticky lg:top-[76px] lg:block">
            <div class="space-y-3">
              <section class="rounded-2xl bg-surface p-3.5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
                <p class="text-xs font-medium text-muted">封面缩略图</p>
                <button
                  type="button"
                  class="mt-2 block aspect-[4/3] w-full overflow-hidden rounded bg-canvas"
                  :aria-label="coverBlurred ? '点按揭开封面预览' : '封面缩略图'"
                  @click="coverRevealed = coverBlurred"
                >
                  <img
                    v-if="coverPreview"
                    :src="coverPreview"
                    alt="封面缩略图"
                    class="h-full w-full object-cover transition-[filter] duration-200"
                    :class="coverBlurred ? 'blur-lg' : ''"
                  />
                  <span v-else class="flex h-full items-center justify-center text-xs text-muted">生成中…</span>
                </button>
                <p v-if="coverBlurred" class="mt-1 text-[11px] text-muted">防社死模糊已开启，点按封面可临时揭开。</p>
                <dl class="tnum mt-3 space-y-1 text-xs text-muted">
                  <div class="flex justify-between gap-2">
                    <dt>宽度</dt>
                    <dd>400px WebP</dd>
                  </div>
                  <div class="flex justify-between gap-2">
                    <dt>体积</dt>
                    <dd>{{ coverBytes > 0 ? formatBytes(coverBytes) : '—' }}</dd>
                  </div>
                  <div class="flex justify-between gap-2">
                    <dt>封面文件</dt>
                    <dd class="max-w-[62%] truncate" :title="coverTile?.name">{{ coverTile?.name ?? '—' }}</dd>
                  </div>
                </dl>
              </section>

              <section class="rounded-2xl bg-surface p-3.5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
                <MetaPanel
                  v-model="draft"
                  :meta-text="metaText"
                  :meta-source="metaSource"
                  :parse-default="metaParseMode"
                  :disabled="locked"
                  @error="pushError"
                />
              </section>

              <section class="rounded-2xl bg-surface p-3.5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
                <ModeSwitch :mode="mode" :auto-compress="autoCompress" :disabled="!ready || locked" @select="setMode" @toggle-compress="onAutoCompress" />

                <div class="mt-3 border-t border-line pt-3">
                  <p class="text-xs font-medium text-muted">发布方式</p>
                  <div class="mt-1.5 grid grid-cols-2 gap-1.5" role="group" aria-label="发布方式">
                    <button
                      type="button"
                      class="h-10 rounded-lg border px-2 text-xs font-medium transition"
                      :class="publishAuto ? 'border-brand bg-brand-soft text-ink' : 'border-line bg-surface text-muted hover:bg-canvas'"
                      :aria-pressed="publishAuto"
                      :disabled="postId > 0 || submitting"
                      @click="publishAuto = true"
                    >
                      上传后自动发布
                    </button>
                    <button
                      type="button"
                      class="h-10 rounded-lg border px-2 text-xs font-medium transition"
                      :class="!publishAuto ? 'border-brand bg-brand-soft text-ink' : 'border-line bg-surface text-muted hover:bg-canvas'"
                      :aria-pressed="!publishAuto"
                      :disabled="postId > 0 || submitting"
                      @click="publishAuto = false"
                    >
                      仅存图集
                    </button>
                  </div>
                  <p v-if="postId > 0" class="mt-1 text-[11px] leading-relaxed text-muted">已建任务沿用建单时的发布授权。</p>
                </div>

                <div class="mt-3 border-t border-line pt-3">
                  <p class="tnum text-sm font-medium">
                    <template v-if="postId > 0">已提交 {{ uploadedCount }} / {{ imageCount }} 张</template>
                    <template v-else>共 {{ imageCount }} 张 · {{ formatBytes(totalSize) }}</template>
                  </p>
                  <p v-if="progressText" class="mt-1 text-xs leading-relaxed text-muted">{{ progressText }}</p>
                  <p v-else class="mt-1 text-xs leading-relaxed text-muted">封面 {{ coverTile?.name ?? '—' }}</p>
                </div>

                <div class="mt-3 space-y-2">
                  <button
                    type="button"
                    class="h-11 w-full rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60"
                    :disabled="busy || working || tiles.length === 0"
                    @click="submitFromWorkbench"
                  >
                    {{ postId > 0 ? '继续上传' : primaryLabel }}
                  </button>
                  <button
                    type="button"
                    class="h-9 w-full rounded-xl px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
                    :disabled="busy || working || tiles.length === 0"
                    @click="goDraft"
                  >
                    继续编辑（草稿页）
                  </button>
                  <button
                    v-if="finished"
                    type="button"
                    class="h-11 w-full rounded-xl px-3 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink"
                    @click="clearAll"
                  >
                    再发一组
                  </button>
                  <button
                    v-else-if="phase === 'failed' || phase === 'queued'"
                    type="button"
                    class="h-11 w-full rounded-xl px-3 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
                    :disabled="busy || working"
                    @click="discardSnapshot"
                  >
                    重新开始
                  </button>
                </div>
              </section>
            </div>
          </aside>
        </div>

        <div class="sticky bottom-0 z-30 -mx-5 mt-4 border-t border-line bg-surface px-5 py-2.5 lg:hidden">
          <div class="flex items-center gap-3">
            <div class="min-w-0 flex-1">
              <p class="tnum truncate text-sm font-medium">
                <template v-if="postId > 0">已提交 {{ uploadedCount }} / {{ imageCount }}</template>
                <template v-else>{{ imageCount }} 张 · {{ formatBytes(totalSize) }}</template>
              </p>
              <p class="truncate text-xs text-muted">{{ progressText !== '' ? progressText : '封面 ' + (coverTile?.name ?? '—') }}</p>
            </div>
            <button
              v-if="finished"
              type="button"
              class="h-11 shrink-0 rounded-xl px-3.5 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink"
              @click="clearAll"
            >
              再发一组
            </button>
            <button
              v-else-if="phase === 'failed' || phase === 'queued'"
              type="button"
              class="h-11 shrink-0 rounded-xl px-3.5 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
              :disabled="busy || working"
              @click="discardSnapshot"
            >
              重新开始
            </button>
            <button
              type="button"
              class="h-11 shrink-0 rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60"
              :disabled="busy || working || tiles.length === 0"
              @click="submitFromWorkbench"
            >
              {{ postId > 0 ? '继续上传' : primaryLabel }}
            </button>
            <button
              type="button"
              class="h-9 shrink-0 rounded-xl px-2 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
              :disabled="busy || working || tiles.length === 0"
              @click="goDraft"
            >
              编辑
            </button>
          </div>
        </div>
      </template>

      <!-- 视频预览：点击才创建对象 URL，关闭与离开页面都会释放。 -->
      <div
        v-if="previewUrl"
        class="fixed inset-0 z-50 flex items-center justify-center bg-ink/75 p-4"
        role="dialog"
        aria-modal="true"
        aria-label="视频预览"
        @click.self="closePreview"
      >
        <div class="relative w-full max-w-[720px]">
          <video
            :src="previewUrl"
            controls
            autoplay
            playsinline
            class="w-full rounded-2xl bg-ink transition-[filter] duration-200"
            :class="previewBlurred ? 'blur-lg' : ''"
            @click="previewRevealed = previewBlurred"
          />
          <button
            v-if="previewBlurred"
            type="button"
            class="absolute inset-0 flex items-end justify-center rounded-2xl bg-ink/25 pb-3 text-xs font-medium text-white"
            aria-label="点按揭开视频预览"
            @click="previewRevealed = true"
          >
            防社死模糊已开启，点按画面揭开
          </button>
          <button
            type="button"
            class="absolute -top-12 right-0 flex h-11 w-11 items-center justify-center rounded-lg bg-surface text-lg text-ink shadow transition hover:bg-canvas"
            aria-label="关闭预览"
            @click="closePreview"
          >
            ×
          </button>
        </div>
      </div>
    </main>

    <BackToTop lift-on-narrow />
  </div>
</template>

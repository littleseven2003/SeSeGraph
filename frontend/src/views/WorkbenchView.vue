<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute } from 'vue-router'
import AppHeader from '../components/AppHeader.vue'
import BackToTop from '../components/BackToTop.vue'
import DropZone from '../components/workbench/DropZone.vue'
import ImageGrid from '../components/workbench/ImageGrid.vue'
import ModeSwitch from '../components/workbench/ModeSwitch.vue'
import MetaPanel from '../components/workbench/MetaPanel.vue'
import TaskProgressCard from '../components/tasks/TaskProgressCard.vue'
import ThumbProgressDialog from '../components/workbench/ThumbProgressDialog.vue'
import TaskProgressDialog from '../components/workbench/TaskProgressDialog.vue'
import {
  applyEditDraft,
  changeCover,
  commitPost,
  createPost,
  fetchMediaBlob,
  fetchProgress,
  getEditDraft,
  pauseTask,
  publishPost,
  reorderImages,
  reportCompressedCount,
  republishPost,
  resumeTask,
  retryPost,
  saveEditDraft,
  stageEditDraft,
  stopTask,
  updateDraftMeta,
  uploadImage,
  uploadThumb,
  type ServerProgress,
} from '../api/posts.ts'
import { fetchPostDetail, type GalleryImage, type PostDetail } from '../api/gallery.ts'
import { ApiError } from '../api/client.ts'
import { makeCover } from '../utils/cover.ts'
import { THUMB_MAX_PIXELS, renderThumb, thumbGateTimeout, withTimeout } from '../utils/thumbs.ts'
import { classifySubmitError, quotaRetryDelay, type SubmitFailureKind } from '../utils/submit-failure.ts'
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
const draft = ref<PostMeta>({ title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' })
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

// ---- 编辑原图集（/posts/:id/workbench）----
// 只有这条路由按编号读取图集与待提交版本；普通 /workbench 仍是新建与续传。
const editTargetId = computed(() => {
  if (route.name !== 'post-workbench') return 0
  const raw = Number(route.params.id ?? '')
  return Number.isInteger(raw) && raw > 0 ? raw : 0
})
const editMode = computed(() => editTargetId.value > 0)
const editDetail = ref<PostDetail | null>(null)
const editLoading = ref(false)
const editPublished = computed(() => editDetail.value?.publish_state === 'published')
// editInitial 记录进入编辑时的元信息与清单，用于「未改动直接返回 / 有改动先确认」。
const editInitial = ref<{ keys: string[]; title: string; description: string; author: string; downloadUrl: string; processMethod: string; tags: string[]; coverId: string } | null>(null)
// editMissing 表示待提交版本里有条目缺少本地原件（刷新后无法补传）。
const editMissing = ref(false)

// ---- 导入缩略图闸门 ----
// 清单确定后先逐张生成小图：全部就绪才展示编辑详情，失败列名并可重试/移除/取消。
const importOpen = ref(false)
const importPhase = ref<'reading' | 'thumbs' | 'failed'>('reading')
const importTotal = ref(0)
const importDone = ref(0)
const importFailures = ref<{ name: string; reason: string }[]>([])
const importProblems = ref<string[]>([])
let importSeq = 0
let importPrevTiles: WorkbenchTile[] = []
let importPrevCover = ''
let importWait: (() => void) | null = null
let importTimer: number | undefined
// importIds 只统计本批导入的卡片：旧卡片迟到的结果不能把 X/N 提前推到满。
const importIds = new Set<string>()

// ---- 提交进度弹窗 ----
const submitOpen = ref(false)
const submitState = ref<'working' | 'done' | 'failed'>('working')
const submitPhase = ref<'compressing' | 'uploading' | 'queuing'>('compressing')
const submitNote = ref('')
// submitFailure 记录失败原因分类，弹窗据此区分上传繁忙/超时/清单不符与真正的停止。
const submitFailure = ref<SubmitFailureKind>('')
let beforeUnloadBound = false

// 总进度按四阶段的平均比例算，压缩阶段也能随着已处理项数推进。
const submitPercent = computed(() => {
  if (submitState.value === 'done') return 100
  if (stages.value.length === 0) return submitState.value === 'working' ? 2 : 0
  const sum = stages.value.reduce((total, item) => total + item.ratio, 0)
  return Math.max(2, Math.min(100, Math.round((sum / stages.value.length) * 100)))
})

// dialogBlocking 表示遮罩弹窗正在接管交互：页面主体与顶栏加 inert，焦点与点击都进不来。
const dialogBlocking = computed(
  () => importOpen.value || (submitOpen.value && submitState.value === 'working'),
)

const submitCanPause = computed(
  () => postId.value > 0 && (phase.value === 'uploading' || serverProgress.value?.status === 'uploading'),
)

// onBeforeUnload 在压缩/上传期间提示未保存：浏览器只显示通用文案，不能自定义。
function guardUnload(event: BeforeUnloadEvent): void {
  event.preventDefault()
  event.returnValue = ''
}

function beginSubmitGuard(): void {
  if (beforeUnloadBound) return
  beforeUnloadBound = true
  window.addEventListener('beforeunload', guardUnload)
}

function endSubmitGuard(): void {
  if (!beforeUnloadBound) return
  beforeUnloadBound = false
  window.removeEventListener('beforeunload', guardUnload)
}

// 开关重新开启的瞬间把两处临时揭开记录一起复位，避免切页后“漏光”。
watch(blurEnabled, (on) => {
  if (!on) return
  coverRevealed.value = false
  previewRevealed.value = false
})

async function openPreview(id: string): Promise<void> {
  const tile = tiles.value.find((item) => item.id === id)
  if (!tile || tile.kind !== 'video') return
  closePreview()
  previewTile.value = tile
  previewRevealed.value = false
  // 编辑原图集时已存视频没有本地原件：按物理序号回源取一次再播放。
  if (tile.stored === true && tile.blob.size === 0 && tile.serverOrder !== undefined && postId.value > 0) {
    try {
      const blob = await fetchMediaBlob(postId.value, tile.serverOrder)
      if (previewTile.value?.id !== id) return
      previewUrl.value = URL.createObjectURL(blob)
    } catch {
      pushError('视频预览读取失败，请稍后重试')
    }
    return
  }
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
  let serverReceived = 0
  if (progress !== null) {
    for (const image of progress.images) {
      if (image.status === 'uploaded' || image.status === 'stored' || image.status === 'failed') serverReceived += 1
    }
  }
  // 上传期间轮询有延迟：客户端逐项回包的结果先计入，取两者最大值，进度条不会停在旧快照。
  return Math.max(uploadedCount.value, serverReceived)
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
    // 本轮刚压缩完时以本地记录为准：任务在压缩前就建好，服务端的 compressed_count 可能还是 0。
    // 没有本地记录时读服务端；旧任务缺该字段才给 null（显示「未记录」）。
    compressedCount:
      compressDone.value !== null
        ? Math.max(compressDone.value, serverProgress.value?.compressed_count ?? 0)
        : serverProgress.value
          ? serverProgress.value.compressed_count ?? null
          : 0,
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

// 同页切换 ?resume=<id> 或进入 /posts/:id/workbench 不会重新挂载组件，这里跟着路由重新初始化。
watch(
  () => [route.name, route.params.id, route.query.resume],
  () => {
    if (route.name !== 'workbench' && route.name !== 'post-workbench') return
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
  draft.value = { title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' }
  message.value = ''
  modeTouched = false
  // 编辑原图集与导入闸门的状态不带到下一条路由。
  editDetail.value = null
  editLoading.value = false
  editInitial.value = null
  editMissing.value = false
  importSeq += 1
  importOpen.value = false
  importWait = null
  importPrevTiles = []
  importPrevCover = ''
  importFailures.value = []
  importProblems.value = []
  submitOpen.value = false
  submitState.value = 'working'
  endSubmitGuard()
  // 只清本页展示，不动本机快照：离开或重新进入续传时提示还能回来。
  resetProgressView()
}

// applyRoute 先把设置与续传进度读完再开放文件入口，
// 避免用户先拖入 ZIP 或先重选原图时用到还没确定的规则。
async function applyRoute(targetID: number): Promise<void> {
  const seq = (initSeq += 1)
  ready.value = false
  resetForRoute()
  // 编辑原图集走独立初始化：按编号读图集、待提交版本与进度，不读本机续传快照。
  if (editTargetId.value > 0) {
    await loadEditRoute(editTargetId.value, seq)
    if (seq === initSeq) ready.value = true
    return
  }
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
    if (tile.stored === true) continue
    if (verdictFor(tile).state === 'pending' && !localCompress.has(tile.id)) {
      localCompress.request(tile.id)
    }
  }
  await localCompress.idle()

  // photo 模式额外按 Telegram sendPhoto 尺寸规则复核：宽高和 ≤10000、长宽比 ≤20:1。
  // 已压缩产物在 fitScale 内本就合规；这里主要兜住“小于压缩阈值/保留原图”等未过压缩的原件。
  if (frozenMode === 'photo') {
    for (const tile of tiles.value) {
      if (tile.stored === true) continue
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
    if (tile.stored === true) continue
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
  // 已存在服务端的媒体直接展示站内小图：不重新下载原件，也不改写封面缩略图。
  if (tile.missingSource === true) {
    clearCover()
    return
  }
  if (tile.stored === true) {
    if (token !== coverSeq || coverTile.value?.id !== tile.id) return
    coverPreview.value = tile.thumbUrl
    coverDataUrl.value = ''
    coverBytes.value = 0
    coverOwnerId.value = tile.id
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
  // 导入阶段只生成小图：高保真压缩统一放到提交阶段，避免和小图交错拖慢导入。
  for (const tile of tiles.value) queueLocalThumb(tile)
}

// renderLocalThumb 给单张生成加截止时间：异常图片不会把整条串行队列拖住。
function renderLocalThumb(blob: Blob): Promise<Blob> {
  return withTimeout(renderThumb(blob, THUMB_MAX_PIXELS), 20_000, '缩略图生成超时，可重试')
}

// localThumbs 按稳定 ID 去重并校验回写：重排、删除、清空与离页都有确定的回收口径。
// 生成前与回写前各确认一次该项仍在列表里，迟到的结果不会挂回网格。
const localThumbs = new LocalThumbScheduler(thumbQueue, {
  isAlive: (id) => tiles.value.some((tile) => tile.id === id),
  render: async (id) => {
    const tile = tiles.value.find((item) => item.id === id)
    if (tile === undefined) throw new Error('该项已不在列表中')
    // 编辑原图集时已存媒体没有本地原件：按物理序号回源取一次，只为生成小图。
    if (tile.stored === true && tile.blob.size === 0 && tile.serverOrder !== undefined && postId.value > 0) {
      const blob = await fetchMediaBlob(postId.value, tile.serverOrder)
      if (tile.kind === 'video') {
        const meta = await extractVideoMeta(blob).catch(() => null)
        const poster = meta?.poster
        if (poster === undefined || poster === null) throw new Error('视频首帧读取失败')
        return renderLocalThumb(poster)
      }
      return renderLocalThumb(blob)
    }
    const source = tile.kind === 'video' ? (tile.posterBlob ?? tile.blob) : tile.blob
    return renderLocalThumb(source)
  },
  attach: (id, blob) => {
    const tile = tiles.value.find((item) => item.id === id)
    if (tile === undefined) return
    tile.thumbBlob = blob
    tile.thumbUrl = URL.createObjectURL(blob)
    tile.thumbFailed = false
  },
  settle: (id, outcome, reason) => {
    const tile = tiles.value.find((item) => item.id === id)
    if (tile === undefined) return
    // 失败要落到卡片上：网格显示可重试的失败占位并带原因，导入弹窗逐项列出。
    if (outcome === 'failed') {
      tile.thumbFailed = true
      tile.thumbError = reason === '' ? '缩略图生成失败' : (reason ?? '缩略图生成失败')
    }
    if (importPhase.value !== 'thumbs' || importWait === null) return
    if (!importIds.has(id)) return
    importDone.value += 1
    if (outcome === 'failed') importFailures.value = [...importFailures.value, { name: tile.name, reason: tile.thumbError ?? '缩略图生成失败' }]
    if (importDone.value >= importTotal.value) {
      const resume = importWait
      importWait = null
      resume()
    }
  },
})

// queueLocalThumb 生成网格用的 512px 小图；网格只挂这份小图，绝不挂原图 Blob。
// 失败落到卡片状态上，由导入弹窗或网格的重试入口显式补生成。
function queueLocalThumb(tile: WorkbenchTile): void {
  if (tile.thumbUrl !== '' || tile.thumbBlob !== undefined) return
  if (tile.thumbFailed === true) return
  // 导入闸门开着时按「唯一条目」推进 X/N：重排会再次调用这里，同一 ID 不能重复计数。
  if (importOpen.value && importPhase.value === 'thumbs' && !importIds.has(tile.id)) {
    importIds.add(tile.id)
    importTotal.value += 1
  }
  localThumbs.request(tile.id)
}

// localCompress 只在提交阶段按需压缩超出阈值的静态图；
// 与缩略图共用同一条串行队列，同一时刻只有一张原图展开进内存。
const localCompress = new LocalCompressScheduler(thumbQueue, {
  isAlive: (id) => tiles.value.some((tile) => tile.id === id),
  run: async (id) => {
    await compressTile(id)
  },
  settle: () => {
    // 提交弹窗里按实际处理项数推进压缩阶段。
    if (submitting.value) {
      compressDone.value = (compressDone.value ?? 0) + 1
      if (submitOpen.value && submitState.value === 'working') submitPhase.value = 'compressing'
    }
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
  // 模式只影响判定与提交时的压缩目标，草稿可自由切换并回到原图重新评估；压缩仍留到提交。
  resetToSource()
  localCompress.reset()
  announceStatus()
  void refreshCover()
}

function onAutoCompress(enabled: boolean): void {
  if (locked.value) return
  autoCompress.value = enabled
  saveAutoCompress(storage, enabled)
  resetToSource()
  localCompress.reset()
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

// beginImport 打开导入弹窗并记下当前画布：取消时原样恢复，不丢已选媒体。
function beginImport(): number {
  importSeq += 1
  importPrevTiles = tiles.value.slice()
  importPrevCover = coverId.value
  importOpen.value = true
  importPhase.value = 'reading'
  importTotal.value = 0
  importDone.value = 0
  importFailures.value = []
  importProblems.value = []
  importIds.clear()
  return importSeq
}

// releaseAbsent 回收已经不在画布上的旧卡片：取消要恢复它们，所以只能等导入真正完成后再释放。
function releaseAbsent(previous: WorkbenchTile[]): void {
  for (const tile of previous) {
    if (tiles.value.some((item) => item.id === tile.id)) continue
    if (tile.previewUrl !== '') URL.revokeObjectURL(tile.previewUrl)
    if (tile.thumbUrl !== '') URL.revokeObjectURL(tile.thumbUrl)
    tile.thumbBlob = undefined
  }
}

// finishImport 关闭闸门并展示编辑详情；旧画布在此时才回收。
function finishImport(): void {
  if (importTimer !== undefined) {
    window.clearTimeout(importTimer)
    importTimer = undefined
  }
  importWait = null
  importOpen.value = false
  importPhase.value = 'thumbs'
  releaseAbsent(importPrevTiles)
  importPrevTiles = []
  void nextTick(() => window.scrollTo({ top: 0, behavior: 'smooth' }))
}

// cancelImport 作废本批：在途小图结果丢弃，恢复导入前的媒体与封面。
function cancelImport(): void {
  importSeq += 1
  if (importTimer !== undefined) {
    window.clearTimeout(importTimer)
    importTimer = undefined
  }
  // 结束等待：正在 await 的导入函数要能继续走到 finally，否则导入锁（working）永不释放。
  const waiting = importWait
  importWait = null
  waiting?.()
  importOpen.value = false
  const current = tiles.value
  tiles.value = importPrevTiles
  coverId.value = importPrevCover
  for (const tile of current) {
    if (importPrevTiles.some((item) => item.id === tile.id)) continue
    if (tile.previewUrl !== '') URL.revokeObjectURL(tile.previewUrl)
    if (tile.thumbUrl !== '') URL.revokeObjectURL(tile.thumbUrl)
    tile.thumbBlob = undefined
  }
  importPrevTiles = []
  // 作废在途生成，再给恢复出来的卡片补上还没生成的小图。
  localThumbs.reset()
  for (const tile of tiles.value) queueLocalThumb(tile)
  void refreshCover()
  message.value = '已取消本次导入'
}

// runThumbGate 清单确定后逐张等待小图：全部结束按失败项进入 failed，或直接完成。
// 超过 120 秒仍未结束的项按失败处理，避免弹窗无限转圈。
async function runThumbGate(seq: number, apply: () => void): Promise<void> {
  if (seq !== importSeq) return
  importPhase.value = 'thumbs'
  importTotal.value = 0
  importDone.value = 0
  importFailures.value = []
  importIds.clear()
  let resolve: (() => void) | null = null
  const waiting = new Promise<void>((done) => {
    resolve = done
  })
  importWait = resolve
  apply()
  if (importTotal.value === 0) {
    finishImport()
    return
  }
  importTimer = window.setTimeout(() => {
    for (const tile of tiles.value) {
      if (tile.thumbUrl === '' && tile.thumbFailed !== true) {
        tile.thumbFailed = true
        tile.thumbError = '生成超时，可重试'
        importFailures.value = [...importFailures.value, { name: tile.name, reason: '生成超时，可重试' }]
      }
    }
    const resume = importWait
    importWait = null
    resume?.()
  }, thumbGateTimeout(importTotal.value))
  await waiting
  if (seq !== importSeq) return
  if (importTimer !== undefined) {
    window.clearTimeout(importTimer)
    importTimer = undefined
  }
  if (importFailures.value.length > 0) {
    importPhase.value = 'failed'
    return
  }
  finishImport()
}

// retryImportFailures 只重排失败项：成功项不再解码，进度从 0 重新计。
function retryImportFailures(): void {
  const failed = tiles.value.filter((tile) => tile.thumbFailed === true)
  if (failed.length === 0) {
    finishImport()
    return
  }
  void runThumbGate(importSeq, () => {
    for (const tile of failed) {
      tile.thumbFailed = false
      tile.thumbError = ''
      queueLocalThumb(tile)
    }
  })
}

// continueWithFailures 失败项不阻塞整体：保留可重试占位直接进入编辑详情。
function continueWithFailures(): void {
  importFailures.value = []
  finishImport()
  message.value = '已带占位继续，失败项可在网格中逐项重试'
}

// removeImportFailures 移除生成不出小图的项后继续：保留其余媒体进入编辑详情。
function removeImportFailures(): void {
  const failed = tiles.value.filter((tile) => tile.thumbFailed === true)
  let next = tiles.value
  for (const tile of failed) next = removeItem(next, tile.id)
  tiles.value = assignSortOrders(next)
  for (const tile of failed) {
    if (tile.previewUrl !== '') URL.revokeObjectURL(tile.previewUrl)
    if (tile.thumbUrl !== '') URL.revokeObjectURL(tile.thumbUrl)
  }
  if (tiles.value.length === 0) {
    cancelImport()
    message.value = '没有可保留的媒体，已取消本次导入'
    return
  }
  finishImport()
}

async function onZip(file: File): Promise<void> {
  const seq = beginImport()
  working.value = true
  message.value = ''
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
    if (seq !== importSeq) return
    if (!result.ok) {
      // 解压被取消（清空或离开）时不当作错误提示，避免把用户的主动操作报成失败。
      importOpen.value = false
      if (result.cancelled === true) {
        message.value = '已取消本次解压'
        return
      }
      pushError(result.error)
      return
    }
    if (entries.length > MAX_IMAGE_COUNT) {
      importOpen.value = false
      pushError(`单个帖子最多 ${MAX_IMAGE_COUNT} 张图片，请先精简压缩包`)
      return
    }
    // 压缩包内同样统一预处理：视频读首帧、标记动图，高保真压缩留到提交阶段。
    const problems: string[] = []
    const next = await prepareTiles(entries, problems)
    if (seq !== importSeq) return
    // 续传重选压缩包：按名称与原始体积复用快照里的条目身份，刷新后不会换新 key。
    if (snapshot.value !== null) {
      for (const tile of next) {
        const matched = snapshot.value.files.find(
          (file) => file.name === tile.name && file.size === (tile.sourceSize ?? tile.size),
        )
        if (matched !== undefined && matched.itemKey !== undefined && matched.itemKey !== '') tile.id = matched.itemKey
      }
    }
    importProblems.value = problems
    metaText.value = result.metaText
    metaSource.value = result.metaText === '' ? '' : result.metaName
    await runThumbGate(seq, () => {
      applyTiles(next)
      restoreOrder()
    })
    if (seq !== importSeq) return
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
    importOpen.value = false
    pushError('压缩包读取失败，请确认文件完整且没有加密')
  } finally {
    working.value = false
  }
}

async function onImages(files: File[], unread: string[] = []): Promise<void> {
  const seq = beginImport()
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
      importOpen.value = false
      pushError(selectionSummary(tally))
      return
    }
    const problems: string[] = []
    const accepted = await prepareTiles(entries, problems)
    if (seq !== importSeq) return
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
      importOpen.value = false
      pushError([selectionSummary(tally), ...problems].join('；'))
      return
    }
    importProblems.value = problems
    // 文件夹与多图入口默认按文件名自然排序；续传时失配的旧选择整体替换掉。
    const sorted = sortByNaturalName(accepted, (tile) => tile.name)
    if (replace) coverId.value = ''
    await runThumbGate(seq, () => {
      applyTiles(appendSelection(replace ? [] : tiles.value, sorted, replace))
      restoreOrder()
    })
    if (seq !== importSeq) return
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
    void refreshCover()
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
  // 编辑原图集时封面随待提交版本一起保存，不在这里单独改远端。
  if (editMode.value) return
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
    const current = next[image.sort_order]
    if (image.status === 'stored') {
      next[image.sort_order] = 'stored'
    } else if (image.status === 'uploaded') {
      // 已存入频道的项不因旧快照回退。
      if (current !== 'stored') next[image.sort_order] = 'uploaded'
    } else if (image.status === 'failed') {
      if (current !== 'uploaded' && current !== 'stored') next[image.sort_order] = 'failed'
    } else if (current === undefined || current === 'pending') {
      // 不把客户端刚标记为上传中的项降回 pending，避免进度条抖动。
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
  // 换一批文件：作废在途生成与压缩，迟到的结果不再挂回空网格。
  importSeq += 1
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
  draft.value = { title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' }
  compressDone.value = null
  // 先按当前任务编号清掉它自己的槽位，再放开引用；新草稿没有编号就不动存储。
  resetProgress(snapshot.value?.postId ?? (postId.value > 0 ? postId.value : undefined))
  snapshot.value = null
  resumableHint.value = loadTask(storage)
  resetToDefaultMode()
}

const router = useRouter()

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
    download_url: draft.value.downloadUrl.trim(),
    process_method: draft.value.processMethod.trim(),
    upload_mode: mode.value,
    image_count: tiles.value.length,
    cover_thumbnail: coverReady ? coverDataUrl.value : '',
    cover_sort_order: coverReady ? chosenOrder : 0,
    // 稳定条目身份清单，服务端据此预建 pending 行。
    item_keys: tiles.value.map((item) => item.id),
    // 任务在压缩前就建好，此时还没有处理项：不写 0，避免刷新后进度卡误显示「压缩 0/N」。
    // 本轮压缩完成后由本地 compressDone 驱动阶段条，服务端旧值只作后备。
    compressed_count: compressDone.value !== null && compressDone.value > 0 ? compressDone.value : undefined,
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

// 发布：校验 → 冻结任务清单并写续传快照 → 压缩 → 按服务端进度补传 → 提交入队。
// intent=auto 表示管理员在提交时明确选了「提交并发布」，服务端会持久化并在同步完成后自动入队。
async function publish(intent: 'auto' | 'manual' = 'manual'): Promise<void> {
  // 提交锁覆盖压缩与上传整段：双击、换模式、排序都不能插进来。
  // 压缩/上传进行中、正在追加文件或解包 ZIP 时都不接受新的提交。
  if (submitBlocked({ busy: busy.value, submitting: submitting.value }) || working.value) return
  if (editMode.value) {
    await submitEdit()
    return
  }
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
  compressDone.value = 0
  submitOpen.value = true
  submitState.value = 'working'
  submitPhase.value = 'compressing'
  submitFailure.value = ''
  submitNote.value = '正在固定任务清单并压缩本次媒体…'
  beginSubmitGuard()
  try {
    // 先建任务并写入续传快照，再压缩：压缩阶段关页也已经有任务可续传。
    const id = await ensureTask(intent, routeRound)
    if (routeRound !== initSeq) return
    if (id === null) {
      submitState.value = 'failed'
      submitFailure.value = 'mismatch'
      submitNote.value = '任务清单与本地文件不一致，请重新选择同一批文件后再提交。'
      endSubmitGuard()
      return
    }
    const frozen = freezeSubmitStrategy(mode.value, autoCompress.value)
    const compression = await compressForSubmit(frozen.mode, frozen.autoCompress)
    if (routeRound !== initSeq) return
    if (compression.problem !== '') {
      submitState.value = 'failed'
      submitFailure.value = 'compress'
      submitNote.value = compression.problem
      pushError(compression.problem)
      endSubmitGuard()
      return
    }
    if (compression.summary !== '') message.value = compression.summary
    compressDone.value = tiles.value.length
    // 压缩完成即写回服务端，关页后任务页显示实际压缩数而不是「未记录」。
    await reportCompressedCount(id, compressDone.value).catch(() => {})

    submitPhase.value = 'uploading'
    submitNote.value = `正在上传 ${tiles.value.length} 项媒体，已完成上传的项不会重复上传…`
    phase.value = 'creating'
    await runUpload(intent, routeRound)
    if (routeRound !== initSeq) return
    const controlState = serverProgress.value?.control_state ?? 'running'
    if ((phase.value as Phase) === 'queued') {
      submitState.value = 'done'
      submitNote.value = '任务已进入上传队列，可以关闭此页面；同步与发布继续在服务端运行。'
    } else if (controlState === 'stopped') {
      submitState.value = 'failed'
      submitFailure.value = 'stopped'
      submitNote.value = '任务已停止，不再上传或发布。'
    } else if (controlState === 'paused') {
      submitState.value = 'done'
      submitNote.value = '任务已暂停，可以关闭此页面；继续上传只会补未完成的项。'
    } else {
      submitState.value = 'failed'
      if (submitFailure.value === '') submitFailure.value = 'upload'
      if (submitNote.value === '') submitNote.value = '本轮上传未完成，可继续上传补齐未完成的项。'
    }
    endSubmitGuard()
  } catch (error) {
    if (routeRound === initSeq) {
      submitState.value = 'failed'
      submitFailure.value = classifySubmitError(error)
      submitNote.value = error instanceof ApiError ? error.message : '提交失败，请稍后重试。'
      endSubmitGuard()
    }
  } finally {
    submitting.value = false
  }
}

// continueFailedSubmit 从失败弹窗直接续传：先关弹窗再走同一提交流程，
// 服务端已接收清单会在 runUpload 里重新拉取，只补未完成的项。
async function continueFailedSubmit(): Promise<void> {
  submitOpen.value = false
  submitFailure.value = ''
  await publish(publishAuto.value ? 'auto' : 'manual')
}

// uploadImageWithQuotaRetry 对「上传繁忙」做有限退避：只重试当前项，最多 3 次尝试，
// 避免 503 等待名额超时把整批判失败；暂停或停止后立即放弃重试。
async function uploadImageWithQuotaRetry(
  postIdValue: number,
  item: { sortOrder: number; tile: WorkbenchTile },
  round: number,
  signal?: AbortSignal,
): Promise<Awaited<ReturnType<typeof uploadImage>>> {
  let attempt = 0
  for (;;) {
    try {
      return await uploadImage(postIdValue, item.sortOrder, item.tile.blob, item.tile.mime, round, signal, item.tile.id)
    } catch (error) {
      if (error instanceof ApiError && error.status === 503 && attempt < 2 && signal?.aborted !== true) {
        await new Promise((resolve) => setTimeout(resolve, quotaRetryDelay(attempt)))
        attempt += 1
        continue
      }
      throw error
    }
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
      if (progress.status === 'failed') {
        submitFailure.value = 'upload'
        submitNote.value = progress.error !== undefined && progress.error !== ''
          ? progress.error
          : '服务端任务已失败，可到任务页重试失败图片。'
      }
      applyServerProgress(progress)
      startPolling(id)
      return
    }

    // 按稳定条目身份算缺项：已接收项复用，只补新增/替换/缺失；旧任务无 key 时自动回落按序号。
    const planned = planUploadsByKey(progress, tiles.value.map((item) => item.id))
    if ('error' in planned) {
      phase.value = 'idle'
      submitFailure.value = 'mismatch'
      submitNote.value = planned.error
      pushError(planned.error)
      return
    }

    // 上传一开始就展示服务端进度，并立即启动轮询：不能等 commit 后，
    // 否则整个上传期间弹窗只读建单时的旧快照，进度会停住或最后跳满。
    applyServerProgress(progress)
    phase.value = 'uploading'
    startPolling(id)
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
        const uploaded = await uploadImageWithQuotaRetry(id, item, round, uploadAbort?.signal)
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
      submitFailure.value = classifySubmitError(failure.error)
      const reason = failure.error instanceof ApiError ? failure.error.message : '网络中断或超时'
      submitNote.value = `第 ${failure.index + 1}/${queue.length} 项 ${item.tile.name} 上传失败：${reason}`
      pushError(`${submitNote.value}；点「继续上传」只补未完成的项`)
      return
    }

    const committed = await commitPost(id, undefined, round)
    if (routeRound !== initSeq || postId.value !== id) return
    phase.value = committed.status === 'queued' ? 'queued' : 'failed'
    if (committed.missing && committed.missing.length > 0) {
      submitFailure.value = 'commit'
      submitNote.value = '还有图片未上传完整，点「继续上传」只补未完成的项。'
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
    submitFailure.value = classifySubmitError(error)
    submitNote.value = error instanceof ApiError ? error.message : '发布失败，请稍后重试'
    pushError(submitNote.value)
  }
}

// ---- 编辑原图集：读取、还原、提交与返回 ----

function apiMessageOf(error: unknown, fallback: string): string {
  return error instanceof ApiError && error.message !== '' ? error.message : fallback
}

interface EditCurrent {
  keys: string[]
  title: string
  description: string
  author: string
  downloadUrl: string
  processMethod: string
  tags: string[]
  coverId: string
}

function editCurrent(): EditCurrent {
  return {
    keys: tiles.value.map((tile) => tile.id),
    title: draft.value.title.trim(),
    description: draft.value.description.trim(),
    author: draft.value.author.trim(),
    downloadUrl: draft.value.downloadUrl.trim(),
    processMethod: draft.value.processMethod.trim(),
    tags: draft.value.tags,
    coverId: coverId.value,
  }
}

// editSnapshot 记下进入编辑时的状态，用于「未改动直接返回 / 有改动先确认」。
function editSnapshot(): EditCurrent {
  return editCurrent()
}

function hasEditChanges(): boolean {
  const initial = editInitial.value
  if (initial === null) return false
  const now = editCurrent()
  return (
    now.keys.join('\u0000') !== initial.keys.join('\u0000') ||
    now.title !== initial.title ||
    now.description !== initial.description ||
    now.author !== initial.author ||
    now.downloadUrl !== initial.downloadUrl ||
    now.processMethod !== initial.processMethod ||
    now.tags.join('\u0000') !== initial.tags.join('\u0000') ||
    now.coverId !== initial.coverId
  )
}

// buildEditTile 把服务端已存条目还原成一张只读卡片：使用站内缩略图，不下载原件。
function buildEditTile(target: number, key: string, index: number, image: GalleryImage | undefined): WorkbenchTile {
  const done = image !== undefined && (image.status === 'stored' || image.status === 'uploaded')
  const missing = image === undefined || (!done && image.file_size === 0)
  const mime = image?.mime_type ?? ''
  // 只信服务端已落盘的 thumb_url；没有时留空，交给调度器用原媒体现生成一次。
  const thumb = image === undefined || !done ? '' : image.thumb_url
  return {
    id: key,
    name: image !== undefined && image.short_code !== '' ? `已存媒体 ${image.short_code}` : `第 ${index + 1} 项`,
    size: image?.file_size ?? 0,
    sourceSize: image?.file_size ?? 0,
    mime,
    kind: mime.startsWith('video/') ? 'video' : 'image',
    blob: new Blob([]),
    sortOrder: 0,
    previewUrl: '',
    thumbUrl: thumb,
    stored: done,
    shortCode: image?.short_code ?? '',
    serverOrder: image?.sort_order,
    missingSource: missing,
    thumbFailed: false,
  }
}

// loadEditRoute 读取当前图集与待提交版本：只有明确的 404 才按「没有编辑草稿」处理。
async function loadEditRoute(target: number, seq: number): Promise<void> {
  editLoading.value = true
  message.value = ''
  try {
    const detail = await fetchPostDetail(target)
    if (seq !== initSeq) return
    const progress = await fetchProgress(target).catch(() => null)
    if (seq !== initSeq) return
    let edit: Awaited<ReturnType<typeof getEditDraft>> = null
    let draftUnavailable = false
    try {
      edit = await getEditDraft(target)
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 404)) draftUnavailable = true
    }
    if (seq !== initSeq) return

    editDetail.value = detail
    postId.value = detail.id
    serverProgress.value = progress
    mode.value = detail.upload_mode === 'document' ? 'document' : 'photo'
    autoCompress.value = readAutoCompress(storage)
    phase.value = progress === null ? 'queued' : progress.status === 'uploading' ? 'idle' : progress.status === 'failed' ? 'failed' : 'queued'

    const imageByKey = new Map<string, GalleryImage>()
    for (const image of detail.images) {
      const key = image.item_key ?? ''
      if (key !== '') imageByKey.set(key, image)
    }
    let keys: string[] = []
    if (edit !== null && edit.keys.length > 0) {
      keys = edit.keys.filter((key) => key.trim() !== '')
    } else {
      // detail.images 已按版本成员表顺序返回（对外的展示顺序）；不能再按物理 sort_order 排，
      // 否则已发布图集换序后重新打开会退回旧顺序。
      keys = detail.images
        .map((image) => image.item_key ?? '')
        .filter((key) => key !== '')
    }
    const next = keys.map((key, index) => buildEditTile(target, key, index, imageByKey.get(key)))

    const meta = edit ?? {
      title: detail.title,
      description: detail.description,
      author_name: detail.author_name,
      download_url: detail.download_url,
      process_method: detail.process_method,
      tags: detail.tags,
      cover_sort_order: detail.cover_sort_order,
    }
    draft.value = {
      title: meta.title,
      description: meta.description,
      tags: [...(meta.tags ?? [])],
      author: meta.author_name,
      downloadUrl: meta.download_url ?? '',
      processMethod: meta.process_method ?? '',
    }
    const coverOrder = meta.cover_sort_order > 0 ? meta.cover_sort_order : detail.cover_sort_order
    applyTiles(next)
    coverId.value = next[coverOrder - 1]?.id ?? next[0]?.id ?? ''
    void refreshCover()
    // 进度标记按展示顺序恢复，物理序号与展示顺序可能不同。
    const statusesNext: Record<number, UploadStatus> = {}
    for (const tile of tiles.value) statusesNext[tile.sortOrder] = tile.stored === true ? 'stored' : 'pending'
    statuses.value = statusesNext
    editMissing.value = tiles.value.some((tile) => tile.missingSource === true)
    editInitial.value = editSnapshot()
    if (draftUnavailable) {
      message.value = '待提交版本读取失败，已按当前版本展示；保存时会重新建立待提交版本。'
    } else if (edit !== null) {
      message.value = '已恢复上次未提交的修改，可继续编辑后保存。'
    }
  } catch (error) {
    if (seq !== initSeq) return
    pushError(
      error instanceof ApiError && error.status === 404
        ? '图集不存在或已被删除'
        : apiMessageOf(error, '读取图集失败，请返回图集页重试'),
    )
  } finally {
    if (seq === initSeq) editLoading.value = false
  }
}

// refreshEditState 应用成功后重新读取图集与进度，并把新增条目标记为已存。
async function refreshEditState(target: number, routeRound: number): Promise<void> {
  const [detail, progress] = await Promise.all([
    fetchPostDetail(target).catch(() => null),
    fetchProgress(target).catch(() => null),
  ])
  if (routeRound !== initSeq || editTargetId.value !== target) return
  if (detail !== null) editDetail.value = detail
  if (progress !== null) {
    serverProgress.value = progress
    phase.value = progress.status === 'uploading' ? 'idle' : progress.status === 'failed' ? 'failed' : 'queued'
    const byKey = new Map(
      progress.images.filter((image) => (image.item_key ?? '') !== '').map((image) => [image.item_key as string, image]),
    )
    for (const tile of tiles.value) {
      const row = byKey.get(tile.id)
      if (row === undefined) continue
      tile.serverOrder = row.sort_order
      if (row.status === 'stored' || row.status === 'uploaded') {
        tile.stored = true
        tile.missingSource = false
      }
    }
  }
  editMissing.value = tiles.value.some((tile) => tile.missingSource === true)
}

// uploadNewItems 只补本次新增的本地媒体：按条目身份对齐服务端行，旧图零重传。
async function uploadNewItems(
  target: number,
  progress: ServerProgress,
  round: number,
  routeRound: number,
): Promise<void> {
  const local = tiles.value.filter((tile) => tile.stored !== true && tile.missingSource !== true)
  if (local.length === 0) return
  const planned = planUploadsByKey(progress, local.map((tile) => tile.id))
  if ('error' in planned) throw new Error(planned.error)
  if (planned.plan.pending.length === 0) return
  const queue = planUploadQueue(local, planned.plan.pending)
  const concurrency = effectiveUploadConcurrency(
    readUploadConcurrency(window.localStorage),
    rules.value.uploadConcurrency,
  )
  const failure = await runUploadPool(queue, concurrency, async (item) => {
    if (routeRound !== initSeq) return
    statuses.value = { ...statuses.value, [item.sortOrder]: 'uploading' }
    const uploaded = await uploadImage(
      target,
      item.sortOrder,
      item.tile.blob,
      item.tile.mime,
      round,
      undefined,
      item.tile.id,
    )
    if (routeRound !== initSeq) return
    statuses.value = { ...statuses.value, [item.sortOrder]: 'uploaded' }
    queueThumbQuietly(target, item.sortOrder, item.tile, uploaded.media_version)
  })
  if (failure !== null) throw failure.error
}

// syncServerOrders 应用新版本后按 key 取回物理序号：追加项的物理序号是 MAX+1，
// 与展示顺序不同，读原图生成封面时必须用物理序号，不能拿展示下标去取。
async function syncServerOrders(target: number): Promise<void> {
  const progress = await fetchProgress(target).catch(() => null)
  if (progress === null) return
  const byKey = new Map(
    progress.images.filter((image) => (image.item_key ?? '') !== '').map((image) => [image.item_key as string, image]),
  )
  for (const tile of tiles.value) {
    const row = byKey.get(tile.id)
    if (row !== undefined) tile.serverOrder = row.sort_order
  }
}

// pushEditCover 更换封面时生成新的缩略图并写回：已存媒体按物理序号回源读取。
async function pushEditCover(target: number): Promise<void> {
  const tile = coverTile.value
  if (tile === undefined) return
  let dataUrl = coverDataUrl.value
  if (dataUrl === '' || coverOwnerId.value !== tile.id) {
    const source =
      tile.stored === true
        ? await fetchMediaBlob(target, tile.serverOrder ?? tile.sortOrder)
        : tile.posterBlob ?? tile.blob
    const cover = await makeCover(source)
    dataUrl = cover.dataUrl
  }
  await changeCover(target, tile.sortOrder, dataUrl)
}

// draftCoverThumbnail 草稿/暂停任务保存封面：换了封面且本地没有缩略图时，按条目回源生成一份。
async function draftCoverThumbnail(target: number): Promise<string> {
  const initial = editInitial.value
  if (initial === null || initial.coverId === coverId.value) return ''
  const tile = coverTile.value
  if (tile === undefined) return ''
  if (coverDataUrl.value !== '' && coverOwnerId.value === tile.id) return coverDataUrl.value
  try {
    const source =
      tile.stored === true
        ? await fetchMediaBlob(target, tile.serverOrder ?? tile.sortOrder)
        : tile.posterBlob ?? tile.blob
    return (await makeCover(source)).dataUrl
  } catch {
    return ''
  }
}

// submitEdit 统一保存入口：上传中/暂停中的任务走元信息+重排+补传；已完成图集走待提交版本→暂存→补传→应用。
async function submitEdit(): Promise<void> {
  const detail = editDetail.value
  if (detail === null) return
  if (submitBlocked({ busy: busy.value, submitting: submitting.value }) || working.value) return
  message.value = ''
  if (tiles.value.length === 0) {
    pushError('请至少保留一项媒体')
    return
  }
  if (draft.value.title.trim() === '') {
    pushError('请填写总标题')
    return
  }
  if (editMissing.value) {
    pushError('有待提交条目缺少本地原件，请移除该条目或重新选择文件后再保存')
    return
  }
  const publishing = detail.publish_state === 'published'
  submitting.value = true
  const routeRound = initSeq
  submitOpen.value = true
  submitState.value = 'working'
  submitPhase.value = 'compressing'
  submitFailure.value = ''
  submitNote.value = publishing ? '正在保存修改，随后更新 Telegraph 页面…' : '正在保存修改…'
  beginSubmitGuard()
  try {
    const keys = tiles.value.map((tile) => tile.id)
    const coverOrder = Math.max(1, tiles.value.findIndex((tile) => tile.id === coverId.value) + 1)
    // 编辑提交同样走工作台的压缩与 photo 尺寸校验：新增媒体不能把超限原件直接传给 Telegram。
    const frozen = freezeSubmitStrategy(mode.value, autoCompress.value)
    const compression = await compressForSubmit(frozen.mode, frozen.autoCompress)
    if (routeRound !== initSeq) return
    if (compression.problem !== '') {
      submitState.value = 'failed'
      submitFailure.value = 'compress'
      submitNote.value = compression.problem
      pushError(compression.problem)
      return
    }
    if (compression.summary !== '') message.value = compression.summary
    compressDone.value = tiles.value.length
    submitPhase.value = 'uploading'
    const taskFlow = detail.status === 'uploading' || detail.status === 'queued' || detail.status === 'publishing'
    if (taskFlow) {
      // 编辑在途任务时同样写回压缩数，任务页刷新后不再显示「未记录」。
      await reportCompressedCount(detail.id, compressDone.value).catch(() => {})
      let before = await fetchProgress(detail.id)
      if (routeRound !== initSeq) return
      // 在途任务先暂停并等 Worker 交还，避免与重排/补传互相覆盖。
      if (before.control_state === 'running' && (before.status === 'queued' || before.status === 'publishing')) {
        await pauseTask(detail.id)
        if (routeRound !== initSeq) return
        // 发布中的 Worker 要到下一个检查点才会交还；最多等 15 秒。
        const deadline = Date.now() + 15_000
        while (Date.now() < deadline) {
          const handedBack = await fetchProgress(detail.id).catch(() => null)
          if (handedBack === null || handedBack.status !== 'publishing') break
          await new Promise((resolve) => setTimeout(resolve, 300))
          if (routeRound !== initSeq) return
        }
        before = await fetchProgress(detail.id)
        if (routeRound !== initSeq) return
      }
      if (before.status === 'publishing') throw new Error('任务仍在同步，请稍后再保存修改')
      await updateDraftMeta(detail.id, {
        title: draft.value.title.trim(),
        description: draft.value.description,
        author_name: draft.value.author.trim(),
        download_url: draft.value.downloadUrl.trim(),
        process_method: draft.value.processMethod.trim(),
        upload_mode: mode.value,
        tags: draft.value.tags,
        cover_sort_order: coverOrder,
        cover_thumbnail: await draftCoverThumbnail(detail.id),
      })
      if (routeRound !== initSeq) return
      await reorderImages(detail.id, keys, coverOrder, before.upload_round)
      if (routeRound !== initSeq) return
      const current = await fetchProgress(detail.id)
      submitPhase.value = 'uploading'
      submitNote.value = '正在上传新增媒体，只补未完成的项…'
      await uploadNewItems(detail.id, current, current.upload_round, routeRound)
      if (routeRound !== initSeq) return
      const after = await fetchProgress(detail.id)
      const running = after.control_state === 'running'
      // 暂停中的任务保存后仍保持暂停：恢复任务时由 Worker 补齐后续阶段，不在这里强行入队。
      if (after.status === 'uploading' && running) {
        // 续传沿用画集原来的发布意图：编辑页不再让用户重选，避免仅存图的图集被顺手公开。
        const intent = (before.publish_intent ?? '') === 'auto' ? 'auto' : ''
        await commitPost(detail.id, intent, after.upload_round)
      }
      submitState.value = 'done'
      submitNote.value = running
        ? '修改已保存；继续上传只会补未完成的项。'
        : '修改已保存，任务保持暂停；到任务页继续后会补齐后续阶段。'
    } else {
      await saveEditDraft(detail.id, {
        title: draft.value.title.trim(),
        description: draft.value.description,
        author_name: draft.value.author.trim(),
        download_url: draft.value.downloadUrl.trim(),
        process_method: draft.value.processMethod.trim(),
        tags: draft.value.tags,
        keys,
        cover_sort_order: coverOrder,
      })
      if (routeRound !== initSeq) return
      const staged = await stageEditDraft(detail.id)
      if (routeRound !== initSeq) return
      const current = await fetchProgress(detail.id)
      submitPhase.value = 'uploading'
      submitNote.value = '正在补传新增媒体，旧图不会重传…'
      await uploadNewItems(detail.id, current, staged.upload_round, routeRound)
      if (routeRound !== initSeq) return
      await applyEditDraft(detail.id)
      if (routeRound !== initSeq) return
      // 封面按条目身份比较：删掉旧封面后新首图仍在第 1 位时，位置没变但缩略图必须换。
      const coverChanged = editInitial.value === null ? false : editInitial.value.coverId !== coverId.value
      if (coverChanged) {
        try {
          await syncServerOrders(detail.id)
          await pushEditCover(detail.id)
        } catch {
          message.value = '封面缩略图更新失败，可稍后在图集详情页重新设置封面'
        }
      }
      if (publishing) {
        submitPhase.value = 'queuing'
        submitNote.value = '正在同步 Telegraph 页面，原首页链接保持不变…'
        await republishPost(detail.id)
      }
      submitState.value = 'done'
      submitNote.value = publishing ? '修改已应用并同步到 Telegraph，原首页链接不变。' : '修改已应用，图集保持私有。'
    }
    if (routeRound !== initSeq) return
    endSubmitGuard()
    editInitial.value = editSnapshot()
    await refreshEditState(detail.id, routeRound)
  } catch (error) {
    if (routeRound === initSeq) {
      submitState.value = 'failed'
      submitFailure.value = classifySubmitError(error)
      submitNote.value = apiMessageOf(error, '保存修改失败，请稍后重试。')
      endSubmitGuard()
    }
  } finally {
    submitting.value = false
  }
}

// leaveEdit 返回图集：未改动直接返回，有改动先确认；服务端已保存的待提交版本不会被删。
function leaveEdit(): void {
  const target = editTargetId.value
  if (target <= 0) return
  if (hasEditChanges() && !window.confirm('放弃本次未提交的修改并返回图集？已保存的待提交版本仍可恢复。')) return
  void router.push(`/posts/${String(target)}`)
}

// onThumbError 处理站内小图失效：清掉坏地址，退回可重试的失败占位，避免一直显示破图。
function onThumbError(id: string): void {
  const tile = tiles.value.find((item) => item.id === id)
  if (tile === undefined) return
  if (tile.thumbUrl.startsWith('blob:')) URL.revokeObjectURL(tile.thumbUrl)
  tile.thumbUrl = ''
  tile.thumbBlob = undefined
  tile.thumbFailed = true
}

// retryThumb 让网格里的失败占位重新生成一次。
function retryThumb(id: string): void {
  const tile = tiles.value.find((item) => item.id === id)
  if (tile === undefined || tile.missingSource === true) return
  tile.thumbFailed = false
  queueLocalThumb(tile)
}

// submitText 按场景给出主按钮文案：编辑原图集保存修改，新建任务提交发布。
const submitText = computed(() => {
  if (editMode.value) return editPublished.value ? '保存并发布修改' : '保存修改'
  if (postId.value > 0) return '继续上传'
  return primaryLabel.value
})

// 提交进行中禁止 SPA 路由离开：浏览器后退、顶栏入口与页内链接都走这里。
onBeforeRouteLeave(() => {
  if (submitOpen.value && submitState.value === 'working') {
    message.value = '任务进行中，请等待入队完成，或先在弹窗内暂停；现在离开会丢失本轮上传进度'
    return false
  }
  return true
})

onBeforeUnmount(() => {
  importSeq += 1
  if (importTimer !== undefined) window.clearTimeout(importTimer)
  endSubmitGuard()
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
    <AppHeader :inert="dialogBlocking" />

    <main class="mx-auto w-full max-w-[1120px] px-5 pb-24 pt-6 lg:pb-6">
      <div :inert="dialogBlocking">
      <p v-if="message" class="mb-4 rounded-2xl bg-surface px-3.5 py-2.5 text-sm text-muted shadow-[0_1px_0_0_rgba(27,26,23,0.05)]" role="status">
        {{ message }}
      </p>

      <div v-if="editMode" class="mb-4 flex flex-wrap items-center gap-3">
        <button
          type="button"
          class="inline-flex h-10 items-center gap-1.5 rounded-xl px-2.5 text-sm text-muted transition hover:bg-canvas hover:text-ink"
          @click="leaveEdit"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" class="h-4 w-4" aria-hidden="true">
            <path d="M15 6l-6 6 6 6" stroke-linecap="round" stroke-linejoin="round" />
          </svg>
          返回图集
        </button>
        <div class="min-w-0">
          <h1 class="truncate text-lg font-semibold">{{ editDetail?.title ?? '修改图集' }}</h1>
          <p class="mt-0.5 text-xs text-muted">
            <template v-if="editDetail?.publish_state === 'published'">修改期间访客继续看到当前公开版本，保存并发布后才会切换，首页链接保持不变。</template>
            <template v-else>修改保存后立即生效；图集保持私有，不会自动公开。</template>
          </p>
        </div>
      </div>

      <div v-if="editMode && editLoading" class="rounded-2xl border border-line bg-surface px-6 py-16 text-center text-sm text-muted">
        正在读取图集与待提交版本…
      </div>

      <div v-else-if="tiles.length === 0 && serverProgress" class="mx-auto mb-4 w-full max-w-[720px]">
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

      <div v-if="tiles.length === 0 && !editMode" class="mx-auto w-full max-w-[720px]">
        <DropZone :disabled="!ready || working || locked" @zip="onZip" @images="onImages" @error="pushError">
          <ModeSwitch layout="stack" :mode="mode" :auto-compress="autoCompress" :disabled="!ready || locked" @select="setMode" @toggle-compress="onAutoCompress" />
        </DropZone>
        <p v-if="!ready" class="mt-3 text-center text-sm text-muted">正在读取设置与续传信息…</p>
        <p v-else-if="working" class="mt-3 text-center text-sm text-muted">正在解压压缩包…</p>
      </div>

      <p v-if="editMode && !editLoading && tiles.length === 0" class="mx-auto max-w-[720px] rounded-2xl bg-surface px-5 py-10 text-center text-sm text-muted">
        这条图集还没有可编辑的媒体。可返回图集页补充，或结束当前任务后重新导入。
      </p>

      <template v-if="tiles.length > 0 && !importOpen">
        <p v-if="editMissing" class="mb-4 rounded-2xl bg-warn-soft px-3.5 py-2.5 text-sm text-warn" role="alert">
          有条目只剩服务端记录、缺少本地原件，无法补传。请移除这些条目，或返回图集页重新导入同一批文件。
        </p>

        <div class="grid gap-5 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start">
          <div class="min-w-0 space-y-4">
            <TaskProgressCard
              v-if="showStages && !editMode"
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
                <p class="mt-1 text-xs text-muted">拖拽或用箭头调整顺序，序号即展示顺序，点选封面用于列表展示。</p>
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
                  v-if="!locked && !editMode"
                  type="button"
                  class="inline-flex h-11 items-center rounded-xl border border-line px-3.5 text-xs font-medium text-muted transition hover:border-ink/25 hover:bg-canvas hover:text-ink"
                  @click="clearAll"
                >
                  清空
                </button>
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
              @retry-thumb="retryThumb"
              @thumb-error="onThumbError"
            />

            <DropZone compact :disabled="working || locked" @zip="onZip" @images="onImages" @error="pushError" />
          </div>

          <aside class="min-w-0 lg:sticky lg:top-[76px]">
            <div class="space-y-3">
              <section class="flex items-center gap-3 rounded-2xl bg-surface p-3 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
                <button
                  type="button"
                  class="relative block h-14 w-20 shrink-0 overflow-hidden rounded-lg bg-canvas"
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
                  <span v-else class="flex h-full items-center justify-center text-[11px] text-muted">生成中…</span>
                </button>
                <div class="min-w-0 flex-1">
                  <div class="flex items-baseline justify-between gap-2">
                    <p class="text-xs font-medium text-muted">封面</p>
                    <p class="tnum text-[11px] text-muted">{{ coverBytes > 0 ? formatBytes(coverBytes) : '400px WebP' }}</p>
                  </div>
                  <p class="mt-0.5 truncate text-sm font-medium" :title="coverTile?.name">{{ coverTile?.name ?? '—' }}</p>
                  <p v-if="coverBlurred" class="mt-0.5 text-[11px] text-muted">防社死模糊已开启，点按封面可临时揭开。</p>
                </div>
              </section>

              <section class="rounded-2xl bg-surface p-3.5 shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
                <ModeSwitch :mode="mode" :auto-compress="autoCompress" :disabled="!ready || locked" @select="setMode" @toggle-compress="onAutoCompress" />

                <div v-if="!editMode || newDraft" class="mt-3 border-t border-line pt-3">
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
                    <template v-if="editMode">共 {{ imageCount }} 项 · {{ formatBytes(totalSize) }}</template>
                    <template v-else-if="postId > 0">已提交 {{ uploadedCount }} / {{ imageCount }} 张</template>
                    <template v-else>共 {{ imageCount }} 张 · {{ formatBytes(totalSize) }}</template>
                  </p>
                  <p v-if="!editMode && progressText" class="mt-1 text-xs leading-relaxed text-muted">{{ progressText }}</p>
                  <p v-else class="mt-1 text-xs leading-relaxed text-muted">封面 {{ coverTile?.name ?? '—' }}</p>
                </div>

                <div class="mt-3 space-y-2">
                  <button
                    type="button"
                    class="h-11 w-full rounded-xl bg-brand px-4 text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60"
                    :disabled="busy || working || tiles.length === 0"
                    @click="submitFromWorkbench"
                  >
                    {{ submitText }}
                  </button>
                  <button
                    v-if="editMode"
                    type="button"
                    class="h-10 w-full rounded-xl px-3 text-xs font-medium text-muted transition hover:bg-canvas hover:text-ink disabled:opacity-50"
                    :disabled="busy || working"
                    @click="leaveEdit"
                  >
                    取消修改并返回
                  </button>
                  <button
                    v-if="!editMode && finished"
                    type="button"
                    class="h-11 w-full rounded-xl px-3 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink"
                    @click="clearAll"
                  >
                    再发一组
                  </button>
                  <button
                    v-else-if="!editMode && (phase === 'failed' || phase === 'queued')"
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
                <template v-if="editMode">共 {{ imageCount }} 项</template>
                <template v-else-if="postId > 0">已提交 {{ uploadedCount }} / {{ imageCount }}</template>
                <template v-else>{{ imageCount }} 张 · {{ formatBytes(totalSize) }}</template>
              </p>
              <p class="truncate text-xs text-muted">{{ !editMode && progressText !== '' ? progressText : '封面 ' + (coverTile?.name ?? '—') }}</p>
            </div>
            <button
              v-if="editMode"
              type="button"
              class="h-11 shrink-0 rounded-xl px-3.5 text-sm font-medium text-muted transition hover:bg-canvas hover:text-ink"
              @click="leaveEdit"
            >
              返回
            </button>
            <button
              v-else-if="finished"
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
              {{ submitText }}
            </button>
          </div>
        </div>
      </template>
      </div>

      <ThumbProgressDialog
        :open="importOpen"
        :phase="importPhase"
        :total="importTotal"
        :done="importDone"
        :failures="importFailures"
        :problems="importProblems"
        @retry="retryImportFailures"
        @remove-failed="removeImportFailures"
        @continue-failed="continueWithFailures"
        @cancel="cancelImport"
      />

      <TaskProgressDialog
        :open="submitOpen"
        :state="submitState"
        :phase="submitPhase"
        :note="submitNote"
        :percent="submitPercent"
        :stages="stages"
        :progress="serverProgress"
        :can-pause="submitCanPause"
        :control-busy="controlBusy"
        :failure="submitFailure"
        @pause="runControl('pause')"
        @resume="runControl('resume')"
        @close="submitOpen = false"
        @continue-submit="continueFailedSubmit"
      />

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

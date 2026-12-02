// 详情抽屉的缩略图按需加载：同一时间只回源一张，缓存固定上限，切帖或关闭即释放。
import type { GalleryImage } from '../api/gallery.ts'
import { captureVideoFrame, isVideoBlob } from './video-frame.ts'
import { COMPRESS_MAX_INPUT_PIXELS } from './media.ts'

// 缓存上限：只留低分辨率 Blob 的 object URL，几天内几十项的列表也不会累计占内存。
export const THUMB_CACHE_LIMIT = 16
// 超过该体积的原图不随列表自动加载，等悬停、键盘聚焦或触控预览时再取。
export const THUMB_EAGER_MAX_BYTES = 4_000_000
// 落盘缩略图的最长边：行内 44px 与 224px 气泡共用这一份，留足高分屏余量。
export const THUMB_MAX_PIXELS = 512

// MAX_DECODE_PIXELS 是解码前允许的源像素上限，与上传压缩预算对齐：
// 48MP 手机照（8000×6000）可以生成小图；超过 1 亿像素仍提前拦下。
export const MAX_DECODE_PIXELS = COMPRESS_MAX_INPUT_PIXELS
// SAFE_FULL_DECODE_PIXELS 以内的图允许退回整张解码；更大的图只走降采样，
// 避免把上亿像素的位图一次性展开进内存。
const SAFE_FULL_DECODE_PIXELS = 24_000_000

// pixelBudgetExceeded 判断源像素是否超出解码预算；读不出尺寸时按可解码处理。
export function pixelBudgetExceeded(size: { width: number; height: number } | null): boolean {
  if (size === null || size.width <= 0 || size.height <= 0) return false
  return size.width * size.height > MAX_DECODE_PIXELS
}

// readImageSize 只读文件头解析宽高，不解码像素。
// 支持 JPEG、PNG、WebP 与 GIF；其他格式返回 null，由调用方按可解码处理。
export async function readImageSize(blob: Blob): Promise<{ width: number; height: number } | null> {
  const head = new DataView(await blob.slice(0, 512 * 1024).arrayBuffer())
  if (head.byteLength < 16) return null
  const tag = (offset: number, length: number): string => {
    let text = ''
    for (let index = 0; index < length; index += 1) {
      text += String.fromCharCode(head.getUint8(offset + index))
    }
    return text
  }
  const u32be = (offset: number): number => head.getUint32(offset, false)
  const u32le = (offset: number): number => head.getUint32(offset, true)

  if (tag(0, 8) === '\x89PNG\r\n\x1a\n' && tag(12, 4) === 'IHDR') {
    return { width: u32be(16), height: u32be(20) }
  }
  if (tag(0, 4) === 'GIF8') {
    return { width: head.getUint16(6, true), height: head.getUint16(8, true) }
  }
  if (tag(0, 4) === 'RIFF' && tag(8, 4) === 'WEBP') {
    const chunk = tag(12, 4)
    if (chunk === 'VP8 ') {
      const offset = 12 + 8 + 6
      if (head.byteLength < offset + 4) return null
      return {
        width: head.getUint16(offset, true) & 0x3fff,
        height: head.getUint16(offset + 2, true) & 0x3fff,
      }
    }
    if (chunk === 'VP8L') {
      const bits = u32le(12 + 8 + 1)
      return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 }
    }
    if (chunk === 'VP8X') {
      const offset = 12 + 8 + 4
      if (head.byteLength < offset + 6) return null
      const read24 = (at: number): number => head.getUint8(at) | (head.getUint8(at + 1) << 8) | (head.getUint8(at + 2) << 16)
      return { width: read24(offset) + 1, height: read24(offset + 3) + 1 }
    }
    return null
  }
  if (head.getUint16(0, false) === 0xffd8) {
    let offset = 2
    while (offset + 9 < head.byteLength) {
      if (head.getUint8(offset) !== 0xff) {
        offset += 1
        continue
      }
      const marker = head.getUint8(offset + 1)
      const length = head.getUint16(offset + 2, false)
      // SOF0–SOF15，跳过 DHT(C4)、JPG(C8) 与 DAC(CC)。
      const isSof = marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc
      if (isSof) {
        return { height: head.getUint16(offset + 5, false), width: head.getUint16(offset + 7, false) }
      }
      if (length < 2) return null
      offset += 2 + length
    }
    return null
  }
  return null
}

// unsupportedFormatReason 区分 HEIC/AVIF 等浏览器解不了的格式与损坏文件，
// 让导入闸门能给出可操作的提示，而不是统一显示「生成失败」。
function unsupportedFormatReason(blob: Blob): string {
  const name = (blob as File).name?.toLowerCase() ?? ''
  const type = blob.type.toLowerCase()
  if (type.includes('heic') || type.includes('heif') || type.includes('avif') || /\.(heic|heif|avif)$/.test(name)) {
    return 'HEIC/AVIF 等格式浏览器无法解码，请转为 JPG/PNG/WebP'
  }
  return '无法识别图片格式或文件已损坏，请转为 JPG/PNG/WebP'
}

// assertDecodable 在解码前拦下超预算的原图，避免先展开整张图再缩放；
// 校验通过时返回文件头里的宽高，解码阶段据此直接降采样。
// 读不出尺寸就无从判断像素，按不支持或损坏处理并给出具体原因。
export async function assertDecodable(blob: Blob): Promise<{ width: number; height: number } | null> {
  const size = await readImageSize(blob)
  if (size === null) {
    throw new Error(unsupportedFormatReason(blob))
  }
  if (pixelBudgetExceeded(size)) {
    const megapixels = Math.round((size.width * size.height) / 1_000_000)
    throw new Error(`原图约 ${megapixels}MP，超过 ${Math.round(MAX_DECODE_PIXELS / 1_000_000)}MP 上限，请先缩小`)
  }
  return size
}

// thumbGateTimeout 按导入张数放宽闸门等待：小批量维持 120 秒，大批量按每张 3 秒放宽，
// 最多 10 分钟，避免 100 张以上的队列被固定超时误判为失败。
export function thumbGateTimeout(total: number): number {
  return Math.min(600_000, Math.max(120_000, Math.max(0, Math.round(total)) * 3_000))
}

// canLoadThumb 判断该项是否有可读的管理员媒体：只有已存入频道的图片能按序号取。
export function canLoadThumb(image: Pick<GalleryImage, 'status'>): boolean {
  return image.status === 'stored'
}

// needsExplicitPreview 判断是否必须等用户明确预览：视频与较大的原图不自动回源。
export function needsExplicitPreview(image: Pick<GalleryImage, 'file_size' | 'mime_type'>): boolean {
  return image.mime_type === 'video/mp4' || image.file_size > THUMB_EAGER_MAX_BYTES
}

// MediaBudget 是整个抽屉共享的原媒体额度：缩略图取图与换封面取原图都从这里排队，
// 任何时刻只有一个原始媒体请求在途，1 核小机器不会因为两个入口同时拉大图而翻倍占用。
export class MediaBudget {
  private readonly limit: number
  private active = 0
  private readonly waiting: WaitingTask[] = []

  constructor(limit = 1) {
    this.limit = Math.max(1, limit)
  }

  /** running 返回正在占用额度的任务数。 */
  get running(): number {
    return this.active
  }

  /** pending 返回仍在排队等待的任务数。 */
  get pending(): number {
    return this.waiting.length
  }

  /** run 在额度内执行一次读取；排队期间被取消则直接失败，不占用槽位。 */
  async run<T>(task: () => Promise<T>, signal?: AbortSignal): Promise<T> {
    await this.acquire(signal)
    try {
      return await task()
    } finally {
      this.release()
    }
  }

  private acquire(signal?: AbortSignal): Promise<void> {
    if (signal?.aborted === true) return Promise.reject(new Error('已取消'))
    if (this.active < this.limit) {
      this.active += 1
      return Promise.resolve()
    }
    return new Promise<void>((resolve, reject) => {
      const entry: WaitingTask = { resolve, reject, signal, onAbort: null }
      if (signal !== undefined) {
        entry.onAbort = () => {
          const index = this.waiting.indexOf(entry)
          if (index >= 0) this.waiting.splice(index, 1)
          reject(new Error('已取消'))
        }
        signal.addEventListener('abort', entry.onAbort, { once: true })
      }
      this.waiting.push(entry)
    })
  }

  private release(): void {
    const next = this.waiting.shift()
    if (next === undefined) {
      this.active = Math.max(0, this.active - 1)
      return
    }
    if (next.onAbort !== null) next.signal?.removeEventListener('abort', next.onAbort)
    // 直接把槽位交给下一位，active 保持不变。
    next.resolve()
  }
}

interface WaitingTask {
  resolve: () => void
  reject: (error: Error) => void
  signal?: AbortSignal
  onAbort: (() => void) | null
}

// 原媒体的统一截止时间：取流、解码、回存各自封顶，超时立即中断并让出共享额度。
export const MEDIA_FETCH_TIMEOUT_MS = 20_000
export const THUMB_DECODE_TIMEOUT_MS = 8_000
// 单张小图回存的服务端截止时间：回存卡住时也要让出串行队列，不拖住后续项。
export const THUMB_SAVE_TIMEOUT_MS = 15_000
// 单张下载/回存的失败重试上限：失败到上限后不再被 404 兜底反复拉原件。
export const THUMB_MAX_ATTEMPTS = 2

export interface MediaReadOptions {
  /** 取流截止时间，超时中断请求而不是干等响应体读完。 */
  fetchTimeout?: number
  /** 解码截止时间，超时中止取帧并释放播放器与对象 URL。 */
  decodeTimeout?: number
  /** 外部取消信号：切帖、关抽屉或换封面被新的操作顶掉。 */
  signal?: AbortSignal
}

// MediaReadTimeoutError 标记截止时间到点导致的失败，界面据此给出可重试的提示。
export class MediaReadTimeoutError extends Error {
  constructor(stage: 'fetch' | 'decode') {
    super(stage === 'fetch' ? '读取超时' : '解码超时')
    this.name = 'MediaReadTimeoutError'
  }
}

// readWithinBudget 在共享额度内完成一次「取流 + 解码」。
// 额度覆盖整段过程：慢响应会在截止时间被中断，下一个任务立刻能拿到通道。
export async function readWithinBudget<T>(
  budget: MediaBudget,
  load: (signal: AbortSignal) => Promise<Blob>,
  decode: (media: Blob, signal: AbortSignal) => Promise<T>,
  options: MediaReadOptions = {},
): Promise<T> {
  const fetchTimeout = options.fetchTimeout ?? MEDIA_FETCH_TIMEOUT_MS
  const decodeTimeout = options.decodeTimeout ?? THUMB_DECODE_TIMEOUT_MS
  const controller = new AbortController()
  const forward = (): void => controller.abort()
  if (options.signal?.aborted === true) controller.abort()
  else options.signal?.addEventListener('abort', forward, { once: true })
  try {
    return await budget.run(async () => {
      let timedOut = false
      // 计时从真正拿到通道开始，排队时间不计入取流截止时间。
      const fetchTimer = setTimeout(() => {
        timedOut = true
        controller.abort()
      }, fetchTimeout)
      try {
        let media: Blob
        try {
          media = await load(controller.signal)
        } catch (cause) {
          // 截止时间到点就按超时上报，其余错误原样抛出。
          if (timedOut) throw new MediaReadTimeoutError('fetch')
          throw cause
        }
        if (controller.signal.aborted) throw new Error('已取消')
        clearTimeout(fetchTimer)
        // 解码也占用额度：小机器上不会一边读一边解两张大图。
        const decodeTimer = setTimeout(() => {
          timedOut = true
          controller.abort()
        }, decodeTimeout)
        try {
          return await withTimeout(decode(media, controller.signal), decodeTimeout, '解码超时')
        } catch (cause) {
          if (timedOut) throw new MediaReadTimeoutError('decode')
          throw cause
        } finally {
          clearTimeout(decodeTimer)
        }
      } finally {
        clearTimeout(fetchTimer)
      }
    }, controller.signal)
  } finally {
    options.signal?.removeEventListener('abort', forward)
  }
}

export interface ThumbEntry {
  url: string
  order: number
}

export type ThumbLoader = (order: number, signal: AbortSignal) => Promise<Blob>

export interface ThumbQueueOptions {
  limit?: number
  createUrl?: (blob: Blob) => string
  revokeUrl?: (url: string) => void
  /** 单张失败后的尝试上限：达到上限后不再被重复请求，避免 404 兜底反复拉原件。 */
  maxAttempts?: number
  /** 每张缩略图入缓存后回调一次，界面据此刷新行内小图。 */
  onStore?: (order: number) => void
  /** 单张读取失败或超时后回调，界面据此结束加载动画并显示占位。 */
  onFail?: (order: number) => void
  /** 超限淘汰时回调，界面据此把该序号切回服务端地址。 */
  onEvict?: (order: number) => void
}

// ThumbQueue 串行回源并做 LRU 淘汰，任一时刻最多一个请求在途。
export class ThumbQueue {
  private readonly loader: ThumbLoader
  private readonly limit: number
  private readonly createUrl: (blob: Blob) => string
  private readonly revokeUrl: (url: string) => void
  private readonly cache = new Map<number, string>()
  private readonly pinned = new Set<number>()
  private readonly onStore: ((order: number) => void) | undefined
  private readonly onFail: ((order: number) => void) | undefined
  private readonly onEvict: ((order: number) => void) | undefined
  private readonly maxAttempts: number
  private readonly attempts = new Map<number, number>()
  // gaveUp 记录已到失败上限的项：后续重复请求直接忽略，避免 404 兜底反复回源。
  private readonly gaveUp = new Set<number>()
  private readonly waiting: number[] = []
  private current: AbortController | null = null
  private running = false
  private disposed = false
  private loaded = 0

  constructor(loader: ThumbLoader, options: ThumbQueueOptions = {}) {
    this.loader = loader
    this.limit = Math.max(1, options.limit ?? THUMB_CACHE_LIMIT)
    this.createUrl = options.createUrl ?? ((blob) => URL.createObjectURL(blob))
    this.revokeUrl = options.revokeUrl ?? ((url) => URL.revokeObjectURL(url))
    this.maxAttempts = Math.max(1, options.maxAttempts ?? THUMB_MAX_ATTEMPTS)
    this.onStore = options.onStore
    this.onFail = options.onFail
    this.onEvict = options.onEvict
  }

  /** size 返回当前缓存的缩略图数量。 */
  get size(): number {
    return this.cache.size
  }

  /** loadedCount 返回本次会话成功加载的数量，便于在界面上说明加载进度。 */
  get loadedCount(): number {
    return this.loaded
  }

  has(order: number): boolean {
    return this.cache.has(order)
  }

  get(order: number): string {
    const url = this.cache.get(order)
    if (url === undefined) return ''
    // 命中即提到队尾，让最近看过的项留得更久。
    this.cache.delete(order)
    this.cache.set(order, url)
    return url
  }

  // request 排队取一张；已在缓存、队列中或已放弃的项会被忽略。
  request(order: number): void {
    if (this.disposed || this.cache.has(order) || this.waiting.includes(order) || this.gaveUp.has(order)) return
    this.waiting.push(order)
    void this.pump()
  }

  private async pump(): Promise<void> {
    if (this.running || this.disposed) return
    this.running = true
    try {
      while (!this.disposed && this.waiting.length > 0) {
        const order = this.waiting.shift() as number
        if (this.cache.has(order) || this.gaveUp.has(order)) continue
        const attempt = (this.attempts.get(order) ?? 0) + 1
        this.attempts.set(order, attempt)
        const controller = new AbortController()
        this.current = controller
        try {
          // 取流与解码由加载器统一放进共享额度，队列本身只负责串行排队。
          const blob = await this.loader(order, controller.signal)
          if (this.disposed || controller.signal.aborted) continue
          this.store(order, blob)
          // 入缓存成功即清零尝试计数，后续正常命中不再走下载。
          this.attempts.delete(order)
        } catch {
          // 单张失败不影响其余项：通知界面结束加载态。
          // 达到尝试上限后标记放弃，避免界面的 404 兜底把同一项反复拉原件。
          if (attempt >= this.maxAttempts) this.gaveUp.add(order)
          if (!this.disposed && !controller.signal.aborted) this.onFail?.(order)
        } finally {
          if (this.current === controller) this.current = null
        }
      }
    } finally {
      this.running = false
    }
  }

  // pin 把正在预览的项钉住，淘汰时跳过它，避免放大气泡里的地址被回收成裂图。
  pin(order: number): void {
    if (this.cache.has(order)) this.pinned.add(order)
  }

  unpin(order: number): void {
    this.pinned.delete(order)
  }

  private store(order: number, blob: Blob): void {
    this.cache.set(order, this.createUrl(blob))
    this.loaded += 1
    this.onStore?.(order)
    while (this.cache.size > this.limit) {
      let victim: number | undefined
      for (const key of this.cache.keys()) {
        if (!this.pinned.has(key)) {
          victim = key
          break
        }
      }
      if (victim === undefined) break
      const url = this.cache.get(victim) ?? ''
      this.cache.delete(victim)
      if (url !== '') this.revokeUrl(url)
      this.onEvict?.(victim)
    }
  }

  // dispose 取消在途请求、清空队列并释放全部 object URL。
  dispose(): void {
    this.disposed = true
    this.waiting.length = 0
    this.current?.abort()
    this.current = null
    for (const url of this.cache.values()) this.revokeUrl(url)
    this.cache.clear()
  }
}

// shouldWaitExplicit 判断小图未命中时是否要等明确预览再回源：
// 详情里的 thumb_url 可能已被缓存淘汰，视频与大图不能借这条 404 分支自动拉原媒体。
export function shouldWaitExplicit(
  image: Pick<GalleryImage, 'file_size' | 'mime_type'>,
  explicit: boolean,
): boolean {
  return !explicit && needsExplicitPreview(image)
}

// hasStoredThumb 判断服务端是否已有这一项的小图；有就不必回源原媒体。
export function hasStoredThumb(image: Pick<GalleryImage, 'thumb_url'>): boolean {
  return (image.thumb_url ?? '') !== ''
}

// pickEagerOrders 只挑可视区里可以自动加载的项：
// 已有落盘小图的项（含视频与大图）直接取小图，其余按原媒体类型与体积决定是否等明确预览。
export function pickEagerOrders(visible: number[], images: GalleryImage[]): number[] {
  const byOrder = new Map(images.map((image) => [image.sort_order, image]))
  const picked: number[] = []
  for (const order of visible) {
    const image = byOrder.get(order)
    if (image === undefined) continue
    if (!canLoadThumb(image)) continue
    if (hasStoredThumb(image) || !needsExplicitPreview(image)) picked.push(order)
  }
  return picked
}

// renderThumb 把原图缩到最长边 max 的 WebP：只保留小体积 Blob，原始大图随即释放。
// 视频先按目标尺寸截一帧，再走同一条缩放流程；不会把视频交给图片解码器。
export async function renderThumb(blob: Blob, max = THUMB_MAX_PIXELS, signal?: AbortSignal): Promise<Blob> {
  if (typeof createImageBitmap !== 'function' || typeof document === 'undefined') {
    throw new Error('当前浏览器不支持缩略图')
  }
  const video = isVideoBlob(blob)
  const still = video ? await captureVideoFrame(blob, { maxPixels: max, signal }) : blob
  // 静态图先看文件头：超预算直接放弃；通过时拿到宽高，解码阶段按比例降采样。
  const size = video ? null : await assertDecodable(still)
  const bitmap = await decodeStill(still, max, size)
  try {
    const scale = Math.min(1, max / Math.max(bitmap.width, bitmap.height))
    const width = Math.max(1, Math.round(bitmap.width * scale))
    const height = Math.max(1, Math.round(bitmap.height * scale))
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    const context = canvas.getContext('2d')
    if (context === null) throw new Error('无法绘制缩略图')
    context.drawImage(bitmap, 0, 0, width, height)
    const output = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/webp', 0.72))
    if (output === null) throw new Error('生成缩略图失败')
    return output
  } finally {
    bitmap.close?.()
  }
}

// decodeStill 解码时就让浏览器按目标尺寸缩小，避免把整张大图先展开进内存。
// 已知宽高时按比例给宽高两个参数，防止只给宽度造成拉伸；
// 超过安全全尺寸解码预算的图不再退回整张解码，失败时给出可操作原因。
async function decodeStill(blob: Blob, max: number, size: { width: number; height: number } | null): Promise<ImageBitmap> {
  if (size !== null) {
    const scale = Math.min(1, (max * 2) / Math.max(size.width, size.height))
    const width = Math.max(1, Math.round(size.width * scale))
    const height = Math.max(1, Math.round(size.height * scale))
    try {
      return await createImageBitmap(blob, { resizeWidth: width, resizeHeight: height, resizeQuality: 'low' })
    } catch {
      if (size.width * size.height > SAFE_FULL_DECODE_PIXELS) {
        throw new Error('浏览器无法降采样解码这张大图，请先缩小到 2400 万像素以内')
      }
    }
  }
  try {
    return await createImageBitmap(blob)
  } catch {
    throw new Error('浏览器无法解码该图片，请转为 JPG/PNG/WebP')
  }
}

// withTimeout 给解码与取图加一道上限，超时按失败处理并回到占位。
export async function withTimeout<T>(task: Promise<T>, ms: number, message = '缩略图超时'): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error(message)), ms)
  })
  try {
    return await Promise.race([task, timeout])
  } finally {
    if (timer !== undefined) clearTimeout(timer)
  }
}

// 短视频与超大静态图的前端预处理规则，与后端上限保持一致。
import { baseName, extensionOf, formatBytes, isImageName, isVideoName, limitForMode, type UploadMode } from './image.ts'

// 单段视频上限，与 Telegram 云端 getFile 的 20MB 硬限制一致。
export const MAX_VIDEO_BYTES = 20000000
// 界面与提交统一使用十进制上限。
export const PHOTO_LIMIT_BYTES = 10000000
export const DOCUMENT_LIMIT_BYTES = 20000000
// 自动压缩的触发值：静态图超过该体积才尝试压缩，等于阈值时直接保留。
// 触发值只决定「是否尝试」，上限才决定「能否上传」，两者不要混用。
export const PHOTO_COMPRESS_THRESHOLD = 2500000
export const DOCUMENT_COMPRESS_THRESHOLD = 8000000

// compressThresholdFor 返回当前模式的自动压缩触发值。
export function compressThresholdFor(mode: UploadMode): number {
  return mode === 'document' ? DOCUMENT_COMPRESS_THRESHOLD : PHOTO_COMPRESS_THRESHOLD
}

// compressTriggerLabel 返回触发值的展示文案，供角标与说明共用。
export function compressTriggerLabel(mode: UploadMode): string {
  return mode === 'document' ? '8MB' : '2.5MB'
}

// limitLabelFor 返回当前模式上限的展示文案。
export function limitLabelFor(mode: UploadMode): string {
  return mode === 'document' ? '20MB' : '10MB'
}
// 选图阶段只拦超 50MB 的静态图，具体上限在模式与开关确定后再判定。
export const MEDIA_IMPORT_MAX_BYTES = 50000000
// 压缩输入的安全上限：避免把整块内存交给超大原图。
export const COMPRESS_MAX_INPUT_BYTES = 50 * 1000 * 1000
export const COMPRESS_MAX_INPUT_PIXELS = 100000000
// 压缩产物的宽高之和与长宽比上限。
export const COMPRESS_MAX_DIMENSION_SUM = 10000
export const COMPRESS_MAX_ASPECT = 20
// 压缩目标体积留出少量余量，避免边界处四舍五入后再超限。
export const COMPRESS_TARGET_BYTES = 9800000
export const COMPRESS_TARGET_DOCUMENT = 19800000

export type MediaKind = 'image' | 'video'

// mediaKind 返回文件属于图片还是视频，未知类型返回空串。
export function mediaKind(name: string, mime: string): MediaKind | '' {
  if (isVideoName(name) || mime === 'video/mp4') return 'video'
  return 'image'
}

// limitForMedia 返回单文件上限：视频固定 20,000,000 字节，图片按画质模式。
export function limitForMedia(mode: UploadMode, name: string): number {
  return isVideoName(name) ? MAX_VIDEO_BYTES : limitForMode(mode)
}

// needsCompression 判断静态图是否需要尝试压缩：超过当前模式的触发值才尝试。
// 动图与视频不参与压缩，动图由 evaluateMedia 按上限单独放行或提示。
export function needsCompression(mode: UploadMode, name: string, size: number): boolean {
  return !isVideoName(name) && size > compressThresholdFor(mode)
}

// checkMediaFile 返回不放行的原因，放行时返回 null。
// 先按扩展名白名单过滤，避免无法解码的格式进入列表或被压缩流程绕过。
export function checkMediaFile(file: { name: string; size: number }, mode: UploadMode): string | null {
  const name = baseName(file.name)
  if (!isImageName(file.name) && !isVideoName(file.name)) {
    return `${name} 不是支持的格式（仅支持 JPG、PNG、WebP、GIF 与 MP4）`
  }
  if (isVideoName(file.name)) {
    if (file.size > MAX_VIDEO_BYTES) {
      return `${name} 超过 20MB 上限，短视频请先压缩或裁剪`
    }
    return null
  }
  if (needsCompression(mode, file.name, file.size)) {
    if (file.size > COMPRESS_MAX_INPUT_BYTES) {
      return `${name} 超过 64MB，请先用其他工具缩放后再导入`
    }
    return null
  }
  if (file.size > limitForMode(mode)) {
    return `${name} 超过 ${(limitForMode(mode) / (1024 * 1024)).toFixed(0)}MB 上限`
  }
  return null
}

// formatDuration 把秒数格式化为 m:ss，未知时长返回空串。
export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return ''
  const total = Math.round(seconds)
  const minutes = Math.floor(total / 60)
  const rest = total % 60
  return `${minutes}:${String(rest).padStart(2, '0')}`
}

// 压缩结果，带原始与产物体积，供界面显示前后对比。
export interface CompressResult {
  blob: Blob
  width: number
  height: number
  fromSize: number
  toSize: number
}

// 动图判定：GIF 按扩展名；PNG 遍历块找 acTL；WebP 看 VP8X 动画位或 ANIM/ANMF 块。
// 不读整图、也不按任意字节子串猜测，避免静态图里的 tEXt 文本被误判。
export async function isAnimatedImage(blob: Blob, name: string): Promise<boolean> {
  if (extensionOf(name) === 'gif') return true
  const head = await readBytes(blob, 0, 16)
  if (head.length >= 8 && head[0] === 0x89 && head[1] === 0x50 && head[2] === 0x4e && head[3] === 0x47) {
    return pngHasAnimation(blob)
  }
  if (head.length >= 12 && fourCC(head, 0) === 'RIFF' && fourCC(head, 8) === 'WEBP') {
    return webpHasAnimation(blob)
  }
  return false
}

async function readBytes(blob: Blob, start: number, end: number): Promise<Uint8Array> {
  if (end <= start) return new Uint8Array(0)
  return new Uint8Array(await blob.slice(start, end).arrayBuffer())
}

function fourCC(bytes: Uint8Array, offset: number): string {
  return String.fromCharCode(bytes[offset], bytes[offset + 1], bytes[offset + 2], bytes[offset + 3])
}

function uint32(bytes: Uint8Array, offset: number): number {
  return (bytes[offset] << 24 | bytes[offset + 1] << 16 | bytes[offset + 2] << 8 | bytes[offset + 3]) >>> 0
}

// pngHasAnimation 从文件头开始按块长度遍历，遇到 IDAT/IEND 即停止。
async function pngHasAnimation(blob: Blob): Promise<boolean> {
  let offset = 8
  while (offset + 8 <= blob.size) {
    const header = await readBytes(blob, offset, offset + 8)
    if (header.length < 8) return false
    const length = uint32(header, 0)
    const type = fourCC(header, 4)
    if (type === 'acTL') return true
    if (type === 'IDAT' || type === 'IEND') return false
    offset += 12 + length
  }
  return false
}

// webpHasAnimation 解析 RIFF 块：VP8X 的动画位或 ANIM/ANMF 块都表示动图。
async function webpHasAnimation(blob: Blob): Promise<boolean> {
  let offset = 12
  while (offset + 8 <= blob.size) {
    const header = await readBytes(blob, offset, offset + 8)
    if (header.length < 8) return false
    const type = fourCC(header, 0)
    // RIFF 块长度按无符号小端读取，0xFFFFFFF8 这类值不能被当成负数。
    const length = header[4] + header[5] * 256 + header[6] * 65536 + header[7] * 16777216
    if (type === 'ANIM' || type === 'ANMF') return true
    if (type === 'VP8X' && length > 0) {
      const flag = await readBytes(blob, offset + 8, offset + 9)
      if (flag.length > 0 && (flag[0] & 0x02) !== 0) return true
    }
    const next = offset + 8 + length + (length % 2)
    // 块长度越过文件或没有推进时立即结束，避免坏文件把循环卡在同一偏移。
    if (next <= offset || next > blob.size) return false
    offset = next
  }
  return false
}

function loadBitmap(blob: Blob): Promise<{ bitmap: ImageBitmap | HTMLImageElement; close: () => void }> {
  if (typeof createImageBitmap === 'function') {
    return createImageBitmap(blob).then((bitmap) => ({
      bitmap,
      close: () => bitmap.close(),
    }))
  }
  const url = URL.createObjectURL(blob)
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve({ bitmap: image, close: () => URL.revokeObjectURL(url) })
    image.onerror = () => {
      URL.revokeObjectURL(url)
      reject(new Error('图片读取失败'))
    }
    image.src = url
  })
}

function encodeScale(source: CanvasImageSource, width: number, height: number, quality: number): Promise<Blob> {
  const canvas =
    typeof OffscreenCanvas === 'function'
      ? new OffscreenCanvas(width, height)
      : Object.assign(document.createElement('canvas'), { width, height })
  const context = canvas.getContext('2d') as
    | OffscreenCanvasRenderingContext2D
    | CanvasRenderingContext2D
    | null
  if (!context) throw new Error('当前浏览器不支持图片压缩')
  context.drawImage(source, 0, 0, width, height)
  if (canvas instanceof HTMLCanvasElement) {
    return new Promise((resolve, reject) => {
      canvas.toBlob(
        (blob) => (blob ? resolve(blob) : reject(new Error('图片压缩失败'))),
        'image/webp',
        quality,
      )
    })
  }
  return canvas.convertToBlob({ type: 'image/webp', quality })
}

// fitScale 先满足宽高之和与长宽比，再按需要继续缩小。
export function fitScale(width: number, height: number): { width: number; height: number } | null {
  if (width <= 0 || height <= 0) return null
  const aspect = width / height
  if (aspect > COMPRESS_MAX_ASPECT || 1 / aspect > COMPRESS_MAX_ASPECT) return null
  let scale = 1
  if (width + height > COMPRESS_MAX_DIMENSION_SUM) {
    scale = COMPRESS_MAX_DIMENSION_SUM / (width + height)
  }
  let w = Math.max(1, Math.floor(width * scale))
  let h = Math.max(1, Math.floor(height * scale))
  // 取整会让比例卡在边界：反复缩小较长边直到宽高和与长宽比都真正合规（如 12000×600 → 9523×477 仍超 20:1）。
  let guard = 0
  while ((w + h > COMPRESS_MAX_DIMENSION_SUM || w / h > COMPRESS_MAX_ASPECT || h / w > COMPRESS_MAX_ASPECT) && guard < 200000) {
    if (w >= h) w -= 1
    else h -= 1
    if (w < 1 || h < 1) return null
    guard += 1
  }
  return { width: w, height: h }
}

// ImageSize 是文件头里读到的像素尺寸，不触发解码。
export interface ImageSize {
  width: number
  height: number
}

// readImageSize 只读文件头判定像素尺寸：能在解码前拦下超大的原图。
// 认不出的格式返回 null，交给解码后的兜底检查。
export async function readImageSize(blob: Blob): Promise<ImageSize | null> {
  const head = await readBytes(blob, 0, 32)
  if (head.length < 12) return null
  // PNG：IHDR 紧跟签名，宽高各 4 字节大端。
  if (head[0] === 0x89 && head[1] === 0x50 && head[2] === 0x4e && head[3] === 0x47 && head.length >= 24) {
    const width = uint32(head, 16)
    const height = uint32(head, 20)
    return width > 0 && height > 0 ? { width, height } : null
  }
  // GIF：逻辑屏幕宽高各 2 字节小端。
  if (head[0] === 0x47 && head[1] === 0x49 && head[2] === 0x46) {
    const width = head[6] + head[7] * 256
    const height = head[8] + head[9] * 256
    return width > 0 && height > 0 ? { width, height } : null
  }
  if (head[0] === 0xff && head[1] === 0xd8) return jpegSize(blob)
  if (fourCC(head, 0) === 'RIFF' && fourCC(head, 8) === 'WEBP') return webpSize(blob)
  return null
}

// jpegSize 顺序读取段头，遇到 SOFn 时取高度与宽度；只读段头，不碰像素数据。
async function jpegSize(blob: Blob): Promise<ImageSize | null> {
  let offset = 2
  while (offset + 9 <= blob.size) {
    const header = await readBytes(blob, offset, offset + 9)
    if (header.length < 4 || header[0] !== 0xff) return null
    const marker = header[1]
    // 填充字节与无长度的独立标记直接跳过。
    if (marker === 0xff) {
      offset += 1
      continue
    }
    if (marker === 0xd8 || (marker >= 0xd0 && marker <= 0xd9)) {
      offset += 2
      continue
    }
    const length = header[2] * 256 + header[3]
    if (length < 2) return null
    const isSOF = marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc
    if (isSOF) {
      if (header.length < 9) return null
      const height = header[5] * 256 + header[6]
      const width = header[7] * 256 + header[8]
      return width > 0 && height > 0 ? { width, height } : null
    }
    offset += 2 + length
  }
  return null
}

// webpSize 解析 VP8X / VP8 / VP8L 三种块头里的画布尺寸。
async function webpSize(blob: Blob): Promise<ImageSize | null> {
  let offset = 12
  while (offset + 8 <= blob.size) {
    const header = await readBytes(blob, offset, offset + 8)
    if (header.length < 8) return null
    const type = fourCC(header, 0)
    const length = header[4] + header[5] * 256 + header[6] * 65536 + header[7] * 16777216
    if (type === 'VP8X') {
      const body = await readBytes(blob, offset + 8, offset + 18)
      if (body.length < 10) return null
      const width = 1 + (body[4] | body[5] << 8 | body[6] << 16)
      const height = 1 + (body[7] | body[8] << 8 | body[9] << 16)
      return { width, height }
    }
    if (type === 'VP8 ') {
      const body = await readBytes(blob, offset + 8, offset + 18)
      if (body.length < 10) return null
      const width = (body[6] | body[7] << 8) & 0x3fff
      const height = (body[8] | body[9] << 8) & 0x3fff
      return width > 0 && height > 0 ? { width, height } : null
    }
    if (type === 'VP8L') {
      const body = await readBytes(blob, offset + 8, offset + 15)
      if (body.length < 5 || body[0] !== 0x2f) return null
      const bits = body[1] | body[2] << 8 | body[3] << 16 | body[4] << 24
      const width = 1 + (bits & 0x3fff)
      const height = 1 + ((bits >>> 14) & 0x3fff)
      return { width, height }
    }
    const next = offset + 8 + length + (length % 2)
    if (next <= offset || next > blob.size) return null
    offset = next
  }
  return null
}

// compressionGate 在解码前判断这张图该怎么处理：尺寸读不到时不盲目解码，
// 原图合规就保留，已超上限则按无法压缩处理，交给提交前统一拦截。
export function compressionGate(
  originalSize: number,
  limit: number,
  header: ImageSize | null,
): 'compress' | 'keep' | 'block' {
  if (header === null) return originalSize <= limit ? 'keep' : 'block'
  if (header.width * header.height > COMPRESS_MAX_INPUT_PIXELS) return originalSize <= limit ? 'keep' : 'block'
  return 'compress'
}

// compressImage 把静态图压到上限内：按体积逐档降质并缩放，产物满足宽高与长宽比约束。
export async function compressImage(blob: Blob, target = COMPRESS_TARGET_BYTES): Promise<CompressResult> {
  if (blob.size > COMPRESS_MAX_INPUT_BYTES) {
    throw new Error('原图超过 64MB，请先用其他工具缩放')
  }
  // 能在解码前读到的尺寸先拦一次，避免超大图把内存顶爆。
  const header = await readImageSize(blob)
  if (header !== null && header.width * header.height > COMPRESS_MAX_INPUT_PIXELS) {
    throw new Error('原图像素超过 1 亿，请先用其他工具缩放')
  }
  const { bitmap, close } = await loadBitmap(blob)
  const sourceWidth = 'width' in bitmap ? bitmap.width : 0
  const sourceHeight = 'height' in bitmap ? bitmap.height : 0
  try {
    if (sourceWidth * sourceHeight > COMPRESS_MAX_INPUT_PIXELS) {
      throw new Error('原图像素超过 1 亿，请先用其他工具缩放')
    }
    const base = fitScale(sourceWidth, sourceHeight)
    if (!base) {
      throw new Error('原图长宽比超出 20:1，无法压缩')
    }
    let width = base.width
    let height = base.height
    const qualities = [0.9, 0.82, 0.74, 0.66, 0.58, 0.5]
    for (let round = 0; round < 6; round += 1) {
      for (const quality of qualities) {
        const encoded = await encodeScale(bitmap, width, height, quality)
        if (encoded.size <= target) {
          return { blob: encoded, width, height, fromSize: blob.size, toSize: encoded.size }
        }
      }
      width = Math.max(1, Math.floor(width * 0.82))
      height = Math.max(1, Math.floor(height * 0.82))
      if (width + height <= 2) break
    }
    throw new Error(`压缩后仍超过 ${Math.round(target / 1000000)}MB，请先裁剪图片`)
  } finally {
    close()
  }
}

// 视频元信息：时长与首帧封面。
export interface VideoMeta {
  duration: number
  width: number
  height: number
  poster: Blob | null
}

// extractVideoMeta 读取时长并在首帧处截一张 WebP 作为封面；失败时返回空封面。
export async function extractVideoMeta(file: Blob): Promise<VideoMeta> {
  const url = URL.createObjectURL(file)
  const video = document.createElement('video')
  video.preload = 'metadata'
  video.muted = true
  video.playsInline = true
  try {
    await new Promise<void>((resolve, reject) => {
      video.onloadedmetadata = () => resolve()
      video.onerror = () => reject(new Error('视频读取失败'))
      video.src = url
    })
    const duration = Number.isFinite(video.duration) ? video.duration : 0
    const width = video.videoWidth
    const height = video.videoHeight
    const poster = await captureFrame(video, url, duration)
    return { duration, width, height, poster }
  } finally {
    video.removeAttribute('src')
    video.load()
    URL.revokeObjectURL(url)
  }
}

// captureFrame 在 0.1 秒处截一帧，避开黑场开头。
async function captureFrame(video: HTMLVideoElement, _url: string, duration: number): Promise<Blob | null> {
  const seekTo = duration > 0.2 ? Math.min(0.1, duration / 2) : 0
  await new Promise<void>((resolve) => {
    const done = (): void => resolve()
    video.onseeked = done
    try {
      video.currentTime = seekTo
    } catch {
      done()
    }
  })
  const width = video.videoWidth
  const height = video.videoHeight
  if (width <= 0 || height <= 0) return null
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) return null
  context.drawImage(video, 0, 0, width, height)
  return new Promise((resolve) => {
    canvas.toBlob((blob) => resolve(blob), 'image/webp', 0.82)
  })
}

// keepOriginalAfterCompress 判断是否保留原图：原图本身合规且产物不更小时不采用产物。
// 原图已超上限时必须采用产物，否则无法提交。
export function keepOriginalAfterCompress(originalSize: number, compressedSize: number, limit: number): boolean {
  return originalSize <= limit && compressedSize >= originalSize
}

// compressFallback 判断压缩失败后能否按原图继续：原图合规就保留，超上限才算阻塞。
export function compressFallback(originalSize: number, limit: number): 'keep' | 'block' {
  return originalSize <= limit ? 'keep' : 'block'
}

// compressionSummary 汇总本轮压缩：成功压缩的张数与体积变化，另附保留原图的数量。
export function compressionSummary(results: CompressResult[], keptCount = 0): string {
  const parts: string[] = []
  if (results.length > 0) {
    const from = results.reduce((sum, item) => sum + item.fromSize, 0)
    const to = results.reduce((sum, item) => sum + item.toSize, 0)
    parts.push(`已自动压缩 ${results.length} 张静态图（合计 ${formatBytes(from)} → ${formatBytes(to)}）`)
  }
  if (keptCount > 0) {
    parts.push(`${keptCount} 张压缩无收益，保留原图`)
  }
  return parts.join('；')
}

// 供界面显示的体积对比。
export function sizeCompare(fromSize: number, toSize: number): string {
  return `${formatBytes(fromSize)} → ${formatBytes(toSize)}`
}

// checkImportFile 只做选图阶段的格式与原始体积拦截：
// 静态图与动图需小于 50,000,000 字节，MP4 不超过 20,000,000 字节。
export function checkImportFile(file: { name: string; size: number }): string | null {
  if (isVideoName(file.name)) {
    return file.size <= MAX_VIDEO_BYTES ? null : `${baseName(file.name)} 超过 20MB 上限`
  }
  if (!isImageName(file.name)) {
    return `${baseName(file.name)} 不是支持的格式（仅支持 JPG、PNG、WebP、GIF 与 MP4）`
  }
  if (file.size >= MEDIA_IMPORT_MAX_BYTES) {
    return `${baseName(file.name)} 超过 50MB，请先压缩后再导入`
  }
  return null
}

// 选择结果的统计，用于在界面上说明读取、加入与跳过，而不是只留下最后一条错误。
export interface SkipGroup {
  label: string
  names: string[]
}

export interface SelectionTally {
  read: number
  added: number
  unread: string[]
  skipped: SkipGroup[]
}

// selectionSummary 汇总一次导入：读取多少、加入多少、跳过多少与代表原因。
export function selectionSummary(tally: SelectionTally): string {
  const skipped = tally.skipped.reduce((sum, group) => sum + group.names.length, 0)
  const parts = [`读取 ${tally.read} 个文件：加入 ${tally.added} 项`]
  if (skipped > 0) {
    const groups = tally.skipped
      .filter((group) => group.names.length > 0)
      .map((group) => `${group.label} ${group.names.length} 个（如 ${group.names[0]}）`)
      .join('，')
    parts.push(`跳过 ${skipped} 个：${groups}`)
  }
  if (tally.unread.length > 0) {
    parts.push(`无法读取 ${tally.unread.length} 个（如 ${tally.unread[0]}）`)
  }
  return parts.join('；')
}

// 卡片发布状态：满足、可压缩、已压缩、保留原图、无法满足。
export type MediaState = 'ok' | 'pending' | 'compressed' | 'kept' | 'blocked'

export interface MediaEvaluation {
  state: MediaState
  /** 角标文案 */
  label: string
}

// evaluateMedia 按当前模式与自动压缩开关判定单张静态图/视频是否满足发布要求。
// detailUploadModeLabel 返回详情抽屉的画质模式文案。
// 这里按帖子保存的值显示具体模式，不用「画质模式」这类类别名。
export function detailUploadModeLabel(mode: string): string {
  return mode === 'document' ? '原图模式' : '省流量模式'
}

// Telegram sendPhoto 的尺寸约束：宽高之和 ≤ 10000px、长宽比 ≤ 20:1（体积上限等于 photo 上限 10MB）。
// 返回不满足时的中文说明；尺寸未知（null）时返回空串，交给解码/上传环节兜底。
export function photoDimensionProblem(size: { width: number; height: number } | null): string {
  if (size === null || size.width <= 0 || size.height <= 0) return ''
  if (size.width + size.height > COMPRESS_MAX_DIMENSION_SUM) return `宽高之和超过 ${COMPRESS_MAX_DIMENSION_SUM} 像素`
  const aspect = size.width / size.height
  if (aspect > COMPRESS_MAX_ASPECT || 1 / aspect > COMPRESS_MAX_ASPECT) return `长宽比超过 ${COMPRESS_MAX_ASPECT}:1`
  return ''
}

// 判定只看原始体积与是否已压缩，切换模式或开关都可以重算，不会改动原图。
// 超过触发值且合规才提示可压缩；动图始终保留动画，只按上限放行或提示超限。
export function evaluateMedia(input: {
  kind: 'image' | 'video'
  size: number
  compressed: boolean
  animated?: boolean
  animatedKind?: 'gif' | 'other'
  failed?: boolean
  keptOriginal?: boolean
  /** 静态图尺寸超出 Telegram photo 约束时的说明（动图不传，保留既有处理）。 */
  dimensionProblem?: string
}, mode: UploadMode, autoCompress: boolean): MediaEvaluation {
  if (input.kind === 'video') {
    return input.size <= MAX_VIDEO_BYTES ? { state: 'ok', label: '满足' } : { state: 'blocked', label: '超 20MB' }
  }
  // 静态图尺寸超出 Telegram photo 约束：开启自动压缩时等比缩放到合规，否则拦截提示换图/裁剪/选原图。
  if (input.dimensionProblem) {
    if (input.compressed) return { state: 'blocked', label: input.dimensionProblem }
    if (input.animated) return { state: 'blocked', label: input.dimensionProblem }
    if (!autoCompress) return { state: 'blocked', label: input.dimensionProblem }
    return { state: 'pending', label: '待压缩' }
  }
  const limit = mode === 'document' ? DOCUMENT_LIMIT_BYTES : PHOTO_LIMIT_BYTES
  const threshold = compressThresholdFor(mode)
  // 超上限：只有压缩成功或原图合规才有出路，动图与关闭压缩直接拦截。
  if (input.size > limit) {
    if (input.compressed) return { state: 'compressed', label: '已压缩' }
    if (input.failed) return { state: 'blocked', label: '压缩失败' }
    if (input.animated) {
      return { state: 'blocked', label: input.animatedKind === 'gif' ? 'GIF 超限' : '动图超限' }
    }
    if (!autoCompress) return { state: 'blocked', label: `超 ${limitLabelFor(mode)}` }
    return { state: 'pending', label: '待压缩' }
  }
  // 合规区间：压缩是可选项，动图与未超过触发值的图直接放行。
  if (input.compressed) return { state: 'compressed', label: '已压缩' }
  if (input.keptOriginal) return { state: 'kept', label: '保留原图' }
  if (input.animated || !autoCompress || input.size <= threshold) return { state: 'ok', label: '满足' }
  return { state: 'pending', label: '待压缩' }
}

// AUTO_COMPRESS_STORAGE_KEY 记录用户对自动压缩开关的选择，默认开启。
export const AUTO_COMPRESS_STORAGE_KEY = 'sesegraph.workbench.compress'

export function readAutoCompress(storage: { getItem(key: string): string | null } | null): boolean {
  if (!storage) return true
  return storage.getItem(AUTO_COMPRESS_STORAGE_KEY) !== 'off'
}

export function saveAutoCompress(storage: { setItem(key: string, value: string): void } | null, enabled: boolean): void {
  storage?.setItem(AUTO_COMPRESS_STORAGE_KEY, enabled ? 'on' : 'off')
}

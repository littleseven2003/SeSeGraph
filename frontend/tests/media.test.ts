import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mimeForName } from '../src/utils/image.ts'
import {
  detailUploadModeLabel,
  COMPRESS_MAX_DIMENSION_SUM,
  DOCUMENT_LIMIT_BYTES,
  evaluateMedia,
  isAnimatedImage,
  MAX_VIDEO_BYTES,
  checkImportFile,
  checkMediaFile,
  compressionGate,
  compressionSummary,
  fitScale,
  photoDimensionProblem,
  formatDuration,
  limitForMedia,
  mediaKind,
  compressFallback,
  keepOriginalAfterCompress,
  needsCompression,
  PHOTO_LIMIT_BYTES,
  readImageSize,
  selectionSummary,
  sizeCompare,
} from '../src/utils/media.ts'

test('checkMediaFile 区分视频、可压缩静态图与超限输入', () => {
  assert.equal(checkMediaFile({ name: 'clip.mp4', size: MAX_VIDEO_BYTES }, 'photo'), null)
  assert.match(checkMediaFile({ name: 'clip.mp4', size: MAX_VIDEO_BYTES + 1 }, 'photo') ?? '', /20MB/)
  // document 模式同样按 20,000,000 字节限制视频。
  assert.match(checkMediaFile({ name: 'clip.mp4', size: MAX_VIDEO_BYTES + 1 }, 'document') ?? '', /20MB/)
  // 超触发值的静态图交给压缩流程，photo 与 document 都不直接拒绝。
  assert.equal(checkMediaFile({ name: 'big.jpg', size: 12_000_000 }, 'photo'), null)
  assert.equal(checkMediaFile({ name: 'big.jpg', size: 25 * 1024 * 1024 }, 'document'), null)
  assert.match(checkMediaFile({ name: 'big.jpg', size: 70 * 1024 * 1024 }, 'photo') ?? '', /64MB/)
  assert.match(checkMediaFile({ name: 'big.jpg', size: 70 * 1024 * 1024 }, 'document') ?? '', /64MB/)
})

test('needsCompression 按模式触发值判断静态图', () => {
  assert.equal(needsCompression('photo', 'a.jpg', 2_500_000), false)
  assert.equal(needsCompression('photo', 'a.jpg', 2_500_001), true)
  assert.equal(needsCompression('document', 'a.jpg', 8_000_000), false)
  assert.equal(needsCompression('document', 'a.jpg', 8_000_001), true)
  assert.equal(needsCompression('photo', 'a.mp4', 12_000_000), false)
  assert.equal(needsCompression('document', 'a.mp4', 19_000_000), false)
})

test('limitForMedia 按视频与图片分别给出上限', () => {
  assert.equal(limitForMedia('photo', 'a.mp4'), MAX_VIDEO_BYTES)
  assert.equal(limitForMedia('document', 'a.mp4'), MAX_VIDEO_BYTES)
  assert.equal(limitForMedia('photo', 'a.jpg'), 10 * 1024 * 1024)
  assert.equal(limitForMedia('document', 'a.jpg'), 20 * 1024 * 1024)
})

test('mediaKind 区分视频与图片', () => {
  assert.equal(mediaKind('clip.mp4', ''), 'video')
  assert.equal(mediaKind('clip', 'video/mp4'), 'video')
  assert.equal(mediaKind('photo.jpg', 'image/jpeg'), 'image')
})

test('fitScale 遵守宽高之和与长宽比约束', () => {
  const scaled = fitScale(12000, 8000)
  assert.ok(scaled !== null)
  assert.ok(scaled.width + scaled.height <= COMPRESS_MAX_DIMENSION_SUM)
  assert.equal(fitScale(40000, 1000), null)
  assert.equal(fitScale(0, 100), null)
})

test('formatDuration 输出 m:ss', () => {
  assert.equal(formatDuration(18), '0:18')
  assert.equal(formatDuration(78.4), '1:18')
  assert.equal(formatDuration(0), '')
  assert.equal(formatDuration(Number.NaN), '')
})

test('压缩汇总与体积对比文案', () => {
  const summary = compressionSummary([
    { blob: new Blob(), width: 1, height: 1, fromSize: 18_400_000, toSize: 6_200_000 },
    { blob: new Blob(), width: 1, height: 1, fromSize: 12_000_000, toSize: 5_000_000 },
  ])
  assert.match(summary, /已自动压缩 2 张/)
  assert.match(summary, /→/)
  assert.equal(compressionSummary([]), '')
  // 压缩无收益的卡片单独计数，不与已压缩张数混在一起。
  const mixed = compressionSummary(
    [{ blob: new Blob(), width: 1, height: 1, fromSize: 3_200_000, toSize: 1_800_000 }],
    2,
  )
  assert.match(mixed, /已自动压缩 1 张/)
  assert.match(mixed, /2 张压缩无收益，保留原图/)
  assert.equal(compressionSummary([], 3), '3 张压缩无收益，保留原图')
  assert.match(sizeCompare(18_400_000, 6_200_000), /^17\.5 MB → 5\.9 MB$/)
})

test('mimeForName 覆盖 MP4', () => {
  assert.equal(mimeForName('clip.mp4'), 'video/mp4')
  assert.equal(mimeForName('photo.jpg'), 'image/jpeg')
})

test('checkMediaFile 恢复图片扩展名白名单', () => {
  for (const name of ['a.txt', 'IMG_0001.HEIC', 'shot.dng', 'pic.avif']) {
    assert.match(checkMediaFile({ name, size: 1000 }, 'photo') ?? '', /不是支持的格式/)
  }
  assert.equal(checkMediaFile({ name: 'a.JPG', size: 1000 }, 'photo'), null)
  assert.equal(checkMediaFile({ name: 'a.webp', size: 1000 }, 'photo'), null)
  // 40 张正常 JPG 全部放行，不会被体积或格式规则拦下。
  const folder = Array.from({ length: 40 }, (_, index) => ({ name: `IMG_${index + 1}.jpg`, size: 8_000_000 }))
  assert.equal(folder.filter((file) => checkMediaFile(file, 'photo') !== null).length, 0)
})

test('selectionSummary 汇总读取、加入与跳过原因', () => {
  const text = selectionSummary({
    read: 42,
    added: 40,
    unread: [],
    skipped: [{ label: '超过 20MB', names: ['big.jpg'] }],
  })
  assert.match(text, /读取 42 个文件：加入 40 项/)
  assert.match(text, /跳过 1 个：超过 20MB 1 个（如 big\.jpg）/)
})

test('40+ 张 JPG 与混合格式的导入与跳过计数', () => {
  const files = [
    ...Array.from({ length: 42 }, (_, index) => ({ name: `IMG_${index + 1}.jpg`, size: 8_000_000 })),
    { name: 'notes.txt', size: 1000 },
    { name: 'IMG_0043.HEIC', size: 5_000_000 },
    { name: 'clip.mp4', size: 20_000_000 },
    { name: 'big.mp4', size: 20_000_001 },
    { name: 'edge.jpg', size: 49_999_999 },
    { name: 'over.jpg', size: 50_000_000 },
  ]
  const accepted: string[] = []
  const skipped: Record<string, number> = {}
  for (const file of files) {
    const problem = checkImportFile(file)
    if (problem === null) accepted.push(file.name)
    else skipped[problem.includes('50MB') ? '超过 50MB' : problem.includes('20MB') ? '超过 20MB' : '格式不支持'] =
      (skipped[problem.includes('50MB') ? '超过 50MB' : problem.includes('20MB') ? '超过 20MB' : '格式不支持'] ?? 0) + 1
  }
  assert.equal(accepted.length, 44)
  assert.equal(accepted.includes('IMG_0043.HEIC'), false)
  assert.equal(accepted.includes('notes.txt'), false)
  assert.equal(accepted.includes('clip.mp4'), true)
  assert.equal(accepted.includes('edge.jpg'), true)
  assert.equal(skipped['超过 50MB'], 1)
  assert.equal(skipped['超过 20MB'], 1)
  assert.equal(skipped['格式不支持'], 2)
})

test('动图只按上限放行或提示超限，不进入压缩', () => {
  // 合规动图即使超过触发值也保留动画，直接按满足放行。
  assert.equal(evaluateMedia({ kind: 'image', size: 4_000_000, compressed: false, animated: true }, 'photo', true).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 9_000_000, compressed: false, animated: true, animatedKind: 'gif' }, 'photo', true).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 12_000_000, compressed: false, animated: true }, 'document', true).label, '满足')
  // 超限动图无论开关都标为不可压缩，交给界面显示 GIF 超限/动图超限。
  assert.equal(evaluateMedia({ kind: 'image', size: 12_000_000, compressed: false, animated: true }, 'photo', true).state, 'blocked')
  assert.equal(evaluateMedia({ kind: 'image', size: 12_000_000, compressed: false, animated: true }, 'photo', false).state, 'blocked')
  assert.equal(evaluateMedia({ kind: 'image', size: 21_000_000, compressed: false, animated: true }, 'document', true).label, '动图超限')
})

test('模式与开关切换后按原图重算', () => {
  const large = { kind: 'image' as const, size: 12_000_000, compressed: false }
  assert.equal(evaluateMedia(large, 'photo', true).state, 'pending')
  assert.equal(evaluateMedia(large, 'photo', false).state, 'blocked')
  assert.equal(evaluateMedia(large, 'document', true).state, 'pending')
  assert.equal(evaluateMedia(large, 'document', false).label, '满足')
  assert.equal(evaluateMedia({ ...large, compressed: true }, 'photo', true).state, 'compressed')
})

test('触发值等值不变、加一字节进入待压缩', () => {
  assert.equal(evaluateMedia({ kind: 'image', size: 2_500_000, compressed: false }, 'photo', true).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 2_500_001, compressed: false }, 'photo', true).label, '待压缩')
  assert.equal(evaluateMedia({ kind: 'image', size: 8_000_000, compressed: false }, 'document', true).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 8_000_001, compressed: false }, 'document', true).label, '待压缩')
  // 上限本身仍按十进制：等于上限是合规的，超过上限才必须压缩。
  assert.equal(evaluateMedia({ kind: 'image', size: 10_000_000, compressed: false }, 'photo', false).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 10_000_001, compressed: false }, 'photo', true).state, 'pending')
  assert.equal(evaluateMedia({ kind: 'image', size: 20_000_000, compressed: false }, 'document', false).label, '满足')
  assert.equal(evaluateMedia({ kind: 'image', size: 20_000_001, compressed: false }, 'document', true).state, 'pending')
  assert.equal(evaluateMedia({ kind: 'image', size: 10_000_001, compressed: false, animated: true, animatedKind: 'gif' }, 'photo', true).label, 'GIF 超限')
  assert.equal(evaluateMedia({ kind: 'image', size: 10_000_001, compressed: false, animated: true, animatedKind: 'other' }, 'photo', false).label, '动图超限')
  assert.equal(evaluateMedia({ kind: 'image', size: 10_000_001, compressed: false }, 'photo', false).label, '超 10MB')
  assert.equal(evaluateMedia({ kind: 'image', size: 20_000_001, compressed: false }, 'document', false).label, '超 20MB')
})

test('压缩无收益或失败时保留原图并收起待压缩', () => {
  // 原图合规且产物不更小：保留原图，角标显示保留原图而不是一直待压缩。
  assert.equal(keepOriginalAfterCompress(3_000_000, 3_000_000, PHOTO_LIMIT_BYTES), true)
  assert.equal(keepOriginalAfterCompress(3_000_000, 3_400_000, PHOTO_LIMIT_BYTES), true)
  assert.equal(keepOriginalAfterCompress(12_000_000, 12_500_000, PHOTO_LIMIT_BYTES), false)
  assert.equal(keepOriginalAfterCompress(2_500_001, 2_200_000, PHOTO_LIMIT_BYTES), false)
  assert.equal(evaluateMedia({ kind: 'image', size: 3_000_000, compressed: false, keptOriginal: true }, 'photo', true).label, '保留原图')
  assert.equal(evaluateMedia({ kind: 'image', size: 3_000_000, compressed: false, keptOriginal: true }, 'photo', true).state, 'kept')
  // 超上限时不允许保留原图，必须采用压缩产物或明确失败。
  assert.equal(evaluateMedia({ kind: 'image', size: 12_000_000, compressed: false, keptOriginal: true }, 'photo', true).state, 'pending')
  assert.equal(evaluateMedia({ kind: 'image', size: 12_000_000, compressed: false, failed: true }, 'photo', true).label, '压缩失败')
  // 编码失败：原图合规按原图提交，超上限才阻断并定位卡片。
  assert.equal(compressFallback(3_000_000, PHOTO_LIMIT_BYTES), 'keep')
  assert.equal(compressFallback(10_000_000, PHOTO_LIMIT_BYTES), 'keep')
  assert.equal(compressFallback(10_000_001, PHOTO_LIMIT_BYTES), 'block')
  assert.equal(compressFallback(20_000_001, DOCUMENT_LIMIT_BYTES), 'block')
})

function pngChunk(type: string, data: Uint8Array): Uint8Array {
  const chunk = new Uint8Array(12 + data.length)
  const length = data.length
  chunk[0] = (length >>> 24) & 0xff
  chunk[1] = (length >>> 16) & 0xff
  chunk[2] = (length >>> 8) & 0xff
  chunk[3] = length & 0xff
  for (let i = 0; i < 4; i += 1) chunk[4 + i] = type.charCodeAt(i)
  chunk.set(data, 8)
  return chunk
}

function pngOf(...chunks: Uint8Array[]): Blob {
  const signature = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
  return new Blob([signature, ...chunks] as BlobPart[], { type: 'image/png' })
}

test('PNG 动图按块判定，不误读 tEXt 文本', async () => {
  const textual = new TextEncoder().encode('acTL 只是正文里的字样')
  const staticPng = pngOf(pngChunk('IHDR', new Uint8Array(13)), pngChunk('tEXt', textual), pngChunk('IDAT', new Uint8Array(4)))
  assert.equal(await isAnimatedImage(staticPng, 'a.png'), false)

  const bigText = new Uint8Array(1_100_000)
  const apng = pngOf(pngChunk('IHDR', new Uint8Array(13)), pngChunk('tEXt', bigText), pngChunk('acTL', new Uint8Array(8)), pngChunk('IDAT', new Uint8Array(4)))
  assert.equal(await isAnimatedImage(apng, 'b.png'), true)
})

test('WebP 按 VP8X 动画位判定', async () => {
  const build = (flag: number): Blob => {
    const riff = new Uint8Array(12)
    riff.set([0x52, 0x49, 0x46, 0x46], 0)
    riff.set([0x57, 0x45, 0x42, 0x50], 8)
    const chunk = new Uint8Array(9)
    chunk.set([0x56, 0x50, 0x38, 0x58, 1, 0, 0, 0, flag], 0)
    return new Blob([riff, chunk] as BlobPart[], { type: 'image/webp' })
  }
  assert.equal(await isAnimatedImage(build(0x02), 'a.webp'), true)
  assert.equal(await isAnimatedImage(build(0x00), 'b.webp'), false)
  assert.equal(await isAnimatedImage(new Blob([new Uint8Array(1)]), 'c.gif'), true)
})

test('WebP 坏块长度不会卡死', async () => {
  const riff = new Uint8Array(12)
  riff.set([0x52, 0x49, 0x46, 0x46], 0)
  riff.set([0x57, 0x45, 0x42, 0x50], 8)
  const junk = new Uint8Array(12)
  junk.set([0x4a, 0x55, 0x4e, 0x4b], 0) // JUNK
  junk.set([0xf8, 0xff, 0xff, 0xff], 4) // 长度按无符号读取为超大值
  const blob = new Blob([riff, junk] as BlobPart[], { type: 'image/webp' })
  const started = Date.now()
  assert.equal(await isAnimatedImage(blob, 'x.webp'), false)
  assert.ok(Date.now() - started < 1000)
})

test('详情抽屉按帖子保存值显示具体画质模式', () => {
  assert.equal(detailUploadModeLabel('photo'), '省流量模式')
  assert.equal(detailUploadModeLabel('document'), '原图模式')
  assert.equal(detailUploadModeLabel(''), '省流量模式')
})

test('readImageSize 从文件头读出尺寸，不解码像素', async () => {
  // PNG：签名 + IHDR 长度/类型 + 宽 1920 高 1080。
  const png = new Uint8Array(33)
  png.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a], 0)
  png.set([0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52], 8)
  png.set([0x00, 0x00, 0x07, 0x80], 16)
  png.set([0x00, 0x00, 0x04, 0x38], 20)
  assert.deepEqual(await readImageSize(new Blob([png])), { width: 1920, height: 1080 })

  // GIF：逻辑屏幕宽 640 高 480。
  const gif = new Uint8Array(13)
  gif.set([0x47, 0x49, 0x46, 0x38, 0x39, 0x61], 0)
  gif.set([0x80, 0x02, 0xe0, 0x01], 6)
  assert.deepEqual(await readImageSize(new Blob([gif])), { width: 640, height: 480 })

  // WebP VP8X：画布宽高各 3 字节小端，存的是减一后的值。
  const webp = new Uint8Array(30)
  webp.set([0x52, 0x49, 0x46, 0x46], 0)
  webp.set([0x57, 0x45, 0x42, 0x50], 8)
  webp.set([0x56, 0x50, 0x38, 0x58, 0x0a, 0x00, 0x00, 0x00], 12)
  webp.set([0x7f, 0x02, 0x00, 0xdf, 0x01, 0x00], 24)
  assert.deepEqual(await readImageSize(new Blob([webp])), { width: 640, height: 480 })

  // 认不出的格式返回 null，交给解码后的兜底检查。
  assert.equal(await readImageSize(new Blob([new Uint8Array(16)])), null)
})

test('JPEG 段头里的尺寸可直接读取，用于解码前拦截', async () => {
  // SOI + APP0 段 + SOF0（高 3000、宽 4000）。
  const jpeg = new Uint8Array(2 + 4 + 19)
  jpeg.set([0xff, 0xd8], 0)
  jpeg.set([0xff, 0xe0, 0x00, 0x02], 2)
  jpeg.set([0xff, 0xc0, 0x00, 0x11, 0x08, 0x0b, 0xb8, 0x0f, 0xa0], 6)
  assert.deepEqual(await readImageSize(new Blob([jpeg])), { width: 4000, height: 3000 })
})

test('压缩门禁在解码前决定：尺寸读不到就保留原图或拦截', () => {
  const limit = 10_000
  // 尺寸确认不了：原图合规就保留，超上限按无法压缩处理。
  assert.equal(compressionGate(8_000, limit, null), 'keep')
  assert.equal(compressionGate(12_000, limit, null), 'block')
  // 像素超过上限同样不解码。
  assert.equal(compressionGate(8_000, limit, { width: 20_000, height: 10_000 }), 'keep')
  assert.equal(compressionGate(12_000, limit, { width: 20_000, height: 10_000 }), 'block')
  // 正常尺寸才进入压缩。
  assert.equal(compressionGate(12_000, limit, { width: 1920, height: 1080 }), 'compress')
})


test('Telegram photo 尺寸规则：宽高之和与长宽比', () => {
  assert.equal(photoDimensionProblem(null), '', '尺寸未知不拦')
  assert.equal(photoDimensionProblem({ width: 4032, height: 3024 }), '', '常规照片合规')
  assert.match(photoDimensionProblem({ width: 9000, height: 6000 }), /宽高之和/, '宽高和超限')
  assert.match(photoDimensionProblem({ width: 9500, height: 400 }), /长宽比/, '宽高和合规但长宽比超限')
})

test('静态图尺寸超限：开启自动压缩转待压缩，关闭则拦截', () => {
  const base = { kind: 'image' as const, size: 1_000_000, compressed: false }
  const problem = photoDimensionProblem({ width: 9000, height: 6000 })
  assert.equal(evaluateMedia({ ...base, dimensionProblem: problem }, 'photo', true).state, 'pending', '开启压缩→等比缩放到合规')
  assert.equal(evaluateMedia({ ...base, dimensionProblem: problem }, 'photo', false).state, 'blocked', '关闭压缩→拦截')
  assert.equal(evaluateMedia({ ...base, animated: true, dimensionProblem: problem }, 'photo', true).state, 'blocked', '动图不压缩且尺寸超限拦截')
  assert.equal(evaluateMedia({ ...base }, 'photo', true).state, 'ok', '无尺寸问题照常通过')
})

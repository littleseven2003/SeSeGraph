import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import assert from 'node:assert/strict'

const source = readFileSync(new URL('../src/views/DraftView.vue', import.meta.url), 'utf8')

test('草稿发布时随原件回存已生成的小图', () => {
  assert.ok(source.includes('uploadImage, uploadThumb'), '需要导入缩略图回存接口')
  assert.ok(source.includes('const uploaded = await uploadImage('), '上传结果要拿到内容版本')
  assert.ok(source.includes('uploaded.media_version !== \'\''), '只有拿到版本才回存')
  assert.ok(source.includes('uploadThumb(postID, index + 1, uploaded.media_version, image.thumbBlob)'), '按内容版本回存小图')
  assert.equal(source.includes("import { commitPost, createPost, uploadImage } from"), false, '不再缺回存入口')

  // 草稿直提同样按实际处理结果上报压缩计数，历史 NULL 不受影响。
  assert.ok(source.includes('evaluateMedia('), '压缩判定复用统一策略')
  assert.ok(source.includes('isAnimatedImage(image.file, image.name)'), '动图识别后再判定')
  assert.ok(source.includes('draftState.meta.autoCompress !== false'), '沿用工作台自动压缩开关')
  assert.ok(source.includes('compressImage(file, target)'), '提交前完成压缩')
  assert.equal(source.includes('needsCompression('), false, '不再绕过统一判定')
  assert.ok(source.includes('compressed_count: draftState.images.length'), '按处理项数上报压缩计数')
})

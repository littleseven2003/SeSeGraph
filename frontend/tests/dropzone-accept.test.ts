import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const source = readFileSync(new URL('../src/components/workbench/DropZone.vue', import.meta.url), 'utf8')

test('普通与紧凑两处「选择图片 / 视频」选择器都放开了文本类型', () => {
  // 两处 imageInput 都应同时接受图片、MP4 与说明文本，用户可一次选中 info.txt。
  const accepts = source.match(/ref="imageInput" type="file" accept="([^"]+)"/g) ?? []
  assert.equal(accepts.length, 2, '普通与紧凑两处 imageInput 都在')
  for (const tag of accepts) {
    assert.ok(tag.includes('.txt'), 'accept 含 .txt')
    assert.ok(tag.includes('text/plain'), 'accept 含 text/plain')
    assert.ok(tag.includes('image/*'), '仍接受图片')
    assert.ok(tag.includes('video/mp4'), '仍接受 MP4')
  }
  // 文件夹选择器保持不限制，本就包含元信息文件。
  assert.ok(source.includes('ref="folderInput" type="file" multiple'), '文件夹选择器不限制类型')
})

test('界面对「选图片时可一并选 info.txt」有提示', () => {
  assert.ok(source.includes('可一并选 info.txt') || source.includes('可一并带上 info.txt'), '存在元信息文件选择提示')
})

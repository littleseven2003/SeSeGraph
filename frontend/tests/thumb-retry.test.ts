import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ThumbSaveTracker, THUMB_SAVE_FAILURE_LIMIT, thumbSaveKey } from '../src/utils/thumb-retry.ts'

test('回存失败计数按图集+序号+媒体版本隔离', () => {
  const tracker = new ThumbSaveTracker()
  tracker.recordFailure(7, 1, 'v1')
  tracker.recordFailure(7, 1, 'v1')
  assert.equal(tracker.count(7, 1, 'v1'), 2)
  // 换版本或换图集不串计数
  assert.equal(tracker.count(7, 1, 'v2'), 0)
  assert.equal(tracker.count(8, 1, 'v1'), 0)
  assert.equal(tracker.count(7, 2, 'v1'), 0)
})

test('达到上限即判放弃，回存成功后才清零', () => {
  const tracker = new ThumbSaveTracker()
  for (let i = 0; i < THUMB_SAVE_FAILURE_LIMIT - 1; i += 1) tracker.recordFailure(3, 5, 'm')
  assert.equal(tracker.gaveUp(3, 5, 'm'), false, '未到上限不放弃')
  tracker.recordFailure(3, 5, 'm')
  assert.equal(tracker.gaveUp(3, 5, 'm'), true, '到上限即放弃，不再回源')
  tracker.clear(3, 5, 'm')
  assert.equal(tracker.count(3, 5, 'm'), 0)
  assert.equal(tracker.gaveUp(3, 5, 'm'), false, '回存成功后恢复可重试')
})

test('失败计数跨淘汰保留：不因缓存删除而清零', () => {
  const tracker = new ThumbSaveTracker()
  tracker.recordFailure(1, 1, 'x')
  tracker.recordFailure(1, 1, 'x')
  // 模拟本地缓存淘汰：淘汰不触碰 tracker，下一次读取仍记得失败次数。
  assert.equal(tracker.count(1, 1, 'x'), 2)
  assert.equal(tracker.gaveUp(1, 1, 'x'), true)
})

test('thumbSaveKey 同时包含图集与版本，避免跨帖串计数', () => {
  assert.notEqual(thumbSaveKey(1, 2, 'a'), thumbSaveKey(1, 2, 'b'))
  assert.notEqual(thumbSaveKey(1, 2, 'a'), thumbSaveKey(9, 2, 'a'))
  assert.equal(thumbSaveKey(1, 2, 'a'), thumbSaveKey(1, 2, 'a'))
})

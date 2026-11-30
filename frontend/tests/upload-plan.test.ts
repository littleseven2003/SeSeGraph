import assert from 'node:assert/strict'
import test from 'node:test'
import { planUploadsByKey } from '../src/utils/upload.ts'
import type { ServerProgress } from '../src/api/posts.ts'

test('legacy 旧任务按序号跳过已接收项，不把已接收项当新项', () => {
  const progress = {
    image_count: 2,
    images: [
      { sort_order: 1, item_key: 'legacy-1', status: 'stored' },
      { sort_order: 2, item_key: 'legacy-2', status: 'failed' },
    ],
  } as unknown as ServerProgress
  // 本地临时 key 与服务端 legacy-* 不同；应按序号对齐，序号1已接收跳过，只补序号2。
  const result = planUploadsByKey(progress, ['tmp-a', 'tmp-b'])
  assert.equal(result.plan.skipped, 1)
  assert.deepEqual(result.plan.pending.map((p) => p.sortOrder), [2])
})

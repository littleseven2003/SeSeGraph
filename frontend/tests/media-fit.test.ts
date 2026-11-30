import assert from 'node:assert/strict'
import test from 'node:test'
import { fitScale } from '../src/utils/media.ts'

test('fitScale 对 12000x600 取整后仍满足宽高和≤10000 且比例≤20:1', () => {
  const result = fitScale(12000, 600)
  assert.ok(result !== null, '应返回缩放尺寸')
  const { width, height } = result!
  assert.ok(width + height <= 10000, `宽高和 ${width}+${height} 超 10000`)
  assert.ok(width / height <= 20 && height / width <= 20, `比例 ${width}/${height} 超 20:1`)
})

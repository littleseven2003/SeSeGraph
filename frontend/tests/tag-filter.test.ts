import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fitTagCount } from '../src/utils/tag-fit.ts'

test('按可用宽度决定能放几枚标签', () => {
  assert.equal(fitTagCount([], 300), 0)
  // 100 + 8 + 100 = 208 ≤ 250 → 两枚
  assert.equal(fitTagCount([100, 100, 100], 250), 2)
  // 再加 8+100 超过 250 → 仍是两枚
  assert.equal(fitTagCount([100, 100, 100], 320), 3)
  // 一枚都放不下
  assert.equal(fitTagCount([200], 150), 0)
  // 恰好相等也算放得下
  assert.equal(fitTagCount([100, 92], 200), 2)
  // 非法宽度立即停止
  assert.equal(fitTagCount([100, 0, 100], 400), 1)
  assert.equal(fitTagCount([100], 0), 0)
})

test('图集标签栏单行自适应：不出现横向滚动，超出进「全部标签」', () => {
  const source = readFileSync(new URL('../src/components/gallery/TagFilter.vue', import.meta.url), 'utf8')
  assert.ok(source.includes("import { fitTagCount } from '../../utils/tag-fit.ts'"), '复用宽度适配纯函数')
  assert.ok(source.includes('fitTagCount(widths'), '按测量宽度计算可见数量')
  assert.ok(source.includes('visibleItems'), '只渲染能放下的标签')
  assert.ok(source.includes('visibleItems = computed(() => allItems.value.slice(0, visibleCount.value))'), '超出的标签不渲染（退出焦点顺序）')
  assert.ok(source.includes('overflow-hidden'), '单行容器隐藏溢出')
  assert.equal(source.includes('overflow-x-auto'), false, '不再使用横向滚动容器')
  assert.ok(source.includes('ResizeObserver'), '随可用宽度变化重算')
  assert.ok(source.includes('selected: true'), '已选优先排在前')
  // 全部标签面板与已选/清空入口仍在，超出项可在面板内操作。
  assert.ok(source.includes('aria-label="全部标签"'), '保留全部标签面板')
  assert.ok(source.includes('清除标签'), '保留清除入口')
})

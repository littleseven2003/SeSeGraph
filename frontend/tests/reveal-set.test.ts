import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { ref } from 'vue'
import { test } from 'node:test'
import { useRevealSet } from '../src/utils/reveal-set.ts'

test('鼠标点按揭开当前项，移出图片立即回遮，且只影响当前项', () => {
  const blurred = ref(true)
  const reveal = useRevealSet(blurred)
  assert.equal(reveal.masked('a'), true)
  assert.equal(reveal.tap('a', { pointerType: 'mouse' }), true)
  assert.equal(reveal.masked('a'), false)
  assert.equal(reveal.masked('b'), true, '揭开只作用于当前项')
  reveal.onPointerLeave('a')
  assert.equal(reveal.masked('a'), true)
  assert.equal(reveal.masked('b'), true)
})

test('眼睛等显式揭开保持常开，移出图片不回遮', () => {
  const blurred = ref(true)
  const reveal = useRevealSet(blurred)
  reveal.togglePinned('a')
  assert.equal(reveal.masked('a'), false)
  reveal.onPointerLeave('a')
  assert.equal(reveal.masked('a'), false, '显式揭开不被移出事件回遮')
  reveal.togglePinned('a')
  assert.equal(reveal.masked('a'), true)
})

test('再次点按已揭开的项交回调用方，关闭全局遮罩后不再遮罩', () => {
  const blurred = ref(true)
  const reveal = useRevealSet(blurred)
  assert.equal(reveal.tap('a', { pointerType: 'mouse' }), true)
  assert.equal(reveal.tap('a', { pointerType: 'mouse' }), false)
  blurred.value = false
  assert.equal(reveal.masked('a'), false)
})

test('Workbench 网格与 posts 媒体列表都接上点按揭罩和移出回遮', () => {
  const grid = readFileSync(new URL('../src/components/workbench/ImageGrid.vue', import.meta.url), 'utf8')
  const detail = readFileSync(new URL('../src/views/PostDetailView.vue', import.meta.url), 'utf8')
  assert.ok(grid.includes('@mouseleave="revealSet.onPointerLeave(item.id)"'), '网格移出回遮')
  assert.ok(grid.includes('toggleReveal(item, $event)'), '网格点按揭罩')
  assert.ok(detail.includes('@mouseleave="revealSet.onPointerLeave(image.sort_order)"'), '详情媒体列表移出回遮')
  assert.ok(detail.includes('revealSet.tap(sortOrder, event)'), '详情媒体列表点按先揭罩')
  assert.ok(detail.includes('revealSet.togglePinned(sortOrder)'), '眼睛按钮保持显式揭开')
})

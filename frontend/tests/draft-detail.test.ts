import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { clearDraft, draftState, startDraft } from '../src/stores/draft.ts'

const read = (rel: string): string => readFileSync(new URL('../src/' + rel, import.meta.url), 'utf8')

test('草稿 store 记录绑定帖编号，开始新草稿与清空都归零', () => {
  startDraft([{ key: 'a', file: new File([new Uint8Array(0)], 'a'), thumbBlob: new Blob(), kind: 'image', name: 'a', size: 1 }])
  assert.equal(draftState.postId, 0, '新导入默认未绑定帖子')
  draftState.postId = 42
  clearDraft()
  assert.equal(draftState.postId, 0, '清空后释放绑定')
})

test('草稿编辑器支持内嵌、复用已建私有草稿并提交时写入发布意图', () => {
  const draft = read('views/DraftView.vue')
  assert.ok(draft.includes('defineProps<{ embedded?: boolean }>()'), '支持内嵌渲染')
  assert.ok(draft.includes('let postID = draftState.postId'), '复用已建草稿帖')
  assert.ok(draft.includes('if (postID <= 0) {'), '仅在未绑定帖子时新建')
  assert.ok(draft.includes("commitPost(postID, draftState.meta.publishIntent === 'auto' ? 'auto' : '')"), '提交时写入最终发布意图')
  assert.ok(draft.includes('if (props.embedded)'), '内嵌时提交后回详情页')
  assert.ok(draft.includes('<AppHeader v-if="!props.embedded" />'), '内嵌时隐藏自带页头')
})

test('详情页在草稿绑定时直接渲染既有草稿编辑器', () => {
  const view = read('views/PostDetailView.vue')
  assert.ok(view.includes("import DraftView from './DraftView.vue'"), '复用草稿组件')
  assert.ok(view.includes('const draftBound = computed('), '按绑定判断草稿模式')
  assert.ok(view.includes('draftState.postId === postId.value'), '当前帖与草稿绑定一致才进入草稿模式')
  assert.ok(view.includes('<DraftView v-if="draftBound" embedded />'), '草稿模式内嵌渲染')
})

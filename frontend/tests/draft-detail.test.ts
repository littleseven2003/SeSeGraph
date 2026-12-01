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
  assert.ok(draft.includes("commitPost(postID, draftState.meta.publishIntent === 'auto' ? 'auto' : '', uploadRound)"), '提交时写入最终发布意图与轮次')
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

test('建帖携带有序 item_keys、上传按 item_key、进度回收 key', () => {
  const wb = read('views/WorkbenchView.vue')
  // rc4 起新建图集直接在工作台内编辑，不再先建私有草稿再跳详情页。
  assert.equal(wb.includes('startDraft(draftImages)'), false, '导入后不再交接草稿页')
  assert.ok(wb.includes('item_keys: tiles.value.map((item) => item.id)'), '一键提交建帖带 key 清单')
  assert.ok(wb.includes('item.tile.id)'), '上传按稳定条目身份')
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes('item_keys: draftState.images.map((image) => image.key)'), '草稿直提建帖带 key 清单')
  assert.ok(dv.includes('undefined, image.key)'), '草稿上传按稳定条目身份')
  const api = read('api/posts.ts')
  assert.ok(api.includes('item_key?: string'), '进度项带 item_key')
  assert.ok(api.includes('&key=${encodeURIComponent(itemKey)}'), '上传请求带 key')
})

test('草稿编辑提交前按有序 key 清单重排并取新轮次', () => {
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes('reorderImages(postID, draftState.images.map((image) => image.key)'), '按 key 同步增删排序')
  assert.ok(dv.includes('uploadRound = reordered.upload_round'), '取编辑后的新上传轮次')
  assert.ok(dv.includes('payload.mime, uploadRound, undefined, image.key'), '上传按新轮次与 key')
  const api = read('api/posts.ts')
  assert.ok(api.includes('export async function reorderImages(') && api.includes('/images/reorder'), '重排接口')
})

test('发布修改接口存在（保留首页链接逐页更新）', () => {
  const api = read('api/posts.ts')
  assert.ok(api.includes('export async function republishPost(') && api.includes('/republish'), '发布修改接口')
})

test('发布修改失败恢复接口存在（继续更新复用 republish，恢复上一版走快照）', () => {
  const api = read('api/posts.ts')
  assert.ok(api.includes('export async function restorePublishPost(') && api.includes('/restore-publish'), '恢复上一版接口')
  assert.ok(api.includes('/republish'), '继续更新可复用 republish')
})

test('photo 尺寸限制只作用于 photo 模式，压缩失败不放行超限原图', () => {
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes("mode !== 'photo'"), 'document 模式不做 photo 尺寸校验')
  assert.ok(dv.includes("dimensionProblem !== '' || compressFallback"), '尺寸超限压缩失败必须拦截')
})

test('草稿提交完整写回元信息（预建草稿后补全不丢失）', () => {
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes('await updateDraftMeta(postID, {'), '提交前写回标题/画质/封面')
  const api = read('api/posts.ts')
  assert.ok(api.includes('/draft-meta') && api.includes('export async function updateDraftMeta('), '草稿元信息写回接口')
})

test('暂停/草稿可追加媒体、续传按 itemKey 复用', () => {
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes('追加媒体') && dv.includes('onAddMedia'), '追加媒体入口')
  assert.ok(dv.includes('draftState.images.push('), '追加进草稿清单')
  const wb = read('views/WorkbenchView.vue')
  assert.ok(wb.includes('tile.id = matched.itemKey'), '续传按持久化 itemKey 复用')
})

test('预建草稿提交时一并写回实际封面图', () => {
  const dv = read('views/DraftView.vue')
  assert.ok(dv.includes('cover_thumbnail: coverShot !== null ? coverShot.dataUrl'), '封面缩略图随草稿写回')
  const api = read('api/posts.ts')
  assert.ok(api.includes('cover_thumbnail?: string'), '草稿接口带封面字段')
})

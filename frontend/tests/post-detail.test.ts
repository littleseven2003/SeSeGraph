import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

function source(relative: string): string {
  return readFileSync(new URL('../src/' + relative, import.meta.url), 'utf8')
}

test('图集详情有独立路由，与工作台分设', () => {
  const router = source('router/index.ts')
  assert.ok(router.includes("path: '/posts/:id(\\\\d+)', name: 'post'"), '详情页独立路由')
  assert.ok(router.includes('PostDetailView'), '详情页独立组件')
  assert.ok(router.includes("name: 'workbench'"), '工作台仍单独成页')
})

test('画廊点击直达详情页，不再走抽屉', () => {
  const home = source('views/HomeView.vue')
  const start = home.indexOf('async function openDetail')
  const body = home.slice(start, start + 220)
  assert.ok(body.includes("router.push({ name: 'post'"), '点击进入独立详情页')
  assert.equal(body.includes('drawerOpen.value = true'), false, '不再打开侧边抽屉')
})

test('详情页是 1240 版心的非对称双栏，含进度与危险区', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('max-w-[1240px]'), '版心 1240，媒体区更舒展')
  assert.ok(view.includes('lg:grid-cols-[minmax(0,1fr)_312px]'), '桌面非对称双栏，右栏 312px')
  assert.ok(view.includes('lg:sticky lg:top-20'), '右栏滚动时固定')
  assert.ok(view.includes('id="progress"'), '进度区可被深链定位')
  assert.ok(view.includes('v-if="showProgress"'), '完成后隐藏整张进度卡')
  // 进度卡在媒体区上方，隐藏时 #progress 锚点落到媒体区。
  const progressAt = view.indexOf('v-if="showProgress"')
  const mediaAt = view.indexOf(":id=\"showProgress ? 'media' : 'progress'\"")
  assert.ok(progressAt > 0 && mediaAt > progressAt, '进度卡位于媒体区之前且锚点可回落')
  assert.ok(view.includes('<TaskStageBar'), '四阶段复用同一组件')
  assert.ok(view.includes('taskStages(stageInputOf('), '进度口径复用统一判定')
  assert.ok(view.includes('confirmDelete'), '永久删除需二次确认')
  assert.ok(view.includes('setPostDisabled'), '撤回与恢复走目标值接口')
  assert.ok(view.includes('postShareUrl'), '分享链接沿用同一判定')
  assert.ok(view.includes('renderShareText(readShareTemplate(window.localStorage)'), '分享文案复用本机模板与同一渲染')
  assert.ok(view.includes('复制分享文案'), '分享卡提供复制分享文案')
  assert.ok(view.includes('aria-label="刷新浏览量"') && view.includes('title="刷新浏览量"'), '刷新按钮为带语义的图标')
  assert.ok(view.includes('aspect-[3/2] w-full sm:aspect-[4/3]'), '缩略图改为横宽画幅')
  assert.ok(view.includes('flex min-h-11 items-center justify-between gap-1 border-t border-line/70 px-1.5'), '操作栏常驻且窄屏留足触控高度')
  assert.ok(view.includes('h-11 w-9 shrink-0'), '窄屏操作按钮 36×44 热区不再互相重叠')
  const barAt = view.indexOf('揭开第 ${image.sort_order} 张')
  const bar = view.slice(barAt - 400, barAt + 1600)
  assert.equal(bar.includes('-m-2'), false, '媒体操作按钮不用负外边距，相邻热区不再重叠')
  assert.ok(view.includes('sm:h-7 sm:w-7'), '桌面操作按钮收紧')
  assert.ok(view.includes('imageShareUrl'), '单图链接沿用公开条件')
  // 冷缓存回源走串行队列：同一时间最多一张原媒体在途，切帖按批次作废。
  assert.ok(view.includes('new ThumbQueue('), '回源走统一串行队列')
  assert.ok(view.includes('limit: 24'), '队列串行执行')
  assert.ok(view.includes('function disposeThumbs'), '切帖释放本地地址与在途请求')
  assert.ok(view.includes('batch.versions.set(image.sort_order, image.media_version)'), '回存使用发起时的内容版本')
  assert.ok(view.includes('epoch += 1'), '切帖或刷新按批次作废旧结果')
  assert.ok(view.includes('第 {{ image.sort_order }} 张 · 点开查看'), '视频与大图提示点开查看')
  // 预览按媒体类型渲染，视频用 video 播放。
  assert.ok(view.includes('lightboxIsVideo'), '按类型判断预览组件')
  assert.ok(view.includes('<video'), '视频预览用 video 元素')
  assert.ok(view.includes('function mediaPath'), '预览统一走原媒体地址')
  // 统一的「帖子实例 + 加载批次」模型：详情、进度、缩略图回写共用同一校验。
  assert.ok(view.includes('function resetPostState'), '切帖复位逐帖状态')
  assert.ok(view.includes('interface Batch') && view.includes('function beginBatch'), '统一的批次令牌')
  assert.ok(view.includes('function batchCurrent'), '同一校验覆盖全部异步回写')
  assert.ok(view.includes('if (!batchCurrent(batch)) return'), '旧响应一律丢弃')
  assert.ok(view.includes('const batch = activeBatch') && view.includes('if (!batchCurrent(batch)) return'), '进度轮询按批令牌回写')
  assert.ok(view.includes('local.version === image.media_version'), '缩略图按媒体版本失效')
  assert.ok(view.includes('revealed.value = new Set()') && view.includes('lightbox.value = null'), '遮罩与弹层随切帖复位')
  // 淘汰后切回版本化服务端地址。
  assert.ok(view.includes('onEvict: (order) =>'), '淘汰时清本地地址')
  assert.ok(view.includes('serverVersions'), '版本化服务端地址回退')
  assert.ok(view.includes('loadThumbWithTimeouts') && view.includes('MEDIA_FETCH_TIMEOUT_MS'), '取流与解码带时限')
  // 取流、解码、回存三段都有硬时限；回存成功才登记服务端地址，重试有上限。
  assert.ok(view.includes('THUMB_SAVE_TIMEOUT_MS') && view.includes('uploadThumb(pinnedPostId, order, version, thumb, saveCtrl.signal)'), '回存带截止时间且可取消实际 PUT')
  assert.ok(view.includes('withTimeout(renderThumb'), '解码卡住也能到点让出队列')
  assert.ok(view.includes('maxAttempts: 2'), '队列下载/解码失败重试有上限')
  // 超时/切帖通过 AbortController 取消实际 PUT 并释放连接。
  assert.ok(view.includes('const saveCtrl = new AbortController()'), '回存用独立 AbortController')
  assert.ok(view.includes("signal.addEventListener('abort', abortOnQueue"), '切帖取消在途 PUT')
  const saveBlock = view.slice(view.indexOf('uploadThumb(pinnedPostId, order, version, thumb, saveCtrl.signal)'), view.indexOf('return thumb', view.indexOf('uploadThumb(pinnedPostId, order, version, thumb, saveCtrl.signal)')))
  assert.ok(saveBlock.indexOf('saveCtrl.abort()') > 0, '超时或失败时中止实际 PUT')
  assert.ok(saveBlock.indexOf('serverVersions.value = new Map(serverVersions.value).set') > 0, '回存成功后才登记服务端地址')
  assert.ok(saveBlock.indexOf('saveTracker.clear(') > 0, '回存成功清零失败计数')
  assert.ok(saveBlock.indexOf('saveTracker.recordFailure(') > 0, '回存失败按图集+版本计数')
  // 404 清登记并标记失效地址，失败达上限不再回源。
  assert.ok(view.includes('saveTracker.gaveUp(') && view.includes('markThumbBroken(order)'), '失效地址清登记并按持久计数止损')
  assert.ok(view.includes('brokenThumbs'), '失效地址不再回退到 404 地址')
  assert.ok(view.includes("import { ThumbSaveTracker } from '../utils/thumb-retry.ts'"), '失败计数持久化模块')
  // 长说明强制断行且默认全文展示。
  assert.ok(view.includes('[overflow-wrap:anywhere] break-words'), '长 URL 与连续字符强制折行')
  assert.ok(view.includes('min-w-0 [overflow-wrap:anywhere]'), '说明容器可收缩')
  assert.equal(view.includes('line-clamp-6'), false, '本批默认全文展示，不做折叠')
  assert.equal(view.includes('TODO'), false, '不留下待办字样')
})

test('任务页已完成任务可跳到详情进度', () => {
  const view = source('views/TasksView.vue')
  assert.ok(view.includes("name: 'post'"), '任务可跳详情')
  assert.ok(view.includes("hash: '#progress'"), '跳到详情进度区')
  assert.ok(view.includes("task.status === 'completed'"), '只对已完成任务露出入口')
})

test('同步中继续轮询，进度锚点等内容就绪再定位', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes("['uploading', 'queued', 'publishing'].includes(state.status)"), '同步中仍算进行中的任务')
  assert.ok(view.includes('function followAnchor'), '锚点在内容渲染后定位')
  assert.ok(view.includes('followAnchor()'), '加载完成后触发一次定位')
})

test('上传/同步中提供「暂停并修改」入口与 Telegraph 锁定提示', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('pauseTask') && view.includes('resumeTask'), '暂停/继续接口')
  assert.ok(view.includes('pauseAndEdit') && view.includes('继续上传'), '上传中可暂停并修改、暂停后可继续')
  assert.ok(view.includes('已产生 Telegraph 页面时内容锁定'), '已发布内容锁定提示')
})

test('已发布详情页接线「继续更新 / 恢复上一版」', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('continuePublish') && view.includes('republishPost(postId.value)'), '继续更新走 republish')
  assert.ok(view.includes('restorePrevPublish') && view.includes('restorePublishPost(postId.value)'), '恢复上一版走快照接口')
  assert.ok(view.includes('继续更新') && view.includes('恢复上一版'), '按钮可见')
})

test('已发布编辑态：逐图排序/删除 + 发布修改(apply→republish)/恢复 + busy 门禁', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('startEditBundle') && view.includes('moveEdit') && view.includes('removeEdit'), '逐图排序/删除')
  assert.ok(view.includes('applyEditDraft(postId.value)') && view.includes('republishPost(postId.value)'), '发布修改走 apply→republish')
  assert.ok(view.includes('saveEditDraft(postId.value'), '先存待提交版本')
  assert.ok(view.includes('restorePrevPublish'), '恢复上一版')
  const api = source('api/posts.ts')
  assert.ok(api.includes('export async function applyEditDraft(') && api.includes('/edit-draft/apply'), '应用接口')
})

test('已发布编辑可追加新图并按 item_key 补传', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('onBundleAdd') && view.includes('追加图片'), '追加图片入口')
  assert.ok(view.includes('uploadImage(postId.value, order, item.file') && view.includes('staged.upload_round'), '按暂存轮次补传新增项')
})

test('已发布编辑先暂存补传再切版本、编辑态从服务端读草稿', () => {
  const view = source('views/PostDetailView.vue')
  const stage = view.indexOf('stageEditDraft(postId.value)')
  const apply = view.indexOf('applyEditDraft(postId.value)')
  assert.ok(stage > 0 && apply > stage, '暂存/补传在切版本之前')
  assert.ok(view.includes('await getEditDraft(postId.value)'), '编辑态从服务端读草稿')
  const api = source('api/posts.ts')
  assert.ok(api.includes('/edit-draft/stage'), '暂存接口')
})

test('普通草稿详情也提供编辑入口并从服务端读草稿', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes("detail.status === 'uploading'") && view.includes('草稿：可编辑增删排序'), '普通草稿编辑入口')
  assert.ok(view.includes('草稿已更新'), '草稿应用分支')
})

test('普通草稿走 reorder 清单保存而非版本切换', () => {
  const view = source('views/PostDetailView.vue')
  assert.ok(view.includes('await reorderImages(postId.value, editList.value.map((item) => item.itemKey), current.cover_sort_order ?? 0, progress.upload_round)'), '草稿走 reorder 保存')
  assert.ok(view.includes("notice.value = '草稿已更新'"), '草稿保存反馈')
})

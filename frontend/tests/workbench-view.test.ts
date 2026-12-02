import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import assert from 'node:assert/strict'

const source = readFileSync(new URL('../src/views/WorkbenchView.vue', import.meta.url), 'utf8')

test('四阶段进度卡不依赖已选图片，刷新后可继续发布或重试', () => {
  assert.ok(source.indexOf('<TaskProgressCard') > 0, '缺少四阶段进度卡')
  // 有图时是左栏第一块，没图时在空态上方单独渲染：两种状态下都能继续发布或重试。
  assert.ok(source.includes('tiles.length === 0 && serverProgress'), '无图任务也要能看进度与控制')
  assert.ok(source.includes('已选媒体'), '图片区标题与左栏顺序一致')
  assert.ok(source.includes('v-if="showStages && !editMode"'), '未开始时进度卡不占高度，编辑原图集时也不占左栏')
  assert.ok(
    source.includes("serverProgress.value !== null || phase.value !== 'idle' || submitting.value || compressDone.value !== null"),
    '压缩或提交开始后才展示进度卡',
  )
  const leftColumn = source.indexOf('<div class="min-w-0 space-y-4">')
  const card = source.indexOf('<TaskProgressCard', leftColumn)
  const images = source.indexOf('已选媒体', leftColumn)
  assert.ok(card > leftColumn && card < images, '进度卡排在媒体之前')
})

test('左表单左媒体右操作：元信息在已选媒体上方，表单只出现一次', () => {
  const aside = source.indexOf('<aside class="min-w-0 lg:sticky')
  assert.ok(aside > 0, '右栏在窄屏也参与顺排')
  assert.equal(source.indexOf('<MetaPanel', aside), -1, '右栏不再包含元信息面板')
  assert.equal(source.indexOf('class="lg:hidden"'), -1, '不再有左栏隐藏副本')
  assert.equal((source.match(/<MetaPanel/g) ?? []).length, 1, '元信息表单只渲染一次')
  const leftColumn = source.indexOf('<div class="min-w-0 space-y-4">')
  const meta = source.indexOf('<MetaPanel', leftColumn)
  const images = source.indexOf('已选媒体', leftColumn)
  assert.ok(meta > leftColumn && meta < images, '元信息排在已选媒体之前')
  assert.ok(source.includes('lg:grid-cols-[minmax(0,1fr)_340px]'), '宽屏左媒体右表单')
  assert.ok(source.includes('aria-label="发布方式"'), '发布方式可切换')
  assert.ok(source.includes('上传后自动发布') && source.includes('仅存图集'), '两种发布方式文案')
  assert.ok(source.includes('{{ submitText }}'), '主按钮文案随场景切换')
  assert.ok(source.indexOf('已选媒体') < source.indexOf('<aside'), 'DOM 顺序：媒体在前、操作在右侧栏')
  const mobileBar = source.indexOf('sticky bottom-0 z-30')
  assert.ok(source.indexOf('@click="submitFromWorkbench"', mobileBar) > 0, '手机底栏也是一键提交')
})

test('桌面右栏用栏位自身吸顶，长列表滚动时仍可操作', () => {
  assert.ok(source.includes('lg:sticky lg:top-[76px]'), '吸顶要挂在栅格项（aside）上')
  assert.equal(source.includes('<div class="sticky top-[76px] space-y-3">'), false, '内容高度撑不满时，内层吸顶不会生效')
})

test('提交前压缩按模式上限判定，无收益或失败时保留原图', () => {
  // 压缩是否采用产物、失败能否回落都走同一套纯函数，避免界面与提交各判一次。
  assert.ok(source.includes('keepOriginalAfterCompress('), '需要按原图合规性与产物体积决定是否保留原图')
  assert.ok(source.includes('compressFallback('), '压缩失败时按原图是否超限决定保留还是阻断')
  assert.ok(source.includes('restoreSource('), '保留原图要换回 sourceBlob 与原始体积')
  const fallback = source.indexOf('compressFallback(current.sourceSize ?? current.size, limit)')
  assert.ok(fallback > 0, '失败回落按当前策略的上限判定')
  const compressTile = source.slice(source.indexOf('async function compressTile'), source.indexOf('function queueLocalCompress'))
  assert.ok(compressTile.includes('const limit = strategyMode ===') , '上限取自发起时的策略，换模式后重新排队')
  // 提交时先冻结模式与开关，再决定阈值，切到别的模式不会改变本轮判定。
  const frozen = source.indexOf('const compression = await compressForSubmit(frozen.mode, frozen.autoCompress)')
  assert.ok(frozen > 0, '压缩必须使用冻结后的模式与开关')
  assert.ok(source.includes('压缩无收益'), '汇总文案需要说明保留原图的数量')
})


test('小图调度按稳定 ID 去重并在生成前后确认有效性', () => {
  assert.ok(source.includes('new LocalThumbScheduler('), '小图走统一调度器')
  assert.ok(source.includes('isAlive: (id) => tiles.value.some((tile) => tile.id === id)'), '按稳定 ID 判断有效性')
  assert.ok(source.includes('localThumbs.reset()'), '清空后作废在途结果')
  assert.ok(source.includes('localThumbs.dispose()'), '离页后丢弃迟到结果')
  assert.ok(source.includes('disposeArchiveWorker()'), '离页后关闭解压线程')
})

test('新建图集默认干净新建态，只在显式续传时加载任务', () => {
  assert.ok(source.includes("targetID > 0 ? loadTaskFor(storage, targetID) : null"), '默认不自动续传')
  assert.ok(source.includes('resumableHint.value = targetID > 0 ? null : loadTask(storage)'), '非续传时只给轻提示')
  // 历史任务统一在任务页管理，导入页不再出现续传浮框。
  assert.equal(source.includes('前往续传'), false, '导入页不再提供续传浮框')
  assert.equal(source.includes('放弃此任务'), false, '导入页不再显示上次任务区块')
  assert.ok(readFileSync(new URL('../src/views/TasksView.vue', import.meta.url), 'utf8').includes('query: { resume:'), '续传入口集中在任务页')
  assert.ok(source.includes('readUploadConcurrency(window.localStorage)'), '每轮读取同时上传数')
  assert.ok(
    source.includes('effectiveUploadConcurrency(') && source.includes('rules.value.uploadConcurrency'),
    '派发宽度按服务端上限收敛，不多占排队名额',
  )
})

test('空态不显示数量与清空，续传提示已移到任务页', () => {
  assert.equal(source.includes('mb-3 flex items-center justify-end gap-2'), false, '空态顶部不再留孤立工具栏')
  assert.equal(source.includes('前往续传'), false, '续传入口集中在任务页，导入页不再提示')
  const empty = source.indexOf('v-if="tiles.length === 0 && !editMode" class="mx-auto w-full max-w-[720px]"')
  assert.ok(empty > 0, '空态仍有拖放区')
  // 数量与清空收进「已选媒体」标题行，清空是紧凑动作。
  const media = source.indexOf('<h2 class="text-base font-semibold tracking-tight">已选媒体</h2>')
  const count = source.indexOf('{{ imageCount }} 项 · {{ formatBytes(totalSize) }}', media)
  const clear = source.indexOf('清空', media)
  assert.ok(count > media && clear > count, '标题行右侧依次是数量与清空')
  assert.ok(source.slice(clear - 260, clear).includes('rounded-xl'), '清空按钮收敛为 12px 圆角的次级动作')
})

test('导入先生成缩略图，全部就绪才进入工作台编辑', () => {
  const dialog = readFileSync(new URL('../src/components/workbench/ThumbProgressDialog.vue', import.meta.url), 'utf8')
  assert.ok(source.includes('<ThumbProgressDialog'), '导入弹窗接入工作台')
  assert.ok(source.includes('function beginImport()'), '打开导入弹窗并记录原画布')
  assert.ok(source.includes('async function runThumbGate('), '清单确定后等待小图全部结束')
  assert.ok(source.includes("importPhase.value = 'failed'"), '失败项进入待处置状态')
  assert.ok(source.includes('function retryImportFailures('), '失败项可重试')
  assert.ok(source.includes('function removeImportFailures('), '失败项可移除后继续')
  assert.ok(source.includes('function cancelImport('), '取消后作废本批并恢复原画布')
  assert.ok(source.includes('@retry-thumb="retryThumb"'), '网格失败占位可重试')
  assert.ok(dialog.includes('正在生成缩略图'), '弹窗标题')
  assert.ok(dialog.includes('{{ done }} / {{ total }}'), '进度计数 X/N')
  assert.ok(dialog.includes('h-2 overflow-hidden rounded-full bg-line/60'), '进度条轨道')
  assert.ok(dialog.includes('rounded-full bg-brand'), '进度条填充')

  assert.ok(dialog.includes('max-w-[420px] rounded-2xl'), '卡片尺寸与圆角')
  assert.equal(dialog.includes('aria-label="关闭"'), false, '弹窗没有关闭按钮')
  // 导入后直接留在工作台编辑，不再先建私有草稿跳详情页。
  assert.equal(source.includes('startDraft('), false, '不再交接草稿页')
  assert.ok(source.includes('@click="submitFromWorkbench"'), '导入页主按钮一键提交')
  assert.ok(source.includes("await publish(publishAuto.value ? 'auto' : 'manual')"), '提交按所选发布方式传意图')
})

test('导入只生成小图，高保真压缩留到提交阶段并复用同一队列', () => {
  assert.ok(source.includes('new LocalCompressScheduler('), '压缩走独立调度')
  const apply = source.slice(source.indexOf('function applyTiles'), source.indexOf('// localThumbs 按稳定 ID 去重'))
  assert.equal(apply.includes('queueLocalCompress'), false, '导入阶段不再排队高保真压缩')
  assert.ok(apply.includes('queueLocalThumb(tile)'), '导入阶段只生成小图')
  assert.ok(source.includes('localCompress.reset()'), '换模式或清空后作废在途结果')
  assert.ok(source.includes('localCompress.dispose()'), '离页后不再压缩')
  assert.ok(source.includes('await compressTile(id)'), '压缩结果直接写回卡片')
  // 提交只等/补排同一条串行队列，不再另开循环，避免同一张原图被并行解码。
  const submit = source.slice(source.indexOf('async function compressForSubmit'), source.indexOf('// snapshotFiles'))
  assert.ok(submit.includes('await localCompress.idle()'), '提交前等共享队列清空')
  assert.equal(submit.includes('localCompress.reset()'), false, '提交不再作废后台队列')
  assert.ok(submit.includes('photoDimensionProblem('), '尺寸不合规的原件在提交前按需再压，其余仍复用结果')
  assert.ok(submit.includes("compressed: tile.compressedFrom !== undefined"), '已压好的项按结果判定')
  assert.ok(submit.includes('localCompress.request(tile.id)'), '仍待压的项在提交阶段补排队')
  // 换模式与开关会先回到原图，压缩策略只保留到提交时。
  const setMode = source.slice(source.indexOf('async function setMode'), source.indexOf('function onAutoCompress'))
  assert.ok(setMode.indexOf('resetToSource()') < setMode.indexOf('localCompress.reset()'), '换模式先丢弃旧结果')
  assert.equal(setMode.includes('queueLocalCompress'), false, '换模式不触发导入式压缩')
})

test('压缩包逐项交接成 Blob，不再累积展开字节', () => {
  assert.ok(source.includes('const entries: { name: string; blob: Blob }[] = []'), '按项收集 Blob')
  assert.ok(source.includes('(image) => {'), '使用逐项回调')
  assert.ok(source.includes('const next = await prepareTiles(entries, problems)'), '只处理逐项交接的 Blob')
  const zip = source.slice(source.indexOf('async function onZip'), source.indexOf('async function onImages'))
  assert.equal(zip.includes('result.images'), false, '不再读取整包图片数组')
})

test('同页切换续传会重新初始化，旧响应不覆盖新页面', () => {
  assert.ok(source.includes('watch(') && source.includes('route.query.resume'), '监听续传参数变化')
  assert.ok(source.includes('async function applyRoute('), '初始化可重复执行')
  assert.ok(source.includes('const seq = (initSeq += 1)'), '每次初始化取序号')
  assert.ok(source.includes('if (seq !== initSeq) return'), '旧响应直接丢弃')
  assert.ok(source.includes('function resumeIdFromRoute()'), '只认正整数编号')
  assert.ok(source.includes('function resetForRoute()'), '切路由前清掉上一份状态')
  assert.ok(source.includes('localThumbs.reset()') && source.includes('localCompress.reset()'), '旧任务的小图与压缩一起作废')
  assert.ok(source.includes("message.value = '网络异常，未能读取任务进度；续传信息已保留，可稍后刷新重试'"), '网络失败保留快照')
  assert.ok(source.includes('clearTask(storage, saved.postId)'), '只有确认不存在才清快照')
})

test('路由重置只清页面状态，最近任务提示不丢', () => {
  const reset = source.slice(source.indexOf('function resetForRoute()'), source.indexOf('async function applyRoute'))
  assert.equal(reset.includes('resetProgress()'), false, '切路由不能删本机快照')
  assert.ok(reset.includes('resetProgressView()'), '只清页面状态')
  const view = source.slice(source.indexOf('function resetProgressView()'), source.indexOf('// resetProgress 清展示'))
  assert.equal(view.includes('clearTask'), false, '页面重置不碰本机存储')
  assert.ok(view.includes('stopPolling()'), '展示清掉时轮询一并停止')
  // 只有服务端明确 404 才清快照，网络失败仍保留。
  assert.ok(source.includes('init.progressMissing'), '按明确的 404 分支处理')
  assert.ok(source.includes('已不存在，本机续传记录已清除'), '清掉后给出说明')
})

test('发布意图按提交轮次下传，被拦下的提交不会改写上一轮', () => {
  assert.equal(source.includes('let pendingIntent'), false, '不再用模块级变量传递意图')
  assert.ok(source.includes("async function publish(intent: 'auto' | 'manual' = 'manual')"), '意图从入口参数进入')
  const publish = source.slice(source.indexOf('async function publish('), source.indexOf('// runUpload 建任务'))
  const lock = publish.indexOf('submitBlocked(')
  const pass = publish.indexOf('await runUpload(intent, routeRound)')
  assert.ok(lock > 0 && pass > lock, '先过提交锁，再把本轮意图交给上传')
  assert.ok(source.includes("async function runUpload(intent: 'auto' | 'manual', routeRound = initSeq)"), '上传沿用本轮意图')
  assert.ok(source.includes("async function ensureTask(intent: 'auto' | 'manual'"), '建任务沿用本轮意图')
  assert.ok(source.includes("publish_intent: intent === 'auto' ? 'auto' : undefined"), '请求体用局部参数')
})
test('压缩结果绑定发起时的策略版本', () => {
  assert.ok(source.includes('let strategyVersion = 0'), '策略有独立版本')
  const tile = source.slice(source.indexOf('async function compressTile'), source.indexOf('function queueLocalCompress'))
  assert.ok(tile.indexOf('const version = strategyVersion') < tile.indexOf('compressImage('), '发起时固定版本')
  assert.ok(tile.includes('version !== strategyVersion'), '回写前核对版本')
  assert.ok(tile.includes('strategyMode'), '判定与目标都用发起时的策略')
  assert.ok(tile.includes('compressionGate('), '解码前先过门禁')
  assert.ok(tile.includes('await readImageSize('), '尺寸从文件头读')
  const reset = source.slice(source.indexOf('function resetToSource'), source.indexOf('function restoreSource'))
  assert.ok(reset.includes('bumpStrategy()'), '换模式或开关立即升版')
  const clear = source.slice(source.indexOf('function clearAll'), source.indexOf('async function ensureTask'))
  assert.ok(clear.includes('bumpStrategy()'), '清空同样升版')
})

test('清理只作用于当前任务，别的任务续传入口保留', () => {
  const reset = source.slice(source.indexOf('function resetProgress'), source.indexOf('function discardSnapshot'))
  assert.ok(reset.includes('if (abandoned !== undefined && abandoned > 0)'), '没有任务编号时不碰存储')
  assert.ok(
    source.includes('resetProgress(snapshot.value?.postId ?? (postId.value > 0 ? postId.value : undefined))'),
    '清空按当前任务编号清理',
  )
  assert.ok(source.includes('resumableHint.value = loadTask(storage)'), '清空后按剩余快照重读提示')
})
test('切换任务后隔离在途请求', () => {
  const poll = source.slice(source.indexOf('async function refreshProgress'), source.indexOf('// 轮询服务端进度'))
  assert.ok(poll.includes('round !== initSeq || postId.value !== id'), '旧轮询结果按编号与轮次丢弃')
  const start = source.slice(source.indexOf('function startPolling'), source.indexOf('// 管理员确认发布'))
  assert.ok(start.includes('const round = initSeq'), '轮询绑定发起时的路由轮次')
  const cover = source.slice(source.indexOf('function onSelectCover'), source.indexOf('function onSortByName'))
  assert.ok(cover.includes('const target = postId.value'), '换封面锁定发起时的任务编号')
  assert.ok(cover.includes('seq !== coverSelectSeq || round !== initSeq || postId.value !== target'), '生成后仍一致才提交')
  const reset = source.slice(source.indexOf('function resetForRoute'), source.indexOf('async function applyRoute'))
  assert.ok(reset.includes('uploadAbort.abort()'), '切路由中止在途上传')
  const runUploadAt = source.indexOf('async function runUpload')
  const upload = source.slice(runUploadAt, source.indexOf('\n});', runUploadAt))
  assert.ok(upload.includes("runUpload(intent: 'auto' | 'manual', routeRound = initSeq)"), '上传沿用提交轮次')
  assert.ok(upload.includes('if (routeRound !== initSeq) return'), '切走后不再写回状态')
  const publishAt = source.indexOf('async function publish(')
  const publish = source.slice(publishAt, source.indexOf('async function runUpload'))
  assert.ok(publish.indexOf('const routeRound = initSeq') < publish.indexOf('compressForSubmit('), '轮次在等待压缩之前固定')
  assert.ok(source.includes('updateSnapshotStrategy(storage, id, mode.value, autoCompress.value)'), '收尾按任务编号写快照')
})

test('迟到的刷新与上传分支在写入前校验发起时的任务', () => {
  const refresh = source.slice(source.indexOf('async function refreshServerProgress'), source.indexOf('const controlBusy'))
  assert.ok(refresh.includes('round = initSeq'), '刷新带发起时的轮次')
  assert.ok(refresh.indexOf('round !== initSeq || postId.value !== target') < refresh.indexOf('applyServerProgress(progress)'), '应用进度前校验')
  const upload = source.slice(source.indexOf('async function runUpload'), source.indexOf('onBeforeUnmount', source.indexOf('async function runUpload')))
  assert.ok(upload.includes('if (routeRound === initSeq && postId.value === id)'), '失败分支写入前校验')
  assert.ok(upload.includes("await refreshServerProgress(id, routeRound)"), '取消分支按本轮编号刷新')
  const cancel = upload.slice(upload.indexOf('signal.aborted === true'), upload.indexOf('statuses.value = restored'))
  assert.ok(cancel.includes('if (routeRound !== initSeq || postId.value !== id) return'), '取消分支写状态前校验')
})

test('封面生成按代次与卡片绑定，提交只带同一选择的结果', () => {
  assert.ok(source.includes('let coverSeq = 0'), '封面有独立代次')
  assert.ok(source.includes('const coverOwnerId = ref(\'\')'), '记录缩略图所属卡片')
  const refresh = source.slice(source.indexOf('async function refreshCover'), source.indexOf('function applyTiles'))
  assert.ok(refresh.includes('const token = (coverSeq += 1)'), '发起时取代次')
  assert.ok(refresh.includes('token !== coverSeq || coverTile.value?.id !== tile.id'), '回写前校验代次与卡片')
  assert.ok(source.includes('invalidateCover()'), '清空与切路由作废在途封面')
  const ensure = source.slice(source.indexOf('async function ensureTask'), source.indexOf('// 发布：建任务'))
  assert.ok(ensure.includes("cover_thumbnail: coverReady ? coverDataUrl.value : ''"), '只提交同一选择的缩略图')
  assert.ok(ensure.includes('cover_sort_order: coverReady ? chosenOrder : 0'), '缩略图与序号成对提交')
  assert.ok(source.includes('封面缩略图还在生成或生成失败'), '未就绪时提示重试而不是混用旧图')
})

test('同一任务换封面串行，后选覆盖且只有当前选择能回滚', () => {
  const cover = source.slice(source.indexOf('function onSelectCover'), source.indexOf('function onSortByName'))
  assert.ok(source.includes('let coverJob: Promise<void> = Promise.resolve()'), '写请求走串行链')
  assert.ok(cover.includes('coverJob = coverJob'), '每次选择接在链尾')
  assert.ok(cover.includes('if (seq !== coverSelectSeq) return'), '被取代的选择不再发请求')
  assert.ok(cover.includes('seq !== coverSelectSeq || round !== initSeq'), '回写与回滚都核对当前选择')
})

test('换封面成功时记录服务端真实封面，回滚不会退回更早的选择', () => {
  const cover = source.slice(source.indexOf('function onSelectCover'), source.indexOf('function onSortByName'))
  const success = cover.slice(cover.indexOf('await changeCover'), cover.indexOf('message.value = \'封面已更新\''))
  assert.ok(success.includes('cover_sort_order: tile.sortOrder'), '成功后记录服务端封面')
  assert.ok(success.indexOf('cover_sort_order: tile.sortOrder') < success.indexOf('seq !== coverSelectSeq'), '记录先于代次判断，被取代也要记')
})

test('文件夹与多图入口复用同一套元信息解析，与 ZIP 一致', () => {
  const start = source.indexOf('async function onImages')
  const body = source.slice(start, source.indexOf('function onMove', start))
  assert.ok(body.includes('pickMetaFileIndex(files, metaNames.value)'), '按 metaNames 顺序挑元信息文件')
  assert.ok(body.includes('isMetaFileName(file.name, metaNames.value)'), '元信息文件单独识别并跳过格式告警')
  assert.ok(body.includes('prefillFromMeta(metaTextRaw, metaParseMode.value)'), '复用与 ZIP 相同的解析函数')
  // 元信息跳过必须先于格式检查，才不会把 txt 当「格式不支持」。
  assert.ok(body.indexOf('isMetaFileName(file.name, metaNames.value)') < body.indexOf('checkImportFile('), '先跳过元信息再做格式校验')
  assert.ok(body.includes('draft.value = prefillFromMeta'), '预填写回 draft，供草稿页与一键提交沿用')
})

test('工作台一键提交路径复用 Telegram photo 尺寸校验', () => {
  const submit = source.slice(source.indexOf('async function compressForSubmit'), source.indexOf('// snapshotFiles'))
  assert.ok(submit.includes('photoDimensionProblem('), 'photo 模式复核宽高和与长宽比')
  assert.ok(submit.includes("if (frozenMode === 'photo')"), '只在 photo 模式校验尺寸')
  assert.ok(submit.includes('compressImage(tile.blob, COMPRESS_TARGET_BYTES)'), '尺寸超限自动压缩到合规')
})

test('提交前先固定任务编号与续传快照，再压缩上传', () => {
  const publish = source.slice(source.indexOf('async function publish('), source.indexOf('async function runUpload'))
  const task = publish.indexOf('await ensureTask(intent, routeRound)')
  const compress = publish.indexOf('await compressForSubmit(')
  assert.ok(task > 0 && compress > task, '任务建好并写入快照后才开始压缩')
  assert.ok(publish.indexOf('beginSubmitGuard()') < task, '进度弹窗与离页提示先于建任务')
  assert.ok(publish.indexOf('submitState.value = \'failed\'') > 0, '失败保留可重试的失败态')
  assert.ok(publish.indexOf('submitState.value = \'done\'') > 0, '入队成功给出可关闭提示')
  // 快照在 ensureTask 内写入，压缩不会改变续传身份。
  assert.ok(source.includes('saveTask(storage, next)'), '建任务即写续传快照')
})

test('任务进度弹窗在压缩/上传中不可关闭，键盘与遮罩都拦截', () => {
  const dialog = readFileSync(new URL('../src/components/workbench/TaskProgressDialog.vue', import.meta.url), 'utf8')
  assert.ok(dialog.includes("closable: () => closable.value"), '关闭能力按状态判定')
  assert.ok(dialog.includes("if (props.state === 'done') return '已进入上传队列'"), '成功态标题')
  assert.ok(dialog.includes('压缩任务进行中，请勿关闭页面'), '压缩阶段警示')
  assert.ok(dialog.includes('上传任务进行中，请勿关闭页面'), '上传阶段警示')
  assert.ok(dialog.includes('可以关闭此页面'), '入队成功提示')
  assert.ok(dialog.includes('@click.self="closable && emit(\'close\')"'), '遮罩点击仅在可关闭时生效')
  assert.ok(dialog.includes('bg-ink/55 p-4 backdrop-blur-[2px]'), '遮罩视觉')
  assert.ok(dialog.includes('max-w-[460px] rounded-2xl'), '弹窗尺寸与圆角')
  assert.ok(dialog.includes('bg-brand-soft text-brand-strong'), '进行中警示条')
  assert.ok(dialog.includes('bg-accent-soft text-accent'), '成功态配色')
  assert.ok(dialog.includes('TaskStageBar'), '四阶段进度条')
  assert.ok(dialog.includes('@click="emit(\'pause\')"'), '暂停收在弹窗内')
  assert.ok(dialog.includes('ctrlBusy') === false, '不引入无关状态')
})

test('编辑原图集时主按钮保存修改，提交走统一编辑链路', () => {
  assert.ok(source.includes('const submitText = computed('), '主按钮文案按场景切换')
  assert.ok(source.includes("if (editMode.value) return editPublished.value ? '保存并发布修改' : '保存修改'"), '编辑态文案')
  const submit = source.slice(source.indexOf('function submitFromWorkbench'), source.indexOf('// 建任务：已存在任务'))
  assert.ok(submit.includes('await publish(publishAuto.value ?'), '统一走 publish 入口')
  const publishStart = source.indexOf('async function publish(')
  const publish = source.slice(publishStart, source.indexOf('async function runUpload'))
  assert.ok(publish.includes('await submitEdit()'), '编辑原图集交给 submitEdit')
})

test('续传重选按唯一条目计数，取消会结束等待并释放导入锁', () => {
  const queue = source.slice(source.indexOf('function queueLocalThumb'), source.indexOf('// localCompress 只在提交阶段'))
  assert.ok(queue.includes('!importIds.has(tile.id)'), '重排重复调用不能重复计入 X/N')
  const cancel = source.slice(source.indexOf('function cancelImport'), source.indexOf('// runThumbGate'))
  assert.ok(cancel.includes('const waiting = importWait'), '先取出等待函数')
  assert.ok(cancel.includes('waiting?.()'), '取消后必须结束导入等待')
  const gate = source.slice(source.indexOf('async function runThumbGate'), source.indexOf('// retryImportFailures'))
  assert.ok(gate.includes('if (seq !== importSeq) return'), '取消后旧批次不再收尾')
  const zip = source.slice(source.indexOf('async function onZip'), source.indexOf('async function onImages'))
  assert.ok(zip.includes('file.name === tile.name && file.size === (tile.sourceSize ?? tile.size)'), 'ZIP 重选按名称与体积复用 key')
})

test('编辑加载保留版本顺序，不按物理序号重排', () => {
  const load = source.slice(source.indexOf('async function loadEditRoute'), source.indexOf('// refreshEditState'))
  assert.equal(load.includes('.sort((left, right) => left.sort_order - right.sort_order)'), false, '不能按物理 sort_order 重排')
  assert.ok(load.includes('keys = edit.keys.filter') && load.includes('keys = detail.images'), '待提交版本与当前版本都按接口顺序')
})

test('编辑提交复用压缩校验，封面按条目身份判断', () => {
  const submit = source.slice(source.indexOf('async function submitEdit'), source.indexOf('function leaveEdit'))
  const compress = submit.indexOf('const compression = await compressForSubmit(')
  const save = submit.indexOf('await saveEditDraft(')
  assert.ok(compress > 0 && save > compress, '先压缩校验再保存待提交版本')
  assert.ok(submit.includes('freezeSubmitStrategy(mode.value, autoCompress.value)'), '复用冻结策略')
  assert.ok(submit.includes('editInitial.value.coverId !== coverId.value'), '封面按 item_key/卡片身份比较')
  assert.equal(submit.includes('detail.cover_sort_order !== coverOrder'), false, '不再只比位置')
})

test('运行态拦截 SPA 路由离开，背景加 inert', () => {
  assert.ok(source.includes('onBeforeRouteLeave('), '补路由离开门禁')
  const guard = source.slice(source.indexOf('onBeforeRouteLeave('), source.indexOf('onBeforeUnmount('))
  assert.ok(guard.includes("submitState.value === 'working'") && guard.includes('return false'), '压缩/上传中禁止离开')
  assert.ok(source.includes('<AppHeader :inert="dialogBlocking" />'), '顶栏在弹窗期间不可交互')
  assert.ok(source.includes('<div :inert="dialogBlocking">'), '页面主体在弹窗期间不可交互')
})

test('暂停/同步中任务走元信息+重排+补传，不进入已完成图集的版本切换', () => {
  const submit = source.slice(source.indexOf('async function submitEdit'), source.indexOf('function leaveEdit'))
  assert.ok(submit.includes("detail.status === 'uploading' || detail.status === 'queued' || detail.status === 'publishing'"), '任务态分支覆盖暂停与同步中')
  const task = submit.slice(submit.indexOf('if (taskFlow)'), submit.indexOf('} else {', submit.indexOf('if (taskFlow)')))
  assert.ok(task.includes('await updateDraftMeta('), '任务态保存元信息')
  assert.ok(task.includes('await reorderImages('), '任务态按 key 重排与增删')
  assert.ok(task.includes('await uploadNewItems('), '任务态补传缺项')
  assert.equal(task.includes('saveEditDraft('), false, '不误走待提交版本')
  assert.equal(task.includes('applyEditDraft('), false, '不误走公开版本切换')
  assert.ok(task.includes('after.status === \'uploading\' && running'), '只有运行中的上传任务才提交入队')
  assert.ok(task.includes('任务保持暂停'), '暂停任务保存后保持暂停')
})

test('上传进度逐项增长并在压缩完成后写回压缩数', () => {
  // 上传期间轮询立即启动，并优先取客户端已上传数，避免只读建单旧快照。
  assert.ok(source.includes('Math.max(uploadedCount.value, serverReceived)'), '上传进度取客户端与服务端最大值')
  const uploadStart = source.indexOf("phase.value = 'uploading'\n    startPolling(id)")
  assert.ok(uploadStart > 0, '上传开始即启动进度轮询')
  assert.ok(source.includes('reportCompressedCount(id, compressDone.value)'), '新任务压缩完成后写回压缩数')
  assert.ok(source.includes('reportCompressedCount(detail.id, compressDone.value)'), '编辑任务也写回压缩数')
  // 轮询不得把客户端已标记上传/入库的项降回 pending。
  assert.ok(source.includes('if (current !== \'stored\') next[image.sort_order] = \'uploaded\''), '服务端旧快照不降级已上传项')
})

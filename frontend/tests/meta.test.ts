import { test } from 'node:test'
import assert from 'node:assert/strict'
import { isMetaFileName, parseMetaText, pickMetaFileIndex, prefillFromMeta, splitTags } from '../src/utils/meta.ts'

test('首行标题模式：首行标题、其余为说明', () => {
  const meta = parseMetaText('夏日海边写真\n第一段说明\n第二段说明', 'first-line')
  assert.equal(meta.title, '夏日海边写真')
  assert.equal(meta.description, '第一段说明\n第二段说明')
  assert.deepEqual(meta.tags, [])
})

test('首行标题模式跳过开头空行与 BOM', () => {
  const meta = parseMetaText('\uFEFF\n\n标题行\n正文', 'first-line')
  assert.equal(meta.title, '标题行')
  assert.equal(meta.description, '正文')
})

test('键值模式解析标题、说明、标签与作者', () => {
  const text = ['标题：秋日登山', '说明：清晨出发的记录', '标签：户外, 山景，旅行', '作者：小林'].join('\n')
  const meta = parseMetaText(text, 'key-value')
  assert.equal(meta.title, '秋日登山')
  assert.equal(meta.description, '清晨出发的记录')
  assert.deepEqual(meta.tags, ['户外', '山景', '旅行'])
  assert.equal(meta.author, '小林')
})

test('键值模式解析下载链接与处理方式，并支持中英文别名', () => {
  const text = [
    '标题：秋日登山',
    '下载链接：https://pan.example.com/s/abc',
    '处理方式：原图直出',
  ].join('\n')
  const meta = parseMetaText(text, 'key-value')
  assert.equal(meta.downloadUrl, 'https://pan.example.com/s/abc')
  assert.equal(meta.processMethod, '原图直出')

  const aliases = parseMetaText('title: Autumn\ndownload: magnet:?xt=urn:btih:abc\nprocess: 压缩包', 'key-value')
  assert.equal(aliases.downloadUrl, 'magnet:?xt=urn:btih:abc')
  assert.equal(aliases.processMethod, '压缩包')
  const snake = parseMetaText('title: Autumn\ndownload_url: https://example.com/a\nprocess_method: 直出', 'key-value')
  assert.equal(snake.downloadUrl, 'https://example.com/a')
  assert.equal(snake.processMethod, '直出')
})

test('首行标题模式的两个新字段默认为空串', () => {
  const meta = parseMetaText('标题\n正文', 'first-line')
  assert.equal(meta.downloadUrl, '')
  assert.equal(meta.processMethod, '')
})

test('键值模式支持英文键与半角冒号', () => {
  const meta = parseMetaText('title: Autumn\ntags: outdoor, hike', 'key-value')
  assert.equal(meta.title, 'Autumn')
  assert.deepEqual(meta.tags, ['outdoor', 'hike'])
})

test('键值模式无命中时回退首行标题', () => {
  const meta = parseMetaText('随便一行文字\n后续内容', 'key-value')
  assert.equal(meta.title, '随便一行文字')
  assert.equal(meta.description, '后续内容')
})

test('空文本不报错，返回空元信息', () => {
  const empty = { title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' }
  assert.deepEqual(parseMetaText('', 'key-value'), empty)
  assert.deepEqual(parseMetaText('   \n  ', 'first-line'), empty)
})

test('标签去重并忽略空白项', () => {
  assert.deepEqual(splitTags('写真, 写真 ,  ，海边'), ['写真', '海边'])
})

test('工作台按设置解析方式预填导入内容', () => {
  const text = '标题: 键值标题\n说明: 键值说明\n标签: 风景, 旅行'
  const keyValue = prefillFromMeta(text, 'key-value')
  assert.equal(keyValue.title, '键值标题')
  assert.equal(keyValue.description, '键值说明')
  assert.deepEqual(keyValue.tags, ['风景', '旅行'])

  // 同一文本按首行解析时标题会不同，说明模式确实生效。
  const firstLine = prefillFromMeta(text, 'first-line')
  assert.equal(firstLine.title, '标题: 键值标题')
  assert.notEqual(firstLine.title, keyValue.title)
  assert.equal(keyValue.downloadUrl, '')
  assert.equal(keyValue.processMethod, '')
})

const META_NAMES = ['info.txt', 'meta.txt', 'readme.txt']

test('文件夹入口按 metaNames 顺序挑出元信息文件（键值模式预填）', () => {
  const files = [{ name: '旅行/照片1.jpg' }, { name: '旅行/照片2.png' }, { name: '旅行/INFO.TXT' }]
  const index = pickMetaFileIndex(files, META_NAMES)
  assert.equal(index, 2, '大小写不敏感，命中子目录里的 info.txt')
  const text = ['标题：海边旅行', '说明：三天两夜的记录', '标签：海边, 旅行', '作者：小七', '下载链接：https://pan.example.com/s/trip', '处理方式：已压缩'].join('\n')
  const meta = prefillFromMeta(text, 'key-value')
  assert.equal(meta.title, '海边旅行')
  assert.equal(meta.description, '三天两夜的记录')
  assert.deepEqual(meta.tags, ['海边', '旅行'])
  assert.equal(meta.author, '小七')
  assert.equal(meta.downloadUrl, 'https://pan.example.com/s/trip')
  assert.equal(meta.processMethod, '已压缩')
})

test('文件夹入口首行模式预填：无匹配键时首行当标题', () => {
  const files = [{ name: '相册/封面.jpg' }, { name: '相册/info.txt' }]
  const index = pickMetaFileIndex(files, META_NAMES)
  assert.equal(index, 1)
  const meta = prefillFromMeta('秋日登山\n清晨出发的记录\n山顶合影', 'first-line')
  assert.equal(meta.title, '秋日登山')
  assert.equal(meta.description, '清晨出发的记录\n山顶合影')
})

test('多图入口含 meta.txt 时也能命中', () => {
  const files = [{ name: 'a.jpg' }, { name: 'b.jpg' }, { name: 'meta.txt' }]
  assert.equal(pickMetaFileIndex(files, META_NAMES), 2)
})

test('无元信息文件时返回 -1，不预填', () => {
  const files = [{ name: 'a.jpg' }, { name: 'b.png' }]
  assert.equal(pickMetaFileIndex(files, META_NAMES), -1)
})

test('多个候选按 metaNames 顺序取第一个命中', () => {
  // 数组里 meta.txt 在前，但 metaNames 里 info.txt 优先，应选 info.txt。
  const files = [{ name: 'x/meta.txt' }, { name: 'x/info.txt' }]
  assert.equal(pickMetaFileIndex(files, META_NAMES), 1)
})

test('元信息文件识别大小写不敏感，普通图片不被误判', () => {
  assert.equal(isMetaFileName('INFO.TXT', META_NAMES), true)
  assert.equal(isMetaFileName('子目录/Readme.Txt', META_NAMES), true)
  assert.equal(isMetaFileName('照片.jpg', META_NAMES), false)
  assert.equal(isMetaFileName('info.txt.bak', META_NAMES), false)
})

test('标签只按中英文逗号分割，空格/顿号/井号保留在标签名内', () => {
  assert.deepEqual(splitTags('城市 夜景, 人像摄影，旅拍'), ['城市 夜景', '人像摄影', '旅拍'])
  assert.deepEqual(splitTags('A、B#C'), ['A、B#C'], '顿号与井号不再是分隔符')
  assert.deepEqual(splitTags('  前后空格  ,  '), ['前后空格'], '两端空白修剪、空项丢弃')
  assert.deepEqual(splitTags('Tag,tag，TAG'), ['Tag'], '大小写去重')
})

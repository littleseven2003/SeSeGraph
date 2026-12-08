// 解析压缩包内元信息文本，支持两种模式：首行标题、键值匹配。

export type ParseMode = 'first-line' | 'key-value'

// 帖子元信息，与建任务接口字段一致。
export interface PostMeta {
  title: string
  description: string
  tags: string[]
  author: string
  /** downloadUrl 是选填的下载链接，空串表示未填写。 */
  downloadUrl: string
  /** processMethod 是选填的处理方式说明，空串表示未填写。 */
  processMethod: string
}

// 标签分隔符：只按中文逗号「，」与英文逗号「,」分割。
// 空格、顿号、井号都是标签名的一部分（例如「城市 夜景」只算一个标签），两端空白修剪、去重。
export function splitTags(raw: string): string[] {
  const seen = new Set<string>()
  const tags: string[] = []
  for (const piece of raw.split(/[,，]/)) {
    const tag = piece.trim()
    if (tag === '') continue
    const key = tag.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    tags.push(tag)
  }
  return tags
}

const KEY_ALIASES: Record<string, keyof PostMeta> = {
  title: 'title',
  标题: 'title',
  description: 'description',
  desc: 'description',
  说明: 'description',
  描述: 'description',
  正文: 'description',
  tags: 'tags',
  标签: 'tags',
  author: 'author',
  作者: 'author',
  download_url: 'downloadUrl',
  download: 'downloadUrl',
  downloadurl: 'downloadUrl',
  下载链接: 'downloadUrl',
  下载: 'downloadUrl',
  process_method: 'processMethod',
  process: 'processMethod',
  processmethod: 'processMethod',
  处理方式: 'processMethod',
  处理: 'processMethod',
}

function parseFirstLine(lines: string[]): PostMeta {
  const firstIndex = lines.findIndex((line) => line.trim() !== '')
  if (firstIndex < 0) {
    return { title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' }
  }
  return {
    title: lines[firstIndex].trim(),
    description: lines.slice(firstIndex + 1).join('\n').trim(),
    tags: [],
    author: '',
    downloadUrl: '',
    processMethod: '',
  }
}

function parseKeyValue(lines: string[]): PostMeta | null {
  const meta: PostMeta = { title: '', description: '', tags: [], author: '', downloadUrl: '', processMethod: '' }
  let matched = false
  const descriptionLines: string[] = []
  for (const line of lines) {
    const separator = line.search(/[:：]/)
    if (separator <= 0) {
      if (matched && line.trim() !== '') descriptionLines.push(line.trim())
      continue
    }
    const rawKey = line.slice(0, separator).trim().toLowerCase()
    const field = KEY_ALIASES[rawKey]
    if (!field) {
      if (matched && line.trim() !== '') descriptionLines.push(line.trim())
      continue
    }
    matched = true
    const value = line.slice(separator + 1).trim()
    if (field === 'tags') {
      meta.tags = splitTags(value)
    } else {
      meta[field] = value
    }
  }
  if (!matched) return null
  if (descriptionLines.length > 0) {
    meta.description = [meta.description, ...descriptionLines].filter((part) => part !== '').join('\n')
  }
  return meta
}

// parseMetaText 按指定模式解析文本；键值模式无命中时回退到首行标题。
// prefillFromMeta 把包内说明文本转成表单初值。
// 工作台导入与手动重读共用它，保证解析方式只由设置决定。
export function prefillFromMeta(text: string, mode: ParseMode): PostMeta {
  const parsed = parseMetaText(text, mode)
  return {
    title: parsed.title,
    description: parsed.description,
    tags: parsed.tags,
    author: parsed.author,
    downloadUrl: parsed.downloadUrl,
    processMethod: parsed.processMethod,
  }
}

export function parseMetaText(text: string, mode: ParseMode): PostMeta {
  const lines = text.replace(/^\uFEFF/, '').split(/\r?\n/)
  if (mode === 'key-value') {
    return parseKeyValue(lines) ?? parseFirstLine(lines)
  }
  return parseFirstLine(lines)
}

// metaBaseName 取路径的基名并转小写：文件夹展开会带子目录，比较时只看文件名。
function metaBaseName(name: string): string {
  const normalized = name.replace(/\\/g, '/')
  const index = normalized.lastIndexOf('/')
  return (index >= 0 ? normalized.slice(index + 1) : normalized).toLowerCase()
}

// isMetaFileName 判断某个文件名是否为配置的元信息文件（大小写不敏感）。
// 文件夹与多图入口据此跳过元信息文件，不把它们当成「格式不支持」。
export function isMetaFileName(name: string, metaNames: readonly string[]): boolean {
  const base = metaBaseName(name)
  return metaNames.some((meta) => meta.toLowerCase() === base)
}

// pickMetaFileIndex 按 metaNames 顺序返回第一个命中的文件下标，未命中返回 -1。
// 与 ZIP 入口使用同一套文件名规则，多个候选时以 metaNames 顺序为准。
export function pickMetaFileIndex(files: readonly { name: string }[], metaNames: readonly string[]): number {
  for (const meta of metaNames) {
    const target = meta.toLowerCase()
    const index = files.findIndex((file) => metaBaseName(file.name) === target)
    if (index >= 0) return index
  }
  return -1
}

// 断点续传用的本地快照：任务编号与有序文件清单，关闭网页后仍可对照续传。
const STORAGE_KEY = 'sesegraph.workbench.task'

// taskKey 按任务编号返回独立槽位，避免多个任务互相覆盖。
function taskKey(postId: number): string {
  return `${STORAGE_KEY}.${postId}`
}

function readSnapshot(storage: StorageLike | null, key: string): TaskSnapshot | null {
  if (!storage) return null
  let raw: string | null = null
  try {
    raw = storage.getItem(key)
  } catch {
    return null
  }
  if (!raw) return null
  try {
    const parsed: unknown = JSON.parse(raw)
    return isSnapshot(parsed) ? parsed : null
  } catch {
    return null
  }
}

// 快照中的一个文件，用名称与体积确认身份。
export interface SnapshotFile {
  name: string
  size: number
  /** 稳定条目身份；续传时用于按 item_key 对齐，避免删中间项后错传。 */
  itemKey?: string
}

// 任务快照，files 的顺序即服务端 sort_order 顺序。
export interface TaskSnapshot {
  postId: number
  imageCount: number
  files: SnapshotFile[]
  createdAt: number
  /** 建立任务时的画质模式与压缩策略，续传沿用 */
  mode?: 'photo' | 'document'
  autoCompress?: boolean
}

// 最小化的存储接口，便于在测试中替换。
export interface StorageLike {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
  removeItem(key: string): void
}

function fileKey(file: SnapshotFile): string {
  return `${file.name}\u0000${file.size}`
}

function isSnapshotFile(value: unknown): value is SnapshotFile {
  if (typeof value !== 'object' || value === null) return false
  const candidate = value as Partial<SnapshotFile>
  return typeof candidate.name === 'string' && candidate.name !== '' && typeof candidate.size === 'number' && candidate.size >= 0
}

function isSnapshot(value: unknown): value is TaskSnapshot {
  if (typeof value !== 'object' || value === null) return false
  const candidate = value as Partial<TaskSnapshot>
  return (
    typeof candidate.postId === 'number' &&
    candidate.postId > 0 &&
    typeof candidate.imageCount === 'number' &&
    candidate.imageCount > 0 &&
    Array.isArray(candidate.files) &&
    candidate.files.length === candidate.imageCount &&
    candidate.files.every(isSnapshotFile) &&
    typeof candidate.createdAt === 'number'
  )
}

// matchSnapshotFiles 用名称与体积确认本地文件属于上次任务，并给出对应序号。
// 返回 order 时，order[i] 表示快照第 i 个位置对应本地下标；据此可以把列表恢复成原顺序。
export function matchSnapshotFiles(
  expected: readonly SnapshotFile[],
  local: readonly SnapshotFile[],
): { order: number[] } | { error: string } {
  if (local.length !== expected.length) {
    return { error: `本次选择 ${local.length} 张，上次任务有 ${expected.length} 张，无法对应` }
  }

  const positions = new Map<string, number>()
  for (const [index, file] of local.entries()) {
    const key = fileKey(file)
    if (positions.has(key)) {
      return { error: `${file.name} 在本次选择中重复，请确认文件来源` }
    }
    positions.set(key, index)
  }

  const order: number[] = []
  const used = new Set<number>()
  for (const file of expected) {
    const index = positions.get(fileKey(file))
    if (index === undefined) {
      return { error: `本次选择里找不到 ${file.name}，与上次任务不是同一批文件` }
    }
    if (used.has(index)) {
      return { error: `${file.name} 对应到多张图片，请重新选择` }
    }
    used.add(index)
    order.push(index)
  }
  return { order }
}

// loadTask 读取最近一次任务的快照，内容不合法时返回 null。
export function loadTask(storage: StorageLike | null): TaskSnapshot | null {
  return readSnapshot(storage, STORAGE_KEY)
}

// loadTaskFor 按任务编号读取可信快照：优先独立槽位，兼容旧的单键记录。
export function loadTaskFor(storage: StorageLike | null, postId: number): TaskSnapshot | null {
  if (!Number.isInteger(postId) || postId <= 0) return null
  const own = readSnapshot(storage, taskKey(postId))
  if (own !== null && own.postId === postId) return own
  const legacy = loadTask(storage)
  return legacy !== null && legacy.postId === postId ? legacy : null
}

// saveTask 写入快照，存储不可用时静默跳过。
export function saveTask(storage: StorageLike | null, snapshot: TaskSnapshot): void {
  if (!storage) return
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(snapshot))
    storage.setItem(taskKey(snapshot.postId), JSON.stringify(snapshot))
  } catch {
    // 隐私模式下写入可能被拒绝，此时仅失去续传提示
  }
}

// updateSnapshotStrategy 只更新指定任务自己的画质与压缩偏好，返回更新后的该任务快照。
// 最近任务可能是别的编号，这里按编号读写，绝不把本轮策略写进别的任务。
export function updateSnapshotStrategy(
  storage: StorageLike | null,
  postId: number,
  mode: TaskSnapshot['mode'],
  autoCompress: boolean,
): TaskSnapshot | null {
  const own = loadTaskFor(storage, postId)
  if (own === null) return null
  const next: TaskSnapshot = { ...own }
  if (mode !== undefined) next.mode = mode
  next.autoCompress = autoCompress
  if (!storage) return next
  try {
    storage.setItem(taskKey(postId), JSON.stringify(next))
    const recent = readSnapshot(storage, STORAGE_KEY)
    if (recent !== null && recent.postId === postId) storage.setItem(STORAGE_KEY, JSON.stringify(next))
  } catch {
    // 写入被拒绝时仅保留内存里的结果
  }
  return next
}

// clearTask 清除快照，只动指定任务自己的槽位。
// 给出编号时，只有最近任务正好是这一条才一并清掉全局索引，别的任务提示不受影响。
export function clearTask(storage: StorageLike | null, postId?: number): void {
  if (!storage) return
  try {
    if (postId === undefined || postId <= 0) {
      storage.removeItem(STORAGE_KEY)
      return
    }
    const recent = readSnapshot(storage, STORAGE_KEY)
    if (recent === null || recent.postId === postId) storage.removeItem(STORAGE_KEY)
    storage.removeItem(taskKey(postId))
  } catch {
    // 忽略清理失败
  }
}

// browserStorage 返回可用的 localStorage，禁用隐私模式时返回 null。
export function browserStorage(): StorageLike | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage
  } catch {
    return null
  }
}

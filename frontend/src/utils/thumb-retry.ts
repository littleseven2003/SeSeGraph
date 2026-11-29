// 缩略图回存失败的持久计数：按「图集编号 + 序号 + 媒体版本」记失败次数，
// 跨本地缓存淘汰保留，达到上限后不再回源，避免过期地址 404 与回存 507 反复下载原件。
export const THUMB_SAVE_FAILURE_LIMIT = 2

// thumbSaveKey 生成一条回存失败记录的唯一键：图集与媒体版本都参与，
// 切帖或换版后自然落到新键，不会把旧失败记到新内容上。
export function thumbSaveKey(postId: number, order: number, version: string): string {
  return `${String(postId)}:${String(order)}:${version}`
}

// ThumbSaveTracker 记录每张图回存失败次数；跨本地缓存淘汰保留，只在回存成功后清零。
export class ThumbSaveTracker {
  private readonly failures = new Map<string, number>()

  /** count 返回该图集该版本当前的失败次数。 */
  count(postId: number, order: number, version: string): number {
    return this.failures.get(thumbSaveKey(postId, order, version)) ?? 0
  }

  /** recordFailure 累加一次失败并返回新次数。 */
  recordFailure(postId: number, order: number, version: string): number {
    const key = thumbSaveKey(postId, order, version)
    const next = (this.failures.get(key) ?? 0) + 1
    this.failures.set(key, next)
    return next
  }

  /** clear 在回存成功后清零该图的失败记录。 */
  clear(postId: number, order: number, version: string): void {
    this.failures.delete(thumbSaveKey(postId, order, version))
  }

  /** gaveUp 判断是否已达上限，达上限后不再回源。 */
  gaveUp(postId: number, order: number, version: string): boolean {
    return this.count(postId, order, version) >= THUMB_SAVE_FAILURE_LIMIT
  }
}

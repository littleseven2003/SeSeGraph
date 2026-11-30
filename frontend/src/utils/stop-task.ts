import { stopTask } from '../api/posts.ts'
import { deletePost } from '../api/gallery.ts'
import { ApiError } from '../api/client.ts'
import { browserStorage, clearTask } from './task-store.ts'

// stopAndDeletePost 是工作台与任务页「停止」共用的可重试删除链路（1B 语义）：
// 先 stopTask 把任务置为 stopped，再 deletePost 撤回 Telegraph、删本地记录与临时文件，最后清本地续传快照。
// 任一步失败都会抛出，由调用方保留停止/删除入口供重试，不会因第二步失败而丢失入口。
export async function stopAndDeletePost(postId: number): Promise<void> {
  try {
    await stopTask(postId)
  } catch (error) {
    // 停止成功但删除失败后再次重试：任务已 stopped，stopTask 会返回 409，忽略它继续走删除。
    if (!(error instanceof ApiError && error.status === 409)) throw error
  }
  await deletePost(postId)
  clearTask(browserStorage(), postId)
}

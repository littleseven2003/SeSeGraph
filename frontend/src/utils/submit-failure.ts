// 提交失败的原因分类与文案：把上传繁忙、超时、失败、清单不符等分开，
// 只有用户主动停止才使用「已停止」语义，避免把普通失败误读成任务被停止。
import { ApiError } from '../api/client.ts'

export type SubmitFailureKind = '' | 'busy' | 'timeout' | 'upload' | 'commit' | 'mismatch' | 'compress' | 'stopped'

/** classifySubmitError 按错误类型与状态码归类，未知错误按上传失败处理。 */
export function classifySubmitError(error: unknown): SubmitFailureKind {
  if (error instanceof ApiError) {
    if (error.status === 503) return 'busy'
    if (error.status === 408 || error.status === 504 || error.status === 500) return 'timeout'
    return 'upload'
  }
  if (error instanceof Error) {
    if (/超时|超过 5 分钟|timeout/i.test(error.message)) return 'timeout'
    if (/已停止|cancel/i.test(error.message)) return 'upload'
  }
  return 'upload'
}

/** failureHeading 是失败弹窗的标题：仅 stopped 表示任务真的被停止。 */
export function failureHeading(kind: SubmitFailureKind): string {
  return kind === 'stopped' ? '任务已停止' : '本轮上传未完成'
}

/** failureWarning 按原因给出可操作的下一步，不再统一显示「本轮已停止」。 */
export function failureWarning(kind: SubmitFailureKind): string {
  switch (kind) {
    case 'stopped':
      return '任务已停止，不再上传或发布；如需继续请重新开始任务。'
    case 'busy':
      return '上传繁忙：服务器等待上传名额超时，稍后点「继续上传」，只补未完成的项。'
    case 'timeout':
      return '上传超时：本轮有请求未完成，继续上传会先核对服务端已接收项，只补缺口。'
    case 'commit':
      return '还有图片未上传完整，点「继续上传」只补未完成的项。'
    case 'mismatch':
      return '任务清单与本地文件不一致，请重新选择同一批文件后再提交。'
    case 'compress':
      return '压缩未通过，请按提示调整后重试。'
    default:
      return '本轮上传失败，可继续上传未完成的项；已接收的不会重传。'
  }
}

/** canContinueSubmit 判断是否提供「继续上传」：清单不符、压缩被拦与已停止不适合直接续传。 */
export function canContinueSubmit(kind: SubmitFailureKind): boolean {
  return kind !== 'stopped' && kind !== 'mismatch' && kind !== 'compress'
}

/** quotaRetryDelay 是单张上传遇到名额繁忙时的有限退避：800ms、1.6s、3.2s 封顶 4s。 */
export function quotaRetryDelay(attempt: number): number {
  return Math.min(4000, 800 * 2 ** Math.max(0, attempt))
}

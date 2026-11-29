// 标签栏单行适配：按实际可用宽度决定能放几枚标签，放不下的收进「全部标签」。
// 纯函数便于单独验证，组件只负责测量每个标签的宽度与容器宽度。
export function fitTagCount(widths: readonly number[], available: number, gap = 8): number {
  if (!Number.isFinite(available) || available <= 0) return 0
  let used = 0
  let count = 0
  for (const width of widths) {
    if (!Number.isFinite(width) || width <= 0) break
    const next = used + (count > 0 ? gap : 0) + width
    if (next > available) break
    used = next
    count += 1
  }
  return count
}

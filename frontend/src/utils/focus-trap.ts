// 模态框键盘约束：任务进行中不允许 ESC 关闭，Tab 只在弹窗内循环，
// 避免焦点跑到被遮罩的页面上误触提交或离开。
const FOCUSABLE = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

export interface FocusTrapOptions {
  /** 是否允许关闭：为 false 时吞掉 ESC */
  closable: () => boolean
  /** 允许关闭时按 ESC 的动作 */
  onEscape?: () => void
}

/** installFocusTrap 在 document 上监听按键，返回卸载函数。 */
export function installFocusTrap(root: HTMLElement, options: FocusTrapOptions): () => void {
  // 打开时先把焦点收进弹窗，键盘用户不会从页面后方开始 Tab。
  const first = root.querySelector<HTMLElement>(FOCUSABLE)
  first?.focus()

  const handler = (event: KeyboardEvent): void => {
    if (event.key === 'Escape') {
      if (!options.closable()) {
        event.preventDefault()
        event.stopPropagation()
        return
      }
      options.onEscape?.()
      return
    }
    if (event.key !== 'Tab') return
    const nodes = Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
      (node) => node.offsetParent !== null || node === document.activeElement,
    )
    if (nodes.length === 0) {
      event.preventDefault()
      return
    }
    const active = document.activeElement
    const firstNode = nodes[0]
    const lastNode = nodes[nodes.length - 1]
    if (event.shiftKey) {
      if (active === firstNode || !root.contains(active)) {
        event.preventDefault()
        lastNode.focus()
      }
      return
    }
    if (active === lastNode || !root.contains(active)) {
      event.preventDefault()
      firstNode.focus()
    }
  }
  document.addEventListener('keydown', handler, true)
  return () => document.removeEventListener('keydown', handler, true)
}

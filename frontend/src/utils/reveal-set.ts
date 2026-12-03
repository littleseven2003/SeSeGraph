import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { TOUCH_REVEAL_MS, resolveRevealTrigger } from './gallery.ts'

// 多缩略图列表共用的防社死揭罩：鼠标点按只揭开当前项，鼠标移出该项立即回遮；
// 触屏与键盘沿用固定短时回遮；眼睛按钮这类显式操作保持常开，直到再次点按或复位。
export function useRevealSet(isBlurred: Ref<boolean> | (() => boolean)) {
  const blurred = typeof isBlurred === 'function' ? isBlurred : () => isBlurred.value
  const revealed = ref<Set<string | number>>(new Set())
  // pointerRevealed 只记录由鼠标点按图片揭开的项：鼠标离开它才回遮。
  const pointerRevealed = new Set<string | number>()
  const timers = new Map<string | number, ReturnType<typeof setTimeout>>()

  function clearTimer(key: string | number): void {
    const timer = timers.get(key)
    if (timer !== undefined) {
      clearTimeout(timer)
      timers.delete(key)
    }
  }

  function clearAllTimers(): void {
    for (const timer of timers.values()) clearTimeout(timer)
    timers.clear()
  }

  function masked(key: string | number): boolean {
    return blurred() && !revealed.value.has(key)
  }

  function isRevealed(key: string | number): boolean {
    return revealed.value.has(key)
  }

  function add(key: string | number): void {
    const next = new Set(revealed.value)
    next.add(key)
    revealed.value = next
  }

  function remove(key: string | number): void {
    pointerRevealed.delete(key)
    clearTimer(key)
    if (!revealed.value.has(key)) return
    const next = new Set(revealed.value)
    next.delete(key)
    revealed.value = next
  }

  // scheduleRemask 给触屏与键盘一个短时窗口，之后自动回遮。
  function scheduleRemask(key: string | number): void {
    clearTimer(key)
    timers.set(key, setTimeout(() => {
      timers.delete(key)
      remove(key)
    }, TOUCH_REVEAL_MS))
  }

  // tap 处理图片本体的点按：未揭开则揭开并按输入来源决定回遮路径，已揭开则要求再次点按交回调用方。
  // 返回 true 表示这次点按只揭了罩，调用方不要再执行打开预览等动作。
  function tap(key: string | number, event?: { pointerType?: string; detail?: number }): boolean {
    if (!blurred()) return false
    if (revealed.value.has(key)) return false
    add(key)
    if (resolveRevealTrigger(event) === 'pointer') pointerRevealed.add(key)
    else scheduleRemask(key)
    return true
  }

  // toggle 用于没有其他点击动作的列表：再次点按收起遮罩。
  function toggle(key: string | number, event?: { pointerType?: string; detail?: number }): void {
    if (!blurred()) return
    if (revealed.value.has(key)) {
      remove(key)
      return
    }
    add(key)
    if (resolveRevealTrigger(event) === 'pointer') pointerRevealed.add(key)
    else scheduleRemask(key)
  }

  // togglePinned 供眼睛按钮等显式操作使用：保持用户选择的常开/常关，不参与移出回遮。
  function togglePinned(key: string | number): void {
    pointerRevealed.delete(key)
    clearTimer(key)
    if (revealed.value.has(key)) {
      const next = new Set(revealed.value)
      next.delete(key)
      revealed.value = next
      return
    }
    add(key)
  }

  // onPointerLeave 只回遮鼠标点按揭开的项；触屏短时揭开与眼睛常开不受影响。
  function onPointerLeave(key: string | number): void {
    if (!pointerRevealed.has(key)) return
    pointerRevealed.delete(key)
    if (!blurred()) return
    const next = new Set(revealed.value)
    next.delete(key)
    revealed.value = next
  }

  function reset(): void {
    clearAllTimers()
    pointerRevealed.clear()
    revealed.value = new Set()
  }

  watch(blurred, (value) => {
    if (value) reset()
  })

  onBeforeUnmount(clearAllTimers)

  return { masked, isRevealed, tap, toggle, togglePinned, onPointerLeave, reset }
}

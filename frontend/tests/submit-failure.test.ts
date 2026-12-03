import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { ApiError } from '../src/api/client.ts'
import {
  canContinueSubmit,
  classifySubmitError,
  failureHeading,
  failureWarning,
  quotaRetryDelay,
} from '../src/utils/submit-failure.ts'

test('上传繁忙、超时与普通失败分开归类', () => {
  assert.equal(classifySubmitError(new ApiError(503, '上传繁忙')), 'busy')
  assert.equal(classifySubmitError(new ApiError(408, '请求超时')), 'timeout')
  assert.equal(classifySubmitError(new ApiError(504, '网关超时')), 'timeout')
  assert.equal(classifySubmitError(new ApiError(500, '服务器错误')), 'timeout')
  assert.equal(classifySubmitError(new ApiError(400, '参数错误')), 'upload')
  assert.equal(classifySubmitError(new Error('单张上传超过 5 分钟未完成')), 'timeout')
  assert.equal(classifySubmitError(new Error('网络中断')), 'upload')
})

test('只有 stopped 使用已停止语义，繁忙/超时都有可操作提示', () => {
  assert.equal(failureHeading('stopped'), '任务已停止')
  assert.notEqual(failureHeading('busy'), '任务已停止')
  assert.match(failureWarning('busy'), /上传繁忙/)
  assert.match(failureWarning('timeout'), /上传超时/)
  assert.match(failureWarning('stopped'), /任务已停止/)
  for (const kind of ['busy', 'timeout', 'upload', 'commit'] as const) {
    assert.doesNotMatch(failureWarning(kind), /修正后/, `${kind} 不再使用通用文案`)
  }
})

test('清单不符、压缩被拦与已停止不提供直接续传', () => {
  for (const kind of ['busy', 'timeout', 'upload', 'commit'] as const) {
    assert.equal(canContinueSubmit(kind), true, `${kind} 可继续上传`)
  }
  for (const kind of ['mismatch', 'compress', 'stopped'] as const) {
    assert.equal(canContinueSubmit(kind), false, `${kind} 不直接续传`)
  }
})

test('名额繁忙按条目有限退避，最多两次重试', () => {
  assert.deepEqual([0, 1, 2].map(quotaRetryDelay), [800, 1600, 3200])
  assert.equal(quotaRetryDelay(9), 4000)
})

test('提交失败弹窗接入原因分类与继续上传入口', () => {
  const workbench = readFileSync(new URL('../src/views/WorkbenchView.vue', import.meta.url), 'utf8')
  const dialog = readFileSync(new URL('../src/components/workbench/TaskProgressDialog.vue', import.meta.url), 'utf8')
  assert.ok(workbench.includes(':failure="submitFailure"'), '弹窗接收失败分类')
  assert.ok(workbench.includes('@continue-submit="continueFailedSubmit"'), '失败弹窗可继续上传')
  assert.ok(workbench.includes('uploadImageWithQuotaRetry'), '503 按条目有限退避')
  assert.ok(workbench.includes("submitFailure.value = 'stopped'"), '停止态单独标记')
  assert.ok(dialog.includes('failureHeading') && dialog.includes('failureWarning'), '弹窗按原因显示文案')
  assert.ok(dialog.includes("canContinueSubmit(props.failure ?? 'upload')"), '失败态显示继续上传')
})

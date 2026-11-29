import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const read = (rel: string): string => readFileSync(new URL('../src/' + rel, import.meta.url), 'utf8')

test('画廊与任务页的「新建图集」在新标签页打开', () => {
  for (const file of ['views/HomeView.vue', 'views/TasksView.vue']) {
    const src = read(file)
    assert.ok(src.includes('href="/workbench"'), `${file} 用绝对地址 /workbench`)
    assert.ok(src.includes('target="_blank"'), `${file} 新标签页打开`)
    assert.ok(src.includes('rel="noopener"'), `${file} 带 noopener`)
  }
})

test('未登录时带 redirect 回跳，登录后回到原入口', () => {
  const router = read('router/index.ts')
  assert.ok(router.includes('query: { redirect: to.fullPath }'), '未登录跳登录页时带上原路径')
  const login = read('views/LoginView.vue')
  assert.ok(login.includes('route.query.redirect'), '登录页读取 redirect')
  assert.ok(login.includes("target.startsWith('/')") && login.includes("!target.startsWith('//')"), '只接受站内绝对路径，避免开放跳转')
})

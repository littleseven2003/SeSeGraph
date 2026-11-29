<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, login } from '../api/client'
import BrandMark from '../components/BrandMark.vue'
import PasswordVisibilityToggle from '../components/PasswordVisibilityToggle.vue'

const router = useRouter()
const route = useRoute()
const username = ref('')
const password = ref('')
const pending = ref(false)
const errorMessage = ref('')
const showPassword = ref(false)

async function submit(): Promise<void> {
  if (pending.value) return
  errorMessage.value = ''
  pending.value = true
  try {
    await login(username.value.trim(), password.value)
    // 登录后回到站内原入口（如新标签页打开的 /workbench）；只接受站内绝对路径，避免开放跳转。
    const target = route.query.redirect
    const safe = typeof target === 'string' && target.startsWith('/') && !target.startsWith('//') ? target : ''
    await router.replace(safe !== '' ? safe : { name: 'home' })
  } catch (error) {
    errorMessage.value = error instanceof ApiError ? error.message : '登录失败，请稍后重试'
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <main class="flex min-h-full items-center justify-center px-5 py-12">
    <div class="w-full max-w-[400px]">
      <BrandMark :width="164" />
      <p class="mt-1.5 text-xs font-medium tracking-[0.04em] text-muted">SeSe图册</p>

      <h1 class="mt-8 text-xl font-semibold tracking-tight">回到你的私人图册</h1>
      <p class="mt-1.5 text-sm text-muted">输入管理员账号和密码，继续管理图集与发布记录。</p>

      <form class="mt-6 overflow-hidden rounded-2xl bg-surface p-5 shadow-[0_1px_0_0_rgba(27,26,23,0.05),0_24px_60px_-40px_rgba(27,26,23,0.35)]" novalidate @submit.prevent="submit">
        <div>
          <label for="username" class="block text-xs font-medium text-muted">账号</label>
          <input
            id="username"
            v-model="username"
            name="username"
            type="text"
            autocomplete="username"
            required
            class="mt-1.5 h-11 w-full rounded-xl border border-line bg-canvas px-3 text-sm outline-none transition focus:border-ink/40 focus:bg-surface"
          />
        </div>

        <div class="mt-4">
          <label for="password" class="block text-xs font-medium text-muted">密码</label>
          <div class="relative mt-1.5">
            <input
              id="password"
              v-model="password"
              name="password"
              :type="showPassword ? 'text' : 'password'"
              autocomplete="current-password"
              required
              class="h-11 w-full rounded-xl border border-line bg-canvas pl-3 pr-11 text-sm outline-none transition focus:border-ink/40 focus:bg-surface"
            />
            <PasswordVisibilityToggle
              :shown="showPassword"
              label="密码"
              @toggle="showPassword = !showPassword"
            />
          </div>
        </div>

        <p
          v-if="errorMessage"
          role="alert"
          class="mt-4 rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger"
        >
          {{ errorMessage }}
        </p>

        <button
          type="submit"
          :disabled="pending || username === '' || password === ''"
          class="mt-5 h-11 w-full rounded-xl bg-brand text-sm font-medium text-brand-ink transition hover:bg-brand-strong disabled:cursor-not-allowed disabled:bg-line disabled:text-muted disabled:shadow-none"
        >
          {{ pending ? '正在登录…' : '登录' }}
        </button>
      </form>
    </div>
  </main>
</template>

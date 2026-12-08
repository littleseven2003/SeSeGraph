<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { setThemeMode, themeMode } from '../utils/theme.ts'
import { ApiError } from '../api/client.ts'
import {
  clearMediaThumbs,
  createTelegraphAccount,
  fetchBackupStatus,
  fetchBots,
  fetchSettings,
  fetchTraffic,
  saveTelegram,
  resetPostThumbs,
  saveSettings,
  testConnection,
  triggerBackup,
  updateAdminCredentials,
  SettingsError,
  type BackupStatus,
  type BotEntry,
  type ConnectionResult,
  type SettingsPatch,
  type SettingsPatchKey,
  type SettingsView,
  type TrafficStats,
} from '../api/settings.ts'
import AppHeader from '../components/AppHeader.vue'
import BackToTop from '../components/BackToTop.vue'
import SettingsCard from '../components/settings/SettingsCard.vue'
import {
  UPLOAD_CONCURRENCY_MAX,
  UPLOAD_CONCURRENCY_MIN,
  clampUploadConcurrency,
  readUploadConcurrency,
  saveUploadConcurrency,
  serverUploadConcurrency,
} from '../utils/upload-pref.ts'
import { fetchGallery, fetchPostDetail, type GalleryItem } from '../api/gallery.ts'
import {
  SHARE_PLACEHOLDERS,
  readShareTemplate,
  renderShareText,
  saveShareTemplate,
} from '../utils/gallery.ts'
import { fetchMediaBlob, uploadThumb } from '../api/posts.ts'
import { renderThumb, THUMB_MAX_PIXELS } from '../utils/thumbs.ts'
import {
  channelInvalid,
  changedPatch,
  connectionLabel,
  connectionLatency,
  connectionSummary,
  connectionTone,
  endpointText,
  ENV_MANAGED_HINT,
  FIELD_PROXY_MODE,
  FIELD_PROXY_TELEGRAM,
  FIELD_PROXY_TELEGRAPH,
  FIELD_PROXY_URL,
  FIELD_TELEGRAM_CHANNEL,
  FIELD_TELEGRAM_TOKEN,
  FIELD_TELEGRAPH_AUTHOR,
  FIELD_TELEGRAPH_PATH_MODE,
  FIELD_TELEGRAPH_TOKEN,
  FIELD_UPLOAD_MODE,
  FIELD_TRAFFIC_ALERT,
  FIELD_TRAFFIC_LIMIT,
  FIELD_BACKUP_ENABLED,
  FIELD_BACKUP_TIME,
  FIELD_BACKUP_KEEP,
  FIELD_MEDIA_THUMBS_LIMIT,
  backupTimeInvalid,
  bytesToGB,
  gbToBytes,
  credentialErrors,
  credentialFieldError,
  hasCredentialErrors,
  hasPatch,
  PATH_MODES,
  UPLOAD_MODES,
  PROXY_MODES,
  proxyCustomNeedsURL,
  proxyModeLabel,
  proxyURLHint,
  proxyURLInvalid,
  proxyURLText,
  backupLatestText,
  backupScheduleText,
  saveFailureText,
  tokenPlaceholder,
  telegraphAccountDisabled,
  telegraphAccountHint,
  telegraphAccountState,
  type CredentialErrors,
  type CredentialField,
  type CredentialForm,
  formatTrafficBytes,
  trafficState,
  trafficStateText,
  trafficSummary,
} from '../utils/settings.ts'

// 主题三态：跟随系统、浅色、深色；只记本机，不动媒体遮罩偏好。
const THEME_OPTIONS = [
  { value: 'system' as const, label: '跟随系统' },
  { value: 'light' as const, label: '浅色' },
  { value: 'dark' as const, label: '深色' },
]

const view = ref<SettingsView | null>(null)
// uploadCap 是服务端同时接收上传的上限，仅用于说明；派发时按 min(本地偏好, 上限) 执行。
const uploadCap = computed(() => serverUploadConcurrency(view.value?.upload.concurrency))
const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const feedback = ref('')
const saveError = ref('')
const fieldErrors = ref<string[]>([])
const traffic = ref<TrafficStats | null>(null)
const trafficError = ref('')
const backup = ref<BackupStatus | null>(null)
const backupError = ref('')
const backupNote = ref('')
const backing = ref(false)
const checking = ref(false)
const checkError = ref('')
const telegraphSubmitting = ref(false)
const telegraphError = ref('')
const telegraphNote = ref('')
const credentialForm = reactive<CredentialForm>({
  currentPassword: '',
  username: '',
  newPassword: '',
  confirmPassword: '',
})
const credentialFieldErrors = ref<CredentialErrors>({})
const credentialSubmitting = ref(false)
// 逐图缩略图缓存的在线管理：清理与按图集重建都在浏览器内单路执行。
const thumbBusy = ref(false)
const thumbError = ref('')
const thumbNote = ref('')
const rebuildPosts = ref<GalleryItem[]>([])
const rebuildPostId = ref<number | null>(null)
const rebuildRunning = ref(false)
const rebuildCancel = ref(false)
// rebuildAbort 取消正在读取的原媒体，界面不必等当前请求自然结束。
let rebuildAbort: AbortController | null = null
const rebuildNote = ref('')
const rebuildError = ref('')
const rebuildProgress = reactive({ done: 0, total: 0, failed: 0 })
const credentialError = ref('')
const credentialNote = ref('')
const router = useRouter()
let reloginTimer = 0
const result = ref<ConnectionResult | null>(null)
// activeSection 是滚动高亮项；页面全量平铺，不再隐藏未激活的分组。
const activeSection = ref('telegram')

// 设置导航与锚点偏移按真实全站顶栏高度计算，避免 390px 下被顶栏盖住。
const navTop = ref(118)
const anchorOffset = ref(144)
const pillNav = ref<HTMLElement | null>(null)
function measureChrome(): void {
  const header = document.querySelector('header')
  const headerHeight = header === null ? 0 : Math.round(header.getBoundingClientRect().height)
  const pill = pillNav.value
  const pillHeight = pill !== null && window.getComputedStyle(pill).display !== 'none'
    ? Math.round(pill.getBoundingClientRect().height)
    : 0
  navTop.value = headerHeight
  anchorOffset.value = pillHeight > 0 ? headerHeight + pillHeight + 12 : 144
}

// 统一控件样式，避免同一页里 h-8/h-9/h-11 与 rounded-lg/rounded-xl 混用。
const INPUT_CLASS = 'mt-1 h-10 w-full rounded-lg border border-line-control bg-canvas px-3 text-sm outline-none transition focus:border-brand focus:bg-surface disabled:opacity-60'
const INPUT_CLASS_INLINE = 'mt-1 h-10 rounded-lg border border-line-control bg-canvas px-3 text-sm outline-none transition focus:border-brand focus:bg-surface disabled:opacity-60'
const SELECT_CLASS = 'mt-1 h-10 w-full rounded-lg border border-line-control bg-canvas px-3 text-sm outline-none transition focus:border-brand focus:bg-surface disabled:opacity-60'
const BTN_PRIMARY = 'h-11 rounded-lg bg-brand px-4 text-xs font-medium text-brand-ink transition hover:bg-brand-strong disabled:opacity-60 sm:h-9'
const BTN_SECONDARY = 'h-11 rounded-lg border border-line-control bg-surface px-3 text-xs font-medium text-ink transition hover:bg-canvas disabled:opacity-60 sm:h-9'
const BTN_DANGER = 'h-11 rounded-lg border border-danger/30 bg-danger-soft/50 px-3 text-xs font-medium text-danger transition hover:bg-danger-soft disabled:opacity-60 sm:h-9'
const BTN_MICRO = 'h-9 rounded-lg border border-line-control px-2 transition hover:bg-surface disabled:opacity-40 sm:h-8'
const OPTION_CARD = 'flex min-h-11 cursor-pointer items-center gap-2.5 rounded-xl border border-line bg-canvas px-3 py-2.5 text-sm transition hover:border-ink/25 focus-within:border-brand'

// 每张卡片各自的保存反馈，就近显示在底栏左侧，互不覆盖。
type CardState = 'idle' | 'saving' | 'saved' | 'error'
const cardStatus = reactive<Record<string, { state: CardState; message: string }>>({})
const cardTimers: Record<string, number> = {}
function statusOf(key: string): { state: CardState; message: string } {
  if (cardStatus[key] === undefined) cardStatus[key] = { state: 'idle', message: '' }
  return cardStatus[key]
}
function setCardStatus(key: string, state: CardState, message: string): void {
  if (key === '') return
  cardStatus[key] = { state, message }
  window.clearTimeout(cardTimers[key])
  if (state === 'saved') {
    cardTimers[key] = window.setTimeout(() => {
      if (cardStatus[key]?.state === 'saved') cardStatus[key] = { state: 'idle', message: '' }
    }, 3000)
  }
}
// 默认分享文案只保存在本机：沿用画廊同一套存储键与占位符，保存后详情页立即使用。
const initialShareTemplate = readShareTemplate(typeof window === 'undefined' ? undefined : window.localStorage)
const shareTemplateDraft = ref(initialShareTemplate)
const shareTemplateSaved = ref(initialShareTemplate)
const shareTemplatePreview = computed(() =>
  renderShareText(shareTemplateDraft.value, {
    title: '夏日海边写真',
    description: '这组图片的说明文字',
    url: 'https://telegra.ph/Example-1',
    count: 12,
    tags: ['海边', '夏日'],
    published_at: '2026-12-03',
    download_url: 'https://pan.example.com/s/example',
    process_method: '原图直出',
  }),
)
function insertSharePlaceholder(token: string): void {
  shareTemplateDraft.value = shareTemplateDraft.value + token
}
function saveShareTemplateDraft(): void {
  shareTemplateSaved.value = saveShareTemplate(
    typeof window === 'undefined' ? undefined : window.localStorage,
    shareTemplateDraft.value,
  )
  shareTemplateDraft.value = shareTemplateSaved.value
  setCardStatus('share-template', 'saved', '已保存默认分享文案')
}
function resetShareTemplateDraft(): void {
  shareTemplateSaved.value = saveShareTemplate(
    typeof window === 'undefined' ? undefined : window.localStorage,
    '',
  )
  shareTemplateDraft.value = shareTemplateSaved.value
  setCardStatus('share-template', 'saved', '已恢复默认模板')
}

// cardKeyFor 按本次提交的字段组挑出对应卡片，一次保存只反馈在一张卡上。
function cardKeyFor(keys: SettingsPatchKey[]): string {
  const order: [SettingsPatchKey, string][] = [
    ['telegram', 'telegram'],
    ['telegraph', 'telegraph'],
    ['proxy', 'proxy'],
    ['meta', 'meta'],
    ['upload', 'upload'],
    ['traffic', 'traffic'],
    ['backup', 'backup'],
    ['media_thumbs', 'cache'],
  ]
  for (const [patchKey, card] of order) {
    if (keys.includes(patchKey)) return card
  }
  return ''
}
// dirty 判断某组字段是否有未保存改动；Telegram 还要算上 Bot 列表草稿。
function dirty(keys: SettingsPatchKey[]): boolean {
  if (view.value === null) return false
  if (keys.includes('telegram') && botDraftChanged()) return true
  return hasPatch(changedPatch(view.value, form, keys))
}
// accountDirty 供账号卡显示未保存提醒。
const accountDirty = computed(() =>
  credentialForm.currentPassword !== '' || credentialForm.username !== '' ||
  credentialForm.newPassword !== '' || credentialForm.confirmPassword !== '',
)

// 四组十项：桌面侧栏与手机横滑导航共用同一份顺序，锚点即区块 id。
// 分组按「先配通链路 → 再定发帖习惯 → 后管存储维护 → 末置高危账号」排列。
const SETTING_NAV: { id: string; label: string; group?: string; target: string }[] = [
  { id: 'telegram', label: 'Telegram 图床', group: '连接与发布', target: 'telegram' },
  { id: 'telegraph', label: 'Telegraph 发布', target: 'telegraph' },
  { id: 'proxy', label: '网络代理', target: 'proxy' },
  { id: 'check', label: '连通性自检', target: 'check' },
  { id: 'meta', label: '元信息解析', group: '使用偏好', target: 'meta' },
  { id: 'upload', label: '上传默认', target: 'upload' },
  { id: 'share-template', label: '默认分享文案', target: 'share-template' },
  { id: 'theme', label: '颜色模式', target: 'theme' },
  { id: 'traffic', label: '流量看护', group: '存储与维护', target: 'traffic' },
  { id: 'maintenance', label: '备份与缓存', target: 'backup' },
  { id: 'account', label: '账号安全', group: '账号与安全', target: 'account' },
]

// NAV_OF_TARGET 把卡片锚点反查回导航项：备份与缓存的两张子卡都归「备份与缓存」。
const NAV_OF_TARGET: Record<string, string> = {
  backup: 'maintenance',
  cache: 'maintenance',
  theme: 'theme',
}

// LEGACY_ANCHORS 让旧地址里的锚点落到新区块，直达具体卡片的位置另行映射。
const LEGACY_ANCHORS: Record<string, string> = {
  channel: 'telegram',
  upstream: 'telegram',
  network: 'proxy',
  check: 'check',
  media: 'upload',
  defaults: 'upload',
  storage: 'traffic',
  ops: 'traffic',
  backup: 'maintenance',
  cache: 'maintenance',
  account: 'account',
  security: 'account',
  theme: 'theme',
  appearance: 'theme',
}

// CARD_ANCHORS 指向同一栏内的具体卡片，刷新直达时滚到卡片本身。
const CARD_ANCHORS: Record<string, string> = {
  backup: 'backup',
  cache: 'cache',
}

// fieldErrorText 给字段就近的报错文案，避免只在底部提示。
function fieldErrorText(field: string): string {
  if (!fieldErrors.value.includes(field)) return ''
  if (field === FIELD_TELEGRAM_CHANNEL) return '需为 @用户名 或数字编号'
  if (field === FIELD_TELEGRAPH_AUTHOR) return '作者名不超过 100 字'
  if (field === FIELD_PROXY_URL) return '需为 http://、https:// 或 socks5:// 地址，自定义模式必须填写'
  if (field === FIELD_TRAFFIC_ALERT || field === FIELD_TRAFFIC_LIMIT) return '请填写不小于 0 的 GB 数值，留空表示关闭'
  if (field === FIELD_BACKUP_TIME) return '时刻格式为 HH:MM，例如 03:00'
  if (field === FIELD_BACKUP_KEEP) return '保留份数为 1–60 的整数'
  return '该项填写有误'
}

const form = reactive({
  alertGB: '',
  limitGB: '',
  backupEnabled: false,
  backupTime: '03:00',
  backupKeep: '7',
  thumbGB: '2',
  token: '',
  channelId: '',
  authorName: '',
  pathMode: 'title',
  defaultMode: 'photo',
  uploadConcurrency: String(readUploadConcurrency(typeof window === 'undefined' ? undefined : window.localStorage)),
  proxyMode: 'direct',
  proxyUrl: '',
  proxyTelegram: false,
  proxyTelegraph: false,
  metaFilenames: '',
  metaParseMode: 'first-line',
})

// Bot 池：草稿与服务端条目分开保存，保存成功后整体刷新。
const bots = ref<BotEntry[]>([])
const botDraft = ref<{ bot_id: number; alias: string; token: string; status: string }[]>([])

function applyBots(list: BotEntry[]): void {
  bots.value = list
  botDraft.value = list.map((bot) => ({ bot_id: bot.bot_id, alias: bot.alias, token: '', status: bot.status }))
}

function maskedTokenOf(botID: number): string {
  const found = bots.value.find((bot) => bot.bot_id === botID)
  return found !== undefined && found.masked_token !== '' ? found.masked_token : 'Bot Token'
}

function botStatusClass(botID: number): string {
  const found = bots.value.find((bot) => bot.bot_id === botID)
  if (found === undefined) return ''
  return found.status === 'frozen' || found.status === 'paused' ? 'text-danger' : ''
}

function statusTextOf(botID: number): string {
  const found = bots.value.find((bot) => bot.bot_id === botID)
  if (found === undefined) return ''
  if (found.status === 'frozen') {
    return found.status_note !== '' ? `已冻结：${found.status_note}` : '已冻结'
  }
  if (found.status === 'paused') return '已停用（不参与新写入）'
  return '可写入'
}

async function loadBots(): Promise<void> {
  try {
    applyBots((await fetchBots()).bots)
  } catch {
    // 池接口未启用时保持空列表，单 Bot 配置照常可用。
    applyBots([])
  }
}

function addBotDraft(): void {
  if (botDraft.value.length >= 10) {
    feedback.value = '最多配置 10 个 Bot'
    return
  }
  botDraft.value.push({ bot_id: 0, alias: '', token: '', status: 'ok' })
}

// removedBots 暂存草稿中移除的行，保存前可撤销。
const removedBots = ref<{ bot: { bot_id: number; alias: string; token: string; status: string }; index: number }[]>([])

function removeBotDraft(index: number): void {
  const [bot] = botDraft.value.splice(index, 1)
  if (bot !== undefined) removedBots.value.push({ bot, index })
}

// undoBotRemoval 按原位置放回最近一次移除的行，撤销不触发任何请求。
function undoBotRemoval(): void {
  const last = removedBots.value.pop()
  if (last === undefined) return
  botDraft.value.splice(Math.min(last.index, botDraft.value.length), 0, last.bot)
}

// toggleBotDraft 在草稿里切换停用／启用；停用只退出新写入，已有图片仍可读。
function toggleBotDraft(index: number): void {
  const bot = botDraft.value[index]
  bot.status = bot.status === 'paused' ? 'ok' : 'paused'
}

function moveBotDraft(index: number, offset: number): void {
  const target = index + offset
  if (target < 0 || target >= botDraft.value.length) return
  const list = botDraft.value
  ;[list[index], list[target]] = [list[target], list[index]]
}

// saveBotPool 走 Telegram 卡片自己的入口：频道与 Bot 列表在一次请求里提交，
// 探测与写入都通过后才生效，不会先落半套配置。
async function saveBotPool(): Promise<void> {
  await save(['telegram'])
}

function applyView(next: SettingsView): void {
  view.value = next
  form.channelId = next.telegram.channel_id
  form.authorName = next.telegraph.author_name
  form.pathMode = next.telegraph.path_mode
  form.defaultMode = next.upload.default_mode
  form.alertGB = bytesToGB(next.traffic.alert_bytes)
  form.limitGB = bytesToGB(next.traffic.limit_bytes)
  form.backupEnabled = next.backup.enabled
  form.backupTime = next.backup.time
  form.backupKeep = String(next.backup.keep)
  form.thumbGB = String(Math.round((next.media_thumbs.limit_bytes / (1 << 30)) * 10) / 10)
  form.token = ''
  form.proxyMode = next.proxy.mode
  form.proxyUrl = ''
  form.proxyTelegram = next.proxy.telegram_enabled
  form.proxyTelegraph = next.proxy.telegraph_enabled
  form.metaFilenames = next.meta.filenames.join(', ')
  form.metaParseMode = next.meta.parse_mode
}

// applySubmittedFields 只把本次提交的字段写回草稿：回包期间其他卡片的新输入保持原样。
function applySubmittedFields(next: SettingsView, patch: SettingsPatch): void {
  view.value = next
  if (patch.telegram !== undefined) form.channelId = next.telegram.channel_id
  if (patch.telegraph !== undefined) {
    form.authorName = next.telegraph.author_name
    form.pathMode = next.telegraph.path_mode
  }
  if (patch.proxy !== undefined) {
    form.proxyMode = next.proxy.mode
    form.proxyTelegram = next.proxy.telegram_enabled
    form.proxyTelegraph = next.proxy.telegraph_enabled
    form.proxyUrl = ''
  }
  if (patch.upload !== undefined) form.defaultMode = next.upload.default_mode
  if (patch.traffic !== undefined) {
    form.alertGB = bytesToGB(next.traffic.alert_bytes)
    form.limitGB = bytesToGB(next.traffic.limit_bytes)
  }
  if (patch.backup !== undefined) {
    form.backupEnabled = next.backup.enabled
    form.backupTime = next.backup.time
    form.backupKeep = String(next.backup.keep)
  }
  if (patch.media_thumbs !== undefined) {
    form.thumbGB = String(Math.round((next.media_thumbs.limit_bytes / (1 << 30)) * 10) / 10)
  }
  if (patch.meta !== undefined) {
    form.metaFilenames = next.meta.filenames.join(', ')
    form.metaParseMode = next.meta.parse_mode
  }
}

// applyUploadConcurrency 保存本地偏好，属于本机性能选项，不进服务端配置。
function applyUploadConcurrency(): void {
  form.uploadConcurrency = String(
    saveUploadConcurrency(typeof window === 'undefined' ? undefined : window.localStorage, clampUploadConcurrency(form.uploadConcurrency)),
  )
}

function managed(field: string): boolean {
  return view.value !== null && view.value.env_managed.includes(field)
}

function telegraphState(): ReturnType<typeof telegraphAccountState> {
  return view.value === null ? 'ready' : telegraphAccountState(view.value)
}

async function requestTelegraphAccount(): Promise<void> {
  if (view.value === null || telegraphSubmitting.value || telegraphAccountDisabled(telegraphState())) return
  telegraphSubmitting.value = true
  telegraphError.value = ''
  telegraphNote.value = ''
  try {
    const result = await createTelegraphAccount(form.authorName)
    if (view.value !== null) {
      view.value = {
        ...view.value,
        telegraph: {
          ...view.value.telegraph,
          token_set: result.configured,
          token_source: result.source === '' ? 'stored' : result.source,
          author_name: result.author_name === '' ? view.value.telegraph.author_name : result.author_name,
        },
      }
    }
    telegraphNote.value = result.configured ? '已申请匿名账户，访问令牌保存在服务端' : '账户已存在，沿用现有配置'
  } catch (cause) {
    telegraphError.value = cause instanceof SettingsError ? cause.message : '申请账户失败，请稍后重试'
  } finally {
    telegraphSubmitting.value = false
  }
}

function credentialErrorText(field: CredentialField): string {
  return credentialFieldErrors.value[field] ?? ''
}

async function submitCredentials(): Promise<void> {
  if (credentialSubmitting.value) return
  if (!window.confirm('修改账号后当前登录会失效，需要用新凭据重新登录。确定继续？')) return
  credentialError.value = ''
  credentialNote.value = ''
  const errors = credentialErrors(credentialForm)
  credentialFieldErrors.value = errors
  if (hasCredentialErrors(errors)) {
    credentialError.value = '请检查标红的字段'
    setCardStatus('account', 'error', credentialError.value)
    return
  }
  credentialSubmitting.value = true
  setCardStatus('account', 'saving', '提交中…')
  try {
    await updateAdminCredentials({
      current_password: credentialForm.currentPassword,
      username: credentialForm.username.trim(),
      new_password: credentialForm.newPassword,
      confirm_password: credentialForm.confirmPassword,
    })
    credentialForm.currentPassword = ''
    credentialForm.username = ''
    credentialForm.newPassword = ''
    credentialForm.confirmPassword = ''
    credentialNote.value = '账号已更新，请使用新凭据重新登录'
    setCardStatus('account', 'saved', '账号已更新，请重新登录')
    reloginTimer = window.setTimeout(() => {
      void router.push({ name: 'login' })
    }, 1200)
  } catch (cause) {
    if (cause instanceof SettingsError) {
      credentialError.value = cause.message
      const mapped: CredentialErrors = {}
      for (const field of cause.fields) {
        const key = credentialFieldError(field)
        if (key !== null) mapped[key] = cause.message
      }
      credentialFieldErrors.value = mapped
    } else {
      credentialError.value = '修改账号失败，请稍后重试'
    }
    setCardStatus('account', 'error', credentialError.value)
  } finally {
    credentialSubmitting.value = false
  }
}

async function loadTraffic(): Promise<void> {
  trafficError.value = ''
  try {
    traffic.value = await fetchTraffic()
  } catch (cause) {
    trafficError.value = cause instanceof ApiError && cause.status === 401
      ? '登录已失效，请重新登录后再查看'
      : '读取流量统计失败'
  }
}

async function loadBackup(): Promise<void> {
  backupError.value = ''
  try {
    backup.value = await fetchBackupStatus()
  } catch (cause) {
    backupError.value = cause instanceof ApiError && cause.status === 401
      ? '登录已失效，请重新登录后再查看'
      : '读取备份状态失败'
  }
}

async function runBackup(): Promise<void> {
  if (backing.value) return
  backing.value = true
  backupError.value = ''
  backupNote.value = ''
  setCardStatus('backup', 'saving', '备份中…')
  try {
    const result = await triggerBackup()
    backupNote.value = result.warning !== undefined
      ? result.warning
      : '备份完成：' + result.name + '（' + formatTrafficBytes(result.size) + '）'
    await loadBackup()
    setCardStatus('backup', 'saved', backupNote.value)
  } catch (cause) {
    backupError.value = cause instanceof SettingsError ? cause.message : '备份失败，请稍后重试'
    setCardStatus('backup', 'error', backupError.value)
  } finally {
    backing.value = false
  }
}

// refreshThumbUsage 只刷新占用与条目数，避免冲掉表单里还没保存的改动。
async function refreshThumbUsage(): Promise<void> {
  if (view.value === null) return
  try {
    const next = await fetchSettings()
    if (view.value !== null) view.value = { ...view.value, media_thumbs: next.media_thumbs }
  } catch {
    // 占用只是展示，读取失败不打断其他操作
  }
}

// loadRebuildPosts 读取可重建的图集列表，供按图集重建选择。
async function loadRebuildPosts(): Promise<void> {
  try {
    const page = await fetchGallery({ q: '', tags: [], page: 1, pageSize: 100 })
    rebuildPosts.value = page.items.filter((item) => item.image_count > 0)
  } catch {
    // 列表只是辅助，失败时保留原样
  }
}

// clearThumbs 清空全部逐图小图；原图不受影响，下次打开会重新生成。
async function clearThumbs(): Promise<void> {
  if (thumbBusy.value) return
  if (!window.confirm('确定清空全部逐图缩略图缓存？已发布的原图不受影响，下次打开时会重新生成。')) return
  thumbBusy.value = true
  thumbError.value = ''
  thumbNote.value = ''
  try {
    const result = await clearMediaThumbs()
    thumbNote.value = '已清理 ' + String(result.removed) + ' 项，释放 ' + formatTrafficBytes(result.freed_bytes) + '。'
    await refreshThumbUsage()
  } catch (cause) {
    thumbError.value = cause instanceof Error ? cause.message : '清理失败，请稍后重试'
  } finally {
    thumbBusy.value = false
  }
}

// startRebuild 先清该帖小图并换新内容版本，再在浏览器内串行回源生成并回存，
// 与抽屉共用同一份 512px 规格，迟到写入会因版本不符被服务端拒绝。
async function startRebuild(): Promise<void> {
  if (rebuildRunning.value || rebuildPostId.value === null) return
  const postId = rebuildPostId.value
  rebuildRunning.value = true
  rebuildCancel.value = false
  rebuildError.value = ''
  rebuildNote.value = ''
  rebuildProgress.done = 0
  rebuildProgress.total = 0
  rebuildProgress.failed = 0
  rebuildAbort = new AbortController()
  const signal = rebuildAbort.signal
  try {
    await resetPostThumbs(postId)
    const detail = await fetchPostDetail(postId)
    const targets = detail.images.filter((image) => image.status === 'stored')
    rebuildProgress.total = targets.length
    for (const image of targets) {
      if (signal.aborted) break
      try {
        const source = await fetchMediaBlob(postId, image.sort_order, signal)
        const thumb = await renderThumb(source, THUMB_MAX_PIXELS, signal)
        if (signal.aborted) break
        await uploadThumb(postId, image.sort_order, image.media_version, thumb, signal)
      } catch {
        // 取消导致的中断不算失败项。
        if (!signal.aborted) rebuildProgress.failed += 1
      }
      if (!signal.aborted) rebuildProgress.done += 1
    }
    const okCount = rebuildProgress.done - rebuildProgress.failed
    rebuildNote.value = signal.aborted
      ? '已取消重建，已完成的项保留小图。'
      : '重建完成：' + String(okCount) + '/' + String(rebuildProgress.total) + ' 项成功。'
    await refreshThumbUsage()
  } catch (cause) {
    if (!signal.aborted) rebuildError.value = cause instanceof Error ? cause.message : '重建失败，请稍后重试'
  } finally {
    rebuildAbort = null
    rebuildRunning.value = false
  }
}

// cancelRebuild 立即中止正在读取的原媒体，并保留已完成项。
function cancelRebuild(): void {
  rebuildCancel.value = true
  rebuildAbort?.abort()
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = ''
  try {
    applyView(await fetchSettings())
    await loadBots()
    await loadTraffic()
    await loadBackup()
    await loadRebuildPosts()
  } catch (cause) {
    loadError.value = cause instanceof ApiError && cause.status === 401
      ? '登录已失效，请重新登录后再打开设置'
      : '读取设置失败，请稍后重试'
  } finally {
    loading.value = false
  }
}

function failText(cause: unknown): { message: string; fields: string[] } {
  if (cause instanceof SettingsError) {
    return { message: saveFailureText(cause.status, cause.message, cause.fields), fields: cause.fields }
  }
  if (cause instanceof ApiError) {
    return { message: saveFailureText(cause.status, cause.message, []), fields: [] }
  }
  return { message: '保存失败，请稍后重试', fields: [] }
}


// botDraftChanged 判断 Bot 列表是否有未保存改动（别名、令牌、顺序、启停）。
function botDraftChanged(): boolean {
  if (botDraft.value.length !== bots.value.length) return true
  return botDraft.value.some((bot, index) => {
    const saved = bots.value[index]
    return saved === undefined || bot.bot_id !== saved.bot_id || bot.alias !== saved.alias
      || bot.token !== '' || bot.status !== saved.status
  })
}

// save 只提交按钮自己传进来的字段组：滚动高亮只影响导航，不改变提交范围。
async function save(keys: SettingsPatchKey[]): Promise<void> {
  if (view.value === null || saving.value) return
  if (keys.length === 0) return
  const cardKey = cardKeyFor(keys)
  saveError.value = ''
  fieldErrors.value = []
  feedback.value = ''

  const patch = changedPatch(view.value, form, keys)
  // Telegram 栏的 Bot 列表不在表单补丁里：只改别名或启停时同样要提交。
  const telegramScope = keys.includes('telegram')
  if (!hasPatch(patch) && !(telegramScope && botDraftChanged())) {
    feedback.value = '没有需要保存的改动'
    setCardStatus(cardKey, 'saved', '没有需要保存的改动')
    return
  }
  const invalid = (message: string, fields: string[]): void => {
    saveError.value = message
    fieldErrors.value = fields
    setCardStatus(cardKey, 'error', message)
  }
  if (patch.telegram?.channel_id !== undefined && channelInvalid(patch.telegram.channel_id)) {
    invalid('频道标识需为 @用户名 或数字编号', [FIELD_TELEGRAM_CHANNEL])
    return
  }
  if (patch.telegraph?.author_name !== undefined && Array.from(patch.telegraph.author_name).length > 100) {
    invalid('作者名不超过 100 字', [FIELD_TELEGRAPH_AUTHOR])
    return
  }
  if (patch.proxy?.url !== undefined && proxyURLInvalid(patch.proxy.url)) {
    invalid('代理地址需为 http://、https:// 或 socks5:// 格式', [FIELD_PROXY_URL])
    return
  }
  if (patch.traffic !== undefined && (gbToBytes(form.alertGB) === null || gbToBytes(form.limitGB) === null)) {
    invalid('流量阈值需为不小于 0 的 GB 数值', [FIELD_TRAFFIC_ALERT, FIELD_TRAFFIC_LIMIT])
    return
  }
  if (patch.backup !== undefined && backupTimeInvalid(form.backupTime)) {
    invalid('备份时刻格式为 HH:MM', [FIELD_BACKUP_TIME])
    return
  }
  const keep = Number(form.backupKeep)
  if (patch.backup !== undefined && (!Number.isInteger(keep) || keep < 1 || keep > 60)) {
    invalid('备份保留份数为 1–60 的整数', [FIELD_BACKUP_KEEP])
    return
  }
  if (patch.proxy !== undefined && proxyCustomNeedsURL(form.proxyMode, view.value.proxy.url_set, form.proxyUrl)) {
    invalid('自定义代理需要填写代理地址', [FIELD_PROXY_URL])
    return
  }

  // 保存前若删除了已有 Bot，先确认删除范围；取消不发请求。
  if (telegramScope) {
    const deleted = bots.value.filter((saved) => !botDraft.value.some((draft) => draft.bot_id === saved.bot_id)).length
    if (deleted > 0 && !window.confirm(`将从 Bot 列表删除 ${deleted} 个 Bot，删除后其已上传媒体仍可读取。确定保存？`)) {
      setCardStatus(cardKey, 'idle', '已取消保存')
      return
    }
  }
  saving.value = true
  setCardStatus(cardKey, 'saving', '保存中…')
  try {
    let next: SettingsView
    if (telegramScope) {
      // 频道与 Bot 列表一次提交：候选频道参与探测，失败不会留下半套配置。
      const saved = await saveTelegram(form.channelId.trim(), botDraft.value.map((bot, index) => ({
        bot_id: bot.bot_id,
        alias: bot.alias.trim(),
        token: bot.token.trim(),
        priority: index,
        status: bot.status,
      })))
      applyBots(saved.bots)
      botDraft.value = saved.bots.map((bot) => ({ bot_id: bot.bot_id, alias: bot.alias, token: '', status: bot.status }))
      removedBots.value = []
      next = await fetchSettings()
      // Bot 列表不在表单补丁里，仍按 Telegram 卡回填频道字段。
      applySubmittedFields(next, { ...patch, telegram: patch.telegram ?? {} })
    } else {
      next = await saveSettings(patch)
      applySubmittedFields(next, patch)
    }
    feedback.value = '设置已保存并立即生效'
    setCardStatus(cardKey, 'saved', '已保存并生效')
    void loadTraffic()
    void loadBackup()
  } catch (cause) {
    const failure = failText(cause)
    saveError.value = failure.message
    fieldErrors.value = failure.fields
    setCardStatus(cardKey, 'error', failure.message)
  } finally {
    saving.value = false
  }
}

async function clearToken(): Promise<void> {
  if (view.value === null || saving.value) return
  saving.value = true
  saveError.value = ''
  feedback.value = ''
  try {
    applySubmittedFields(await saveSettings({ telegram: { token: '' } }), { telegram: { token: '' } })
    feedback.value = '已清除保存的 Bot Token'
    setCardStatus('telegram', 'saved', '已清除保存的 Bot Token')
  } catch (cause) {
    saveError.value = failText(cause).message
    setCardStatus('telegram', 'error', saveError.value)
  } finally {
    saving.value = false
  }
}

async function clearProxy(): Promise<void> {
  if (view.value === null || saving.value) return
  saving.value = true
  saveError.value = ''
  feedback.value = ''
  try {
    // 只回填代理卡：其他卡片还没保存的草稿保持输入框里的原值。
    applySubmittedFields(await saveSettings({ proxy: { url: '' } }), { proxy: { url: '' } })
    form.proxyUrl = ''
    feedback.value = '已清除保存的代理地址'
    setCardStatus('proxy', 'saved', '已清除保存的代理地址')
  } catch (cause) {
    saveError.value = failText(cause).message
    setCardStatus('proxy', 'error', saveError.value)
  } finally {
    saving.value = false
  }
}

async function check(): Promise<void> {
  if (checking.value) return
  checking.value = true
  checkError.value = ''
  try {
    result.value = await testConnection()
  } catch (cause) {
    checkError.value = cause instanceof ApiError && cause.status === 401
      ? '登录已失效，请重新登录后再检测'
      : '连通性检测失败，请稍后重试'
  } finally {
    checking.value = false
  }
}

// pendingJump 短暂锁定主动跳转的选中项，防止平滑滚动途中高亮被沿途区块抢走。
let pendingJump = ''
let pendingTimer = 0
let settleTimer = 0

// anchorTarget 把地址里的锚点解析成实际元素 id：卡片锚点优先，其次是导航项与旧映射。
function anchorTarget(raw: string): string {
  if (raw === '') return ''
  if (CARD_ANCHORS[raw] !== undefined) return CARD_ANCHORS[raw]
  const item = SETTING_NAV.find((entry) => entry.id === raw)
  if (item !== undefined) return item.target
  const legacy = LEGACY_ANCHORS[raw]
  if (legacy === undefined) return ''
  return SETTING_NAV.find((entry) => entry.id === legacy)?.target ?? legacy
}

// navForTarget 找出元素所属的导航项，用于旧锚点与卡片锚点的高亮。
function navForTarget(target: string): string {
  const item = SETTING_NAV.find((entry) => entry.target === target)
  if (item !== undefined) return item.id
  return NAV_OF_TARGET[target] ?? ''
}

// followHash 在页面渲染后按地址定位一次，刷新、前进后退和旧链接都能落到同一位置。
function followHash(): void {
  const raw = window.location.hash.replace(/^#/, '')
  const target = anchorTarget(raw)
  if (target === '') return
  const nav = navForTarget(target)
  if (nav !== '') activeSection.value = nav
  holdJump(nav)
  void nextTick(() => {
    document.getElementById(target)?.scrollIntoView({ block: 'start' })
  })
}

// selectSection 让点按立即更新高亮，并平滑定位到对应区块、写入地址锚点。
function selectSection(id: string): void {
  if (!SETTING_NAV.some((item) => item.id === id)) return
  activeSection.value = id
  holdJump(id)
  // 用 pushState 记一步历史：后退回到上一个区块，而不是直接离开设置页。
  if (window.location.hash !== '#' + id) window.history.pushState(null, '', '#' + id)
  const target = SETTING_NAV.find((item) => item.id === id)?.target ?? id
  document.getElementById(target)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

// holdJump 在主动跳转后的滚动期间按住选中项：滚动静止后再交还给位置判定，
// 另有 1.2 秒兜底，避免平滑滚动把高亮留在沿途区块上。
function holdJump(id: string): void {
  pendingJump = id
  window.clearTimeout(pendingTimer)
  pendingTimer = window.setTimeout(releaseJump, 1200)
}

function releaseJump(): void {
  window.clearTimeout(pendingTimer)
  pendingJump = ''
  syncActiveFromScroll()
  // 字体与图片加载会改变页高，稍后再判一次，避免直达最后一张卡片时高亮回落。
  window.clearTimeout(settleTimer)
  settleTimer = window.setTimeout(() => {
    if (pendingJump === '') syncActiveFromScroll()
  }, 320)
}

// onScroll 跳转期间只等滚动静止，不按途中位置改高亮。
function onScroll(): void {
  // 主动跳转期间按住选中项，等跳转与布局稳定后再交还，避免途中被沿途卡片抢走。
  if (pendingJump !== '') return
  syncActiveFromScroll()
}

// revealActiveNav 把窄屏横向药丸栏里的当前项滚进可视区，不动整页滚动位置。
function revealActiveNav(): void {
  void nextTick(() => {
    const nav = [...document.querySelectorAll<HTMLElement>('nav[aria-label="设置分组"]')]
      .find((element) => window.getComputedStyle(element).overflowX === 'auto')
    if (nav === undefined) return
    const active = nav.querySelector<HTMLElement>('a[href="#' + activeSection.value + '"]')
    if (active === null) return
    const left = active.offsetLeft - (nav.clientWidth - active.offsetWidth) / 2
    nav.scrollTo({ left: Math.max(0, left), behavior: 'smooth' })
  })
}

watch(activeSection, revealActiveNav)

// syncActiveFromScroll 以顶栏下沿为准选出当前区块；滚到底部时兜底最后一项。
// 偏移取 scroll-mt-36 的 144px 略多，锚点定位后的区块才会被认作当前项。
function syncActiveFromScroll(): void {
  if (pendingJump !== '') return
  // 与卡片 scroll-margin 使用同一份动态偏移，另加 8px 容差，锚点落位后不会被前一项抢走。
  const offset = anchorOffset.value + 8
  let current = SETTING_NAV[0]?.id ?? ''
  for (const item of SETTING_NAV) {
    const element = document.getElementById(item.target)
    if (element === null) continue
    if (element.getBoundingClientRect().top - offset <= 0) current = item.id
  }
  if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 24) {
    // 触底兜底：直达的卡片若仍完整可见，保留它的高亮，否则落到最后一项。
    const activeItem = SETTING_NAV.find((item) => item.id === activeSection.value)
    const activeEl = activeItem === undefined ? null : document.getElementById(activeItem.target)
    const rect = activeEl === null ? null : activeEl.getBoundingClientRect()
    const fullyVisible = rect !== null && rect.top >= -1 && rect.bottom <= window.innerHeight + 1
    current = fullyVisible && activeItem !== undefined ? activeItem.id : (SETTING_NAV[SETTING_NAV.length - 1]?.id ?? current)
  }
  activeSection.value = current
}

onMounted(() => {
  // 先挂监听再读设置：加载期间滚动和锚点已经可用，刷新也能回到地址里的位置。
  void nextTick(measureChrome)
  window.addEventListener('resize', measureChrome)
  window.addEventListener('scroll', onScroll, { passive: true })
  window.addEventListener('hashchange', followHash)
  void load().then(async () => {
    await nextTick()
    followHash()
    if (window.location.hash === '') syncActiveFromScroll()
  })
})

onBeforeUnmount(() => {
  window.clearTimeout(reloginTimer)
  window.clearTimeout(pendingTimer)
  window.clearTimeout(settleTimer)
  for (const timer of Object.values(cardTimers)) window.clearTimeout(timer)
  pendingJump = ''
  window.removeEventListener('scroll', onScroll)
  window.removeEventListener('hashchange', followHash)
  window.removeEventListener('resize', measureChrome)
})
</script>

<template>
  <div class="min-h-full">
    <AppHeader />

    <main class="mx-auto w-full max-w-[1120px] px-5 py-7" :style="{ '--settings-anchor': anchorOffset + 'px' }">
      <div class="mb-5">
        <h1 class="text-2xl font-semibold tracking-tight sm:text-3xl">设置</h1>
        <p class="mt-1 text-sm text-muted">图床、发布默认值与存储备份都在这里调整，保存后立即生效。</p>
      </div>

      <nav
        ref="pillNav"
        class="sticky z-20 -mx-5 mb-4 flex gap-2 overflow-x-auto overscroll-x-contain border-b border-line bg-canvas/95 px-5 py-2 backdrop-blur-sm lg:hidden"
        :style="{ top: navTop + 'px' }"
        aria-label="设置分组"
      >
        <a
          v-for="item in SETTING_NAV"
          :key="'narrow-' + item.id"
          :href="'#' + item.id"
          class="inline-flex h-11 shrink-0 items-center -my-1"
          @click="selectSection(item.id)"
        >
          <span
            class="inline-flex h-9 items-center rounded-lg border px-3 text-xs font-medium transition"
            :class="activeSection === item.id ? 'border-brand-soft bg-brand-soft text-ink' : 'border-line bg-surface text-muted hover:bg-canvas hover:text-ink'"
          >
            {{ item.label }}
          </span>
        </a>
      </nav>

      <div class="flex items-start gap-8">
        <nav class="sticky top-24 hidden w-[200px] shrink-0 lg:block" aria-label="设置分组">
          <ul class="space-y-0.5">
            <li v-for="item in SETTING_NAV" :key="item.id">
              <p v-if="item.group" class="px-3 pb-1 pt-3 text-[11px] font-medium text-muted/70 first:pt-0">{{ item.group }}</p>
              <a
                :href="'#' + item.id"
                class="flex items-center gap-2 whitespace-nowrap rounded-lg px-3 py-2 text-sm transition hover:bg-brand-soft/70 hover:text-ink"
                @click="selectSection(item.id)"
                :class="activeSection === item.id ? 'bg-brand-soft text-ink' : 'text-muted'"
              >
                <span
                  class="h-1.5 w-1.5 shrink-0 rounded-full transition"
                  :class="activeSection === item.id ? 'bg-brand' : 'bg-transparent'"
                  aria-hidden="true"
                ></span>
                {{ item.label }}
              </a>
            </li>
          </ul>

          <div class="mt-4 border-t border-line pt-4">
            <p class="text-xs leading-relaxed text-muted">每张卡片单独保存；滚动切换不会改变提交范围。</p>
          </div>
        </nav>

        <div class="min-w-0 max-w-[840px] flex-1">
          <p v-if="loading" class="py-16 text-center text-sm text-muted">正在读取设置…</p>

          <div v-else-if="loadError !== ''" class="rounded-2xl bg-surface px-4 py-10 text-center shadow-[0_1px_0_0_rgba(27,26,23,0.05)]">
            <p class="text-sm text-danger">{{ loadError }}</p>
            <button type="button" :class="BTN_SECONDARY" class="mt-3" @click="load">重试</button>
          </div>

          <div v-else-if="view !== null" class="space-y-10">
            <!-- 连接与发布 -->
            <section class="scroll-mt-36 space-y-4" aria-label="连接与发布">
              <p class="text-xs font-semibold tracking-wide text-muted">连接与发布</p>

              <SettingsCard
                id="telegram"
                title="Telegram 图床"
                desc="Bot 凭据与频道地址，保存后上传队列与图片网关立即使用新配置。"
                :dirty="dirty(['telegram'])"
                :state="statusOf('telegram').state"
                :message="statusOf('telegram').message"
              >
                <label class="block">
                  <span class="text-xs font-medium text-muted">频道标识</span>
                  <input
                    v-model="form.channelId"
                    type="text"
                    autocomplete="off"
                    :disabled="saving || managed(FIELD_TELEGRAM_CHANNEL)"
                    placeholder="@channel 或 -1001234567890"
                    :class="[INPUT_CLASS, fieldErrors.includes(FIELD_TELEGRAM_CHANNEL) ? 'border-danger' : '']"
                  />
                  <p v-if="fieldErrorText(FIELD_TELEGRAM_CHANNEL) !== ''" class="mt-1 text-xs text-danger">
                    {{ fieldErrorText(FIELD_TELEGRAM_CHANNEL) }}
                  </p>
                  <span v-else-if="managed(FIELD_TELEGRAM_CHANNEL)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                </label>

                <div class="rounded-xl bg-canvas px-3 py-2.5">
                  <p class="text-xs text-muted">上游地址</p>
                  <p class="mt-0.5 text-sm">{{ endpointText(view.telegram.api_base_source) }}</p>
                </div>

                <div class="border-t border-line/60 pt-4">
                  <div class="flex flex-wrap items-start justify-between gap-2">
                    <div class="min-w-0">
                      <p class="text-sm font-medium">Bot 列表</p>
                      <p class="mt-1 text-xs text-muted">按顺序尝试，账号受限自动换下一个；令牌只以掩码显示，留空沿用原值。</p>
                    </div>
                    <button type="button" :disabled="saving" :class="BTN_SECONDARY" @click="addBotDraft">添加 Bot</button>
                  </div>

                  <div class="mt-3 space-y-3">
                    <div v-for="(bot, index) in botDraft" :key="index" class="rounded-xl bg-canvas px-3 py-2.5">
                      <div class="flex flex-col gap-2 sm:flex-row sm:items-center">
                        <input
                          v-model="bot.alias"
                          type="text"
                          autocomplete="off"
                          placeholder="别名，如 主力"
                          :class="INPUT_CLASS_INLINE"
                          class="w-full sm:w-32"
                        />
                        <input
                          v-model="bot.token"
                          type="password"
                          autocomplete="off"
                          :placeholder="bot.bot_id > 0 ? maskedTokenOf(bot.bot_id) : '粘贴新的 Bot Token'"
                          :class="INPUT_CLASS_INLINE"
                          class="min-w-0 flex-1"
                        />
                      </div>
                      <div class="mt-2 flex flex-wrap items-center gap-2 text-xs text-muted">
                        <span class="tnum">{{ index + 1 }}</span>
                        <span v-if="bot.bot_id > 0" class="tnum">编号 {{ bot.bot_id }}</span>
                        <span v-if="bot.bot_id > 0" :class="botStatusClass(bot.bot_id)">{{ statusTextOf(bot.bot_id) }}</span>
                        <span v-else>保存后按令牌识别</span>
                        <span class="ml-auto flex gap-1">
                          <button type="button" :disabled="index === 0 || saving" :class="BTN_MICRO" @click="moveBotDraft(index, -1)">上移</button>
                          <button type="button" :disabled="index === botDraft.length - 1 || saving" :class="BTN_MICRO" @click="moveBotDraft(index, 1)">下移</button>
                          <button type="button" :disabled="saving" :class="BTN_MICRO" @click="toggleBotDraft(index)">
                            {{ bot.status === 'paused' ? '启用' : '停用' }}
                          </button>
                          <button type="button" :disabled="saving" :class="[BTN_MICRO, 'text-danger']" @click="removeBotDraft(index)">移除</button>
                        </span>
                      </div>
                    </div>
                    <p v-if="botDraft.length === 0" class="text-xs text-muted">还没有配置额外 Bot，单 Bot 配置照常可用。</p>
                    <div v-if="removedBots.length > 0" class="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line bg-canvas px-3 py-2 text-xs text-muted">
                      <span>已移除 {{ removedBots.length }} 行草稿，保存前仍可撤回。</span>
                      <button type="button" :class="BTN_SECONDARY" @click="undoBotRemoval">撤销移除</button>
                    </div>
                  </div>
                </div>

                <template #hint>频道与 Bot 列表一次提交，探测失败不会落半套配置。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="saveBotPool">保存频道与 Bot 列表</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="telegraph"
                title="Telegraph 发布"
                desc="发布页面的作者名由这里提供，令牌通过「申请账户」或环境变量写入。"
                :dirty="dirty(['telegraph'])"
                :state="statusOf('telegraph').state"
                :message="statusOf('telegraph').message"
              >
                <label class="block">
                  <span class="text-xs font-medium text-muted">作者名</span>
                  <input
                    v-model="form.authorName"
                    type="text"
                    autocomplete="off"
                    :disabled="saving || managed(FIELD_TELEGRAPH_AUTHOR)"
                    placeholder="留空则使用 Telegraph 默认作者"
                    :class="[INPUT_CLASS, fieldErrors.includes(FIELD_TELEGRAPH_AUTHOR) ? 'border-danger' : '']"
                  />
                  <p v-if="fieldErrorText(FIELD_TELEGRAPH_AUTHOR) !== ''" class="mt-1 text-xs text-danger">
                    {{ fieldErrorText(FIELD_TELEGRAPH_AUTHOR) }}
                  </p>
                  <span v-else-if="managed(FIELD_TELEGRAPH_AUTHOR)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                </label>

                <fieldset>
                  <legend class="text-xs font-medium text-muted">链接生成方式</legend>
                  <div class="mt-1 grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <label
                      v-for="option in PATH_MODES"
                      :key="option.value"
                      :class="[OPTION_CARD, form.pathMode === option.value ? 'border-brand bg-brand-soft' : '']"
                    >
                      <input v-model="form.pathMode" type="radio" name="path-mode" :value="option.value" :disabled="saving || managed(FIELD_TELEGRAPH_PATH_MODE)" class="h-6 w-6 shrink-0 accent-accent" />
                      <span>{{ option.label }}</span>
                    </label>
                  </div>
                  <p class="mt-1 text-xs text-muted">只影响之后发起的发布，页面仍显示原标题；已发布页面链接不会改变。</p>
                  <span v-if="managed(FIELD_TELEGRAPH_PATH_MODE)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                </fieldset>

                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div class="rounded-xl bg-canvas px-3 py-2.5">
                    <p class="text-xs text-muted">访问令牌</p>
                    <p class="mt-0.5 text-sm">{{ view.telegraph.token_set ? '已配置' : '未配置' }}</p>
                  </div>
                  <div class="rounded-xl bg-canvas px-3 py-2.5">
                    <p class="text-xs text-muted">上游地址</p>
                    <p class="mt-0.5 text-sm">{{ endpointText(view.telegraph.api_base_source) }}</p>
                  </div>
                </div>

                <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-canvas px-3 py-2.5">
                  <div class="min-w-0">
                    <p class="text-xs text-muted">{{ telegraphAccountHint(telegraphState(), telegraphSubmitting) }}</p>
                    <p v-if="telegraphError !== ''" class="mt-1 text-xs text-danger">{{ telegraphError }}</p>
                    <p v-else-if="telegraphNote !== ''" class="mt-1 text-xs text-accent">{{ telegraphNote }}</p>
                  </div>
                  <button type="button" :disabled="telegraphAccountDisabled(telegraphState()) || telegraphSubmitting" :class="BTN_SECONDARY" @click="requestTelegraphAccount">
                    {{ telegraphSubmitting ? '申请中…' : '申请账户' }}
                  </button>
                </div>

                <template #hint>只影响之后发起的发布。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['telegraph'])">保存发布配置</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="proxy"
                title="网络代理"
                desc="分别控制两项上游是否经代理访问，保存后立即重建传输层。自定义地址可带账密，不会回显。"
                :dirty="dirty(['proxy'])"
                :state="statusOf('proxy').state"
                :message="statusOf('proxy').message"
              >
                <fieldset>
                  <legend class="text-xs font-medium text-muted">代理模式</legend>
                  <div class="mt-1 grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <label
                      v-for="option in PROXY_MODES"
                      :key="option.value"
                      :class="[OPTION_CARD, form.proxyMode === option.value ? 'border-brand bg-brand-soft' : '']"
                    >
                      <input v-model="form.proxyMode" type="radio" name="proxy-mode" :value="option.value" :disabled="saving || managed(FIELD_PROXY_MODE)" class="h-6 w-6 shrink-0 accent-accent" />
                      <span>{{ option.label }}</span>
                    </label>
                  </div>
                  <p class="mt-1 text-xs text-muted">
                    <template v-if="managed(FIELD_PROXY_MODE)">环境变量托管，当前不可在此修改。</template>
                    <template v-else>当前生效：{{ proxyModeLabel(view.proxy.mode) }}</template>
                  </p>
                </fieldset>

                <label class="block">
                  <span class="text-xs font-medium text-muted">自定义代理地址</span>
                  <div class="mt-1 flex items-center gap-2">
                    <input
                      v-model="form.proxyUrl"
                      type="password"
                      autocomplete="off"
                      :disabled="saving || managed(FIELD_PROXY_URL)"
                      :placeholder="proxyURLHint(view.proxy.url_set, view.proxy.mode)"
                      class="h-10 min-w-0 flex-1 rounded-lg border border-line-control bg-canvas px-3 text-sm outline-none transition focus:border-brand focus:bg-surface disabled:opacity-60"
                      :class="fieldErrors.includes(FIELD_PROXY_URL) ? 'border-danger' : ''"
                    />
                    <button v-if="view.proxy.url_set && view.proxy.mode !== 'custom' && !managed(FIELD_PROXY_URL)" type="button" :disabled="saving" :class="BTN_SECONDARY" @click="clearProxy">清除</button>
                  </div>
                  <p v-if="fieldErrorText(FIELD_PROXY_URL) !== ''" class="mt-1 text-xs text-danger">{{ fieldErrorText(FIELD_PROXY_URL) }}</p>
                  <span v-else-if="managed(FIELD_PROXY_URL)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                  <p v-else class="mt-1 text-xs text-muted">{{ proxyURLText(view.proxy.url_set, view.proxy.url_source) }}；切回直连后才能清除已保存的地址。</p>
                </label>

                <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <label :class="OPTION_CARD">
                    <input v-model="form.proxyTelegram" type="checkbox" :disabled="saving || form.proxyMode === 'direct' || managed(FIELD_PROXY_TELEGRAM)" class="h-6 w-6 shrink-0 accent-accent" />
                    <span>Telegram Bot API 走代理</span>
                  </label>
                  <label :class="OPTION_CARD">
                    <input v-model="form.proxyTelegraph" type="checkbox" :disabled="saving || form.proxyMode === 'direct' || managed(FIELD_PROXY_TELEGRAPH)" class="h-6 w-6 shrink-0 accent-accent" />
                    <span>Telegraph API 走代理</span>
                  </label>
                </div>
                <p class="text-xs text-muted">直连模式忽略上面的开关；跟随系统模式读取进程环境变量 HTTP_PROXY / HTTPS_PROXY / ALL_PROXY。</p>

                <template #hint>保存后立即重建传输层，已发布内容不受影响。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['proxy'])">保存代理</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="check"
                title="连通性自检"
                desc="并行检测 Bot 与频道权限、Telegraph 账户，只读请求，不发送任何内容。"
              >
                <template #header>
                  <button type="button" :disabled="checking" :class="BTN_SECONDARY" @click="check">
                    {{ checking ? '检测中…' : '开始检测' }}
                  </button>
                </template>
                <p class="text-xs text-muted">保存设置后再检测，读到的是最新上游配置。</p>
                <p v-if="checkError !== ''" class="text-xs text-danger">{{ checkError }}</p>
                <p v-else-if="result === null" class="text-xs text-muted">尚未检测。</p>
                <template v-else>
                  <div class="space-y-2">
                    <div
                      v-for="item in [
                        { name: 'Telegram', target: result.telegram },
                        { name: 'Telegraph', target: result.telegraph },
                      ]"
                      :key="item.name"
                      class="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-canvas px-3 py-2.5"
                    >
                      <div class="min-w-0">
                        <p class="text-sm font-medium">{{ item.name }}</p>
                        <p class="mt-0.5 text-xs text-muted">{{ item.target.detail }}</p>
                      </div>
                      <div class="flex items-center gap-3 text-xs">
                        <span class="font-medium" :class="connectionTone(item.target.status)">{{ connectionLabel(item.target.status) }}</span>
                        <span class="text-muted tnum">{{ connectionLatency(item.target) }}</span>
                      </div>
                    </div>
                  </div>
                  <p class="mt-2 text-xs text-muted">{{ connectionSummary(result) }}</p>
                </template>
              </SettingsCard>
            </section>

            <!-- 使用偏好 -->
            <section class="scroll-mt-36 space-y-4" aria-label="使用偏好">
              <p class="text-xs font-semibold tracking-wide text-muted">使用偏好</p>

              <SettingsCard
                id="meta"
                title="元信息解析"
                desc="说明文件命中后自动预填标题与说明，工作台的解析方式默认按这里。"
                :dirty="dirty(['meta'])"
                :state="statusOf('meta').state"
                :message="statusOf('meta').message"
              >
                <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <label class="block">
                    <span class="text-xs font-medium text-muted" for="meta-filenames">说明文件名</span>
                    <input
                      id="meta-filenames"
                      v-model="form.metaFilenames"
                      type="text"
                      :class="INPUT_CLASS"
                      placeholder="info.txt, meta.txt, readme.txt"
                    />
                    <p class="mt-1 text-xs text-muted">多个文件名用逗号分隔，最多 10 个，匹配时不区分大小写。</p>
                  </label>
                  <label class="block">
                    <span class="text-xs font-medium text-muted" for="meta-parse-mode">解析方式</span>
                    <select id="meta-parse-mode" v-model="form.metaParseMode" :class="SELECT_CLASS">
                      <option value="first-line">首行标题 + 其余正文</option>
                      <option value="key-value">键值匹配</option>
                    </select>
                  </label>
                </div>
                <template #hint>只影响说明文件解析，不改动已发布内容。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['meta'])">保存元信息</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="upload"
                title="上传默认"
                desc="新任务默认的画质与同时上传数，单帖仍可在工作台覆盖。"
                :dirty="dirty(['upload'])"
                :state="statusOf('upload').state"
                :message="statusOf('upload').message"
              >
                <fieldset>
                  <legend class="text-xs font-medium text-muted">默认画质</legend>
                  <div class="mt-1 grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <label
                      v-for="option in UPLOAD_MODES"
                      :key="option.value"
                      :class="[OPTION_CARD, form.defaultMode === option.value ? 'border-brand bg-brand-soft' : '', managed(FIELD_UPLOAD_MODE) ? 'cursor-not-allowed opacity-60' : '']"
                    >
                      <input v-model="form.defaultMode" type="radio" name="default-mode" :value="option.value" :disabled="saving || managed(FIELD_UPLOAD_MODE)" class="h-6 w-6 shrink-0 accent-accent" />
                      <span>{{ option.label }}</span>
                    </label>
                  </div>
                  <span v-if="managed(FIELD_UPLOAD_MODE)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                </fieldset>

                <label class="block sm:max-w-[260px]">
                  <span class="text-xs font-medium text-muted">同时上传数</span>
                  <select v-model="form.uploadConcurrency" :class="SELECT_CLASS" @change="applyUploadConcurrency">
                    <option v-for="count in 4" :key="count" :value="String(count)">{{ count }} 路</option>
                  </select>
                  <p class="mt-1 text-xs text-muted">
                    范围 {{ UPLOAD_CONCURRENCY_MIN }}–{{ UPLOAD_CONCURRENCY_MAX }} 路，默认 2 路；服务端上限 {{ uploadCap }} 路，超出按上限派发，调整后下一轮生效。
                  </p>
                </label>

                <template #hint>默认画质保存后影响新任务；同时上传数本机即时生效。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['upload'])">保存上传默认</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="share-template"
                title="默认分享文案"
                desc="用于图集详情页一键生成分享文案，保存在当前浏览器本机。"
                badge="本机生效"
                :dirty="shareTemplateDraft !== shareTemplateSaved"
                :state="statusOf('share-template').state"
                :message="statusOf('share-template').message"
              >
                <label class="block">
                  <span class="text-xs font-medium text-muted">分享模板</span>
                  <textarea
                    v-model="shareTemplateDraft"
                    rows="3"
                    aria-label="分享文案模板"
                    class="mt-1 w-full rounded-lg border border-line-control bg-canvas px-3 py-2 text-xs leading-relaxed outline-none transition focus:border-brand focus:bg-surface"
                  ></textarea>
                  <p class="mt-1 text-xs text-muted">支持占位符，留空保存等于恢复默认模板。</p>
                </label>

                <div>
                  <p class="text-xs font-medium text-muted">插入占位符</p>
                  <div class="mt-1 flex flex-wrap gap-1.5">
                    <button
                      v-for="token in SHARE_PLACEHOLDERS"
                      :key="token"
                      type="button"
                      class="inline-flex h-8 items-center rounded-md border border-line bg-canvas px-2 font-mono text-[11px] text-muted transition hover:border-ink/25 hover:text-ink"
                      @click="insertSharePlaceholder(token)"
                    >
                      {{ token }}
                    </button>
                  </div>
                </div>

                <div>
                  <p class="text-xs font-medium text-muted">效果预览</p>
                  <p class="mt-1 whitespace-pre-line rounded-lg bg-canvas px-3 py-2.5 text-xs leading-relaxed text-muted">{{ shareTemplatePreview }}</p>
                </div>

                <template #hint>保存后立即用于后续分享；支持随时恢复默认。</template>
                <template #actions>
                  <button type="button" :class="BTN_SECONDARY" @click="resetShareTemplateDraft">恢复默认</button>
                  <button type="button" :class="BTN_PRIMARY" @click="saveShareTemplateDraft">保存默认文案</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="theme"
                title="颜色模式"
                desc="跟随系统会随设备日夜自动切换；主题只记在本机，不影响媒体遮罩开关。"
                badge="即时生效"
              >
                <div class="inline-flex w-max items-center gap-1 rounded-lg border border-line bg-canvas p-1" role="group" aria-label="主题模式">
                  <button
                    v-for="item in THEME_OPTIONS"
                    :key="item.value"
                    type="button"
                    class="inline-flex h-11 items-center -my-1"
                    :aria-pressed="themeMode === item.value"
                    @click="setThemeMode(item.value)"
                  >
                    <span
                      class="inline-flex h-9 items-center rounded-md px-3 text-xs font-medium transition"
                      :class="themeMode === item.value ? 'bg-surface text-ink shadow-[0_1px_0_0_rgba(27,26,23,0.08)]' : 'text-muted hover:text-ink'"
                    >
                      {{ item.label }}
                    </span>
                  </button>
                </div>
              </SettingsCard>
            </section>

            <!-- 存储与维护 -->
            <section class="scroll-mt-36 space-y-4" aria-label="存储与维护">
              <p class="text-xs font-semibold tracking-wide text-muted">存储与维护</p>

              <SettingsCard
                id="traffic"
                title="流量看护"
                desc="按自然月统计图片出站流量，达到阈值提醒或熔断。"
                :dirty="dirty(['traffic'])"
                :state="statusOf('traffic').state"
                :message="statusOf('traffic').message"
              >
                <template #header>
                  <button type="button" :class="BTN_SECONDARY" @click="loadTraffic">刷新</button>
                </template>
                <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <label class="block">
                    <span class="text-xs font-medium text-muted">月流量预警（GB）</span>
                    <input
                      v-model="form.alertGB"
                      type="number"
                      min="0"
                      step="0.1"
                      :disabled="saving || managed(FIELD_TRAFFIC_ALERT)"
                      placeholder="留空表示关闭"
                      :class="[INPUT_CLASS, 'tnum', fieldErrors.includes(FIELD_TRAFFIC_ALERT) ? 'border-danger' : '']"
                    />
                    <p v-if="managed(FIELD_TRAFFIC_ALERT)" class="mt-2 text-xs leading-relaxed text-muted">环境变量托管，当前不可在此修改。</p>
                    <p v-else class="mt-2 text-xs leading-relaxed text-muted">达到预警值只提醒，不断开图片访问。</p>
                  </label>
                  <label class="block">
                    <span class="text-xs font-medium text-muted">月流量硬上限（GB）</span>
                    <input
                      v-model="form.limitGB"
                      type="number"
                      min="0"
                      step="0.1"
                      :disabled="saving || managed(FIELD_TRAFFIC_LIMIT)"
                      placeholder="留空表示不熔断"
                      :class="[INPUT_CLASS, 'tnum', fieldErrors.includes(FIELD_TRAFFIC_LIMIT) ? 'border-danger' : '']"
                    />
                    <p v-if="managed(FIELD_TRAFFIC_LIMIT)" class="mt-2 text-xs leading-relaxed text-muted">环境变量托管，当前不可在此修改。</p>
                    <p v-else class="mt-2 text-xs leading-relaxed text-muted">达到硬上限后图片网关返回 503，次月自动恢复。</p>
                  </label>
                </div>

                <p v-if="trafficError !== ''" class="text-xs text-danger">{{ trafficError }}</p>
                <p v-else-if="traffic === null" class="text-xs text-muted">尚未读取。</p>
                <template v-else>
                  <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <div class="rounded-xl bg-canvas px-3 py-2.5">
                      <p class="text-xs text-muted">本月出站</p>
                      <p class="mt-0.5 text-sm font-medium tnum">{{ formatTrafficBytes(traffic.bytes_out) }}</p>
                    </div>
                    <div class="rounded-xl bg-canvas px-3 py-2.5">
                      <p class="text-xs text-muted">统计月份</p>
                      <p class="mt-0.5 text-sm font-medium tnum">{{ traffic.month }}</p>
                    </div>
                    <div class="rounded-xl bg-canvas px-3 py-2.5">
                      <p class="text-xs text-muted">状态</p>
                      <p class="mt-0.5 text-sm font-medium" :class="trafficState(traffic) === 'ok' ? 'text-accent' : 'text-danger'">{{ trafficStateText(traffic) }}</p>
                    </div>
                  </div>
                  <p class="mt-2 text-xs leading-relaxed text-muted">{{ trafficSummary(traffic) }}</p>
                </template>

                <template #hint>只提交流量阈值，备份与缓存的草稿保持原样。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['traffic'])">保存流量阈值</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="backup"
                title="自动备份"
                desc="每日快照与逐图小图缓存各自独立保存与维护。"
                :dirty="dirty(['backup'])"
                :state="statusOf('backup').state"
                :message="statusOf('backup').message"
              >
                <template #header>
                  <button type="button" :disabled="backing" :class="BTN_SECONDARY" @click="runBackup">{{ backing ? '备份中…' : '立即备份' }}</button>
                  <a v-if="backup !== null && backup.latest !== null" href="/api/backup/download" class="inline-flex h-11 items-center rounded-lg border border-line-control bg-surface px-3 text-xs font-medium text-ink transition hover:bg-canvas sm:h-9">下载最近备份</a>
                </template>

                <label class="flex min-h-11 items-center justify-between gap-2.5 rounded-xl bg-canvas px-3.5 py-2.5 text-sm">
                  <span class="min-w-0">启用每日自动备份<span v-if="managed(FIELD_BACKUP_ENABLED)" class="mt-0.5 block text-xs text-muted">环境变量托管，当前不可在此修改。</span></span>
                  <input v-model="form.backupEnabled" type="checkbox" :disabled="saving || managed(FIELD_BACKUP_ENABLED)" class="h-5 w-5 shrink-0 accent-accent" />
                </label>

                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label class="block">
                    <span class="text-xs font-medium text-muted">每日时刻</span>
                    <input v-model="form.backupTime" type="time" :disabled="saving || managed(FIELD_BACKUP_TIME)" :class="[INPUT_CLASS, fieldErrors.includes(FIELD_BACKUP_TIME) ? 'border-danger' : '']" />
                  </label>
                  <label class="block">
                    <span class="text-xs font-medium text-muted">本地保留份数</span>
                    <input v-model="form.backupKeep" type="number" min="1" max="60" :disabled="saving || managed(FIELD_BACKUP_KEEP)" :class="[INPUT_CLASS, 'tnum', fieldErrors.includes(FIELD_BACKUP_KEEP) ? 'border-danger' : '']" />
                  </label>
                </div>
                <p class="text-xs text-muted">按服务器时区执行；计划保存后立即更新下一次执行时间。运行中的备份会自然完成。</p>

                <p v-if="backupError !== ''" class="text-xs text-danger">{{ backupError }}</p>
                <p v-else-if="backupNote !== ''" class="text-xs text-accent">{{ backupNote }}</p>
                <div class="grid grid-cols-1 gap-3 rounded-xl bg-canvas px-3.5 py-2.5 sm:grid-cols-2">
                  <div>
                    <p class="text-xs text-muted">执行计划</p>
                    <p class="mt-0.5 text-sm">{{ backup !== null ? backupScheduleText(backup) : '尚未读取' }}</p>
                  </div>
                  <div>
                    <p class="text-xs text-muted">最近备份</p>
                    <p class="mt-0.5 text-sm">{{ backup !== null ? backupLatestText(backup) : '尚未读取' }}</p>
                  </div>
                </div>

                <template #hint>只提交这一张卡片的字段，缓存上限的草稿保持原样。</template>
                <template #actions>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['backup'])">保存备份计划</button>
                </template>
              </SettingsCard>

              <SettingsCard
                id="cache"
                title="媒体缩略图缓存"
                desc="每项媒体保存一份最长边 512px 的 WebP，行内小图与放大气泡共用。"
                :dirty="dirty(['media_thumbs'])"
                :state="statusOf('cache').state"
                :message="statusOf('cache').message"
              >
                <template #header>
                  <button type="button" :class="BTN_SECONDARY" @click="refreshThumbUsage">刷新占用</button>
                </template>

                <div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
                  <div class="rounded-xl bg-canvas px-3 py-2.5">
                    <p class="text-xs text-muted">已占用</p>
                    <p class="mt-0.5 text-sm font-medium tnum">{{ formatTrafficBytes(view?.media_thumbs.used_bytes ?? 0) }}</p>
                  </div>
                  <div class="rounded-xl bg-canvas px-3 py-2.5">
                    <p class="text-xs text-muted">缓存条目</p>
                    <p class="mt-0.5 text-sm font-medium tnum">{{ view?.media_thumbs.count ?? 0 }}</p>
                  </div>
                  <div class="rounded-xl bg-canvas px-3 py-2.5">
                    <p class="text-xs text-muted">当前上限</p>
                    <p class="mt-0.5 text-sm font-medium tnum">{{ formatTrafficBytes(view?.media_thumbs.limit_bytes ?? 0) }}</p>
                  </div>
                </div>

                <label class="block sm:max-w-[220px]">
                  <span class="text-xs font-medium text-muted">缓存上限（GB）</span>
                  <input v-model="form.thumbGB" type="number" min="0.0625" max="50" step="0.5" :disabled="saving || managed(FIELD_MEDIA_THUMBS_LIMIT)" :class="[INPUT_CLASS, 'tnum']" />
                  <span v-if="managed(FIELD_MEDIA_THUMBS_LIMIT)" class="mt-1 inline-flex rounded-md border border-line bg-canvas px-2 py-0.5 text-[11px] text-muted">环境变量托管</span>
                </label>

                <p class="text-xs leading-relaxed text-muted">保存后按最近最少使用淘汰到新上限，磁盘余量不足时暂停写入新的小图。</p>

                <div class="space-y-2 rounded-xl bg-canvas p-3.5">
                  <p class="text-xs font-medium text-muted">按图集重建</p>
                  <div class="flex flex-wrap items-center gap-2">
                    <select v-model.number="rebuildPostId" :disabled="rebuildRunning" class="mt-0 h-10 min-w-0 flex-1 rounded-lg border border-line-control bg-canvas px-3 text-sm outline-none transition focus:border-brand focus:bg-surface disabled:opacity-60">
                      <option :value="null">选择图集</option>
                      <option v-for="item in rebuildPosts" :key="item.id" :value="item.id">{{ item.title }}（{{ item.image_count }} 项）</option>
                    </select>
                    <button type="button" :disabled="rebuildRunning || rebuildPostId === null" :class="BTN_PRIMARY" @click="startRebuild">开始重建</button>
                    <button v-if="rebuildRunning" type="button" :class="BTN_SECONDARY" @click="cancelRebuild">取消</button>
                  </div>
                  <p v-if="rebuildProgress.total > 0" class="text-xs text-muted tnum">已处理 {{ rebuildProgress.done }} / {{ rebuildProgress.total }}，失败 {{ rebuildProgress.failed }}</p>
                  <p v-if="rebuildNote !== ''" class="text-xs text-accent">{{ rebuildNote }}</p>
                  <p v-if="rebuildError !== ''" class="text-xs text-danger">{{ rebuildError }}</p>
                  <p v-else class="text-xs text-muted">重建会清掉该图集的小图并换新内容版本，再在浏览器内逐项回源生成。</p>
                </div>

                <p v-if="thumbError !== ''" class="text-xs text-danger">{{ thumbError }}</p>
                <p v-else-if="thumbNote !== ''" class="text-xs text-accent">{{ thumbNote }}</p>

                <template #hint>清空只删小图，原图与已发布内容不受影响。</template>
                <template #actions>
                  <button type="button" :disabled="thumbBusy || saving" :class="BTN_DANGER" @click="clearThumbs">清空缓存</button>
                  <button type="button" :disabled="saving" :class="BTN_PRIMARY" @click="save(['media_thumbs'])">保存缓存上限</button>
                </template>
              </SettingsCard>
            </section>

            <!-- 账号与安全 -->
            <section class="scroll-mt-36 space-y-4" aria-label="账号与安全">
              <p class="text-xs font-semibold tracking-wide text-muted">账号与安全</p>

              <SettingsCard
                id="account"
                title="修改管理员用户名与密码"
                desc="先验证当前密码；用户名或新密码留空表示不修改，至少改动一项。"
                tone="danger"
                badge="高危操作"
                :dirty="accountDirty"
                :state="statusOf('account').state"
                :message="statusOf('account').message"
              >
                <label class="block">
                  <span class="text-xs font-medium text-muted">当前密码</span>
                  <input
                    v-model="credentialForm.currentPassword"
                    type="password"
                    autocomplete="current-password"
                    :disabled="credentialSubmitting"
                    placeholder="用于确认是本人操作"
                    :class="[INPUT_CLASS, credentialErrorText('current_password') !== '' ? 'border-danger' : '']"
                  />
                  <p v-if="credentialErrorText('current_password') !== ''" class="mt-1 text-xs text-danger">{{ credentialErrorText('current_password') }}</p>
                </label>

                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label class="block">
                    <span class="text-xs font-medium text-muted">新用户名</span>
                    <input v-model="credentialForm.username" type="text" autocomplete="username" :disabled="credentialSubmitting" placeholder="留空则不修改" :class="[INPUT_CLASS, credentialErrorText('username') !== '' ? 'border-danger' : '']" />
                    <p v-if="credentialErrorText('username') !== ''" class="mt-1 text-xs text-danger">{{ credentialErrorText('username') }}</p>
                  </label>
                  <label class="block">
                    <span class="text-xs font-medium text-muted">新密码</span>
                    <input v-model="credentialForm.newPassword" type="password" autocomplete="new-password" :disabled="credentialSubmitting" placeholder="至少 12 个字符" :class="[INPUT_CLASS, credentialErrorText('new_password') !== '' ? 'border-danger' : '']" />
                    <p v-if="credentialErrorText('new_password') !== ''" class="mt-1 text-xs text-danger">{{ credentialErrorText('new_password') }}</p>
                  </label>
                </div>

                <label class="block">
                  <span class="text-xs font-medium text-muted">确认新密码</span>
                  <input v-model="credentialForm.confirmPassword" type="password" autocomplete="new-password" :disabled="credentialSubmitting" placeholder="再次输入新密码" :class="[INPUT_CLASS, credentialErrorText('confirm_password') !== '' ? 'border-danger' : '']" />
                  <p v-if="credentialErrorText('confirm_password') !== ''" class="mt-1 text-xs text-danger">{{ credentialErrorText('confirm_password') }}</p>
                </label>

                <p v-if="credentialError !== ''" class="text-xs text-danger">{{ credentialError }}</p>
                <p v-else-if="credentialNote !== ''" class="text-xs text-accent">{{ credentialNote }}</p>
                <p v-else class="text-xs text-muted">修改成功后当前登录会失效，需要用新凭据重新登录。</p>

                <template #actions>
                  <button type="button" :disabled="credentialSubmitting" :class="BTN_PRIMARY" @click="submitCredentials">
                    {{ credentialSubmitting ? '提交中…' : '保存账号修改' }}
                  </button>
                </template>
              </SettingsCard>
            </section>
          </div>
        </div>
      </div>

      <div class="sticky bottom-0 z-20 -mx-5 mt-6 border-t border-line bg-surface px-5 py-3 lg:hidden">
        <div class="flex items-center justify-between gap-3">
          <div class="min-w-0 flex-1 text-xs" aria-live="polite">
            <p v-if="saveError !== ''" class="text-danger">{{ saveError }}</p>
            <p v-else-if="feedback !== ''" class="text-accent">{{ feedback }}</p>
            <p v-else class="text-muted">每张卡片单独保存；滚动切换不会改变提交范围。</p>
          </div>
        </div>
      </div>
    </main>

    <BackToTop />
  </div>
</template>

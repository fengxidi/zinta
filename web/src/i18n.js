// vue-i18n 配置:Composition API 模式,语言持久化到 localStorage。
// 新增语言:在 messages 里加一个 key 即可。

import { createI18n } from 'vue-i18n'
import zhCN from './locales/zh-CN.json'
import enUS from './locales/en-US.json'

const LANG_KEY = 'agent_registry_lang'

/** 可用语言列表(用于切换器渲染) */
export const availableLocales = [
  { code: 'zh-CN', label: '中文' },
  { code: 'en-US', label: 'English' },
]

function detectLocale() {
  const saved = localStorage.getItem(LANG_KEY)
  if (saved && availableLocales.some((l) => l.code === saved)) return saved
  const browser = navigator.language
  if (browser && browser.startsWith('zh')) return 'zh-CN'
  return 'en-US'
}

const i18n = createI18n({
  legacy: false, // Composition API 模式
  locale: detectLocale(),
  fallbackLocale: 'en-US',
  messages: {
    'zh-CN': zhCN,
    'en-US': enUS,
  },
})

/** 切换语言并持久化 */
export function setLocale(code) {
  i18n.global.locale.value = code
  localStorage.setItem(LANG_KEY, code)
  document.documentElement.lang = code
}

/** 获取当前语言 */
export function getLocale() {
  return i18n.global.locale.value
}

/** 供非组件代码(api.js 等)使用的翻译函数 */
export function t(key, params) {
  return i18n.global.t(key, params)
}

// 初始化 html lang 属性
document.documentElement.lang = i18n.global.locale.value

export default i18n

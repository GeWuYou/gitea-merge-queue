import { en } from './en'
import { zhCN } from './zh-CN'

export type Locale = 'zh-CN' | 'en'

const locales = {
  'zh-CN': zhCN,
  en,
} as const

export function getMessages(locale: Locale) {
  return locales[locale] ?? zhCN
}

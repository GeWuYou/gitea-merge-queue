import { type ClassValue, clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'
import type { Locale } from '@/locales'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export function shortSha(sha?: string | null): string {
  if (!sha) return '—'
  return sha.slice(0, 7)
}

function toIntlLocale(locale: Locale): string {
  return locale === 'zh-CN' ? 'zh-CN' : 'en-US'
}

function toValidDate(input?: string | number | Date | null): Date | null {
  if (input === undefined || input === null || input === '') return null
  const date = input instanceof Date ? input : new Date(input)
  return Number.isNaN(date.getTime()) ? null : date
}

const dateTimeFormatters = new Map<string, Intl.DateTimeFormat>()
const numberFormatters = new Map<string, Intl.NumberFormat>()

function getCachedDateTimeFormatter(
  kind: 'datetime' | 'date' | 'time',
  locale: Locale,
): Intl.DateTimeFormat {
  const intlLocale = toIntlLocale(locale)
  const key = `${kind}:${intlLocale}`
  let fmt = dateTimeFormatters.get(key)
  if (!fmt) {
    if (kind === 'datetime') {
      fmt = new Intl.DateTimeFormat(intlLocale, {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
      })
    } else if (kind === 'date') {
      fmt = new Intl.DateTimeFormat(intlLocale, {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
      })
    } else {
      fmt = new Intl.DateTimeFormat(intlLocale, {
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
      })
    }
    dateTimeFormatters.set(key, fmt)
  }
  return fmt
}

export function formatDateTime(input?: string | number | Date | null, locale: Locale = 'en'): string {
  const date = toValidDate(input)
  if (!date) return '—'
  return getCachedDateTimeFormatter('datetime', locale).format(date)
}

export function formatDateOnly(input?: string | number | Date | null, locale: Locale = 'en'): string {
  const date = toValidDate(input)
  if (!date) return '—'
  return getCachedDateTimeFormatter('date', locale).format(date)
}

export function formatTimeOnly(input?: string | number | Date | null, locale: Locale = 'en'): string {
  const date = toValidDate(input)
  if (!date) return '—'
  return getCachedDateTimeFormatter('time', locale).format(date)
}

export function formatRelativeTime(iso: string | null | undefined, locale: Locale): string {
  if (!iso) return '—'
  const ts = new Date(iso).getTime()
  if (Number.isNaN(ts)) return '—'
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (locale === 'zh-CN') {
    if (diffSec < 60) return `${diffSec} 秒前`
    const min = Math.floor(diffSec / 60)
    if (min < 60) return `${min} 分钟前`
    const hr = Math.floor(min / 60)
    if (hr < 24) return `${hr} 小时前`
    return `${Math.floor(hr / 24)} 天前`
  }
  if (diffSec < 60) return `${diffSec}s ago`
  const min = Math.floor(diffSec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  return `${Math.floor(hr / 24)}d ago`
}

export function formatDuration(sec?: number | null): string {
  if (sec === undefined || sec === null || !Number.isFinite(sec) || sec < 0) return '—'
  const total = Math.round(sec)
  if (total < 60) return `${total}s`
  const min = Math.floor(total / 60)
  const remSec = total % 60
  if (min < 60) return remSec > 0 ? `${min}m ${remSec}s` : `${min}m`
  const hr = Math.floor(min / 60)
  const remMin = min % 60
  if (hr < 24) return remMin > 0 ? `${hr}h ${remMin}m` : `${hr}h`
  const days = Math.floor(hr / 24)
  const remHr = hr % 24
  return remHr > 0 ? `${days}d ${remHr}h` : `${days}d`
}

export function formatPercent(val?: number | null): string {
  if (val === undefined || val === null || !Number.isFinite(val)) return '—'
  const rounded = Math.round(val * 10) / 10
  return `${Number.isInteger(rounded) ? rounded.toFixed(0) : rounded.toFixed(1)}%`
}

export function formatNumber(n?: number | null, locale: Locale = 'en'): string {
  if (n === undefined || n === null || !Number.isFinite(n)) return '—'
  const intlLocale = toIntlLocale(locale)
  let fmt = numberFormatters.get(intlLocale)
  if (!fmt) {
    fmt = new Intl.NumberFormat(intlLocale)
    numberFormatters.set(intlLocale, fmt)
  }
  return fmt.format(n)
}

export function formatElapsedSince(iso?: string | null, nowMs: number = Date.now()): string {
  if (!iso) return '—'
  const ts = new Date(iso).getTime()
  if (Number.isNaN(ts)) return '—'
  return formatDuration(Math.max(0, Math.floor((nowMs - ts) / 1000)))
}

export function formatBytes(bytes?: number | null, locale: Locale = 'en'): string {
  if (bytes === undefined || bytes === null || !Number.isFinite(bytes) || bytes < 0) return '—'
  if (bytes < 1024) return `${formatNumber(Math.round(bytes), locale)} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let val = bytes / 1024
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx += 1
  }
  const rounded = val >= 10 ? Math.round(val) : Math.round(val * 10) / 10
  return `${formatNumber(rounded, locale)} ${units[idx]}`
}

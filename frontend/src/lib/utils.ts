import { type ClassValue, clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

export function shortSha(sha?: string | null): string {
  if (!sha) return '—'
  return sha.slice(0, 7)
}

export function formatRelativeTime(iso?: string | null, locale: 'zh-CN' | 'en' = 'en'): string {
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

export function formatNumber(n?: number | null): string {
  if (n === undefined || n === null || !Number.isFinite(n)) return '—'
  return new Intl.NumberFormat().format(n)
}

export function formatElapsedSince(iso?: string | null, nowMs: number = Date.now()): string {
  if (!iso) return '—'
  const ts = new Date(iso).getTime()
  if (Number.isNaN(ts)) return '—'
  return formatDuration(Math.max(0, Math.floor((nowMs - ts) / 1000)))
}

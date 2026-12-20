import { useState } from 'react'
import { useUIStore } from '@/stores/uiStore'

export function useCopyWithFeedback(copiedLabel: string, unavailableLabel: string) {
  const showToast = useUIStore((s) => s.showToast)
  const [copiedKey, setCopiedKey] = useState<string | null>(null)

  async function handleCopy(key: string, text: string) {
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      setCopiedKey(key)
      showToast('success', copiedLabel)
      window.setTimeout(() => {
        setCopiedKey((cur) => (cur === key ? null : cur))
      }, 2000)
    } catch {
      showToast('error', unavailableLabel)
    }
  }

  return { copiedKey, handleCopy }
}

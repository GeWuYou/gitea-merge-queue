import { useMutation } from '@tanstack/react-query'
import { api } from '@/api/client'
import { resolveApiErrorMessage } from '@/api/clientError'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

function splitRepoFullName(full: string): [string, string] {
  const idx = full.indexOf('/')
  if (idx < 0) return [full, '']
  return [full.slice(0, idx), full.slice(idx + 1)]
}

interface UseQueueControlMutationsOptions {
  reconcileAllDoneLabel: string
  reconcileRepoDoneLabel: string
  onRefresh: () => void
  onEjected: () => void
}

export function useQueueControlMutations({
  reconcileAllDoneLabel,
  reconcileRepoDoneLabel,
  onRefresh,
  onEjected,
}: UseQueueControlMutationsOptions) {
  const showToast = useUIStore((s) => s.showToast)
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)

  const reconcileAllMut = useMutation({
    mutationFn: api.reconcileAll,
    onSuccess: () => {
      showToast('success', reconcileAllDoneLabel)
      onRefresh()
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const reconcileMut = useMutation({
    mutationFn: (full: string) => {
      const [o, r] = splitRepoFullName(full)
      return api.reconcileRepo(o, r)
    },
    onSuccess: () => {
      showToast('success', reconcileRepoDoneLabel)
      onRefresh()
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  const ejectMut = useMutation({
    mutationFn: ({ full, pr }: { full: string; pr: number }) => {
      const [o, r] = splitRepoFullName(full)
      return api.ejectItem(o, r, pr)
    },
    onSuccess: () => {
      onEjected()
      onRefresh()
    },
    onError: (e: Error) => showToast('error', resolveApiErrorMessage(e, t.apiErrors)),
  })

  return { reconcileAllMut, reconcileMut, ejectMut }
}

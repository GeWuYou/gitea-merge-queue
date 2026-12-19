import { useQuery } from '@tanstack/react-query'
import { api } from '@/api/client'

export function useAuthCapabilities() {
  const { data } = useQuery({
    queryKey: ['auth'],
    queryFn: api.getAuthStatus,
    staleTime: 30_000,
  })
  const caps = new Set(data?.capabilities ?? [])
  const authRequired = Boolean(data?.auth_required)
  const can = (cap: string) => !authRequired || caps.has(cap)
  return {
    auth: data,
    authRequired,
    user: data?.user,
    can,
    isAdmin: can('users.manage'),
  }
}

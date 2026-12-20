import { useCallback } from 'react'
import { useSearchParams } from 'react-router-dom'

export function useUrlPagination(pageSizes: readonly number[], defaultPageSize: number) {
  const [searchParams, setSearchParams] = useSearchParams()
  const pageRaw = Number.parseInt(searchParams.get('page') ?? '1', 10)
  const page = Number.isFinite(pageRaw) && pageRaw > 0 ? pageRaw : 1
  const pageSizeRaw = Number.parseInt(searchParams.get('pageSize') ?? String(defaultPageSize), 10)
  const pageSize = pageSizes.includes(pageSizeRaw) ? pageSizeRaw : defaultPageSize

  const updateParams = useCallback(
    (patch: Record<string, string | null>) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          for (const [k, v] of Object.entries(patch)) {
            if (!v) next.delete(k)
            else next.set(k, v)
          }
          return next
        },
        { replace: true },
      )
    },
    [setSearchParams],
  )

  const buildPagination = (total: number) => ({
    mode: 'server' as const,
    page,
    pageSize,
    total,
    pageSizes,
    onPageChange: (p: number) => updateParams({ page: p <= 1 ? null : String(p) }),
    onPageSizeChange: (size: number) =>
      updateParams({
        pageSize: size === defaultPageSize ? null : String(size),
        page: null,
      }),
  })

  return { searchParams, page, pageSize, updateParams, buildPagination }
}

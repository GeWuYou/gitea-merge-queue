import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api } from '@/api/client'
import { ALL_EVENT_KINDS, getEventMeta } from '@/lib/eventMeta'
import { AuditLogPage } from './AuditLogPage'
import { useUIStore } from '@/stores/uiStore'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="audit-loc">{`${loc.pathname}${loc.search}`}</div>
}

describe('AuditLogPage URL-synced AppPagination', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('updates pageSize and resets page to 1 atomically when changing page size from page 2', async () => {
    const listEventsSpy = vi.spyOn(api, 'listEvents').mockResolvedValue({
      total: 120,
      events: [
        {
          id: '0195b4e2-3d9a-7000-8000-000000000101',
          repo_full_name: 'acme/app',
          pr_number: 42,
          kind: 'merged',
          message: 'Auto-merged PR #42',
          created_at: '2026-12-19T10:00:00Z',
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/events?page=2']}>
        <QueryClientProvider client={client}>
          <AuditLogPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    // Wait for events & pagination to load, then open Items per page selector and pick 20 / page
    const pageSizeTrigger = await screen.findByRole('combobox', { name: 'Items per page' })
    expect(screen.queryByRole('button', { name: /^Refresh$/i })).not.toBeInTheDocument()
    expect(listEventsSpy).toHaveBeenCalledWith(expect.objectContaining({ limit: 50, offset: 50 }))
    expect(screen.getByTestId('audit-loc')).toHaveTextContent('/events?page=2')

    fireEvent.click(pageSizeTrigger)
    const opt20 = await screen.findByRole('option', { name: '20 / page' })
    fireEvent.click(opt20)

    await waitFor(() => {
      expect(screen.getByTestId('audit-loc')).toHaveTextContent('/events?pageSize=20')
      expect(listEventsSpy).toHaveBeenCalledWith(expect.objectContaining({ limit: 20, offset: 0 }))
    })
  })

  it('exposes pure queue event kinds without dead or security audit entries', () => {
    expect(ALL_EVENT_KINDS).toContain('merge_reconciled')
    expect(ALL_EVENT_KINDS).toContain('dry_run_check')
    expect(ALL_EVENT_KINDS).not.toContain('dry_run_skip')
    expect(ALL_EVENT_KINDS).not.toContain('auth_login')
    expect(getEventMeta('merge_reconciled', 'en').label).toBe('Merge Reconciled')
    expect(getEventMeta('merge_reconciled', 'zh-CN').label).toBe('合入状态对账确认')
  })
})

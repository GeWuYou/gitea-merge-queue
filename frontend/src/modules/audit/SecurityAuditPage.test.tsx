import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { api } from '@/api/client'
import { useUIStore } from '@/stores/uiStore'
import { SecurityAuditPage } from './SecurityAuditPage'

function LocationProbe() {
  const loc = useLocation()
  return <div data-testid="sec-audit-loc">{`${loc.pathname}${loc.search}`}</div>
}

describe('SecurityAuditPage admin-only audit console', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('zh-CN')
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000001',
        username: 'admin',
        display_name: 'Admin',
        role: 'admin',
        source: 'gitea_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'users.manage'],
    })
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('blocks non-admin users without calling getSecurityAuditLogs', async () => {
    vi.spyOn(api, 'getAuthStatus').mockResolvedValue({
      auth_required: true,
      authenticated: true,
      user: {
        id: '0195b4e2-3d9a-7000-8000-000000000002',
        username: 'operator',
        display_name: 'Operator',
        role: 'operator',
        source: 'gitea_oauth',
        disabled: false,
        created_at: '2026-01-01T00:00:00Z',
      },
      capabilities: ['dashboard.read', 'queues.operate', 'events.read'],
    })
    const getSpy = vi.spyOn(api, 'getSecurityAuditLogs')

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/audit']}>
        <QueryClientProvider client={client}>
          <SecurityAuditPage />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect(await screen.findByTestId('security-audit-access-denied')).toBeInTheDocument()
    expect(getSpy).not.toHaveBeenCalled()
  })

  it('renders localized system alert without bot label, expands metadata via AppCollapsible, and syncs filters to URL', async () => {
    const auditSpy = vi.spyOn(api, 'getSecurityAuditLogs').mockResolvedValue({
      total: 1,
      limit: 50,
      offset: 0,
      items: [
        {
          id: '0195b4e2-3d9a-7000-8000-000000000042',
          category: 'auth',
          action: 'auth.token_replay_revoked',
          result: 'denied',
          actor_type: 'system',
          target_type: 'session',
          target_id: 'fam-9988',
          ip_address: '203.0.113.10',
          request_id: '01950000-1111-7222-8333-444455556666',
          summary: 'Revoked session family fam-9988 after refresh token replay',
          metadata_json: JSON.stringify({ session_kind: 'web', family_prefix: 'fam-9988' }),
          created_at: '2026-12-20T01:00:00Z',
        },
      ],
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <MemoryRouter initialEntries={['/audit']}>
        <QueryClientProvider client={client}>
          <SecurityAuditPage />
          <LocationProbe />
        </QueryClientProvider>
      </MemoryRouter>,
    )

    expect((await screen.findAllByText('令牌重放吊销')).length).toBeGreaterThanOrEqual(1)
    expect(screen.getAllByText('系统风控').length).toBeGreaterThanOrEqual(1)
    expect(screen.queryByText('调度机器人')).not.toBeInTheDocument()
    expect(screen.getByTestId('security-audit-mobile-cards')).toBeInTheDocument()

    // Expand structured metadata via AppCollapsible.
    const metaBtns = screen.getAllByRole('button', { name: /展开元数据/i })
    fireEvent.click(metaBtns[0])
    expect(screen.getAllByTestId('audit-meta-collapsible-0195b4e2-3d9a-7000-8000-000000000042')[0]).toHaveAttribute(
      'data-open',
      'true',
    )
    expect(screen.getAllByText(/"family_prefix": "fam-9988"/).length).toBeGreaterThanOrEqual(1)

    // Filter by category=auth -> URL updates and API re-queries.
    const catSelect = screen.getByRole('combobox', { name: '全部分类' })
    fireEvent.click(catSelect)
    const authOpt = await screen.findByRole('option', { name: '认证安全' })
    fireEvent.click(authOpt)

    await waitFor(() => {
      expect(screen.getByTestId('sec-audit-loc')).toHaveTextContent('/audit?category=auth')
      expect(auditSpy).toHaveBeenCalledWith(expect.objectContaining({ category: 'auth' }))
    })
  })
})

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { api, type UpdateInfoResponse } from '@/api/client'
import { UpdateDialog } from './UpdateDialog'
import { useUIStore } from '@/stores/uiStore'

function makeUpdateInfo(overrides?: Partial<UpdateInfoResponse>): UpdateInfoResponse {
  return {
    current_version: 'v0.1.0',
    git_commit: 'abc1234',
    build_time: '2026-12-19T00:00:00Z',
    channel: 'stable',
    check_enabled: true,
    cleanup_old_artifacts: true,
    update_available: true,
    latest_version: '0.2.0',
    latest_tag: 'v0.2.0',
    manifest_verified: true,
    executor_mode: 'sidecar',
    can_apply: true,
    active_heads: 0,
    operation: {
      operation_id: '',
      state: 'idle',
      progress: 0,
      from_version: 'v0.1.0',
      target_version: '',
      message: 'idle',
      updated_at: '2026-12-19T00:00:00Z',
    },
    ...overrides,
  }
}

describe('UpdateDialog cleanup controls and summary', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('en')
    useUIStore.getState().setUpdateModalOpen(true)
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
      capabilities: ['dashboard.read', 'system.update'],
    })
  })

  afterEach(() => {
    useUIStore.getState().setUpdateModalOpen(false)
    cleanup()
    vi.restoreAllMocks()
  })

  it('defaults cleanup checkbox from info and sends toggled override to applySystemUpdate', async () => {
    vi.spyOn(api, 'getSystemUpdate').mockResolvedValue(makeUpdateInfo({ cleanup_old_artifacts: true }))
    const applySpy = vi.spyOn(api, 'applySystemUpdate').mockResolvedValue({
      operation_id: 'op-1',
      state: 'pulling',
      progress: 25,
      from_version: 'v0.1.0',
      target_version: '0.2.0',
      message: 'Pulling image',
      updated_at: '2026-12-19T00:00:00Z',
    })

    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={client}>
        <UpdateDialog />
      </QueryClientProvider>,
    )

    const checkbox = await screen.findByTestId('update-cleanup-checkbox')
    expect(checkbox).toHaveAttribute('aria-checked', 'true')

    fireEvent.click(checkbox)
    expect(checkbox).toHaveAttribute('aria-checked', 'false')

    fireEvent.click(screen.getByRole('button', { name: /Update to v0\.2\.0/i }))
    await waitFor(() => {
      expect(applySpy).toHaveBeenCalledWith({
        target_version: '0.2.0',
        force_when_busy: false,
        cleanup_old_artifacts: false,
      })
    })
  })

  it('displays cleanup summary for removed, empty, and skipped outcomes', async () => {
    const cases: Array<{
      summary: NonNullable<NonNullable<UpdateInfoResponse['operation']>['cleanup_summary']>
      expectedText: string
    }> = [
      {
        summary: { skipped: false, removed_containers: 2, removed_images: 1 },
        expectedText: 'Cleaned up 2 old container(s) and 1 old image(s).',
      },
      {
        summary: { skipped: false, removed_containers: 0, removed_images: 0 },
        expectedText: 'No stale containers or old images needed cleanup.',
      },
      {
        summary: { skipped: true, removed_containers: 0, removed_images: 0 },
        expectedText: 'Retained previous rollback container and image per cleanup setting.',
      },
    ]

    for (const tc of cases) {
      vi.spyOn(api, 'getSystemUpdate').mockResolvedValue(
        makeUpdateInfo({
          update_available: false,
          can_apply: false,
          operation: {
            operation_id: 'op-done',
            state: 'succeeded',
            progress: 100,
            from_version: 'v0.1.0',
            target_version: '0.2.0',
            message: 'Successfully updated to v0.2.0',
            updated_at: '2026-12-19T00:01:00Z',
            cleanup_summary: tc.summary,
          },
        }),
      )

      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
      render(
        <QueryClientProvider client={client}>
          <UpdateDialog />
        </QueryClientProvider>,
      )

      const summaryEl = await screen.findByTestId('update-cleanup-summary')
      expect(summaryEl).toHaveTextContent(tc.expectedText)
      cleanup()
    }
  })
})

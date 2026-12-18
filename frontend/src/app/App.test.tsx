import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { StateStepper } from '@/modules/dashboard/StateStepper'
import { App } from './App'

describe('StateStepper', () => {
  it('renders all 4 pipeline stages', () => {
    render(<StateStepper state="WAITING_CI" />)
    expect(screen.getByText('Check')).toBeInTheDocument()
    expect(screen.getByText('Update')).toBeInTheDocument()
    expect(screen.getByText('CI')).toBeInTheDocument()
    expect(screen.getByText('Merge')).toBeInTheDocument()
  })
})

describe('App auth gate', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('renders auth gate when auth_required is true and not authenticated', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ auth_required: true, authenticated: false }),
      }),
    )
    render(<App />)
    await waitFor(() => {
      expect(screen.getByText('Gitea Merge Queue')).toBeInTheDocument()
    })
  })
})

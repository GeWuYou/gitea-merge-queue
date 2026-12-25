import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { getMessages } from '@/locales'
import { RepoOverrideRow } from './RepoOverrideRow'

describe('RepoOverrideRow lane badge', () => {
  afterEach(() => {
    cleanup()
  })

  it('shows compact lane count badge only when lanes are configured', () => {
    const t = getMessages('en')
    const { rerender } = render(
      <RepoOverrideRow
        override={{
          repo_full_name: 'acme/mono',
          paused: false,
          lanes: [
            { name: 'frontend', paths: ['web/**'] },
            { name: 'backend', paths: ['api/**'] },
          ],
        }}
        canWritePolicies={false}
        t={t}
        onEdit={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    expect(screen.getByText('2 lanes')).toBeInTheDocument()

    rerender(
      <RepoOverrideRow
        override={{
          repo_full_name: 'acme/plain',
          paused: false,
        }}
        canWritePolicies={false}
        t={t}
        onEdit={vi.fn()}
        onDelete={vi.fn()}
      />,
    )

    expect(screen.queryByText(/lanes/i)).not.toBeInTheDocument()
  })
})

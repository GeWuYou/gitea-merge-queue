import { useRef, useState } from 'react'
import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { AppCollapsible } from './collapsible'

function DemoCollapsible({ initialOpen = false }: { initialOpen?: boolean }) {
  const [open, setOpen] = useState(initialOpen)
  const triggerRef = useRef<HTMLButtonElement | null>(null)
  return (
    <div>
      <button
        ref={triggerRef}
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        Toggle
      </button>
      <AppCollapsible open={open} triggerRef={triggerRef} id="demo-panel" testId="demo-collapsible">
        <button type="button">Inner action</button>
      </AppCollapsible>
    </div>
  )
}

describe('AppCollapsible', () => {
  afterEach(() => {
    cleanup()
  })

  it('synchronizes data-open, aria-hidden, and inert when toggling', () => {
    render(<DemoCollapsible initialOpen={false} />)
    const panel = screen.getByTestId('demo-collapsible')
    expect(panel).toHaveAttribute('id', 'demo-panel')
    expect(panel).toHaveAttribute('data-open', 'false')
    expect(panel).toHaveAttribute('aria-hidden', 'true')
    expect(panel).toHaveAttribute('inert')
    expect(panel.inert).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: 'Toggle' }))
    expect(panel).toHaveAttribute('data-open', 'true')
    expect(panel).not.toHaveAttribute('aria-hidden')
    expect(panel).not.toHaveAttribute('inert')
    expect(panel.inert).toBe(false)
  })

  it('returns focus to triggerRef when closing while focus is inside panel', () => {
    render(<DemoCollapsible initialOpen />)
    const trigger = screen.getByRole('button', { name: 'Toggle' })
    const innerBtn = screen.getByRole('button', { name: 'Inner action' })

    innerBtn.focus()
    expect(document.activeElement).toBe(innerBtn)

    fireEvent.click(trigger)
    expect(document.activeElement).toBe(trigger)
    expect(screen.getByTestId('demo-collapsible')).toHaveAttribute('inert')
  })

  it('does not steal focus when closing if focus is outside panel', () => {
    render(
      <div>
        <button type="button">Outside</button>
        <DemoCollapsible initialOpen />
      </div>,
    )
    const outside = screen.getByRole('button', { name: 'Outside' })
    outside.focus()
    expect(document.activeElement).toBe(outside)

    fireEvent.click(screen.getByRole('button', { name: 'Toggle' }))
    expect(document.activeElement).toBe(outside)
  })
})

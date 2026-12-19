import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { TooltipProvider } from '@/components/ui/controls'
import { LocaleMenu } from './LocaleMenu'
import { useUIStore } from '@/stores/uiStore'

describe('LocaleMenu', () => {
  beforeEach(() => {
    useUIStore.getState().setLocale('zh-CN')
  })

  afterEach(() => {
    cleanup()
  })

  it('opens language radio menu and switches locale between zh-CN and en', async () => {
    render(
      <TooltipProvider>
        <LocaleMenu />
      </TooltipProvider>,
    )

    const trigger = screen.getByRole('button', { name: '切换语言' })
    fireEvent.pointerDown(trigger)
    fireEvent.click(trigger)

    const enOption = await screen.findByRole('menuitemradio', { name: 'English' })
    const zhOption = screen.getByRole('menuitemradio', { name: '简体中文' })
    expect(zhOption).toHaveAttribute('aria-checked', 'true')
    expect(enOption).toHaveAttribute('aria-checked', 'false')

    fireEvent.click(enOption)

    await waitFor(() => {
      expect(useUIStore.getState().locale).toBe('en')
      expect(document.documentElement.lang).toBe('en')
    })
  })
})

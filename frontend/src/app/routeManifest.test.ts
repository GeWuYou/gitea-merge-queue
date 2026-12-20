import { describe, expect, it } from 'vitest'
import { CONSOLE_ROUTE_PATHS, CONSOLE_ROUTES } from './routeManifest'

describe('routeManifest', () => {
  it('declares all 8 canonical authenticated console routes without duplicates', () => {
    expect(CONSOLE_ROUTES).toHaveLength(8)
    expect(CONSOLE_ROUTE_PATHS).toEqual([
      '/',
      '/queues',
      '/repos',
      '/policies',
      '/events',
      '/access',
      '/audit',
      '/settings',
    ])
    expect(new Set(CONSOLE_ROUTE_PATHS).size).toBe(CONSOLE_ROUTES.length)
  })
})

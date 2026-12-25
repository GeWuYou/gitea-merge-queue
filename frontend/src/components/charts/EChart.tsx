import { useEffect, useRef } from 'react'
import * as echarts from 'echarts/core'
import { BarChart, LineChart, PieChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { SVGRenderer } from 'echarts/renderers'
import type { EChartsCoreOption } from 'echarts/core'
import { cn } from '@/lib/utils'

echarts.use([SVGRenderer, LineChart, BarChart, PieChart, GridComponent, TooltipComponent, LegendComponent])

interface EChartProps {
  option: EChartsCoreOption
  className?: string
  height?: number
  ariaLabel?: string
  onWidthChange?: (width: number) => void
  onPointClick?: (params: { name?: string; seriesName?: string; dataIndex?: number; data?: unknown }) => void
}

export function EChart({ option, className, height = 260, ariaLabel, onWidthChange, onPointClick }: EChartProps) {
  const containerRef = useRef<HTMLDivElement | null>(null)
  const chartRef = useRef<echarts.ECharts | null>(null)
  const clickHandlerRef = useRef(onPointClick)
  clickHandlerRef.current = onPointClick
  const widthHandlerRef = useRef(onWidthChange)
  widthHandlerRef.current = onWidthChange
  const initialHeightRef = useRef(height)

  useEffect(() => {
    const el = containerRef.current
    if (!el) return

    let instance: echarts.ECharts | null = null
    try {
      const w = el.clientWidth > 0 ? el.clientWidth : 600
      const h = el.clientHeight > 0 ? el.clientHeight : initialHeightRef.current
      if (el.clientWidth > 0) widthHandlerRef.current?.(el.clientWidth)
      instance = echarts.init(el, undefined, { renderer: 'svg', width: w, height: h })
      chartRef.current = instance
      instance.on('click', (params: unknown) => {
        if (clickHandlerRef.current && params && typeof params === 'object') {
          clickHandlerRef.current(params as { name?: string; seriesName?: string; dataIndex?: number; data?: unknown })
        }
      })
    } catch {
      chartRef.current = null
      return
    }

    let observer: ResizeObserver | null = null
    if (typeof ResizeObserver !== 'undefined') {
      observer = new ResizeObserver(() => {
        if (!chartRef.current || !containerRef.current) return
        const nextW = containerRef.current.clientWidth
        const nextH = containerRef.current.clientHeight
        if (nextW > 0) widthHandlerRef.current?.(nextW)
        if (nextW > 0 && nextH > 0) {
          chartRef.current.resize({ width: nextW, height: nextH })
        }
      })
      observer.observe(el)
    }

    return () => {
      observer?.disconnect()
      instance?.dispose()
      chartRef.current = null
    }
  }, [])

  useEffect(() => {
    const chart = chartRef.current
    const el = containerRef.current
    if (!chart || !el) return
    const nextW = el.clientWidth > 0 ? el.clientWidth : 600
    try {
      chart.resize({ width: nextW, height })
    } catch {
      // Guard non-browser test environments
    }
  }, [height])

  useEffect(() => {
    const chart = chartRef.current
    if (!chart) return
    try {
      chart.setOption(option, { notMerge: true, lazyUpdate: false })
    } catch {
      // Guard non-browser test environments
    }
  }, [option])

  return (
    <div
      ref={containerRef}
      role="img"
      aria-label={ariaLabel}
      className={cn('w-full min-w-0 overflow-hidden select-none', className)}
      style={{ height: `${height}px` }}
    />
  )
}

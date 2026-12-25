import { useMemo, useState } from 'react'
import { TrendingUp } from 'lucide-react'
import type { EChartsCoreOption } from 'echarts/core'
import type { AnalyticsTrendPoint } from '@/api/client'
import { EChart } from '@/components/charts/EChart'
import { useChartPalette } from '@/components/charts/useChartPalette'
import { DomainCard } from '@/components/ui/card'
import { EmptyState, Skeleton } from '@/components/ui/controls'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface ThroughputTrendCardProps {
  trends: AnalyticsTrendPoint[]
  isLoading: boolean
}

export function ThroughputTrendCard({ trends, isLoading }: ThroughputTrendCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const palette = useChartPalette()
  const [chartWidth, setChartWidth] = useState(640)
  const isCompact = chartWidth > 0 && chartWidth < 480

  const hasData = useMemo(
    () => trends.some((p) => p.merged > 0 || p.branch_updates > 0 || p.ejected > 0 || p.cancelled_main_ci > 0),
    [trends],
  )

  const option = useMemo<EChartsCoreOption>(() => {
    const labels = trends.map((p) => p.label)
    return {
      animation: true,
      animationDuration: 320,
      textStyle: { color: palette.fgMuted, fontFamily: palette.fontUi },
      grid: isCompact
        ? { left: 4, right: 8, top: 16, bottom: 42, outerBoundsMode: 'same' }
        : { left: 10, right: 14, top: 38, bottom: 8, outerBoundsMode: 'same' },
      tooltip: {
        trigger: 'axis',
        confine: true,
        backgroundColor: palette.surfaceRaised,
        borderColor: palette.border,
        borderWidth: 1,
        textStyle: { color: palette.fg, fontSize: 12, fontFamily: palette.fontUi },
        extraCssText: `box-shadow: ${palette.shadowFloating}; border-radius: 10px;`,
        axisPointer: {
          type: 'line',
          lineStyle: { color: palette.border, width: 1, type: 'dashed' },
        },
      },
      legend: isCompact
        ? {
            type: 'scroll',
            bottom: 0,
            left: 0,
            right: 0,
            icon: 'roundRect',
            itemWidth: 10,
            itemHeight: 3,
            itemGap: 8,
            pageIconSize: 10,
            pageIconColor: palette.fgMuted,
            pageIconInactiveColor: palette.border,
            pageTextStyle: { color: palette.fgMuted, fontSize: 10 },
            textStyle: { color: palette.fgMuted, fontSize: 11 },
          }
        : {
            top: 0,
            right: 0,
            icon: 'roundRect',
            itemWidth: 12,
            itemHeight: 4,
            itemGap: 14,
            textStyle: { color: palette.fgMuted, fontSize: 12 },
          },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: labels,
        axisLine: { lineStyle: { color: palette.border } },
        axisTick: { show: false },
        axisLabel: { color: palette.fgFaint, fontSize: isCompact ? 10 : 11, hideOverlap: true },
      },
      yAxis: {
        type: 'value',
        minInterval: 1,
        splitLine: { lineStyle: { color: palette.border, type: 'dashed' } },
        axisLabel: { color: palette.fgFaint, fontSize: isCompact ? 10 : 11 },
      },
      series: [
        {
          name: t.dashboard.seriesMerged,
          type: 'line',
          smooth: 0.25,
          showSymbol: trends.length <= 14,
          symbolSize: isCompact ? 5 : 6,
          data: trends.map((p) => p.merged),
          lineStyle: { width: 2.5, color: palette.chartMerged },
          itemStyle: { color: palette.chartMerged },
          areaStyle: { color: palette.chartMerged, opacity: 0.12 },
        },
        {
          name: t.dashboard.seriesUpdates,
          type: 'line',
          smooth: 0.25,
          showSymbol: trends.length <= 14,
          symbolSize: 5,
          data: trends.map((p) => p.branch_updates),
          lineStyle: { width: 2, color: palette.chartUpdates },
          itemStyle: { color: palette.chartUpdates },
          areaStyle: { color: palette.chartUpdates, opacity: 0.08 },
        },
        {
          name: t.dashboard.seriesEjected,
          type: 'line',
          smooth: 0.25,
          showSymbol: trends.length <= 14,
          symbolSize: 5,
          data: trends.map((p) => p.ejected),
          lineStyle: { width: 2, color: palette.chartEjected },
          itemStyle: { color: palette.chartEjected },
        },
        {
          name: t.dashboard.seriesSavedCI,
          type: 'line',
          smooth: 0.25,
          showSymbol: trends.length <= 14,
          symbolSize: 5,
          data: trends.map((p) => p.cancelled_main_ci),
          lineStyle: { width: 2, type: 'dashed', color: palette.chartSavedCI },
          itemStyle: { color: palette.chartSavedCI },
        },
      ],
    }
  }, [trends, palette, t, isCompact])

  return (
    <DomainCard title={t.dashboard.trendTitle} description={t.dashboard.trendDesc} icon={TrendingUp}>
      {isLoading && trends.length === 0 ? (
        <Skeleton className="h-[230px] sm:h-[268px] w-full rounded-xl" />
      ) : !hasData ? (
        <EmptyState icon={TrendingUp} title={t.dashboard.trendEmpty} />
      ) : (
        <EChart
          option={option}
          height={isCompact ? 228 : 268}
          ariaLabel={t.dashboard.trendTitle}
          onWidthChange={setChartWidth}
        />
      )}
    </DomainCard>
  )
}

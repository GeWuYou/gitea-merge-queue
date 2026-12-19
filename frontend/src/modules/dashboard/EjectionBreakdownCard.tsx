import { useMemo } from 'react'
import { useNavigate } from 'react-router-dom'
import { CheckCircle2, ShieldAlert } from 'lucide-react'
import type { EChartsCoreOption } from 'echarts/core'
import type { EjectionReasonStat } from '@/api/client'
import { EChart } from '@/components/charts/EChart'
import { useChartPalette } from '@/components/charts/useChartPalette'
import { DomainCard } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/controls'
import { getEjectCategoryMeta } from '@/lib/eventMeta'
import { formatNumber, formatPercent } from '@/lib/utils'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'

interface EjectionBreakdownCardProps {
  reasons: EjectionReasonStat[]
  selectedRepo: string
  isLoading: boolean
}

export function EjectionBreakdownCard({
  reasons,
  selectedRepo,
  isLoading,
}: EjectionBreakdownCardProps) {
  const locale = useUIStore((s) => s.locale)
  const t = getMessages(locale)
  const navigate = useNavigate()
  const palette = useChartPalette()

  const total = useMemo(() => reasons.reduce((acc, r) => acc + r.count, 0), [reasons])

  const enriched = useMemo(
    () =>
      reasons.map((r) => {
        const meta = getEjectCategoryMeta(r.category, locale)
        return {
          ...r,
          label: meta.label,
          color: palette[meta.colorKey],
        }
      }),
    [reasons, locale, palette],
  )

  const option = useMemo<EChartsCoreOption>(() => {
    return {
      animation: true,
      animationDuration: 300,
      tooltip: {
        trigger: 'item',
        confine: true,
        backgroundColor: palette.surfaceRaised,
        borderColor: palette.border,
        borderWidth: 1,
        textStyle: { color: palette.fg, fontSize: 12, fontFamily: palette.fontUi },
        extraCssText: `box-shadow: ${palette.shadowFloating}; border-radius: 10px;`,
        formatter: '{b}: <b>{c}</b> ({d}%)',
      },
      series: [
        {
          name: t.dashboard.ejectionTitle,
          type: 'pie',
          radius: ['56%', '82%'],
          center: ['50%', '50%'],
          avoidLabelOverlap: true,
          itemStyle: {
            borderRadius: 6,
            borderColor: palette.surface,
            borderWidth: 2,
          },
          label: {
            show: true,
            position: 'center',
            formatter: `{total|${total}}\n{sub|${t.dashboard.ejectionTotalLabel}}`,
            rich: {
              total: {
                fontSize: 22,
                fontWeight: 700,
                color: palette.fg,
                lineHeight: 28,
                fontFamily: palette.fontUi,
              },
              sub: {
                fontSize: 11,
                color: palette.fgMuted,
                fontFamily: palette.fontUi,
              },
            },
          },
          labelLine: { show: false },
          data: enriched.map((item) => ({
            name: item.label,
            value: item.count,
            itemStyle: { color: item.color },
          })),
        },
      ],
    }
  }, [enriched, palette, total, t])

  const drillToEvents = () => {
    const qs = new URLSearchParams({ kind: 'ejected' })
    if (selectedRepo) qs.set('repo', selectedRepo)
    navigate(`/events?${qs.toString()}`)
  }

  return (
    <DomainCard
      title={t.dashboard.ejectionTitle}
      description={t.dashboard.ejectionDesc}
      icon={ShieldAlert}
    >
      {isLoading && reasons.length === 0 ? (
        <Skeleton className="h-[220px] w-full rounded-xl" />
      ) : enriched.length === 0 ? (
        <div className="rounded-xl border border-[var(--app-success-border)] bg-[var(--app-success-soft)]/50 px-4 py-5 flex items-center gap-3">
          <span className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-[var(--app-surface)] text-[var(--app-success)] border border-[var(--app-success-border)]">
            <CheckCircle2 className="h-4.5 w-4.5" />
          </span>
          <div className="min-w-0">
            <div className="text-sm font-semibold text-[var(--app-fg)]">
              {t.dashboard.ejectionEmptyTitle}
            </div>
            <div className="text-xs text-[var(--app-fg-muted)] mt-0.5 leading-relaxed">
              {t.dashboard.ejectionEmptyDesc}
            </div>
          </div>
        </div>
      ) : (
        <div className="space-y-4">
          <EChart
            option={option}
            height={176}
            ariaLabel={t.dashboard.ejectionTitle}
            onPointClick={drillToEvents}
          />
          <ul className="space-y-2 m-0 p-0 list-none">
            {enriched.map((item) => (
              <li key={item.category}>
                <button
                  type="button"
                  onClick={drillToEvents}
                  className="w-full text-left rounded-lg px-2.5 py-2 hover:bg-[var(--app-surface-hover)] transition-colors cursor-pointer space-y-1.5"
                >
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <span className="flex items-center gap-2 min-w-0 font-medium text-[var(--app-fg)]">
                      <span
                        className="h-2.5 w-2.5 rounded-full shrink-0"
                        style={{ backgroundColor: item.color }}
                      />
                      <span className="truncate">{item.label}</span>
                    </span>
                    <span className="tabular-nums text-[var(--app-fg-muted)] shrink-0">
                      <strong className="text-[var(--app-fg)]">{formatNumber(item.count, locale)}</strong> ·{' '}
                      {formatPercent(item.percentage)}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-[var(--app-border)]/70 overflow-hidden">
                    <div
                      className="h-full rounded-full transition-all duration-300"
                      style={{
                        width: `${Math.max(4, Math.min(100, item.percentage))}%`,
                        backgroundColor: item.color,
                      }}
                    />
                  </div>
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </DomainCard>
  )
}

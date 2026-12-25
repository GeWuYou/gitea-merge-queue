import { CalendarClock, Plus, Trash2 } from 'lucide-react'
import type { FreezeWindow } from '@/api/client'
import { Button } from '@/components/ui/button'
import { DomainCard } from '@/components/ui/card'
import { AppCheckbox } from '@/components/ui/checkbox'
import { Input, Label } from '@/components/ui/controls'
import type { getMessages } from '@/locales'

type Messages = ReturnType<typeof getMessages>

function toDatetimeLocalUTC(iso?: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString().slice(0, 16)
}

function fromDatetimeLocalUTC(raw: string): string | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const normalized = trimmed.endsWith('Z') ? trimmed : `${trimmed}:00Z`
  const d = new Date(normalized)
  return Number.isNaN(d.getTime()) ? null : d.toISOString()
}

export function FreezeWindowsSection({
  windows,
  canWritePolicies,
  t,
  onChange,
}: {
  windows: FreezeWindow[]
  canWritePolicies: boolean
  t: Messages
  onChange: (next: FreezeWindow[]) => void
}) {
  const dayOptions = [
    { day: 0, label: t.policies.freezeDaySun },
    { day: 1, label: t.policies.freezeDayMon },
    { day: 2, label: t.policies.freezeDayTue },
    { day: 3, label: t.policies.freezeDayWed },
    { day: 4, label: t.policies.freezeDayThu },
    { day: 5, label: t.policies.freezeDayFri },
    { day: 6, label: t.policies.freezeDaySat },
  ]

  function updateWindow(idx: number, patch: Partial<FreezeWindow>) {
    onChange(windows.map((w, i) => (i === idx ? { ...w, ...patch } : w)))
  }

  function toggleDay(idx: number, day: number) {
    const cur = new Set(windows[idx]?.days_of_week ?? [])
    if (cur.has(day)) cur.delete(day)
    else cur.add(day)
    const sorted = [...cur].sort((a, b) => a - b)
    updateWindow(idx, { days_of_week: sorted.length > 0 ? sorted : undefined })
  }

  function handleAdd() {
    onChange([
      ...windows,
      {
        name: t.policies.freezeDefaultName.replace('{n}', String(windows.length + 1)),
        days_of_week: [5, 6],
        start_utc: '22:00',
        end_utc: '06:00',
        reason: '',
        allow_urgent_bypass: true,
      },
    ])
  }

  function handleRemove(idx: number) {
    onChange(windows.filter((_, i) => i !== idx))
  }

  return (
    <DomainCard
      title={t.policies.freezeTitle}
      description={t.policies.freezeDesc}
      icon={CalendarClock}
      actions={
        <Button type="button" size="sm" variant="outline" disabled={!canWritePolicies} onClick={handleAdd}>
          <Plus className="h-3.5 w-3.5" />
          <span>{t.policies.freezeAdd}</span>
        </Button>
      }
    >
      {windows.length === 0 ? (
        <p className="text-xs sm:text-sm text-[var(--app-fg-muted)]">{t.policies.freezeEmpty}</p>
      ) : (
        <div className="space-y-4">
          {windows.map((win, idx) => (
            <div
              key={`${idx}-${win.name}`}
              data-testid={`freeze-window-card-${idx}`}
              className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 p-3.5 sm:p-4 space-y-3.5"
            >
              <div className="flex flex-wrap items-end justify-between gap-3">
                <div className="flex-1 min-w-44 space-y-1.5">
                  <Label htmlFor={`freeze-name-${idx}`}>{t.policies.freezeName}</Label>
                  <Input
                    id={`freeze-name-${idx}`}
                    disabled={!canWritePolicies}
                    value={win.name}
                    placeholder={t.policies.freezeNamePlaceholder}
                    onChange={(e) => updateWindow(idx, { name: e.target.value })}
                  />
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={!canWritePolicies}
                  onClick={() => handleRemove(idx)}
                  className="text-[var(--app-danger)]"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  <span>{t.policies.freezeRemove}</span>
                </Button>
              </div>

              <div className="space-y-1.5">
                <Label>{t.policies.freezeDays}</Label>
                <div className="flex flex-wrap gap-2">
                  {dayOptions.map((opt) => {
                    const checked = (win.days_of_week ?? []).includes(opt.day)
                    return (
                      <label
                        key={opt.day}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface)] px-2.5 py-1.5 text-xs text-[var(--app-fg)] cursor-pointer select-none"
                      >
                        <AppCheckbox
                          checked={checked}
                          disabled={!canWritePolicies}
                          ariaLabel={opt.label}
                          onCheckedChange={() => toggleDay(idx, opt.day)}
                        />
                        <span>{opt.label}</span>
                      </label>
                    )
                  })}
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 min-w-0">
                <div className="space-y-1.5">
                  <Label htmlFor={`freeze-start-${idx}`}>{t.policies.freezeStartUtc}</Label>
                  <Input
                    id={`freeze-start-${idx}`}
                    disabled={!canWritePolicies}
                    value={win.start_utc ?? ''}
                    placeholder="22:00"
                    onChange={(e) => updateWindow(idx, { start_utc: e.target.value || undefined })}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor={`freeze-end-${idx}`}>{t.policies.freezeEndUtc}</Label>
                  <Input
                    id={`freeze-end-${idx}`}
                    disabled={!canWritePolicies}
                    value={win.end_utc ?? ''}
                    placeholder="06:00"
                    onChange={(e) => updateWindow(idx, { end_utc: e.target.value || undefined })}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor={`freeze-until-${idx}`}>{t.policies.freezeUntil}</Label>
                  <Input
                    id={`freeze-until-${idx}`}
                    type="datetime-local"
                    disabled={!canWritePolicies}
                    value={toDatetimeLocalUTC(win.until)}
                    onChange={(e) => updateWindow(idx, { until: fromDatetimeLocalUTC(e.target.value) })}
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-end min-w-0">
                <div className="space-y-1.5">
                  <Label htmlFor={`freeze-reason-${idx}`}>{t.policies.freezeReason}</Label>
                  <Input
                    id={`freeze-reason-${idx}`}
                    disabled={!canWritePolicies}
                    value={win.reason ?? ''}
                    placeholder={t.policies.freezeReasonPlaceholder}
                    onChange={(e) => updateWindow(idx, { reason: e.target.value || undefined })}
                  />
                </div>
                <label className="inline-flex items-center gap-2 text-xs sm:text-sm text-[var(--app-fg)] cursor-pointer select-none pb-2">
                  <AppCheckbox
                    checked={Boolean(win.allow_urgent_bypass)}
                    disabled={!canWritePolicies}
                    ariaLabel={t.policies.freezeUrgentBypass}
                    onCheckedChange={(v) => updateWindow(idx, { allow_urgent_bypass: v })}
                  />
                  <span>{t.policies.freezeUrgentBypass}</span>
                </label>
              </div>
            </div>
          ))}
        </div>
      )}
    </DomainCard>
  )
}

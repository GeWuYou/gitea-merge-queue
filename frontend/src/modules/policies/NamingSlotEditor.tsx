import { useEffect, useState } from 'react'
import { AlertCircle, CheckCircle2, RotateCcw } from 'lucide-react'
import {
  namingApi,
  type NamingPreviewResponse,
  type NamingSlot,
  type NamingSlotSpec,
  type NamingSource,
  type NamingVariableSpec,
} from '@/api/naming'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input, Label, Tooltip } from '@/components/ui/controls'
import type { getMessages, Locale } from '@/locales'
import { getNamingErrorCopy, getNamingSlotCopy, getNamingVariableDesc } from '@/locales/namingPresentation'

interface NamingSlotEditorProps {
  spec: NamingSlotSpec
  value: string | null | undefined
  inheritedValue?: string
  source?: NamingSource
  variables: NamingVariableSpec[]
  canWrite: boolean
  isOverrideMode?: boolean
  repo?: string
  t: ReturnType<typeof getMessages>
  locale: Locale
  onChange: (next: string | null) => void
}

function sourceLabel(source: NamingSource | undefined, t: ReturnType<typeof getMessages>): string {
  switch (source) {
    case 'global':
      return t.policies.namingSourceGlobal
    case 'toml':
      return t.policies.namingSourceToml
    case 'override':
      return t.policies.namingSourceOverride
    default:
      return t.policies.namingSourceDefault
  }
}

export function NamingSlotEditor({
  spec,
  value,
  inheritedValue,
  source,
  variables,
  canWrite,
  isOverrideMode = false,
  repo,
  t,
  locale,
  onChange,
}: NamingSlotEditorProps) {
  const isSet = value !== null && value !== undefined
  const effectiveText = isSet ? value : (inheritedValue ?? spec.default_template)
  const [preview, setPreview] = useState<NamingPreviewResponse | null>(null)

  const allowedVars = variables.filter((v) => spec.allowed_variables.includes(v.key))
  const slotCopy = getNamingSlotCopy(spec.slot, locale, spec.label, spec.description)

  useEffect(() => {
    let cancelled = false
    const timer = window.setTimeout(() => {
      void namingApi
        .preview({
          slot: spec.slot,
          template: effectiveText,
          repo: repo?.trim() || undefined,
        })
        .then((res) => {
          if (!cancelled) setPreview(res)
        })
        .catch(() => {
          if (!cancelled) setPreview(null)
        })
    }, 250)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [spec.slot, effectiveText, repo])

  function handleInsertVar(token: string) {
    if (!canWrite) return
    const base = isSet ? value : isOverrideMode ? '' : spec.default_template
    const sep = base.length > 0 && !base.endsWith(' ') && !base.endsWith('\n') ? ' ' : ''
    onChange(`${base}${sep}${token}`)
  }

  const inputId = `${isOverrideMode ? 'ov-' : 'global-'}naming-${spec.slot}`

  return (
    <div
      data-testid={`naming-slot-${spec.slot}`}
      className="rounded-xl border border-[var(--app-border)] bg-[var(--app-surface-muted)]/30 p-3.5 space-y-2.5 min-w-0"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 min-w-0">
        <div className="flex flex-wrap items-center gap-2 min-w-0">
          <Label htmlFor={inputId} className="font-medium text-[var(--app-fg)]">
            {slotCopy.label}
          </Label>
          <Badge variant={source && source !== 'default' ? 'primary' : 'neutral'} className="font-mono text-[11px]">
            {sourceLabel(source, t)}
          </Badge>
        </div>
        {canWrite && (
          <div className="flex flex-wrap items-center gap-1.5">
            {spec.allow_empty && (!isSet || value !== '') && (
              <Button type="button" size="sm" variant="outline" onClick={() => onChange('')}>
                <span>{t.policies.namingDisableTrailers}</span>
              </Button>
            )}
            {isSet && (
              <Button type="button" size="sm" variant="outline" onClick={() => onChange(null)}>
                <RotateCcw className="h-3 w-3" />
                <span>{isOverrideMode ? t.policies.namingInheritSlot : t.policies.namingResetSlot}</span>
              </Button>
            )}
          </div>
        )}
      </div>

      <p className="text-xs text-[var(--app-fg-muted)] leading-relaxed">{slotCopy.description}</p>

      {spec.allow_newlines ? (
        <textarea
          id={inputId}
          rows={2}
          disabled={!canWrite}
          value={isSet ? value : ''}
          placeholder={inheritedValue ?? spec.default_template}
          onChange={(e) => onChange(e.target.value)}
          className="flex w-full rounded-lg border border-[var(--app-border-control)] bg-[var(--app-surface)] px-3 py-2 font-mono text-xs text-[var(--app-fg)] placeholder:text-[var(--app-fg-faint)] shadow-2xs transition-colors focus-visible:outline-none focus-visible:border-[var(--app-primary)] focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50"
        />
      ) : (
        <Input
          id={inputId}
          disabled={!canWrite}
          value={isSet ? value : isOverrideMode ? '' : spec.default_template}
          placeholder={inheritedValue ?? spec.default_template}
          onChange={(e) => {
            const next = e.target.value
            if (isOverrideMode && !spec.allow_empty && next === '') {
              onChange(null)
              return
            }
            onChange(next)
          }}
          className="font-mono text-xs"
        />
      )}

      <div className="flex flex-wrap items-center gap-1.5 min-w-0">
        {allowedVars.map((v) => {
          const desc = getNamingVariableDesc(v.key, locale, v.description)
          return (
            <Tooltip key={v.key} content={`${desc} (${v.example})`}>
              <button
                type="button"
                disabled={!canWrite}
                aria-label={`${v.name}: ${desc} (${v.example})`}
                onClick={() => handleInsertVar(v.name)}
                className="inline-flex items-center min-h-9 sm:min-h-7 rounded-md border border-[var(--app-border)] bg-[var(--app-surface)] px-2 py-1 font-mono text-[11px] text-[var(--app-fg-muted)] hover:border-[var(--app-primary)] hover:text-[var(--app-fg)] transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--app-ring)] disabled:opacity-50"
              >
                {v.name}
              </button>
            </Tooltip>
          )
        })}
      </div>

      {preview && (
        <div
          data-testid={`naming-preview-${spec.slot}`}
          className={`rounded-lg border px-3 py-2 text-xs space-y-1.5 min-w-0 ${
            preview.valid
              ? 'border-[var(--app-border)] bg-[var(--app-surface)]'
              : 'border-[var(--app-danger-border)] bg-[var(--app-danger-soft)]/50'
          }`}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 font-medium text-[var(--app-fg-muted)]">
              {preview.valid ? (
                <CheckCircle2 className="h-3.5 w-3.5 text-[var(--app-success)]" />
              ) : (
                <AlertCircle className="h-3.5 w-3.5 text-[var(--app-danger)]" />
              )}
              <span>{t.policies.namingPreviewLabel}</span>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge variant="neutral" className="text-[10px]">
                {preview.sample_source === 'live_candidate'
                  ? t.policies.namingPreviewSampleLive
                  : t.policies.namingPreviewSampleBuiltin}
              </Badge>
              {preview.truncated && (
                <Badge variant="warning" className="text-[10px]">
                  {t.policies.namingPreviewTruncated}
                </Badge>
              )}
            </div>
          </div>

          {preview.valid ? (
            <pre className="font-mono text-xs text-[var(--app-fg)] whitespace-pre-wrap break-all m-0">
              {preview.rendered === '' ? t.policies.namingPreviewEmpty : preview.rendered}
            </pre>
          ) : (
            <ul className="space-y-1 m-0 p-0 list-none">
              {preview.errors.map((err, idx) => {
                const errCopy = getNamingErrorCopy(err, locale)
                return (
                  <li key={`${err.code}-${idx}`} className="text-[var(--app-danger)] space-y-0.5 break-words">
                    <div className="font-mono text-[11px]">
                      [{err.code}] {err.variable ? `${err.variable} — ` : ''}
                      {errCopy.message}
                    </div>
                    {errCopy.hint && <div className="text-[11px] text-[var(--app-fg-muted)]">{errCopy.hint}</div>}
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      )}
    </div>
  )
}

export function getNamingSlotValue(
  templates: Partial<Record<NamingSlot, string | null>> | undefined,
  slot: NamingSlot,
): string | null | undefined {
  return templates?.[slot]
}

export function setNamingSlotValue(
  templates: Partial<Record<NamingSlot, string | null>> | undefined,
  slot: NamingSlot,
  value: string | null,
): Partial<Record<NamingSlot, string | null>> | undefined {
  const next: Partial<Record<NamingSlot, string | null>> = { ...(templates ?? {}) }
  if (value === null) {
    delete next[slot]
  } else {
    next[slot] = value
  }
  return Object.keys(next).length > 0 ? next : undefined
}

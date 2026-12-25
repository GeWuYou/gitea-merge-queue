import { useEffect, useState } from 'react'
import type {
  NotificationChannel,
  NotificationChannelKind,
  NotificationChannelRequest,
  NotificationEventType,
} from '@/api/client'
import { Button } from '@/components/ui/button'
import { AppCheckbox } from '@/components/ui/checkbox'
import { AppSelect, Input, Label } from '@/components/ui/controls'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { getMessages, type Locale } from '@/locales'

const ALL_CHANNEL_KINDS: readonly NotificationChannelKind[] = [
  'generic_webhook',
  'slack',
  'discord',
  'feishu',
  'dingtalk',
  'telegram',
  'smtp',
]

const ALL_CHANNEL_EVENTS: readonly NotificationEventType[] = [
  'pr_ejected',
  'batch_fallback',
  'webhook_signature_error',
  'update_available',
  'runner_offline',
  'queue_paused',
  'queue_stuck',
  'ci_timeout_spike',
  'storage_cap_enforced',
  'token_replay_detected',
  'break_glass_used',
]

function csvToList(raw: string): string[] {
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
}

function readConfigStr(cfg: Record<string, unknown> | undefined, key: string): string {
  const val = cfg?.[key]
  if (typeof val === 'string') return val
  if (typeof val === 'number') return String(val)
  if (Array.isArray(val)) return val.map((item) => String(item)).join(', ')
  return ''
}

export function NotificationChannelDialog({
  open,
  channel,
  locale,
  saving,
  onOpenChange,
  onSubmit,
}: {
  open: boolean
  channel: NotificationChannel | null
  locale: Locale
  saving: boolean
  onOpenChange: (open: boolean) => void
  onSubmit: (payload: NotificationChannelRequest) => void
}) {
  const t = getMessages(locale)
  const tc = t.settings.channels
  const isEdit = channel !== null

  const [name, setName] = useState('')
  const [kind, setKind] = useState<NotificationChannelKind>('slack')
  const [enabled, setEnabled] = useState(true)
  const [targetUrl, setTargetUrl] = useState('')
  const [secret, setSecret] = useState('')
  const [clearSecret, setClearSecret] = useState(false)
  const [repoPatternsText, setRepoPatternsText] = useState('')
  const [events, setEvents] = useState<NotificationEventType[]>(['pr_ejected', 'batch_fallback', 'queue_paused'])
  const [chatId, setChatId] = useState('')
  const [smtpFrom, setSmtpFrom] = useState('')
  const [smtpTo, setSmtpTo] = useState('')
  const [smtpUser, setSmtpUser] = useState('')
  const [smtpStartTls, setSmtpStartTls] = useState(true)

  useEffect(() => {
    if (!open) return
    if (channel) {
      setName(channel.name)
      setKind(channel.kind)
      setEnabled(channel.enabled)
      setTargetUrl(channel.target_url)
      setSecret('')
      setClearSecret(false)
      setRepoPatternsText((channel.repo_patterns ?? []).join(', '))
      setEvents([...(channel.events ?? [])])
      setChatId(readConfigStr(channel.config, 'chat_id'))
      setSmtpFrom(readConfigStr(channel.config, 'from'))
      setSmtpTo(readConfigStr(channel.config, 'to'))
      setSmtpUser(readConfigStr(channel.config, 'username'))
      setSmtpStartTls(Boolean(channel.config?.use_starttls ?? true))
    } else {
      setName('')
      setKind('slack')
      setEnabled(true)
      setTargetUrl('')
      setSecret('')
      setClearSecret(false)
      setRepoPatternsText('')
      setEvents(['pr_ejected', 'batch_fallback', 'queue_paused'])
      setChatId('')
      setSmtpFrom('')
      setSmtpTo('')
      setSmtpUser('')
      setSmtpStartTls(true)
    }
  }, [open, channel])

  function toggleEvent(ev: NotificationEventType) {
    setEvents((prev) => (prev.includes(ev) ? prev.filter((item) => item !== ev) : [...prev, ev]))
  }

  function handleSave(e: React.FormEvent) {
    e.preventDefault()
    const config: Record<string, unknown> = {}
    if (kind === 'telegram' && chatId.trim()) {
      config.chat_id = chatId.trim()
    }
    if (kind === 'smtp') {
      if (smtpFrom.trim()) config.from = smtpFrom.trim()
      const recipients = csvToList(smtpTo)
      if (recipients.length > 0) config.to = recipients
      if (smtpUser.trim()) config.username = smtpUser.trim()
      config.use_starttls = smtpStartTls
    }
    onSubmit({
      name: name.trim(),
      kind,
      enabled,
      target_url: targetUrl.trim() || undefined,
      secret: clearSecret ? undefined : secret.trim() || undefined,
      clear_secret: isEdit && clearSecret ? true : undefined,
      config,
      events,
      repo_patterns: csvToList(repoPatternsText),
    })
  }

  const targetPlaceholder =
    kind === 'smtp'
      ? tc.targetUrlPlaceholderSmtp
      : kind === 'telegram'
        ? tc.targetUrlPlaceholderTelegram
        : tc.targetUrlPlaceholderWebhook

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:w-[min(94vw,42rem)]">
        <DialogHeader>
          <DialogTitle>{isEdit ? tc.editTitle : tc.createTitle}</DialogTitle>
          <DialogDescription>{tc.dialogDesc}</DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSave} className="mt-4 space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
            <div className="space-y-1.5">
              <Label htmlFor="notify-ch-name">{tc.name}</Label>
              <Input
                id="notify-ch-name"
                required
                value={name}
                placeholder={tc.namePlaceholder}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label>{tc.kind}</Label>
              <AppSelect
                layout="field"
                value={kind}
                ariaLabel={tc.kind}
                onValueChange={(v) => setKind(v as NotificationChannelKind)}
                options={ALL_CHANNEL_KINDS.map((k) => ({ value: k, label: tc.kinds[k] }))}
              />
            </div>
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="notify-ch-url">{tc.targetUrl}</Label>
            <Input
              id="notify-ch-url"
              value={targetUrl}
              placeholder={targetPlaceholder}
              onChange={(e) => setTargetUrl(e.target.value)}
            />
          </div>

          {kind === 'telegram' && (
            <div className="space-y-1.5">
              <Label htmlFor="notify-ch-chat-id">{tc.telegramChatId}</Label>
              <Input
                id="notify-ch-chat-id"
                value={chatId}
                placeholder={tc.telegramChatIdPlaceholder}
                onChange={(e) => setChatId(e.target.value)}
              />
            </div>
          )}

          {kind === 'smtp' && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
              <div className="space-y-1.5">
                <Label htmlFor="notify-ch-smtp-from">{tc.smtpFrom}</Label>
                <Input
                  id="notify-ch-smtp-from"
                  value={smtpFrom}
                  placeholder={tc.smtpFromPlaceholder}
                  onChange={(e) => setSmtpFrom(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="notify-ch-smtp-to">{tc.smtpTo}</Label>
                <Input
                  id="notify-ch-smtp-to"
                  value={smtpTo}
                  placeholder={tc.smtpToPlaceholder}
                  onChange={(e) => setSmtpTo(e.target.value)}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="notify-ch-smtp-user">{tc.smtpUsername}</Label>
                <Input id="notify-ch-smtp-user" value={smtpUser} onChange={(e) => setSmtpUser(e.target.value)} />
              </div>
              <label className="inline-flex items-center gap-2 text-xs sm:text-sm text-[var(--app-fg)] cursor-pointer select-none pt-6">
                <AppCheckbox checked={smtpStartTls} ariaLabel={tc.smtpStartTls} onCheckedChange={setSmtpStartTls} />
                <span>{tc.smtpStartTls}</span>
              </label>
            </div>
          )}

          <div className="space-y-1.5">
            <Label htmlFor="notify-ch-secret">{tc.secret}</Label>
            <Input
              id="notify-ch-secret"
              type="password"
              autoComplete="new-password"
              disabled={clearSecret}
              value={secret}
              placeholder={tc.secretPlaceholder}
              onChange={(e) => setSecret(e.target.value)}
            />
            {isEdit && channel.has_secret && (
              <label className="inline-flex items-center gap-2 text-xs text-[var(--app-fg-muted)] cursor-pointer select-none pt-1">
                <AppCheckbox
                  checked={clearSecret}
                  ariaLabel={tc.clearSecret}
                  onCheckedChange={(v) => {
                    setClearSecret(v)
                    if (v) setSecret('')
                  }}
                />
                <span>{tc.clearSecret}</span>
              </label>
            )}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="notify-ch-repos">{tc.repoPatterns}</Label>
            <Input
              id="notify-ch-repos"
              value={repoPatternsText}
              placeholder={tc.repoPatternsPlaceholder}
              onChange={(e) => setRepoPatternsText(e.target.value)}
            />
          </div>

          <label className="inline-flex items-center gap-2 text-xs sm:text-sm text-[var(--app-fg)] cursor-pointer select-none">
            <AppCheckbox checked={enabled} ariaLabel={tc.enabledLabel} onCheckedChange={setEnabled} />
            <span>{tc.enabledLabel}</span>
          </label>

          <div className="space-y-2">
            <Label>{tc.eventsLabel}</Label>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              {ALL_CHANNEL_EVENTS.map((ev) => (
                <label
                  key={ev}
                  className="flex items-center gap-2 rounded-lg border border-[var(--app-border)] bg-[var(--app-surface-muted)]/35 px-2.5 py-2 text-xs text-[var(--app-fg)] cursor-pointer select-none"
                >
                  <AppCheckbox
                    checked={events.includes(ev)}
                    ariaLabel={t.settings.updates.events[ev]}
                    onCheckedChange={() => toggleEvent(ev)}
                  />
                  <span className="min-w-0 truncate">{t.settings.updates.events[ev]}</span>
                </label>
              ))}
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {tc.cancel}
            </Button>
            <Button type="submit" disabled={saving || !name.trim() || events.length === 0}>
              {saving ? tc.saving : tc.save}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

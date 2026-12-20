import { ConfirmDialog } from '@/components/ui/controls'

export interface EjectTarget {
  full: string
  pr: number
}

interface EjectConfirmDialogProps {
  target: EjectTarget | null
  title: string
  description: string
  confirmLabel: string
  cancelLabel: string
  loading: boolean
  onClose: () => void
  onConfirm: (target: EjectTarget) => void
}

export function EjectConfirmDialog({
  target,
  title,
  description,
  confirmLabel,
  cancelLabel,
  loading,
  onClose,
  onConfirm,
}: EjectConfirmDialogProps) {
  return (
    <ConfirmDialog
      open={Boolean(target)}
      onOpenChange={(open) => !open && onClose()}
      title={title}
      description={target ? `${target.full}#${target.pr} — ${description}` : description}
      confirmLabel={confirmLabel}
      cancelLabel={cancelLabel}
      danger
      loading={loading}
      onConfirm={() => {
        if (target) onConfirm(target)
      }}
    />
  )
}

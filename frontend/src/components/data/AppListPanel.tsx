import type { ReactNode } from 'react'
import { Card } from '@/components/ui/card'
import { cn } from '@/lib/utils'

export interface AppListPanelProps {
  toolbar?: ReactNode
  children: ReactNode
  footer?: ReactNode
  className?: string
}

export function AppListPanel({ toolbar, children, footer, className }: AppListPanelProps) {
  return (
    <Card className={cn('overflow-hidden', className)}>
      {toolbar}
      {children}
      {footer}
    </Card>
  )
}

import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

export type StatusTone = 'ok' | 'warn' | 'err' | 'muted' | 'info'

interface StatusBadgeProps {
  tone: StatusTone
  label: string
  pulse?: boolean
  className?: string
}

const toneClasses: Record<StatusTone, { badge: string; dot: string }> = {
  ok: {
    badge: 'border-[var(--status-ok)]/25 bg-[var(--status-ok)]/10 text-[var(--status-ok)]',
    dot: 'bg-[var(--status-ok)]',
  },
  warn: {
    badge: 'border-[var(--status-warn)]/30 bg-[var(--status-warn)]/10 text-[var(--status-warn)]',
    dot: 'bg-[var(--status-warn)]',
  },
  err: {
    badge: 'border-[var(--status-err)]/30 bg-[var(--status-err)]/10 text-[var(--status-err)]',
    dot: 'bg-[var(--status-err)]',
  },
  info: {
    badge: 'border-primary/25 bg-primary/10 text-primary',
    dot: 'bg-primary',
  },
  muted: {
    badge: 'border-border bg-muted/60 text-muted-foreground',
    dot: 'bg-muted-foreground/60',
  },
}

export function StatusBadge({ tone, label, pulse = false, className }: StatusBadgeProps) {
  const style = toneClasses[tone]
  return (
    <Badge
      variant="outline"
      className={cn('gap-1.5 font-medium whitespace-nowrap', style.badge, className)}
    >
      <span className="relative flex size-1.5 shrink-0">
        {pulse && (
          <span
            className={cn(
              'absolute inline-flex size-full animate-ping rounded-full opacity-60',
              style.dot
            )}
          />
        )}
        <span className={cn('relative inline-flex size-1.5 rounded-full', style.dot)} />
      </span>
      <span>{label}</span>
    </Badge>
  )
}

export function StatusDot({ tone, className }: { tone: Exclude<StatusTone, 'info'>; className?: string }) {
  return (
    <span
      className={cn(
        'inline-block size-1.5 shrink-0 rounded-full',
        toneClasses[tone].dot,
        className
      )}
    />
  )
}

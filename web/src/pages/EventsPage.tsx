import { useEffect, useState } from 'react'
import { Bell, BellOff, Radio, RefreshCw } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { InlineError } from '@/components/InlineError'
import { useRootOutletContext } from '@/components/RootLayout'
import { useEventsQuery } from '@/hooks/use-router-queries'
import { rpcClient } from '@/lib/client'
import { errorMessage } from '@/lib/helpers'
import { formatDateTime, formatRelativeTime } from '@/lib/format'
import type { SystemEvent } from '@/gen/lanpilot/v1/lanpilot_pb'

const KIND_FILTERS = [
  { value: '', label: 'All' },
  { value: 'device_joined', label: 'Devices' },
  { value: 'wan_transition', label: 'WAN' },
  { value: 'ddns_update', label: 'DDNS' },
  { value: 'policy_reload', label: 'Policy' },
]

function severityTone(sev: string): 'ok' | 'warn' | 'err' | 'muted' {
  switch (sev) {
    case 'error':
      return 'err'
    case 'warn':
      return 'warn'
    case 'info':
      return 'ok'
    default:
      return 'muted'
  }
}

export function EventsPage() {
  const { systemHealth } = useRootOutletContext()
  const [kindFilter, setKindFilter] = useState('')
  const [liveEvents, setLiveEvents] = useState<SystemEvent[]>([])
  const [streaming, setStreaming] = useState(false)

  const eventsQuery = useEventsQuery(150, kindFilter)

  // Live stream via Connect-RPC ServerStream
  useEffect(() => {
    const controller = new AbortController()
    let active = true
    setStreaming(false)

    ;(async () => {
      try {
        setStreaming(true)
        for await (const res of rpcClient.streamEvents({}, { signal: controller.signal })) {
          if (!active || !res.event) break
          const ev = res.event
          setLiveEvents((prev) => {
            if (ev.id > 0n && prev.some((p) => p.id === ev.id)) return prev
            return [ev, ...prev].slice(0, 50)
          })
        }
      } catch {
        // Expected on unmount / abort
      } finally {
        if (active) setStreaming(false)
      }
    })()

    return () => {
      active = false
      controller.abort()
    }
  }, [])

  const fetched = eventsQuery.data ?? []
  const merged = [...liveEvents.filter((e) => !kindFilter || e.kind === kindFilter), ...fetched]
  const seen = new Set<string>()
  const rows = merged.filter((ev) => {
    const key = ev.id > 0n ? `id:${ev.id}` : `${ev.timestampUnix}:${ev.kind}:${ev.title}:${ev.message}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })

  return (
    <div className="space-y-5">
      <PageHeader
        title="Events"
        description="Live network and control-plane activity stream"
        actions={
          <div className="flex items-center gap-2">
            {systemHealth?.notifyEnabled ? (
              <Badge variant="outline" className="gap-1.5 font-mono text-[10px]">
                <Bell className="size-3 text-[var(--status-ok)]" />
                Webhook ({systemHealth.notifyFormat || 'json'})
              </Badge>
            ) : (
              <Badge variant="secondary" className="gap-1.5 font-mono text-[10px] text-muted-foreground">
                <BellOff className="size-3" />
                Webhook off
              </Badge>
            )}
            <StatusBadge
              tone={streaming ? 'ok' : 'muted'}
              label={streaming ? 'Live stream' : 'Connecting…'}
              pulse={streaming}
            />
            <Button
              variant="outline"
              size="sm"
              onClick={() => eventsQuery.refetch()}
              disabled={eventsQuery.isFetching}
            >
              <RefreshCw className={eventsQuery.isFetching ? 'size-3.5 animate-spin' : 'size-3.5'} />
              Refresh
            </Button>
          </div>
        }
      />

      <ToggleGroup
        type="single"
        variant="outline"
        size="sm"
        spacing={0}
        value={kindFilter}
        onValueChange={(v) => setKindFilter(v)}
      >
        {KIND_FILTERS.map((f) => (
          <ToggleGroupItem key={f.label} value={f.value} className="h-8 px-3 text-xs">
            {f.label}
          </ToggleGroupItem>
        ))}
      </ToggleGroup>

      {eventsQuery.isError && (
        <InlineError
          title="Failed to load events"
          message={errorMessage(eventsQuery.error)}
          onRetry={() => eventsQuery.refetch()}
        />
      )}

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-sm">Activity Feed</CardTitle>
          <CardDescription className="text-xs">
            Shows new device joins, WAN state transitions, DDNS updates, and policy reload errors.
          </CardDescription>
        </CardHeader>
        <CardContent className="p-0">
          {rows.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Radio />
                </EmptyMedia>
                <EmptyTitle>No events recorded yet</EmptyTitle>
                <EmptyDescription>
                  Network transitions and new device discoveries will appear here in real time.
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <div className="divide-y">
              {rows.map((ev, idx) => (
                <div
                  key={ev.id > 0n ? `${ev.id}` : `${ev.timestampUnix}-${idx}`}
                  className="flex flex-col gap-1 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="min-w-0 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusBadge tone={severityTone(ev.severity)} label={ev.severity} className="py-0 text-[10px]" />
                      <span className="text-sm font-medium">{ev.title}</span>
                      <Badge variant="outline" className="font-mono text-[10px]">
                        {ev.kind}
                      </Badge>
                    </div>
                    {ev.message && (
                      <p className="truncate font-mono text-xs text-muted-foreground">{ev.message}</p>
                    )}
                  </div>
                  <div className="shrink-0 text-right font-mono text-[11px] text-muted-foreground">
                    <div>{formatRelativeTime(ev.timestampUnix)}</div>
                    <div className="hidden text-[10px] opacity-75 sm:block">
                      {formatDateTime(ev.timestampUnix)}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

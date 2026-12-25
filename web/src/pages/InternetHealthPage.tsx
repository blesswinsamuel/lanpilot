import { Activity, AlertTriangle, CheckCircle2 } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { useRootOutletContext } from '@/components/RootLayout'
import { formatLatency, formatPercent, formatDateTime, formatDuration } from '@/lib/format'

export function InternetHealthPage() {
  const { health } = useRootOutletContext()
  const targets = health?.targets || []
  const outages = health?.recentOutages || []

  const overallTone =
    health?.overallStatus === 'down'
      ? 'err'
      : health?.overallStatus === 'degraded'
      ? 'warn'
      : health?.overallStatus === 'operational'
      ? 'ok'
      : 'muted'

  return (
    <div className="space-y-5">
      <PageHeader
        title="Internet Health"
        description="WAN reachability probes, latency, jitter, packet loss, and outage transitions"
        badge={
          health && (
            <StatusBadge
              tone={overallTone}
              label={health.overallStatus || 'unknown'}
              pulse={overallTone === 'ok'}
              className="capitalize"
            />
          )
        }
      />

      <div className="grid grid-cols-3 gap-3">
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-[11px] text-muted-foreground sm:text-xs">Avg Latency</div>
            <div className="font-mono text-base font-semibold sm:text-2xl">
              {formatLatency(health?.overallLatencySeconds)}
            </div>
          </CardContent>
        </Card>
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-[11px] text-muted-foreground sm:text-xs">Avg Jitter</div>
            <div className="font-mono text-base font-semibold sm:text-2xl">
              {formatLatency(health?.overallJitterSeconds)}
            </div>
          </CardContent>
        </Card>
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-[11px] text-muted-foreground sm:text-xs">Packet Loss</div>
            <div className="font-mono text-base font-semibold sm:text-2xl">
              {formatPercent(health?.overallPacketLossRatio)}
            </div>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Probe Targets</CardTitle>
        </CardHeader>
        <CardContent className="p-0">
          {targets.length === 0 ? (
            <Empty className="py-10">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Activity />
                </EmptyMedia>
                <EmptyTitle>No probe targets reported</EmptyTitle>
                <EmptyDescription>Configure reachability targets in lanpilot to monitor WAN quality.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Target</TableHead>
                      <TableHead>Type</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead className="text-right">Latency</TableHead>
                      <TableHead className="text-right">Avg / Jitter</TableHead>
                      <TableHead className="pr-4 text-right">Loss</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {targets.map((t) => (
                      <TableRow key={t.target}>
                        <TableCell className="pl-4">
                          <div className="text-sm font-medium">{t.name}</div>
                          <div className="font-mono text-[11px] text-muted-foreground">{t.target}</div>
                        </TableCell>
                        <TableCell>
                          <Badge variant="secondary" className="font-mono text-[10px] uppercase">
                            {t.probeType}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          {t.isUp ? (
                            <StatusBadge tone="ok" label="Up" className="text-[11px]" />
                          ) : (
                            <span title={t.lastError}>
                              <StatusBadge tone="err" label="Down" className="text-[11px]" />
                            </span>
                          )}
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs">
                          {formatLatency(t.latencySeconds)}
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs text-muted-foreground">
                          {formatLatency(t.avgLatencySeconds)} / {formatLatency(t.jitterSeconds)}
                        </TableCell>
                        <TableCell className="pr-4 text-right font-mono text-xs">
                          {formatPercent(t.packetLossRatio)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {targets.map((t) => (
                  <div key={t.target} className="space-y-1.5 px-3.5 py-3">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="truncate text-sm font-medium">{t.name}</div>
                        <div className="truncate font-mono text-[11px] text-muted-foreground">{t.target}</div>
                      </div>
                      <StatusBadge tone={t.isUp ? 'ok' : 'err'} label={t.isUp ? 'Up' : 'Down'} className="text-[10px]" />
                    </div>
                    <div className="flex items-center justify-between font-mono text-[11px] text-muted-foreground">
                      <Badge variant="secondary" className="font-mono text-[10px] uppercase">
                        {t.probeType}
                      </Badge>
                      <span>
                        {formatLatency(t.latencySeconds)} · jit {formatLatency(t.jitterSeconds)} ·{' '}
                        {formatPercent(t.packetLossRatio)}
                      </span>
                    </div>
                    {!t.isUp && t.lastError && (
                      <div className="font-mono text-[10px] text-destructive">{t.lastError}</div>
                    )}
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Recent Outages &amp; Degradations</CardTitle>
          <CardDescription>Recorded state transitions stored in SQLite</CardDescription>
        </CardHeader>
        <CardContent className="p-0">
          {outages.length === 0 ? (
            <Empty className="py-10">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <CheckCircle2 className="text-[var(--status-ok)]" />
                </EmptyMedia>
                <EmptyTitle>No outages recorded</EmptyTitle>
                <EmptyDescription>WAN connectivity has been clean with no logged drops.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Started</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>Duration</TableHead>
                      <TableHead className="pr-4">Reason</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {outages.map((o) => (
                      <TableRow key={String(o.id)}>
                        <TableCell className="pl-4 whitespace-nowrap font-mono text-xs">
                          {formatDateTime(o.startUnix)}
                        </TableCell>
                        <TableCell>
                          <StatusBadge
                            tone={o.status === 'down' ? 'err' : 'warn'}
                            label={o.status}
                            className="capitalize text-[11px]"
                          />
                        </TableCell>
                        <TableCell className="font-mono text-xs">
                          {o.endUnix > 0n ? formatDuration(o.durationSeconds) : 'Ongoing'}
                        </TableCell>
                        <TableCell className="pr-4 text-xs text-muted-foreground">{o.reason}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {outages.map((o) => (
                  <div key={String(o.id)} className="space-y-1 px-3.5 py-3 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {formatDateTime(o.startUnix)}
                      </span>
                      <StatusBadge
                        tone={o.status === 'down' ? 'err' : 'warn'}
                        label={o.endUnix > 0n ? formatDuration(o.durationSeconds) : 'Ongoing'}
                        className="text-[10px]"
                      />
                    </div>
                    <div className="flex items-center gap-1.5 text-muted-foreground">
                      <AlertTriangle className="size-3 shrink-0" />
                      <span>{o.reason}</span>
                    </div>
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

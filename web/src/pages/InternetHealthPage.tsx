import { CheckCircle2, AlertTriangle, XCircle } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { useRootOutletContext } from '@/components/RootLayout'
import { formatLatency, formatPercent, formatDateTime, formatDuration } from '@/lib/format'

export function InternetHealthPage() {
  const { health } = useRootOutletContext()
  const targets = health?.targets || []
  const outages = health?.recentOutages || []

  return (
    <div className="space-y-5">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Internet Health</h1>
          <p className="text-sm text-muted-foreground">WAN reachability probes, latency, jitter, packet loss, and outage log</p>
        </div>
        {health && (
          <Badge
            variant={health.overallStatus === 'down' ? 'destructive' : 'outline'}
            className={
              health.overallStatus === 'degraded'
                ? 'border-amber-500/40 bg-amber-500/10 text-amber-600'
                : health.overallStatus === 'operational'
                ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600'
                : ''
            }
          >
            {health.overallStatus}
          </Badge>
        )}
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
        <Card className="p-4">
          <div className="text-xs text-muted-foreground">Avg Latency</div>
          <div className="text-2xl font-semibold font-mono mt-1">{formatLatency(health?.overallLatencySeconds)}</div>
        </Card>
        <Card className="p-4">
          <div className="text-xs text-muted-foreground">Avg Jitter</div>
          <div className="text-2xl font-semibold font-mono mt-1">{formatLatency(health?.overallJitterSeconds)}</div>
        </Card>
        <Card className="p-4">
          <div className="text-xs text-muted-foreground">Packet Loss</div>
          <div className="text-2xl font-semibold font-mono mt-1">{formatPercent(health?.overallPacketLossRatio)}</div>
        </Card>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-base">Probe Targets</CardTitle>
        </CardHeader>
        <CardContent className="p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Target</TableHead>
                <TableHead>Type</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">Latency</TableHead>
                <TableHead className="text-right">Avg / Jitter</TableHead>
                <TableHead className="text-right">Loss</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {targets.map((t) => (
                <TableRow key={t.target}>
                  <TableCell>
                    <div className="font-medium text-sm">{t.name}</div>
                    <div className="text-[11px] font-mono text-muted-foreground">{t.target}</div>
                  </TableCell>
                  <TableCell>
                    <Badge variant="secondary" className="font-mono text-[10px] uppercase">
                      {t.probeType}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    {t.isUp ? (
                      <span className="flex items-center gap-1 text-xs text-emerald-600 dark:text-emerald-400">
                        <CheckCircle2 className="w-3.5 h-3.5" /> Up
                      </span>
                    ) : (
                      <span className="flex items-center gap-1 text-xs text-destructive" title={t.lastError}>
                        <XCircle className="w-3.5 h-3.5" /> Down
                      </span>
                    )}
                  </TableCell>
                  <TableCell className="text-right font-mono text-xs">{formatLatency(t.latencySeconds)}</TableCell>
                  <TableCell className="text-right font-mono text-xs text-muted-foreground">
                    {formatLatency(t.avgLatencySeconds)} / {formatLatency(t.jitterSeconds)}
                  </TableCell>
                  <TableCell className="text-right font-mono text-xs">{formatPercent(t.packetLossRatio)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-base">Recent Outages &amp; Degradations</CardTitle>
          <CardDescription>Recorded transitions stored in SQLite</CardDescription>
        </CardHeader>
        <CardContent className="p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Started</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Duration</TableHead>
                <TableHead>Reason</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {outages.map((o) => (
                <TableRow key={String(o.id)}>
                  <TableCell className="font-mono text-xs whitespace-nowrap">{formatDateTime(o.startUnix)}</TableCell>
                  <TableCell>
                    <Badge
                      variant={o.status === 'down' ? 'destructive' : 'outline'}
                      className={o.status === 'degraded' ? 'border-amber-500/40 text-amber-600' : ''}
                    >
                      <AlertTriangle className="w-3 h-3 mr-1" />
                      {o.status}
                    </Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    {o.endUnix > 0n ? formatDuration(o.durationSeconds) : 'Ongoing'}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">{o.reason}</TableCell>
                </TableRow>
              ))}
              {outages.length === 0 && (
                <TableRow>
                  <TableCell colSpan={4} className="text-center text-sm text-muted-foreground py-8">
                    No outages recorded.
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  )
}

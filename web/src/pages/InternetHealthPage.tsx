import { useMemo, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Activity, AlertTriangle, CheckCircle2 } from 'lucide-react'
import { Area, AreaChart, CartesianGrid, Line, LineChart, XAxis, YAxis } from 'recharts'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { InlineError } from '@/components/InlineError'
import { useRootOutletContext } from '@/components/RootLayout'
import { rpcClient } from '@/lib/client'
import { errorMessage } from '@/lib/helpers'
import { getPeriodRange } from '@/lib/period'
import { POLL_INTERVAL_MS, queryKeys } from '@/hooks/use-router-queries'
import { formatLatency, formatPercent, formatDateTime, formatDuration, formatChartTime } from '@/lib/format'

const CHART_COLORS = [
  'var(--chart-1)',
  'var(--chart-2)',
  'var(--chart-3)',
  'var(--chart-4)',
  'var(--chart-5)',
]

type StatusState = 'operational' | 'degraded' | 'down'

interface StatusBucket {
  ts: number
  time: string
  state: StatusState
  value: number
  minValue: number
  avgLatencySec?: number
}

interface TargetSeriesMeta {
  key: string
  target: string
  label: string
  color: string
}

const avgLatencyChartConfig = {
  avgMs: { label: 'Avg Latency', color: 'var(--chart-1)' },
} satisfies ChartConfig

function classifyStatusBucket(value: number, minValue: number): StatusState {
  if (minValue < 0.49 || value < 0.25) return 'down'
  if (minValue < 0.99 || value < 0.99) return 'degraded'
  return 'operational'
}

const STATUS_META: Record<StatusState, { label: string; barClass: string; textClass: string }> = {
  operational: {
    label: 'Operational',
    barClass: 'bg-[var(--status-ok)]',
    textClass: 'text-[var(--status-ok)]',
  },
  degraded: {
    label: 'Degraded',
    barClass: 'bg-[var(--status-warn)]',
    textClass: 'text-[var(--status-warn)]',
  },
  down: {
    label: 'Down',
    barClass: 'bg-[var(--status-err)]',
    textClass: 'text-[var(--status-err)]',
  },
}

export function InternetHealthPage() {
  const { health, period } = useRootOutletContext()
  const [latencyMode, setLatencyMode] = useState<'avg' | 'targets'>('avg')

  const targets = health?.targets || []
  const outages = health?.recentOutages || []

  const targetNameByAddr = useMemo(() => {
    const map = new Map<string, string>()
    for (const t of targets) {
      map.set(t.target, t.name || t.target)
    }
    return map
  }, [targets])

  const historyQuery = useQuery({
    queryKey: queryKeys.timeSeries(period, 'internet-health'),
    queryFn: async ({ signal }) => {
      const { fromUnix, toUnix, stepSeconds } = getPeriodRange(period, 90)
      const res = await rpcClient.queryTimeSeries(
        {
          queries: [
            { metricName: 'internet_status', matchLabels: {} },
            { metricName: 'internet_latency_seconds', matchLabels: {} },
          ],
          fromUnix: BigInt(fromUnix),
          toUnix: BigInt(toUnix),
          stepSeconds,
        },
        { signal }
      )
      return res.series ?? []
    },
    placeholderData: keepPreviousData,
    refetchInterval: POLL_INTERVAL_MS,
  })

  const { statusBuckets, uptimePct, degradedCount, downCount, targetMetas, latencyChartData, targetsChartConfig } =
    useMemo(() => {
      const series = historyQuery.data ?? []
      const statusSeries = series.find((s) => s.metricName === 'internet_status')
      const latencySeriesList = series.filter((s) => s.metricName === 'internet_latency_seconds')

      // Build per-timestamp latency map across targets
      const tsLatencySum = new Map<number, { sum: number; count: number }>()
      const tsRowMap = new Map<number, Record<string, string | number | null>>()

      const metas: TargetSeriesMeta[] = latencySeriesList.map((s, idx) => {
        const targetAddr = s.labels?.target || `target-${idx}`
        const key = `t_${idx}`
        const label = targetNameByAddr.get(targetAddr) || targetAddr
        const color = CHART_COLORS[idx % CHART_COLORS.length]

        for (const p of s.points || []) {
          const ts = Number(p.timestampUnix)
          const row = tsRowMap.get(ts) || {
            ts,
            time: formatChartTime(new Date(ts * 1000), period),
          }
          if (p.value > 0) {
            row[key] = p.value * 1000
            const agg = tsLatencySum.get(ts) || { sum: 0, count: 0 }
            agg.sum += p.value
            agg.count += 1
            tsLatencySum.set(ts, agg)
          } else {
            row[key] = null
          }
          tsRowMap.set(ts, row)
        }

        return { key, target: targetAddr, label, color }
      })

      const chartRows = Array.from(tsRowMap.entries())
        .sort(([a], [b]) => a - b)
        .map(([ts, row]) => {
          const agg = tsLatencySum.get(ts)
          return {
            ...row,
            avgMs: agg && agg.count > 0 ? (agg.sum / agg.count) * 1000 : null,
          }
        })

      const cfg: ChartConfig = {}
      for (const m of metas) {
        cfg[m.key] = { label: m.label, color: m.color }
      }

      const buckets: StatusBucket[] = (statusSeries?.points || []).map((p) => {
        const ts = Number(p.timestampUnix)
        const agg = tsLatencySum.get(ts)
        const state = classifyStatusBucket(p.value, p.minValue)
        return {
          ts,
          time: formatChartTime(new Date(ts * 1000), period),
          state,
          value: p.value,
          minValue: p.minValue,
          avgLatencySec: agg && agg.count > 0 ? agg.sum / agg.count : undefined,
        }
      })

      let upBuckets = 0
      let degBuckets = 0
      let dwnBuckets = 0
      for (const b of buckets) {
        if (b.state === 'operational') upBuckets++
        else if (b.state === 'degraded') degBuckets++
        else dwnBuckets++
      }
      const total = buckets.length
      // Reachable percentage (operational + degraded counts as up, or exact operational ratio)
      const pct = total > 0 ? ((upBuckets + degBuckets * 0.5) / total) * 100 : null

      return {
        statusBuckets: buckets,
        uptimePct: pct,
        degradedCount: degBuckets,
        downCount: dwnBuckets,
        targetMetas: metas,
        latencyChartData: chartRows,
        targetsChartConfig: cfg,
      }
    }, [historyQuery.data, period, targetNameByAddr])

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
        description={
          <span>
            WAN reachability probes, latency, jitter, packet loss, and outage transitions ·{' '}
            <span className="font-mono text-xs">Window {period}</span>
          </span>
        }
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

      {historyQuery.isError && (
        <InlineError
          title="Internet history unavailable"
          message={errorMessage(historyQuery.error)}
          onRetry={() => historyQuery.refetch()}
        />
      )}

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

      {/* Internet Up Status History */}
      <Card>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div className="space-y-0.5">
            <CardTitle className="text-base">Internet Status History</CardTitle>
            <CardDescription className="text-xs">
              Reachability timeline over the last {period}
              {(degradedCount > 0 || downCount > 0) && (
                <span className="ml-2 font-mono">
                  · {degradedCount > 0 ? `${degradedCount} degraded` : ''}
                  {degradedCount > 0 && downCount > 0 ? ', ' : ''}
                  {downCount > 0 ? `${downCount} down` : ''}
                </span>
              )}
            </CardDescription>
          </div>
          {uptimePct !== null && (
            <div className="flex items-center gap-2">
              <span className="font-mono text-sm font-semibold">{uptimePct.toFixed(1)}%</span>
              <span className="text-xs text-muted-foreground">uptime</span>
            </div>
          )}
        </CardHeader>
        <CardContent className="space-y-2.5">
          {statusBuckets.length === 0 ? (
            <div className="flex h-16 items-center justify-center text-sm text-muted-foreground">
              Waiting for internet status samples…
            </div>
          ) : (
            <>
              <div
                className="flex h-8 w-full items-stretch gap-px rounded-md bg-muted/40 p-0.5"
                role="img"
                aria-label="Internet status timeline"
              >
                {statusBuckets.map((b) => {
                  const meta = STATUS_META[b.state]
                  return (
                    <Tooltip key={b.ts}>
                      <TooltipTrigger asChild>
                        <div
                          className={`flex-1 rounded-[2px] transition-opacity hover:opacity-75 ${meta.barClass}`}
                        />
                      </TooltipTrigger>
                      <TooltipContent side="top" className="space-y-0.5 text-xs">
                        <div className={`font-medium ${meta.textClass}`}>{meta.label}</div>
                        <div className="font-mono text-[11px] text-muted-foreground">
                          {formatDateTime(b.ts)}
                        </div>
                        {b.avgLatencySec !== undefined && (
                          <div className="font-mono text-[11px]">
                            Avg latency: {formatLatency(b.avgLatencySec)}
                          </div>
                        )}
                      </TooltipContent>
                    </Tooltip>
                  )
                })}
              </div>
              <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted-foreground">
                <span className="font-mono">{statusBuckets[0]?.time}</span>
                <div className="flex items-center gap-3">
                  <span className="flex items-center gap-1">
                    <span className="size-2 rounded-xs bg-[var(--status-ok)]" />
                    Operational
                  </span>
                  <span className="flex items-center gap-1">
                    <span className="size-2 rounded-xs bg-[var(--status-warn)]" />
                    Degraded
                  </span>
                  <span className="flex items-center gap-1">
                    <span className="size-2 rounded-xs bg-[var(--status-err)]" />
                    Down
                  </span>
                </div>
                <span className="font-mono">{statusBuckets[statusBuckets.length - 1]?.time}</span>
              </div>
            </>
          )}
        </CardContent>
      </Card>

      {/* Latency History */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div className="space-y-1">
            <CardTitle className="text-base">Latency History</CardTitle>
            <CardDescription className="text-xs">
              {latencyMode === 'avg'
                ? 'Mean round-trip latency across reachable probe targets'
                : 'Per-target round-trip latency'}
            </CardDescription>
          </div>
          <ToggleGroup
            type="single"
            variant="outline"
            size="sm"
            spacing={0}
            value={latencyMode}
            onValueChange={(v) => v && setLatencyMode(v as 'avg' | 'targets')}
          >
            <ToggleGroupItem value="avg" className="h-7 px-2.5 text-[11px]">
              Average
            </ToggleGroupItem>
            <ToggleGroupItem value="targets" className="h-7 px-2.5 text-[11px]">
              By Target
            </ToggleGroupItem>
          </ToggleGroup>
        </CardHeader>
        <CardContent className="space-y-3">
          {latencyChartData.length === 0 ? (
            <div className="flex h-[240px] items-center justify-center text-sm text-muted-foreground">
              Waiting for latency samples…
            </div>
          ) : latencyMode === 'avg' ? (
            <ChartContainer config={avgLatencyChartConfig} className="h-[240px] w-full sm:h-[260px]">
              <AreaChart data={latencyChartData} margin={{ top: 8, right: 6, left: 0, bottom: 0 }}>
                <defs>
                  <linearGradient id="wanLatGrad" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="5%" stopColor="var(--chart-1)" stopOpacity={0.28} />
                    <stop offset="95%" stopColor="var(--chart-1)" stopOpacity={0.01} />
                  </linearGradient>
                </defs>
                <CartesianGrid vertical={false} strokeDasharray="3 3" strokeOpacity={0.4} />
                <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={42} fontSize={10} />
                <YAxis
                  tickLine={false}
                  axisLine={false}
                  width={54}
                  fontSize={10}
                  tickFormatter={(v) => `${Number(v).toFixed(Number(v) < 10 ? 1 : 0)} ms`}
                />
                <ChartTooltip
                  content={
                    <ChartTooltipContent
                      formatter={(val) => (
                        <div className="flex w-full items-center justify-between gap-4">
                          <span className="text-muted-foreground">Avg Latency</span>
                          <span className="font-mono font-medium">{formatLatency(Number(val) / 1000)}</span>
                        </div>
                      )}
                    />
                  }
                />
                <Area
                  type="monotone"
                  dataKey="avgMs"
                  stroke="var(--chart-1)"
                  strokeWidth={1.75}
                  fill="url(#wanLatGrad)"
                  connectNulls={false}
                  isAnimationActive={false}
                />
              </AreaChart>
            </ChartContainer>
          ) : (
            <>
              <ChartContainer config={targetsChartConfig} className="h-[240px] w-full sm:h-[260px]">
                <LineChart data={latencyChartData} margin={{ top: 8, right: 6, left: 0, bottom: 0 }}>
                  <CartesianGrid vertical={false} strokeDasharray="3 3" strokeOpacity={0.4} />
                  <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={42} fontSize={10} />
                  <YAxis
                    tickLine={false}
                    axisLine={false}
                    width={54}
                    fontSize={10}
                    tickFormatter={(v) => `${Number(v).toFixed(Number(v) < 10 ? 1 : 0)} ms`}
                  />
                  <ChartTooltip
                    content={
                      <ChartTooltipContent
                        formatter={(val, name) => {
                          const meta = targetMetas.find((m) => m.key === String(name))
                          return (
                            <div className="flex w-full items-center justify-between gap-4">
                              <span className="truncate text-muted-foreground">
                                {meta?.label || String(name)}
                              </span>
                              <span className="font-mono font-medium">
                                {formatLatency(Number(val) / 1000)}
                              </span>
                            </div>
                          )
                        }}
                      />
                    }
                  />
                  {targetMetas.map((m) => (
                    <Line
                      key={m.key}
                      type="monotone"
                      dataKey={m.key}
                      stroke={m.color}
                      strokeWidth={1.75}
                      dot={false}
                      connectNulls={false}
                      isAnimationActive={false}
                    />
                  ))}
                </LineChart>
              </ChartContainer>
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted-foreground">
                {targetMetas.map((m) => (
                  <span key={m.key} className="flex items-center gap-1.5">
                    <span className="size-2 rounded-full" style={{ backgroundColor: m.color }} />
                    <span className="truncate">{m.label}</span>
                  </span>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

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

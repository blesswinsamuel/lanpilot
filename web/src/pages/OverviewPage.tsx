import { useState, useMemo } from 'react'
import { Link } from 'react-router-dom'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import {
  Activity,
  AlertCircle,
  ArrowDown,
  ArrowUp,
  ChevronRight,
  Clock,
  Cpu,
  EthernetPort,
  Laptop,
  Pause,
  Shield,
  Thermometer,
} from 'lucide-react'
import { AreaChart, Area, XAxis, YAxis, CartesianGrid } from 'recharts'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Separator } from '@/components/ui/separator'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge, StatusDot } from '@/components/StatusBadge'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { DeviceQuickPolicy } from '@/components/DeviceQuickPolicy'
import { useRootOutletContext } from '@/components/RootLayout'
import { InlineError } from '@/components/InlineError'
import { rpcClient } from '@/lib/client'
import { errorMessage, isDeviceOnline, wanStatusMeta } from '@/lib/helpers'
import { getPeriodRange } from '@/lib/period'
import { getDeviceCategory } from '@/lib/device-icons'
import { POLL_INTERVAL_MS, queryKeys } from '@/hooks/use-router-queries'
import {
  formatBytes,
  formatRate,
  formatPacketsRate,
  formatLatency,
  formatPercent,
  formatDuration,
  formatChartTime,
  formatRelativeTime,
} from '@/lib/format'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

const trafficChartConfig = {
  download: { label: 'Download', color: 'var(--chart-1)' },
  upload: { label: 'Upload', color: 'var(--chart-2)' },
} satisfies ChartConfig

interface ChartPoint {
  time: string
  download: number
  upload: number
}

export function OverviewPage() {
  const { overview, devices, systemHealth, period, fetchAllData } = useRootOutletContext()
  const [scope, setScope] = useState<'wan' | 'lan'>('wan')
  const [unit, setUnit] = useState<'bytes' | 'packets'>('bytes')
  const [editingDevice, setEditingDevice] = useState<Device | null>(null)

  const seriesQuery = useQuery({
    queryKey: queryKeys.timeSeries(period, `${scope}:${unit}`),
    queryFn: async ({ signal }) => {
      const { fromUnix, toUnix, stepSeconds } = getPeriodRange(period)
      const metric =
        scope === 'wan'
          ? unit === 'bytes'
            ? 'wan_traffic_bytes_rate'
            : 'wan_traffic_packets_rate'
          : unit === 'bytes'
          ? 'lan_traffic_bytes_rate'
          : 'lan_traffic_packets_rate'
      const res = await rpcClient.queryTimeSeries(
        {
          queries: [
            { metricName: metric, matchLabels: { direction: 'ingress' } },
            { metricName: metric, matchLabels: { direction: 'egress' } },
          ],
          fromUnix: BigInt(fromUnix),
          toUnix: BigInt(toUnix),
          stepSeconds,
        },
        { signal }
      )
      const map = new Map<number, ChartPoint>()
      for (const s of res.series || []) {
        const isDl = s.labels?.direction === 'ingress'
        for (const p of s.points || []) {
          const ts = Number(p.timestampUnix)
          const existing = map.get(ts) || {
            time: formatChartTime(new Date(ts * 1000), period),
            download: 0,
            upload: 0,
          }
          if (isDl) existing.download = p.value
          else existing.upload = p.value
          map.set(ts, existing)
        }
      }
      return Array.from(map.entries()).sort(([a], [b]) => a - b).map(([, v]) => v)
    },
    placeholderData: keepPreviousData,
    refetchInterval: POLL_INTERVAL_MS,
  })
  const chartData = seriesQuery.data ?? []

  const onlineDevices = useMemo(
    () => devices.filter((d) => isDeviceOnline(d)),
    [devices]
  )
  const unknownDevices = useMemo(
    () => onlineDevices.filter((d) => !d.isConfigured),
    [onlineDevices]
  )
  const pausedDevices = useMemo(() => devices.filter((d) => d.isPaused), [devices])

  const topConsumers = useMemo(
    () =>
      [...devices]
        .sort((a, b) => {
          const av = Number(a.wan?.downloadBytes || 0) + Number(a.wan?.uploadBytes || 0)
          const bv = Number(b.wan?.downloadBytes || 0) + Number(b.wan?.uploadBytes || 0)
          return bv - av
        })
        .slice(0, 8),
    [devices]
  )

  const maxConsumerBytes = useMemo(() => {
    const first = topConsumers[0]
    if (!first) return 0
    return Number(first.wan?.downloadBytes || 0) + Number(first.wan?.uploadBytes || 0)
  }, [topConsumers])

  const memUsedBytes =
    systemHealth && systemHealth.memTotalBytes > 0n
      ? Number(systemHealth.memTotalBytes - systemHealth.memAvailBytes)
      : 0
  const memTotalBytes = Number(systemHealth?.memTotalBytes || 0)
  const memPct = memTotalBytes > 0 ? Math.min(100, Math.round((memUsedBytes / memTotalBytes) * 100)) : 0

  const diskUsedBytes =
    systemHealth && systemHealth.diskTotalBytes > 0n
      ? Number(systemHealth.diskTotalBytes - systemHealth.diskAvailBytes)
      : 0
  const diskTotalBytes = Number(systemHealth?.diskTotalBytes || 0)
  const diskPct = diskTotalBytes > 0 ? Math.min(100, Math.round((diskUsedBytes / diskTotalBytes) * 100)) : 0

  const traffic = scope === 'wan' ? overview?.wan : overview?.lan
  const formatVal = (v: number) => (unit === 'bytes' ? formatRate(v) : formatPacketsRate(v))

  const wanTone = wanStatusMeta(overview?.internetStatus).tone

  const interfaces = systemHealth?.interfaces || []

  return (
    <div className="space-y-5">
      <PageHeader
        title="Overview"
        description={
          <span className="font-mono text-xs">
            {[overview?.interfaceName, overview?.lanSubnetCidr].filter(Boolean).join(' · ') || 'Router'} · Window {period}
          </span>
        }
      />

      {seriesQuery.isError && (
        <InlineError
          title="Traffic chart unavailable"
          message={errorMessage(seriesQuery.error)}
          onRetry={() => seriesQuery.refetch()}
        />
      )}

      {/* Primary KPI Strip */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Card size="sm">
          <CardContent className="space-y-1.5">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>WAN Live</span>
              <ArrowDown className="size-3.5 text-[var(--chart-1)]" />
            </div>
            <div className="font-mono text-lg font-semibold tracking-tight sm:text-xl">
              {formatRate(overview?.wan?.downloadBytesPerSec)}
            </div>
            <div className="flex items-center justify-between gap-2 font-mono text-[11px] text-muted-foreground">
              <span className="flex items-center gap-0.5 text-[var(--chart-2)]">
                <ArrowUp className="size-3" />
                {formatRate(overview?.wan?.uploadBytesPerSec)}
              </span>
              <span className="truncate">{formatBytes(overview?.wan?.downloadBytes)}</span>
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1.5">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>Devices</span>
              <Laptop className="size-3.5" />
            </div>
            <div className="flex items-baseline gap-1.5 font-mono text-lg font-semibold tracking-tight sm:text-xl">
              <span>{onlineDevices.length}</span>
              <span className="text-xs font-normal text-muted-foreground">/ {devices.length}</span>
            </div>
            <div className="flex items-center gap-2 text-[11px]">
              {unknownDevices.length > 0 ? (
                <Link
                  to="/devices?filter=unknown"
                  className="font-medium text-[var(--status-warn)] hover:underline"
                >
                  {unknownDevices.length} unknown
                </Link>
              ) : (
                <span className="text-muted-foreground">All online known</span>
              )}
              {pausedDevices.length > 0 && (
                <span className="text-muted-foreground">· {pausedDevices.length} paused</span>
              )}
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1.5">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>WAN Latency</span>
              <Activity className="size-3.5" />
            </div>
            <div className="flex items-center gap-2 font-mono text-lg font-semibold tracking-tight sm:text-xl">
              <span>{formatLatency(overview?.internetLatencySeconds)}</span>
              <StatusDot tone={wanTone} />
            </div>
            <div className="font-mono text-[11px] text-muted-foreground">
              Jitter {formatLatency(overview?.internetJitterSeconds)} · Loss{' '}
              {formatPercent(overview?.internetPacketLossRatio)}
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1.5">
            <div className="flex items-center justify-between text-xs text-muted-foreground">
              <span>Uptime</span>
              <Clock className="size-3.5" />
            </div>
            <div className="font-mono text-lg font-semibold tracking-tight sm:text-xl">
              {systemHealth?.uptimeSeconds ? formatDuration(systemHealth.uptimeSeconds) : '--'}
            </div>
            <div className="flex items-center gap-1.5 font-mono text-[11px] text-muted-foreground">
              <Thermometer className="size-3" />
              <span>{systemHealth?.tempCelsius ? `${systemHealth.tempCelsius.toFixed(0)}°C` : '--'}</span>
              <span>· Load {systemHealth ? systemHealth.load1.toFixed(2) : '--'}</span>
            </div>
          </CardContent>
        </Card>
      </div>

      {/* Main Chart + Router Appliance Vitals */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-3">
        <Card className="xl:col-span-2">
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="space-y-1">
              <CardTitle>{scope === 'wan' ? 'WAN Throughput' : 'LAN Throughput'}</CardTitle>
              <CardDescription className="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono text-xs">
                <span className="flex items-center gap-1.5">
                  <span className="size-2 rounded-full bg-[var(--chart-1)]" />
                  <span className="text-foreground font-medium">
                    {unit === 'bytes'
                      ? formatRate(traffic?.downloadBytesPerSec)
                      : formatPacketsRate(traffic?.downloadPacketsPerSec)}
                  </span>
                  <span className="text-muted-foreground">({formatBytes(traffic?.downloadBytes)})</span>
                </span>
                <span className="flex items-center gap-1.5">
                  <span className="size-2 rounded-full bg-[var(--chart-2)]" />
                  <span className="text-foreground font-medium">
                    {unit === 'bytes'
                      ? formatRate(traffic?.uploadBytesPerSec)
                      : formatPacketsRate(traffic?.uploadPacketsPerSec)}
                  </span>
                  <span className="text-muted-foreground">({formatBytes(traffic?.uploadBytes)})</span>
                </span>
              </CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <ToggleGroup
                type="single"
                variant="outline"
                size="sm"
                spacing={0}
                value={scope}
                onValueChange={(v) => v && setScope(v as 'wan' | 'lan')}
              >
                <ToggleGroupItem value="wan" className="h-7 px-2.5 text-[11px] uppercase">
                  WAN
                </ToggleGroupItem>
                <ToggleGroupItem value="lan" className="h-7 px-2.5 text-[11px] uppercase">
                  LAN
                </ToggleGroupItem>
              </ToggleGroup>
              <ToggleGroup
                type="single"
                variant="outline"
                size="sm"
                spacing={0}
                value={unit}
                onValueChange={(v) => v && setUnit(v as 'bytes' | 'packets')}
              >
                <ToggleGroupItem value="bytes" className="h-7 px-2.5 text-[11px]">
                  Bytes
                </ToggleGroupItem>
                <ToggleGroupItem value="packets" className="h-7 px-2.5 text-[11px]">
                  Pkts
                </ToggleGroupItem>
              </ToggleGroup>
            </div>
          </CardHeader>
          <CardContent>
            {chartData.length === 0 ? (
              <div className="flex h-[240px] items-center justify-center text-sm text-muted-foreground">
                Waiting for traffic samples…
              </div>
            ) : (
              <ChartContainer config={trafficChartConfig} className="h-[240px] w-full sm:h-[260px]">
                <AreaChart data={chartData} margin={{ top: 8, right: 6, left: 0, bottom: 0 }}>
                  <defs>
                    <linearGradient id="ovDlGrad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="5%" stopColor="var(--chart-1)" stopOpacity={0.28} />
                      <stop offset="95%" stopColor="var(--chart-1)" stopOpacity={0.01} />
                    </linearGradient>
                    <linearGradient id="ovUlGrad" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="5%" stopColor="var(--chart-2)" stopOpacity={0.24} />
                      <stop offset="95%" stopColor="var(--chart-2)" stopOpacity={0.01} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid vertical={false} strokeDasharray="3 3" strokeOpacity={0.4} />
                  <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={42} fontSize={10} />
                  <YAxis
                    tickLine={false}
                    axisLine={false}
                    width={64}
                    fontSize={10}
                    tickFormatter={(v) => formatVal(Number(v))}
                  />
                  <ChartTooltip
                    content={
                      <ChartTooltipContent
                        formatter={(val, name) => (
                          <div className="flex w-full items-center justify-between gap-4">
                            <span className="capitalize text-muted-foreground">{String(name)}</span>
                            <span className="font-mono font-medium">{formatVal(Number(val))}</span>
                          </div>
                        )}
                      />
                    }
                  />
                  <Area
                    type="monotone"
                    dataKey="download"
                    stroke="var(--chart-1)"
                    strokeWidth={1.75}
                    fill="url(#ovDlGrad)"
                    isAnimationActive={false}
                  />
                  <Area
                    type="monotone"
                    dataKey="upload"
                    stroke="var(--chart-2)"
                    strokeWidth={1.75}
                    fill="url(#ovUlGrad)"
                    isAnimationActive={false}
                  />
                </AreaChart>
              </ChartContainer>
            )}
          </CardContent>
        </Card>

        {/* Router Appliance Vitals */}
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <Cpu className="size-4 text-muted-foreground" />
              Router System
            </CardTitle>
            <CardDescription className="font-mono text-xs">
              Load avg {systemHealth ? `${systemHealth.load1.toFixed(2)} · ${systemHealth.load5.toFixed(2)} · ${systemHealth.load15.toFixed(2)}` : '--'}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-xs">
                <span className="text-muted-foreground">Memory</span>
                <span className="font-mono font-medium">
                  {memTotalBytes > 0 ? `${memPct}% · ${formatBytes(memUsedBytes)} / ${formatBytes(memTotalBytes)}` : '--'}
                </span>
              </div>
              <Progress value={memPct} />
            </div>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-xs">
                <span className="text-muted-foreground">Storage</span>
                <span className="font-mono font-medium">
                  {diskTotalBytes > 0 ? `${diskPct}% · ${formatBytes(systemHealth?.diskAvailBytes)} free` : '--'}
                </span>
              </div>
              <Progress value={diskPct} />
            </div>

            <Separator />

            <div className="space-y-2">
              <div className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
                <EthernetPort className="size-3.5" />
                <span>Interfaces ({interfaces.length})</span>
              </div>
              {interfaces.length === 0 ? (
                <p className="text-xs text-muted-foreground">No interface link data reported.</p>
              ) : (
                <div className="grid grid-cols-1 gap-1.5">
                  {interfaces.slice(0, 6).map((iface) => {
                    const isUp = iface.operState.toLowerCase() === 'up'
                    return (
                      <div
                        key={iface.name}
                        className="flex items-center justify-between rounded-md border bg-muted/30 px-2.5 py-1.5 text-xs"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <StatusDot tone={isUp ? 'ok' : 'muted'} />
                          <span className="truncate font-mono font-medium">{iface.name}</span>
                        </div>
                        <div className="flex items-center gap-2 font-mono text-[11px] text-muted-foreground shrink-0">
                          {iface.speedMbps > 0n && <span>{Number(iface.speedMbps)}M</span>}
                          <span className={isUp ? 'text-[var(--status-ok)]' : ''}>
                            {iface.operState || 'unknown'}
                          </span>
                        </div>
                      </div>
                    )
                  })}
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      </div>

      {/* Attention Callouts */}
      {(unknownDevices.length > 0 || pausedDevices.length > 0) && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          {unknownDevices.length > 0 && (
            <Card className="border-[var(--status-warn)]/30">
              <CardHeader className="flex flex-row items-start justify-between gap-2 pb-2">
                <div>
                  <CardTitle className="flex items-center gap-2 text-sm text-[var(--status-warn)]">
                    <AlertCircle className="size-4" />
                    {unknownDevices.length} Unconfigured Device{unknownDevices.length > 1 ? 's' : ''}
                  </CardTitle>
                  <CardDescription className="text-xs">
                    Active on LAN without a reservation in devices.yaml
                  </CardDescription>
                </div>
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/devices?filter=unknown">
                    Review <ChevronRight className="size-3" />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent className="space-y-2">
                {unknownDevices.slice(0, 4).map((d) => (
                  <div
                    key={d.macAddr || d.ipAddr}
                    className="flex items-center justify-between gap-2 rounded-md border bg-muted/25 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <Link
                        to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                        className="block truncate text-sm font-medium hover:underline"
                      >
                        {d.hostname || d.vendor || d.ipAddr}
                      </Link>
                      <div className="truncate font-mono text-[11px] text-muted-foreground">
                        {d.ipAddr} · {d.macAddr}
                      </div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                      <Button variant="outline" size="xs" onClick={() => setEditingDevice(d)}>
                        Reserve
                      </Button>
                    </div>
                  </div>
                ))}
              </CardContent>
            </Card>
          )}

          {pausedDevices.length > 0 && (
            <Card>
              <CardHeader className="flex flex-row items-start justify-between gap-2 pb-2">
                <div>
                  <CardTitle className="flex items-center gap-2 text-sm">
                    <Pause className="size-4 text-[var(--status-warn)]" />
                    {pausedDevices.length} Paused Device{pausedDevices.length > 1 ? 's' : ''}
                  </CardTitle>
                  <CardDescription className="text-xs">
                    Currently placed in the paused_devices nftables set
                  </CardDescription>
                </div>
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/policy">
                    Policies <ChevronRight className="size-3" />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent className="space-y-2">
                {pausedDevices.slice(0, 4).map((d) => {
                  const ov = d.activeOverrides?.find((o) => o.tag === 'paused' && o.action === 'add')
                  return (
                    <div
                      key={d.macAddr || d.ipAddr}
                      className="flex items-center justify-between gap-2 rounded-md border bg-muted/25 px-3 py-2"
                    >
                      <div className="min-w-0">
                        <Link
                          to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                          className="block truncate text-sm font-medium hover:underline"
                        >
                          {d.hostname || d.ipAddr}
                        </Link>
                        <div className="font-mono text-[11px] text-muted-foreground">
                          {ov?.expiresAtUnix
                            ? `Expires ${formatRelativeTime(ov.expiresAtUnix)}`
                            : ov
                            ? 'Paused until resumed'
                            : 'Paused by schedule'}
                        </div>
                      </div>
                      <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                    </div>
                  )
                })}
              </CardContent>
            </Card>
          )}
        </div>
      )}

      {/* Top WAN Consumers */}
      <Card>
        <CardHeader className="flex flex-row items-center justify-between gap-2">
          <div>
            <CardTitle>Top Consumers ({period})</CardTitle>
            <CardDescription>Highest WAN bandwidth usage in the selected window</CardDescription>
          </div>
          <Button variant="ghost" size="sm" asChild>
            <Link to="/devices">
              All devices <ChevronRight className="size-3.5" />
            </Link>
          </Button>
        </CardHeader>
        <CardContent className="p-0">
          {topConsumers.length === 0 ? (
            <Empty className="py-10">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Shield />
                </EmptyMedia>
                <EmptyTitle>No traffic recorded yet</EmptyTitle>
                <EmptyDescription>Device bandwidth counters appear once eBPF samples arrive.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              {/* Desktop table */}
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Device</TableHead>
                      <TableHead>Segment</TableHead>
                      <TableHead className="w-44">Share</TableHead>
                      <TableHead className="text-right">Down</TableHead>
                      <TableHead className="text-right">Up</TableHead>
                      <TableHead className="pr-4 text-right">Policy</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {topConsumers.map((d) => {
                      const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                      const totalBytes = Number(d.wan?.downloadBytes || 0) + Number(d.wan?.uploadBytes || 0)
                      const sharePct = maxConsumerBytes > 0 ? Math.round((totalBytes / maxConsumerBytes) * 100) : 0
                      return (
                        <TableRow key={d.ipAddr || d.macAddr}>
                          <TableCell className="pl-4">
                            <Link
                              to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                              className="flex items-center gap-2.5 group"
                            >
                              <div className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                                <Icon className="size-4" />
                              </div>
                              <div className="min-w-0">
                                <div className="flex items-center gap-1.5 text-sm font-medium group-hover:underline">
                                  <span className="truncate">{d.hostname || d.ipAddr}</span>
                                  {d.isPaused && <StatusBadge tone="warn" label="paused" className="py-0 text-[10px]" />}
                                </div>
                                <div className="font-mono text-[11px] text-muted-foreground">{d.ipAddr}</div>
                              </div>
                            </Link>
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1">
                              {d.vlan && (
                                <Badge variant="secondary" className="font-mono text-[10px]">
                                  {d.vlan}
                                </Badge>
                              )}
                              {!d.isConfigured && (
                                <StatusBadge tone="warn" label="new" className="py-0 text-[10px]" />
                              )}
                            </div>
                          </TableCell>
                          <TableCell>
                            <Progress value={sharePct} className="h-1.5" />
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs">
                            <div>{formatBytes(d.wan?.downloadBytes)}</div>
                            {d.wan && d.wan.downloadBytesPerSec > 0 && (
                              <div className="text-[10px] text-[var(--chart-1)]">
                                {formatRate(d.wan.downloadBytesPerSec)}
                              </div>
                            )}
                          </TableCell>
                          <TableCell className="text-right font-mono text-xs">
                            <div>{formatBytes(d.wan?.uploadBytes)}</div>
                            {d.wan && d.wan.uploadBytesPerSec > 0 && (
                              <div className="text-[10px] text-[var(--chart-2)]">
                                {formatRate(d.wan.uploadBytesPerSec)}
                              </div>
                            )}
                          </TableCell>
                          <TableCell className="pr-4 text-right">
                            <div className="flex justify-end">
                              <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                            </div>
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>

              {/* Mobile compact list */}
              <div className="divide-y md:hidden">
                {topConsumers.map((d) => {
                  const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                  const totalBytes = Number(d.wan?.downloadBytes || 0) + Number(d.wan?.uploadBytes || 0)
                  const sharePct = maxConsumerBytes > 0 ? Math.round((totalBytes / maxConsumerBytes) * 100) : 0
                  return (
                    <div key={d.ipAddr || d.macAddr} className="flex items-center gap-3 px-4 py-3">
                      <Link
                        to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                        className="flex min-w-0 flex-1 items-center gap-3"
                      >
                        <div className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                          <Icon className="size-4" />
                        </div>
                        <div className="min-w-0 flex-1 space-y-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate text-sm font-medium">{d.hostname || d.ipAddr}</span>
                            <span className="shrink-0 font-mono text-xs text-foreground">
                              {formatBytes(totalBytes)}
                            </span>
                          </div>
                          <Progress value={sharePct} className="h-1" />
                          <div className="flex items-center justify-between font-mono text-[10px] text-muted-foreground">
                            <span>{d.ipAddr}{d.vlan ? ` · ${d.vlan}` : ''}</span>
                            <span>
                              ↓ {formatBytes(d.wan?.downloadBytes)} · ↑ {formatBytes(d.wan?.uploadBytes)}
                            </span>
                          </div>
                        </div>
                      </Link>
                      <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                    </div>
                  )
                })}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <EditDeviceModal
        isOpen={Boolean(editingDevice)}
        onClose={() => setEditingDevice(null)}
        device={editingDevice}
        onSaved={fetchAllData}
      />
    </div>
  )
}

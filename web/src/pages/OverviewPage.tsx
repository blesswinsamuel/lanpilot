import { useEffect, useState, useMemo, useCallback } from 'react'
import { Link } from 'react-router-dom'
import {
  Cpu,
  HardDrive,
  MemoryStick,
  Thermometer,
  Clock,
  Activity,
  ArrowDown,
  ArrowUp,
  AlertCircle,
  Pause,
  ChevronRight,
  Shield,
} from 'lucide-react'
import { AreaChart, Area, XAxis, YAxis, CartesianGrid } from 'recharts'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { DeviceQuickPolicy } from '@/components/DeviceQuickPolicy'
import { useRootOutletContext } from '@/components/RootLayout'
import { rpcClient } from '@/lib/client'
import { getPeriodRange } from '@/lib/period'
import { getDeviceCategory } from '@/lib/device-icons'
import {
  formatBytes,
  formatRate,
  formatLatency,
  formatDuration,
  formatChartTime,
  formatRelativeTime,
} from '@/lib/format'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

const trafficChartConfig = {
  download: { label: 'Download', color: '#10b981' },
  upload: { label: 'Upload', color: '#0ea5e9' },
} satisfies ChartConfig

interface ChartPoint {
  time: string
  download: number
  upload: number
}

export function OverviewPage() {
  const { overview, devices, systemHealth, period, fetchAllData } = useRootOutletContext()
  const [scope, setScope] = useState<'wan' | 'lan'>('wan')
  const [chartData, setChartData] = useState<ChartPoint[]>([])
  const [editingDevice, setEditingDevice] = useState<Device | null>(null)

  const fetchSeries = useCallback(async () => {
    try {
      const { fromUnix, toUnix, stepSeconds } = getPeriodRange(period)
      const metric = scope === 'wan' ? 'wan_traffic_bytes_rate' : 'lan_traffic_bytes_rate'
      const res = await rpcClient.queryTimeSeries({
        queries: [
          { metricName: metric, matchLabels: { direction: 'ingress' } },
          { metricName: metric, matchLabels: { direction: 'egress' } },
        ],
        fromUnix: BigInt(fromUnix),
        toUnix: BigInt(toUnix),
        stepSeconds,
      })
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
      setChartData(Array.from(map.entries()).sort(([a], [b]) => a - b).map(([, v]) => v))
    } catch (err) {
      console.error('Failed to fetch overview series:', err)
    }
  }, [period, scope])

  useEffect(() => {
    fetchSeries()
    const id = setInterval(fetchSeries, 15000)
    return () => clearInterval(id)
  }, [fetchSeries])

  const onlineDevices = useMemo(
    () => devices.filter((d) => d.status === 'active' || d.status === 'static'),
    [devices]
  )
  const unknownDevices = useMemo(
    () => onlineDevices.filter((d) => !d.isConfigured),
    [onlineDevices]
  )
  const pausedDevices = useMemo(
    () => devices.filter((d) => d.isPaused),
    [devices]
  )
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

  const memUsedBytes =
    systemHealth && systemHealth.memTotalBytes > 0n
      ? Number(systemHealth.memTotalBytes - systemHealth.memAvailBytes)
      : 0
  const memTotalBytes = Number(systemHealth?.memTotalBytes || 0)
  const memPct = memTotalBytes > 0 ? Math.round((memUsedBytes / memTotalBytes) * 100) : 0

  const diskUsedBytes =
    systemHealth && systemHealth.diskTotalBytes > 0n
      ? Number(systemHealth.diskTotalBytes - systemHealth.diskAvailBytes)
      : 0
  const diskTotalBytes = Number(systemHealth?.diskTotalBytes || 0)
  const diskPct = diskTotalBytes > 0 ? Math.round((diskUsedBytes / diskTotalBytes) * 100) : 0

  const traffic = scope === 'wan' ? overview?.wan : overview?.lan

  return (
    <div className="space-y-5">
      <div className="flex flex-col sm:flex-row sm:items-end justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Overview</h1>
          <p className="text-sm text-muted-foreground">
            {onlineDevices.length} online • {devices.length} total known &amp; discovered devices
          </p>
        </div>
        <div className="flex items-center gap-2 text-xs text-muted-foreground font-mono">
          {overview?.internetLatencySeconds ? (
            <span>WAN RTT {formatLatency(overview.internetLatencySeconds)}</span>
          ) : null}
        </div>
      </div>

      {/* Router System Health Strip */}
      <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-3">
        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>CPU Load</span>
            <Cpu className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {systemHealth ? systemHealth.load1.toFixed(2) : '--'}
          </div>
          <div className="text-[11px] text-muted-foreground font-mono">
            {systemHealth ? `${systemHealth.load5.toFixed(2)} / ${systemHealth.load15.toFixed(2)}` : '5m / 15m'}
          </div>
        </Card>

        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>Memory</span>
            <MemoryStick className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {memTotalBytes > 0 ? `${memPct}%` : '--'}
          </div>
          <div className="text-[11px] text-muted-foreground font-mono">
            {memTotalBytes > 0 ? `${formatBytes(memUsedBytes)} / ${formatBytes(memTotalBytes)}` : '--'}
          </div>
        </Card>

        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>Disk</span>
            <HardDrive className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {diskTotalBytes > 0 ? `${diskPct}%` : '--'}
          </div>
          <div className="text-[11px] text-muted-foreground font-mono">
            {diskTotalBytes > 0 ? `${formatBytes(systemHealth?.diskAvailBytes)} free` : '--'}
          </div>
        </Card>

        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>Temp</span>
            <Thermometer className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {systemHealth?.tempCelsius ? `${systemHealth.tempCelsius.toFixed(0)}°C` : '--'}
          </div>
          <div className="text-[11px] text-muted-foreground">thermal max</div>
        </Card>

        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>Uptime</span>
            <Clock className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {systemHealth?.uptimeSeconds ? formatDuration(systemHealth.uptimeSeconds) : '--'}
          </div>
          <div className="text-[11px] text-muted-foreground">router host</div>
        </Card>

        <Card className="p-3.5">
          <div className="flex items-center justify-between text-xs text-muted-foreground">
            <span>Latency</span>
            <Activity className="w-3.5 h-3.5" />
          </div>
          <div className="text-lg font-semibold font-mono mt-1">
            {formatLatency(overview?.internetLatencySeconds)}
          </div>
          <div className="text-[11px] text-muted-foreground capitalize">
            {overview?.internetStatus || 'unknown'}
          </div>
        </Card>
      </div>

      {/* Attention Callouts: Unknown Devices & Active Pauses */}
      {(unknownDevices.length > 0 || pausedDevices.length > 0) && (
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          {unknownDevices.length > 0 && (
            <Card className="border-amber-500/30">
              <CardHeader className="pb-2.5 flex flex-row items-center justify-between space-y-0">
                <div>
                  <CardTitle className="text-sm font-semibold flex items-center gap-1.5 text-amber-600 dark:text-amber-400">
                    <AlertCircle className="w-4 h-4" />
                    {unknownDevices.length} New / Unknown Device{unknownDevices.length > 1 ? 's' : ''}
                  </CardTitle>
                  <CardDescription className="text-xs">
                    Seen on LAN without an entry in devices.yaml
                  </CardDescription>
                </div>
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/devices?filter=unknown" className="gap-0.5">
                    View all <ChevronRight className="w-3 h-3" />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent className="space-y-2">
                {unknownDevices.slice(0, 4).map((d) => (
                  <div
                    key={d.macAddr || d.ipAddr}
                    className="flex items-center justify-between gap-2 p-2 border bg-muted/30"
                  >
                    <div className="min-w-0">
                      <Link
                        to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                        className="text-sm font-medium hover:underline truncate block"
                      >
                        {d.hostname || d.vendor || d.ipAddr}
                      </Link>
                      <div className="text-[11px] font-mono text-muted-foreground truncate">
                        {d.ipAddr} • {d.macAddr}
                        {d.vendor ? ` • ${d.vendor}` : ''}
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                      <Button variant="outline" size="xs" onClick={() => setEditingDevice(d)}>
                        Add
                      </Button>
                    </div>
                  </div>
                ))}
              </CardContent>
            </Card>
          )}

          {pausedDevices.length > 0 && (
            <Card>
              <CardHeader className="pb-2.5 flex flex-row items-center justify-between space-y-0">
                <div>
                  <CardTitle className="text-sm font-semibold flex items-center gap-1.5">
                    <Pause className="w-4 h-4 text-amber-500" />
                    {pausedDevices.length} Paused Device{pausedDevices.length > 1 ? 's' : ''}
                  </CardTitle>
                  <CardDescription className="text-xs">
                    Currently placed in the paused_devices nftables set
                  </CardDescription>
                </div>
                <Button variant="ghost" size="xs" asChild>
                  <Link to="/policy" className="gap-0.5">
                    Policies <ChevronRight className="w-3 h-3" />
                  </Link>
                </Button>
              </CardHeader>
              <CardContent className="space-y-2">
                {pausedDevices.slice(0, 4).map((d) => {
                  const ov = d.activeOverrides?.find((o) => o.tag === 'paused' && o.action === 'add')
                  return (
                    <div
                      key={d.macAddr || d.ipAddr}
                      className="flex items-center justify-between gap-2 p-2 border bg-muted/30"
                    >
                      <div className="min-w-0">
                        <div className="text-sm font-medium truncate">{d.hostname || d.ipAddr}</div>
                        <div className="text-[11px] font-mono text-muted-foreground">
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

      {/* Traffic Chart */}
      <Card>
        <CardHeader className="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3">
          <div>
            <CardTitle className="text-base">
              {scope === 'wan' ? 'WAN Throughput' : 'LAN Throughput'}
            </CardTitle>
            <CardDescription className="flex items-center gap-4 mt-1 font-mono text-xs">
              <span className="flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
                <ArrowDown className="w-3 h-3" />
                {formatRate(traffic?.downloadBytesPerSec)} ({formatBytes(traffic?.downloadBytes)})
              </span>
              <span className="flex items-center gap-1 text-sky-600 dark:text-sky-400">
                <ArrowUp className="w-3 h-3" />
                {formatRate(traffic?.uploadBytesPerSec)} ({formatBytes(traffic?.uploadBytes)})
              </span>
            </CardDescription>
          </div>
          <div className="flex items-center bg-muted p-0.5 border border-border/50 w-fit">
            {(['wan', 'lan'] as const).map((s) => (
              <button
                key={s}
                type="button"
                onClick={() => setScope(s)}
                className={`px-2.5 py-1 text-xs font-medium uppercase cursor-pointer ${
                  scope === s ? 'bg-background text-foreground shadow-xs' : 'text-muted-foreground hover:text-foreground'
                }`}
              >
                {s}
              </button>
            ))}
          </div>
        </CardHeader>
        <CardContent>
          {chartData.length === 0 ? (
            <div className="h-[240px] flex items-center justify-center text-sm text-muted-foreground">
              Waiting for traffic samples…
            </div>
          ) : (
            <ChartContainer config={trafficChartConfig} className="h-[240px] w-full">
              <AreaChart data={chartData} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
                <defs>
                  <linearGradient id="ovDl" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="5%" stopColor="#10b981" stopOpacity={0.28} />
                    <stop offset="95%" stopColor="#10b981" stopOpacity={0} />
                  </linearGradient>
                  <linearGradient id="ovUl" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="5%" stopColor="#0ea5e9" stopOpacity={0.25} />
                    <stop offset="95%" stopColor="#0ea5e9" stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid vertical={false} strokeDasharray="3 3" opacity={0.3} />
                <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={40} fontSize={11} />
                <YAxis
                  tickLine={false}
                  axisLine={false}
                  width={68}
                  fontSize={11}
                  tickFormatter={(v) => formatRate(Number(v))}
                />
                <ChartTooltip
                  content={
                    <ChartTooltipContent
                      formatter={(val, name) => (
                        <div className="flex items-center justify-between gap-4 w-full">
                          <span className="capitalize text-muted-foreground">{String(name)}</span>
                          <span className="font-mono font-medium">{formatRate(Number(val))}</span>
                        </div>
                      )}
                    />
                  }
                />
                <Area
                  type="monotone"
                  dataKey="download"
                  stroke="#10b981"
                  strokeWidth={2}
                  fill="url(#ovDl)"
                  isAnimationActive={false}
                />
                <Area
                  type="monotone"
                  dataKey="upload"
                  stroke="#0ea5e9"
                  strokeWidth={2}
                  fill="url(#ovUl)"
                  isAnimationActive={false}
                />
              </AreaChart>
            </ChartContainer>
          )}
        </CardContent>
      </Card>

      {/* Top Consumers */}
      <Card>
        <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-3">
          <div>
            <CardTitle className="text-base">Top WAN Consumers ({period})</CardTitle>
            <CardDescription>Highest internet bandwidth usage in the selected period</CardDescription>
          </div>
          <Button variant="ghost" size="sm" asChild>
            <Link to="/devices" className="gap-1">
              All devices <ChevronRight className="w-3.5 h-3.5" />
            </Link>
          </Button>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Device</TableHead>
                <TableHead>VLAN / Tags</TableHead>
                <TableHead className="text-right">Down</TableHead>
                <TableHead className="text-right">Up</TableHead>
                <TableHead className="text-right w-28">Policy</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {topConsumers.map((d) => {
                const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                return (
                  <TableRow key={d.ipAddr || d.macAddr}>
                    <TableCell>
                      <Link
                        to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                        className="flex items-center gap-2.5 hover:underline"
                      >
                        <Icon className="w-4 h-4 text-muted-foreground shrink-0" />
                        <div className="min-w-0">
                          <div className="font-medium text-sm truncate flex items-center gap-1.5">
                            <span>{d.hostname || d.ipAddr}</span>
                            {d.isPaused && (
                              <Badge variant="outline" className="text-[10px] py-0 px-1 border-amber-500/40 text-amber-600">
                                paused
                              </Badge>
                            )}
                          </div>
                          <div className="text-[11px] font-mono text-muted-foreground">{d.ipAddr}</div>
                        </div>
                      </Link>
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1">
                        {d.vlan && (
                          <Badge variant="secondary" className="text-[10px] py-0 px-1.5 font-mono">
                            {d.vlan}
                          </Badge>
                        )}
                        {!d.isConfigured && (
                          <Badge variant="outline" className="text-[10px] py-0 px-1.5 border-amber-500/40 text-amber-600">
                            new
                          </Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs">
                      <div>{formatBytes(d.wan?.downloadBytes)}</div>
                      {d.wan && d.wan.downloadBytesPerSec > 0 && (
                        <div className="text-[10px] text-emerald-600 dark:text-emerald-400">
                          {formatRate(d.wan.downloadBytesPerSec)}
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs">
                      <div>{formatBytes(d.wan?.uploadBytes)}</div>
                      {d.wan && d.wan.uploadBytesPerSec > 0 && (
                        <div className="text-[10px] text-sky-600 dark:text-sky-400">
                          {formatRate(d.wan.uploadBytesPerSec)}
                        </div>
                      )}
                    </TableCell>
                    <TableCell className="text-right">
                      <div className="flex justify-end">
                        <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })}
              {topConsumers.length === 0 && (
                <TableRow>
                  <TableCell colSpan={5} className="text-center text-sm text-muted-foreground py-8">
                    <Shield className="w-5 h-5 mx-auto mb-1 opacity-50" />
                    No device traffic recorded yet.
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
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

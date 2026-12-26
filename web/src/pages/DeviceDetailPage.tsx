import { useEffect, useState, useMemo, useCallback } from 'react'
import { useParams, Link } from 'react-router-dom'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  ArrowLeft,
  Copy,
  Network,
  Pencil,
  Power,
  RefreshCw,
  Shield,
  Trash2,
  Zap,
} from 'lucide-react'
import { AreaChart, Area, XAxis, YAxis, CartesianGrid } from 'recharts'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Progress } from '@/components/ui/progress'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@/components/ui/breadcrumb'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Skeleton } from '@/components/ui/skeleton'
import { StatusBadge } from '@/components/StatusBadge'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { DeviceQuickPolicy } from '@/components/DeviceQuickPolicy'
import { useRootOutletContext } from '@/components/RootLayout'
import { queryKeys, useDeviceDetailQuery } from '@/hooks/use-router-queries'
import { rpcClient } from '@/lib/client'
import { copyToClipboard, errorMessage, isDeviceOnline } from '@/lib/helpers'
import { getPeriodRange } from '@/lib/period'
import { getDeviceCategory } from '@/lib/device-icons'
import {
  formatBytes,
  formatRate,
  formatLatency,
  formatRelativeTime,
  formatDateTime,
  formatChartTime,
} from '@/lib/format'
import type {
  CheckTcpPortResponse,
  ConnectionEntry,
  LookupDnsResponse,
  PingDeviceResponse,
} from '@/gen/lanpilot/v1/lanpilot_pb'

const chartConfig = {
  download: { label: 'Download', color: 'var(--chart-1)' },
  upload: { label: 'Upload', color: 'var(--chart-2)' },
} satisfies ChartConfig

export function DeviceDetailPage() {
  const { ip } = useParams<{ ip: string }>()
  const { devices, period, isLoading, fetchAllData } = useRootOutletContext()
  const summaryDevice = useMemo(() => devices.find((d) => d.ipAddr === ip) || null, [devices, ip])
  const detailQuery = useDeviceDetailQuery(ip, period, Boolean(ip))
  const detailDevice = detailQuery.data?.ipAddr === ip ? detailQuery.data : null
  const device = detailDevice ?? summaryDevice

  const [scope, setScope] = useState<'wan' | 'lan' | 'total'>('wan')
  const [connections, setConnections] = useState<ConnectionEntry[]>([])
  const [connError, setConnError] = useState<string | null>(null)
  const [connLoading, setConnLoading] = useState(false)

  const [pingResult, setPingResult] = useState<PingDeviceResponse | null>(null)
  const [pingLoading, setPingLoading] = useState(false)
  const [tcpPort, setTcpPort] = useState('443')
  const [tcpResult, setTcpResult] = useState<CheckTcpPortResponse | null>(null)
  const [tcpLoading, setTcpLoading] = useState(false)
  const [dnsDomain, setDnsDomain] = useState('')
  const [dnsResult, setDnsResult] = useState<LookupDnsResponse | null>(null)
  const [dnsLoading, setDnsLoading] = useState(false)
  const [wolLoading, setWolLoading] = useState(false)
  const [editOpen, setEditOpen] = useState(false)
  const [overrideToDelete, setOverrideToDelete] = useState<bigint | null>(null)
  const [deletingOverride, setDeletingOverride] = useState(false)

  // Reset transient device-scoped state when navigating between /devices/:ip routes.
  useEffect(() => {
    setPingResult(null)
    setTcpResult(null)
    setDnsResult(null)
    setConnections([])
    setConnError(null)
  }, [ip])

  const handleCheckTcp = async () => {
    if (!ip) return
    const port = Number.parseInt(tcpPort, 10)
    if (!Number.isFinite(port) || port < 1 || port > 65535) {
      toast.error('Enter a valid port (1–65535)')
      return
    }
    setTcpLoading(true)
    try {
      const res = await rpcClient.checkTcpPort({ host: ip, port })
      setTcpResult(res)
    } catch (err) {
      toast.error(errorMessage(err, 'TCP check failed'))
    } finally {
      setTcpLoading(false)
    }
  }

  const handleLookupDns = async () => {
    const domain = dnsDomain.trim()
    if (!domain) return
    setDnsLoading(true)
    try {
      const res = await rpcClient.lookupDns({ domain, server: '' })
      setDnsResult(res)
    } catch (err) {
      toast.error(errorMessage(err, 'DNS lookup failed'))
    } finally {
      setDnsLoading(false)
    }
  }

  const copyValue = (label: string, val: string) => {
    void copyToClipboard(val, label)
  }

  const historyQuery = useQuery({
    queryKey: queryKeys.timeSeries(period, `dev:${scope}`, ip),
    enabled: Boolean(ip),
    placeholderData: keepPreviousData,
    queryFn: async ({ signal }) => {
      if (!ip) return []
      const { fromUnix, toUnix, stepSeconds } = getPeriodRange(period)
      const metric =
        scope === 'wan'
          ? 'device_wan_bytes_rate'
          : scope === 'lan'
          ? 'device_lan_bytes_rate'
          : 'device_traffic_bytes_rate'
      const res = await rpcClient.queryTimeSeries(
        {
          queries: [
            { metricName: metric, matchLabels: { ip, direction: 'ingress' } },
            { metricName: metric, matchLabels: { ip, direction: 'egress' } },
          ],
          fromUnix: BigInt(fromUnix),
          toUnix: BigInt(toUnix),
          stepSeconds,
        },
        { signal }
      )
      const map = new Map<number, { time: string; download: number; upload: number }>()
      for (const s of res.series || []) {
        const isDl = s.labels?.direction === 'ingress'
        for (const p of s.points || []) {
          const ts = Number(p.timestampUnix)
          const row = map.get(ts) || {
            time: formatChartTime(new Date(ts * 1000), period),
            download: 0,
            upload: 0,
          }
          if (isDl) row.download = p.value
          else row.upload = p.value
          map.set(ts, row)
        }
      }
      return Array.from(map.entries()).sort(([a], [b]) => a - b).map(([, v]) => v)
    },
  })
  const history = historyQuery.data ?? []

  const fetchConnections = useCallback(async () => {
    if (!ip) return
    setConnLoading(true)
    setConnError(null)
    try {
      const res = await rpcClient.listConnections({ ipFilter: ip, limit: 150 })
      setConnections(res.connections || [])
    } catch (err) {
      setConnError(errorMessage(err, 'Failed to read conntrack'))
    } finally {
      setConnLoading(false)
    }
  }, [ip])

  const handlePing = async () => {
    if (!ip) return
    setPingLoading(true)
    try {
      const res = await rpcClient.pingDevice({ ipAddr: ip, packetCount: 4 })
      setPingResult(res)
      if (res.isReachable) {
        toast.success(`Ping OK · avg ${formatLatency(res.avgLatencySeconds)}`)
      } else {
        toast.error(res.errorMessage || 'Device unreachable')
      }
    } catch (err: any) {
      toast.error(err?.message || 'Ping failed')
    } finally {
      setPingLoading(false)
    }
  }

  const handleWake = async () => {
    if (!device?.macAddr) return
    setWolLoading(true)
    try {
      const res = await rpcClient.wakeOnLan({
        macAddr: device.macAddr,
        ipAddr: device.ipAddr,
        interface: device.interface || '',
      })
      if (res.success) {
        toast.success(`WoL packet sent via ${res.broadcastAddr}`)
      } else {
        toast.error(res.errorMessage || 'Wake-on-LAN failed')
      }
    } catch (err: any) {
      toast.error(err?.message || 'Wake-on-LAN failed')
    } finally {
      setWolLoading(false)
    }
  }

  if (!device && (isLoading || detailQuery.isLoading)) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-6 w-48" />
        <Skeleton className="h-28 w-full" />
        <Skeleton className="h-72 w-full" />
      </div>
    )
  }

  if (!device) {
    return (
      <div className="space-y-4">
        <Button variant="ghost" size="sm" asChild>
          <Link to="/devices">
            <ArrowLeft className="size-4" /> Back to Devices
          </Link>
        </Button>
        <Card>
          <Empty className="py-12">
            <EmptyHeader>
              <EmptyTitle>Device not found</EmptyTitle>
              <EmptyDescription>
                No device with IP <span className="font-mono">{ip}</span> is currently in inventory.
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        </Card>
      </div>
    )
  }

  const { icon: Icon, label: categoryLabel } = getDeviceCategory(device.hostname, device.vendor)
  const isOnline = isDeviceOnline(device)
  const scoped = scope === 'wan' ? device.wan : scope === 'lan' ? device.lan : device.total

  const totalProtoBytes = (device.protocols || []).reduce(
    (sum, p) => sum + Number(p.traffic?.downloadBytes || 0) + Number(p.traffic?.uploadBytes || 0),
    0
  )

  return (
    <div className="space-y-5">
      <Breadcrumb>
        <BreadcrumbList>
          <BreadcrumbItem>
            <BreadcrumbLink asChild>
              <Link to="/devices">Devices</Link>
            </BreadcrumbLink>
          </BreadcrumbItem>
          <BreadcrumbSeparator />
          <BreadcrumbItem>
            <BreadcrumbPage>{device.hostname || device.ipAddr}</BreadcrumbPage>
          </BreadcrumbItem>
        </BreadcrumbList>
      </Breadcrumb>

      {/* Header */}
      <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
        <div className="flex items-start gap-3">
          <div className="flex size-11 shrink-0 items-center justify-center rounded-lg border bg-muted/60 text-foreground">
            <Icon className="size-5" />
          </div>
          <div className="min-w-0 space-y-1.5">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="text-xl font-semibold tracking-tight sm:text-2xl">
                {device.hostname || device.ipAddr}
              </h1>
              {device.isPaused ? (
                <StatusBadge tone="warn" label="Paused" />
              ) : isOnline ? (
                <StatusBadge tone="ok" label="Online" pulse />
              ) : (
                <StatusBadge tone="muted" label="Offline" />
              )}
              {!device.isConfigured && <StatusBadge tone="warn" label="Unconfigured" />}
            </div>

            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <button
                type="button"
                onClick={() => copyValue('IP address', device.ipAddr)}
                className="inline-flex items-center gap-1 rounded-sm border bg-muted/40 px-1.5 py-0.5 font-mono text-[11px] hover:bg-muted"
              >
                {device.ipAddr}
                <Copy className="size-2.5 text-muted-foreground" />
              </button>
              {device.macAddr && (
                <button
                  type="button"
                  onClick={() => copyValue('MAC address', device.macAddr)}
                  className="inline-flex items-center gap-1 rounded-sm border bg-muted/40 px-1.5 py-0.5 font-mono text-[11px] hover:bg-muted"
                >
                  {device.macAddr}
                  <Copy className="size-2.5 text-muted-foreground" />
                </button>
              )}
              {device.vlan && (
                <Badge variant="secondary" className="font-mono text-[10px]">
                  vlan:{device.vlan}
                </Badge>
              )}
              <span className="text-muted-foreground">{device.vendor || categoryLabel}</span>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <DeviceQuickPolicy device={device} onChanged={fetchAllData} />
          {device.macAddr && (
            <Button variant="outline" size="sm" onClick={handleWake} disabled={wolLoading}>
              <Power className="size-3.5" />
              {wolLoading ? 'Sending…' : 'Wake'}
            </Button>
          )}
          <Button variant="outline" size="sm" onClick={handlePing} disabled={pingLoading}>
            <Zap className="size-3.5" />
            {pingLoading ? 'Pinging…' : 'Ping'}
          </Button>
          <Button variant="outline" size="sm" onClick={() => setEditOpen(true)}>
            <Pencil className="size-3.5" />
            {device.isConfigured ? 'Edit' : 'Reserve'}
          </Button>
        </div>
      </div>

      {/* Quick KPI Strip */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-xs text-muted-foreground">WAN Down ({period})</div>
            <div className="font-mono text-base font-semibold sm:text-lg">
              {formatBytes(device.wan?.downloadBytes)}
            </div>
            <div className="font-mono text-[11px] text-[var(--chart-1)]">
              {formatRate(device.wan?.downloadBytesPerSec)}
            </div>
          </CardContent>
        </Card>
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-xs text-muted-foreground">WAN Up ({period})</div>
            <div className="font-mono text-base font-semibold sm:text-lg">
              {formatBytes(device.wan?.uploadBytes)}
            </div>
            <div className="font-mono text-[11px] text-[var(--chart-2)]">
              {formatRate(device.wan?.uploadBytesPerSec)}
            </div>
          </CardContent>
        </Card>
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-xs text-muted-foreground">LAN Local ({period})</div>
            <div className="font-mono text-base font-semibold sm:text-lg">
              {formatBytes(Number(device.lan?.downloadBytes || 0) + Number(device.lan?.uploadBytes || 0))}
            </div>
            <div className="font-mono text-[11px] text-muted-foreground">
              {device.peers?.length || 0} peer{(device.peers?.length || 0) === 1 ? '' : 's'}
            </div>
          </CardContent>
        </Card>
        <Card size="sm">
          <CardContent className="space-y-0.5">
            <div className="text-xs text-muted-foreground">Last Seen</div>
            <div className="font-mono text-base font-semibold sm:text-lg">
              {isOnline ? 'Now' : formatRelativeTime(device.lastSeenUnix)}
            </div>
            <div className="truncate font-mono text-[11px] text-muted-foreground">
              {device.interface || 'lan'}
            </div>
          </CardContent>
        </Card>
      </div>

      {/* Inline Ping Diagnostic */}
      {pingResult && (
        <Card size="sm" className={pingResult.isReachable ? 'border-[var(--status-ok)]/30' : 'border-destructive/30'}>
          <CardContent className="flex flex-wrap items-center justify-between gap-2 text-xs font-mono">
            {pingResult.isReachable ? (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                <StatusBadge tone="ok" label="Reachable" />
                <span>avg {formatLatency(pingResult.avgLatencySeconds)}</span>
                <span className="text-muted-foreground">min {formatLatency(pingResult.minLatencySeconds)}</span>
                <span className="text-muted-foreground">max {formatLatency(pingResult.maxLatencySeconds)}</span>
                <span className="text-muted-foreground">
                  loss {(pingResult.packetLossRatio * 100).toFixed(0)}%
                </span>
              </div>
            ) : (
              <span className="text-destructive">
                Ping failed: {pingResult.errorMessage || 'Host unreachable'}
              </span>
            )}
            <Button variant="ghost" size="xs" onClick={() => setPingResult(null)}>
              Dismiss
            </Button>
          </CardContent>
        </Card>
      )}

      {/* Inline Diagnostics Strip */}
      <Card size="sm">
        <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={tcpPort}
              onChange={(e) => setTcpPort(e.target.value)}
              placeholder="Port"
              className="h-7 w-20 font-mono text-xs"
              inputMode="numeric"
              aria-label="TCP port"
            />
            <Button variant="outline" size="xs" onClick={handleCheckTcp} disabled={tcpLoading}>
              {tcpLoading ? 'Checking…' : 'Check TCP'}
            </Button>
            {tcpResult && (
              <span className={tcpResult.open ? 'font-mono text-xs text-[var(--status-ok)]' : 'font-mono text-xs text-destructive'}>
                {tcpResult.open
                  ? `:${tcpResult.port} open (${formatLatency(tcpResult.latencySeconds)})`
                  : `:${tcpResult.port} closed`}
              </span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={dnsDomain}
              onChange={(e) => setDnsDomain(e.target.value)}
              placeholder={device.configHostnames?.[0] || 'Lookup domain…'}
              className="h-7 w-44 font-mono text-xs"
              aria-label="DNS lookup domain"
            />
            <Button variant="outline" size="xs" onClick={handleLookupDns} disabled={dnsLoading || !dnsDomain.trim()}>
              {dnsLoading ? 'Resolving…' : 'DNS Lookup'}
            </Button>
            {dnsResult && (
              <span className={dnsResult.ok ? 'font-mono text-xs text-[var(--status-ok)]' : 'font-mono text-xs text-destructive'}>
                {dnsResult.ok
                  ? `${dnsResult.addresses.join(', ')} (${formatLatency(dnsResult.latencySeconds)})`
                  : dnsResult.errorMessage || 'Failed'}
              </span>
            )}
          </div>
        </CardContent>
      </Card>

      <Tabs defaultValue="traffic" onValueChange={(v) => v === 'connections' && fetchConnections()}>
        <TabsList>
          <TabsTrigger value="traffic">Traffic</TabsTrigger>
          <TabsTrigger value="connections">Connections</TabsTrigger>
          <TabsTrigger value="policy">Policy &amp; Info</TabsTrigger>
        </TabsList>

        <TabsContent value="traffic" className="mt-4 space-y-4">
          <Card>
            <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
              <div className="space-y-1">
                <CardTitle>Bandwidth History ({period})</CardTitle>
                <CardDescription className="font-mono text-xs">
                  ↓ {formatBytes(scoped?.downloadBytes)} ({formatRate(scoped?.downloadBytesPerSec)}) · ↑{' '}
                  {formatBytes(scoped?.uploadBytes)} ({formatRate(scoped?.uploadBytesPerSec)})
                </CardDescription>
              </div>
              <ToggleGroup
                type="single"
                variant="outline"
                size="sm"
                spacing={0}
                value={scope}
                onValueChange={(v) => v && setScope(v as 'wan' | 'lan' | 'total')}
              >
                <ToggleGroupItem value="wan" className="h-7 px-2.5 text-[11px] uppercase">
                  WAN
                </ToggleGroupItem>
                <ToggleGroupItem value="lan" className="h-7 px-2.5 text-[11px] uppercase">
                  LAN
                </ToggleGroupItem>
                <ToggleGroupItem value="total" className="h-7 px-2.5 text-[11px] uppercase">
                  Total
                </ToggleGroupItem>
              </ToggleGroup>
            </CardHeader>
            <CardContent>
              {history.length === 0 ? (
                <div className="flex h-[240px] items-center justify-center text-sm text-muted-foreground">
                  No historical samples for this period.
                </div>
              ) : (
                <ChartContainer config={chartConfig} className="h-[240px] w-full">
                  <AreaChart data={history}>
                    <defs>
                      <linearGradient id="devDlGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="var(--chart-1)" stopOpacity={0.28} />
                        <stop offset="95%" stopColor="var(--chart-1)" stopOpacity={0.01} />
                      </linearGradient>
                      <linearGradient id="devUlGrad" x1="0" y1="0" x2="0" y2="1">
                        <stop offset="5%" stopColor="var(--chart-2)" stopOpacity={0.24} />
                        <stop offset="95%" stopColor="var(--chart-2)" stopOpacity={0.01} />
                      </linearGradient>
                    </defs>
                    <CartesianGrid vertical={false} strokeDasharray="3 3" strokeOpacity={0.4} />
                    <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={40} fontSize={10} />
                    <YAxis
                      tickLine={false}
                      axisLine={false}
                      width={64}
                      fontSize={10}
                      tickFormatter={(v) => formatRate(Number(v))}
                    />
                    <ChartTooltip
                      content={
                        <ChartTooltipContent
                          formatter={(val, name) => (
                            <div className="flex w-full items-center justify-between gap-4">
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
                      stroke="var(--chart-1)"
                      strokeWidth={1.75}
                      fill="url(#devDlGrad)"
                      isAnimationActive={false}
                    />
                    <Area
                      type="monotone"
                      dataKey="upload"
                      stroke="var(--chart-2)"
                      strokeWidth={1.75}
                      fill="url(#devUlGrad)"
                      isAnimationActive={false}
                    />
                  </AreaChart>
                </ChartContainer>
              )}
            </CardContent>
          </Card>

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle className="text-sm">Protocols</CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                {(device.protocols || []).length === 0 ? (
                  <p className="py-4 text-center text-xs text-muted-foreground">No protocol data.</p>
                ) : (
                  device.protocols.map((p) => {
                    const sum = Number(p.traffic?.downloadBytes || 0) + Number(p.traffic?.uploadBytes || 0)
                    const pct = totalProtoBytes > 0 ? Math.round((sum / totalProtoBytes) * 100) : 0
                    return (
                      <div key={p.protocol} className="space-y-1">
                        <div className="flex items-center justify-between text-xs">
                          <span className="font-mono font-medium">{p.protocol}</span>
                          <span className="font-mono text-muted-foreground">
                            ↓ {formatBytes(p.traffic?.downloadBytes)} · ↑ {formatBytes(p.traffic?.uploadBytes)}
                          </span>
                        </div>
                        <Progress value={pct} className="h-1.5" />
                      </div>
                    )
                  })
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="text-sm">LAN Peers</CardTitle>
              </CardHeader>
              <CardContent className="p-0">
                {(device.peers || []).length === 0 ? (
                  <p className="px-4 py-8 text-center text-xs text-muted-foreground">No LAN peer traffic.</p>
                ) : (
                  <div className="divide-y">
                    {device.peers.slice(0, 10).map((pr) => (
                      <Link
                        key={pr.ipAddr}
                        to={`/devices/${encodeURIComponent(pr.ipAddr)}`}
                        className="flex items-center justify-between gap-2 px-4 py-2.5 text-xs hover:bg-muted/40"
                      >
                        <div className="min-w-0">
                          <div className="truncate font-medium">{pr.hostname || pr.ipAddr}</div>
                          <div className="font-mono text-[10px] text-muted-foreground">{pr.ipAddr}</div>
                        </div>
                        <div className="shrink-0 text-right font-mono text-[11px] text-muted-foreground">
                          <div>↓ {formatBytes(pr.traffic?.downloadBytes)}</div>
                          <div>↑ {formatBytes(pr.traffic?.uploadBytes)}</div>
                        </div>
                      </Link>
                    ))}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="connections" className="mt-4">
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-2">
              <div>
                <CardTitle>Active Connections</CardTitle>
                <CardDescription>Live conntrack snapshot for {device.ipAddr}</CardDescription>
              </div>
              <Button variant="outline" size="sm" onClick={fetchConnections} disabled={connLoading}>
                <RefreshCw className={connLoading ? 'size-3.5 animate-spin' : 'size-3.5'} />
                Refresh
              </Button>
            </CardHeader>
            <CardContent className="p-0">
              {connError && <div className="px-4 pb-3 text-xs text-destructive">{connError}</div>}
              {connections.length === 0 ? (
                <Empty className="py-10">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <Network />
                    </EmptyMedia>
                    <EmptyTitle>{connLoading ? 'Loading connections…' : 'No active connections'}</EmptyTitle>
                    <EmptyDescription>Open sockets tracked by nf_conntrack appear here.</EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <>
                  <div className="hidden md:block">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead className="pl-4">Proto</TableHead>
                          <TableHead>Remote Endpoint</TableHead>
                          <TableHead>State</TableHead>
                          <TableHead className="text-right">Sent</TableHead>
                          <TableHead className="pr-4 text-right">Recv</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {connections.map((c, idx) => {
                          const isOutgoing = c.srcIp === device.ipAddr
                          const remoteIp = isOutgoing ? c.dstIp : c.srcIp
                          const remotePort = isOutgoing ? c.dstPort : c.srcPort
                          const remoteHost = isOutgoing ? c.dstHostname : c.srcHostname
                          return (
                            <TableRow key={idx}>
                              <TableCell className="pl-4">
                                <Badge variant="secondary" className="font-mono text-[10px]">
                                  {c.protocol}
                                </Badge>
                              </TableCell>
                              <TableCell className="font-mono text-xs">
                                {remoteHost
                                  ? `${remoteHost} (${remoteIp}:${remotePort})`
                                  : `${remoteIp}:${remotePort}`}
                              </TableCell>
                              <TableCell className="text-xs text-muted-foreground">{c.state || '--'}</TableCell>
                              <TableCell className="text-right font-mono text-xs">
                                {formatBytes(c.bytesSent)}
                              </TableCell>
                              <TableCell className="pr-4 text-right font-mono text-xs">
                                {formatBytes(c.bytesRecv)}
                              </TableCell>
                            </TableRow>
                          )
                        })}
                      </TableBody>
                    </Table>
                  </div>

                  <div className="divide-y md:hidden">
                    {connections.map((c, idx) => {
                      const isOutgoing = c.srcIp === device.ipAddr
                      const remoteIp = isOutgoing ? c.dstIp : c.srcIp
                      const remotePort = isOutgoing ? c.dstPort : c.srcPort
                      const remoteHost = isOutgoing ? c.dstHostname : c.srcHostname
                      return (
                        <div key={idx} className="space-y-1 px-4 py-2.5 text-xs">
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate font-mono font-medium">
                              {remoteHost || remoteIp}:{remotePort}
                            </span>
                            <Badge variant="secondary" className="font-mono text-[10px] shrink-0">
                              {c.protocol}
                            </Badge>
                          </div>
                          <div className="flex items-center justify-between font-mono text-[10px] text-muted-foreground">
                            <span>{c.state || '--'}</span>
                            <span>
                              ↑ {formatBytes(c.bytesSent)} · ↓ {formatBytes(c.bytesRecv)}
                            </span>
                          </div>
                        </div>
                      )
                    })}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="policy" className="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-sm">
                <Shield className="size-4 text-muted-foreground" />
                Effective Tags &amp; Overrides
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="space-y-1.5">
                <div className="text-xs text-muted-foreground">Effective Tags</div>
                <div className="flex flex-wrap gap-1.5">
                  {(device.effectiveTags || []).map((t) =>
                    t === 'paused' ? (
                      <StatusBadge key={t} tone="warn" label={t} className="font-mono text-xs" />
                    ) : (
                      <Badge key={t} variant="secondary" className="font-mono text-xs">
                        {t}
                      </Badge>
                    )
                  )}
                  {(!device.effectiveTags || device.effectiveTags.length === 0) && (
                    <span className="text-xs text-muted-foreground">None</span>
                  )}
                </div>
              </div>

              <div className="space-y-2">
                <div className="text-xs text-muted-foreground">Active Manual Overrides</div>
                {(device.activeOverrides || []).length === 0 ? (
                  <p className="text-xs text-muted-foreground">No active manual overrides.</p>
                ) : (
                  <div className="space-y-2">
                    {device.activeOverrides.map((ov) => (
                      <div
                        key={String(ov.id)}
                        className="flex items-center justify-between gap-2 rounded-md border bg-muted/25 p-2.5 text-xs"
                      >
                        <div className="min-w-0">
                          <div className="font-mono font-medium">
                            {ov.action} {ov.tag}
                          </div>
                          <div className="truncate text-muted-foreground">
                            {ov.expiresAtUnix > 0n
                              ? `Expires ${formatRelativeTime(ov.expiresAtUnix)}`
                              : 'Indefinite'}
                            {ov.reason ? ` · ${ov.reason}` : ''}
                          </div>
                        </div>
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          className="hover:text-destructive"
                          onClick={() => setOverrideToDelete(ov.id)}
                          aria-label="Remove override"
                          title="Remove override"
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle className="text-sm">Metadata</CardTitle>
            </CardHeader>
            <CardContent>
              <dl className="divide-y text-xs">
                {[
                  ['First Seen', formatDateTime(device.firstSeenUnix)],
                  ['Last Seen', formatDateTime(device.lastSeenUnix)],
                  ['Interface', device.interface || '--'],
                  ['DHCP Hostname', device.dhcpLease?.hostname || '--'],
                  [
                    'Lease Expires',
                    device.dhcpLease?.expireUnix ? formatRelativeTime(device.dhcpLease.expireUnix) : '--',
                  ],
                  ['Config ID', device.configId || '--'],
                ].map(([label, value]) => (
                  <div key={label} className="flex items-center justify-between gap-4 py-2.5">
                    <dt className="text-muted-foreground">{label}</dt>
                    <dd className="truncate font-mono">{value}</dd>
                  </div>
                ))}
              </dl>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      <EditDeviceModal isOpen={editOpen} onClose={() => setEditOpen(false)} device={device} onSaved={fetchAllData} />

      <ConfirmDialog
        open={overrideToDelete !== null}
        onOpenChange={(o) => !o && !deletingOverride && setOverrideToDelete(null)}
        title="Remove override?"
        description="Remove this runtime tag override and re-apply nftables sets?"
        confirmLabel="Remove"
        destructive
        loading={deletingOverride}
        onConfirm={async () => {
          if (overrideToDelete === null) return
          setDeletingOverride(true)
          try {
            await rpcClient.deleteOverride({ id: overrideToDelete })
            toast.success('Override removed')
            setOverrideToDelete(null)
            await fetchAllData()
          } catch (err) {
            toast.error(errorMessage(err, 'Failed to remove override'))
          } finally {
            setDeletingOverride(false)
          }
        }}
      />
    </div>
  )
}

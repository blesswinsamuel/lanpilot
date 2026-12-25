import { useEffect, useState, useMemo, useCallback } from 'react'
import { useParams, Link } from 'react-router-dom'
import { ArrowLeft, Power, Zap, Pencil, RefreshCw, Pause, Shield } from 'lucide-react'
import { AreaChart, Area, XAxis, YAxis, CartesianGrid } from 'recharts'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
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
  formatRelativeTime,
  formatDateTime,
  formatChartTime,
} from '@/lib/format'
import type { ConnectionEntry, PingDeviceResponse, WakeOnLanResponse } from '@/gen/lanpilot/v1/lanpilot_pb'

const chartConfig = {
  download: { label: 'Download', color: '#10b981' },
  upload: { label: 'Upload', color: '#0ea5e9' },
} satisfies ChartConfig

export function DeviceDetailPage() {
  const { ip } = useParams<{ ip: string }>()
  const { devices, period, fetchAllData } = useRootOutletContext()
  const device = useMemo(() => devices.find((d) => d.ipAddr === ip) || null, [devices, ip])

  const [scope, setScope] = useState<'wan' | 'lan' | 'total'>('wan')
  const [history, setHistory] = useState<{ time: string; download: number; upload: number }[]>([])
  const [connections, setConnections] = useState<ConnectionEntry[]>([])
  const [connError, setConnError] = useState<string | null>(null)
  const [connLoading, setConnLoading] = useState(false)

  const [pingResult, setPingResult] = useState<PingDeviceResponse | null>(null)
  const [pingLoading, setPingLoading] = useState(false)
  const [wolResult, setWolResult] = useState<WakeOnLanResponse | null>(null)
  const [wolLoading, setWolLoading] = useState(false)
  const [editOpen, setEditOpen] = useState(false)

  const fetchHistory = useCallback(async () => {
    if (!ip) return
    try {
      const { fromUnix, toUnix, stepSeconds } = getPeriodRange(period)
      const metric =
        scope === 'wan'
          ? 'device_wan_bytes_rate'
          : scope === 'lan'
          ? 'device_lan_bytes_rate'
          : 'device_traffic_bytes_rate'
      const res = await rpcClient.queryTimeSeries({
        queries: [
          { metricName: metric, matchLabels: { ip, direction: 'ingress' } },
          { metricName: metric, matchLabels: { ip, direction: 'egress' } },
        ],
        fromUnix: BigInt(fromUnix),
        toUnix: BigInt(toUnix),
        stepSeconds,
      })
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
      setHistory(Array.from(map.entries()).sort(([a], [b]) => a - b).map(([, v]) => v))
    } catch (err) {
      console.error('Failed to fetch device series:', err)
    }
  }, [ip, period, scope])

  const fetchConnections = useCallback(async () => {
    if (!ip) return
    setConnLoading(true)
    try {
      const res = await rpcClient.listConnections({ ipFilter: ip, limit: 150 })
      setConnections(res.connections || [])
      setConnError(res.errorMessage || null)
    } catch (err: any) {
      setConnError(err?.message || 'Failed to read conntrack')
    } finally {
      setConnLoading(false)
    }
  }, [ip])

  useEffect(() => {
    fetchHistory()
  }, [fetchHistory])

  const handlePing = async () => {
    if (!ip) return
    setPingLoading(true)
    try {
      const res = await rpcClient.pingDevice({ ipAddr: ip, packetCount: 4 })
      setPingResult(res)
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
      setWolResult(res)
    } finally {
      setWolLoading(false)
    }
  }

  if (!device) {
    return (
      <div className="space-y-4">
        <Button variant="ghost" size="sm" asChild>
          <Link to="/devices" className="gap-1.5">
            <ArrowLeft className="w-4 h-4" /> Back to Devices
          </Link>
        </Button>
        <Card className="p-8 text-center text-sm text-muted-foreground">
          Device <span className="font-mono">{ip}</span> not found.
        </Card>
      </div>
    )
  }

  const { icon: Icon } = getDeviceCategory(device.hostname, device.vendor)
  const isOnline = device.status === 'active' || device.status === 'static'
  const scoped = scope === 'wan' ? device.wan : scope === 'lan' ? device.lan : device.total

  return (
    <div className="space-y-5">
      <div className="flex flex-col md:flex-row md:items-start justify-between gap-4">
        <div className="flex items-start gap-3">
          <Button variant="ghost" size="icon" asChild className="mt-0.5">
            <Link to="/devices">
              <ArrowLeft className="w-4 h-4" />
            </Link>
          </Button>
          <div>
            <div className="flex items-center gap-2 flex-wrap">
              <Icon className="w-5 h-5 text-muted-foreground" />
              <h1 className="text-2xl font-semibold tracking-tight">{device.hostname || device.ipAddr}</h1>
              {device.isPaused ? (
                <Badge variant="outline" className="gap-1 border-amber-500/40 bg-amber-500/10 text-amber-600">
                  <Pause className="w-3 h-3" /> Paused
                </Badge>
              ) : isOnline ? (
                <Badge variant="outline" className="border-emerald-500/30 bg-emerald-500/10 text-emerald-600">
                  Online
                </Badge>
              ) : (
                <Badge variant="secondary">Offline</Badge>
              )}
              {!device.isConfigured && (
                <Badge variant="outline" className="border-amber-500/40 text-amber-600">
                  Unconfigured
                </Badge>
              )}
            </div>
            <div className="text-xs font-mono text-muted-foreground mt-1 flex flex-wrap gap-x-3 gap-y-0.5">
              <span>{device.ipAddr}</span>
              <span>{device.macAddr}</span>
              {device.vendor && <span>{device.vendor}</span>}
              {device.vlan && <span>vlan:{device.vlan}</span>}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <DeviceQuickPolicy device={device} onChanged={fetchAllData} />
          {device.macAddr && (
            <Button variant="outline" size="sm" onClick={handleWake} disabled={wolLoading} className="gap-1.5">
              <Power className="w-3.5 h-3.5" />
              {wolLoading ? 'Sending…' : 'Wake'}
            </Button>
          )}
          <Button variant="outline" size="sm" onClick={handlePing} disabled={pingLoading} className="gap-1.5">
            <Zap className="w-3.5 h-3.5" />
            {pingLoading ? 'Pinging…' : 'Ping'}
          </Button>
          <Button variant="outline" size="sm" onClick={() => setEditOpen(true)} className="gap-1.5">
            <Pencil className="w-3.5 h-3.5" />
            {device.isConfigured ? 'Edit' : 'Configure'}
          </Button>
        </div>
      </div>

      {(pingResult || wolResult) && (
        <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
          {pingResult && (
            <Card className="p-3 text-xs font-mono">
              {pingResult.isReachable ? (
                <span className="text-emerald-600 dark:text-emerald-400">
                  Ping OK • avg {formatLatency(pingResult.avgLatencySeconds)} • min {formatLatency(pingResult.minLatencySeconds)} • max {formatLatency(pingResult.maxLatencySeconds)} • loss {(pingResult.packetLossRatio * 100).toFixed(0)}%
                </span>
              ) : (
                <span className="text-destructive">Ping failed: {pingResult.errorMessage || 'unreachable'}</span>
              )}
            </Card>
          )}
          {wolResult && (
            <Card className="p-3 text-xs font-mono">
              {wolResult.success ? (
                <span className="text-emerald-600 dark:text-emerald-400">
                  WoL magic packet sent to {wolResult.macAddr} via {wolResult.broadcastAddr}
                </span>
              ) : (
                <span className="text-destructive">WoL failed: {wolResult.errorMessage}</span>
              )}
            </Card>
          )}
        </div>
      )}

      <Tabs defaultValue="traffic" onValueChange={(v) => v === 'connections' && fetchConnections()}>
        <TabsList>
          <TabsTrigger value="traffic">Traffic</TabsTrigger>
          <TabsTrigger value="connections">Connections</TabsTrigger>
          <TabsTrigger value="policy">Policy &amp; Info</TabsTrigger>
        </TabsList>

        <TabsContent value="traffic" className="space-y-4 mt-4">
          <Card>
            <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-3">
              <div>
                <CardTitle className="text-base">Bandwidth History ({period})</CardTitle>
                <CardDescription className="font-mono text-xs mt-0.5">
                  ↓ {formatBytes(scoped?.downloadBytes)} ({formatRate(scoped?.downloadBytesPerSec)}) • ↑ {formatBytes(scoped?.uploadBytes)} ({formatRate(scoped?.uploadBytesPerSec)})
                </CardDescription>
              </div>
              <div className="flex items-center bg-muted p-0.5 border border-border/50">
                {(['wan', 'lan', 'total'] as const).map((s) => (
                  <button
                    key={s}
                    type="button"
                    onClick={() => setScope(s)}
                    className={`px-2 py-0.5 text-xs uppercase cursor-pointer ${
                      scope === s ? 'bg-background text-foreground shadow-xs' : 'text-muted-foreground'
                    }`}
                  >
                    {s}
                  </button>
                ))}
              </div>
            </CardHeader>
            <CardContent>
              {history.length === 0 ? (
                <div className="h-[240px] flex items-center justify-center text-sm text-muted-foreground">
                  No historical samples for this period.
                </div>
              ) : (
                <ChartContainer config={chartConfig} className="h-[240px] w-full">
                  <AreaChart data={history}>
                    <CartesianGrid vertical={false} strokeDasharray="3 3" opacity={0.3} />
                    <XAxis dataKey="time" tickLine={false} axisLine={false} minTickGap={40} fontSize={11} />
                    <YAxis tickLine={false} axisLine={false} width={68} fontSize={11} tickFormatter={(v) => formatRate(Number(v))} />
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
                    <Area type="monotone" dataKey="download" stroke="#10b981" strokeWidth={2} fill="#10b981" fillOpacity={0.18} isAnimationActive={false} />
                    <Area type="monotone" dataKey="upload" stroke="#0ea5e9" strokeWidth={2} fill="#0ea5e9" fillOpacity={0.15} isAnimationActive={false} />
                  </AreaChart>
                </ChartContainer>
              )}
            </CardContent>
          </Card>

          <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="text-sm">Protocols</CardTitle>
              </CardHeader>
              <CardContent>
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Protocol</TableHead>
                      <TableHead className="text-right">Down</TableHead>
                      <TableHead className="text-right">Up</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(device.protocols || []).map((p) => (
                      <TableRow key={p.protocol}>
                        <TableCell className="font-mono text-xs">{p.protocol}</TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(p.traffic?.downloadBytes)}</TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(p.traffic?.uploadBytes)}</TableCell>
                      </TableRow>
                    ))}
                    {(!device.protocols || device.protocols.length === 0) && (
                      <TableRow>
                        <TableCell colSpan={3} className="text-center text-xs text-muted-foreground py-6">
                          No protocol data.
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle className="text-sm">LAN Peers</CardTitle>
              </CardHeader>
              <CardContent>
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Peer</TableHead>
                      <TableHead className="text-right">Down</TableHead>
                      <TableHead className="text-right">Up</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(device.peers || []).slice(0, 10).map((pr) => (
                      <TableRow key={pr.ipAddr}>
                        <TableCell className="text-xs">
                          <Link to={`/devices/${encodeURIComponent(pr.ipAddr)}`} className="hover:underline font-medium">
                            {pr.hostname || pr.ipAddr}
                          </Link>
                          <div className="font-mono text-[10px] text-muted-foreground">{pr.ipAddr}</div>
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(pr.traffic?.downloadBytes)}</TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(pr.traffic?.uploadBytes)}</TableCell>
                      </TableRow>
                    ))}
                    {(!device.peers || device.peers.length === 0) && (
                      <TableRow>
                        <TableCell colSpan={3} className="text-center text-xs text-muted-foreground py-6">
                          No LAN peer traffic.
                        </TableCell>
                      </TableRow>
                    )}
                  </TableBody>
                </Table>
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        <TabsContent value="connections" className="mt-4">
          <Card>
            <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-3">
              <div>
                <CardTitle className="text-base">Active Connections (conntrack)</CardTitle>
                <CardDescription>Live snapshot from /proc/net/nf_conntrack for {device.ipAddr}</CardDescription>
              </div>
              <Button variant="outline" size="sm" onClick={fetchConnections} disabled={connLoading} className="gap-1.5">
                <RefreshCw className={`w-3.5 h-3.5 ${connLoading ? 'animate-spin' : ''}`} />
                Refresh
              </Button>
            </CardHeader>
            <CardContent>
              {connError && <div className="text-xs text-destructive mb-3">{connError}</div>}
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Proto</TableHead>
                    <TableHead>Remote Endpoint</TableHead>
                    <TableHead>State</TableHead>
                    <TableHead className="text-right">Sent</TableHead>
                    <TableHead className="text-right">Recv</TableHead>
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
                        <TableCell className="font-mono text-xs">{c.protocol}</TableCell>
                        <TableCell className="font-mono text-xs">
                          {remoteHost ? `${remoteHost} (${remoteIp}:${remotePort})` : `${remoteIp}:${remotePort}`}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">{c.state || '--'}</TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(c.bytesSent)}</TableCell>
                        <TableCell className="text-right font-mono text-xs">{formatBytes(c.bytesRecv)}</TableCell>
                      </TableRow>
                    )
                  })}
                  {connections.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={5} className="text-center text-sm text-muted-foreground py-8">
                        {connLoading ? 'Loading connections…' : 'No active connections found.'}
                      </TableCell>
                    </TableRow>
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="policy" className="grid grid-cols-1 lg:grid-cols-2 gap-4 mt-4">
          <Card>
            <CardHeader>
              <CardTitle className="text-sm flex items-center gap-1.5">
                <Shield className="w-4 h-4" /> Effective Tags &amp; Overrides
              </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4 text-sm">
              <div>
                <div className="text-xs text-muted-foreground mb-1.5">Effective Tags (after overrides &amp; schedules)</div>
                <div className="flex flex-wrap gap-1.5">
                  {(device.effectiveTags || []).map((t) => (
                    <Badge key={t} variant={t === 'paused' ? 'destructive' : 'secondary'} className="font-mono text-xs">
                      {t}
                    </Badge>
                  ))}
                  {(!device.effectiveTags || device.effectiveTags.length === 0) && (
                    <span className="text-xs text-muted-foreground">None</span>
                  )}
                </div>
              </div>
              <div>
                <div className="text-xs text-muted-foreground mb-1.5">Active Manual Overrides</div>
                {(device.activeOverrides || []).length === 0 ? (
                  <div className="text-xs text-muted-foreground">No active manual overrides.</div>
                ) : (
                  <div className="space-y-2">
                    {device.activeOverrides.map((ov) => (
                      <div key={String(ov.id)} className="flex items-center justify-between p-2 border text-xs">
                        <div>
                          <span className="font-mono font-semibold">
                            {ov.action} {ov.tag}
                          </span>
                          <div className="text-muted-foreground">
                            {ov.expiresAtUnix > 0n ? `Expires ${formatRelativeTime(ov.expiresAtUnix)}` : 'Indefinite'}
                            {ov.reason ? ` • ${ov.reason}` : ''}
                          </div>
                        </div>
                        <Button
                          variant="ghost"
                          size="xs"
                          onClick={async () => {
                            await rpcClient.deleteOverride({ id: ov.id })
                            fetchAllData()
                          }}
                        >
                          Remove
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
              <CardTitle className="text-sm">Device Metadata</CardTitle>
            </CardHeader>
            <CardContent className="space-y-2 text-xs">
              <div className="flex justify-between py-1 border-b">
                <span className="text-muted-foreground">First Seen</span>
                <span className="font-mono">{formatDateTime(device.firstSeenUnix)}</span>
              </div>
              <div className="flex justify-between py-1 border-b">
                <span className="text-muted-foreground">Last Seen</span>
                <span className="font-mono">{formatDateTime(device.lastSeenUnix)}</span>
              </div>
              <div className="flex justify-between py-1 border-b">
                <span className="text-muted-foreground">Interface</span>
                <span className="font-mono">{device.interface || '--'}</span>
              </div>
              <div className="flex justify-between py-1 border-b">
                <span className="text-muted-foreground">DHCP Hostname</span>
                <span className="font-mono">{device.dhcpLease?.hostname || '--'}</span>
              </div>
              <div className="flex justify-between py-1 border-b">
                <span className="text-muted-foreground">Lease Expires</span>
                <span className="font-mono">
                  {device.dhcpLease?.expireUnix ? formatRelativeTime(device.dhcpLease.expireUnix) : '--'}
                </span>
              </div>
              <div className="flex justify-between py-1">
                <span className="text-muted-foreground">Configured ID</span>
                <span className="font-mono">{device.configId || '--'}</span>
              </div>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>

      <EditDeviceModal isOpen={editOpen} onClose={() => setEditOpen(false)} device={device} onSaved={fetchAllData} />
    </div>
  )
}

import { useEffect, useState, useCallback } from 'react'
import { RefreshCw, Waypoints } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { rpcClient } from '@/lib/client'
import { formatBytes, formatRelativeTime } from '@/lib/format'
import type { GetTailscaleStatusResponse } from '@/gen/lanpilot/v1/lanpilot_pb'

export function TailscalePage() {
  const [status, setStatus] = useState<GetTailscaleStatusResponse | null>(null)
  const [loading, setLoading] = useState(true)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await rpcClient.getTailscaleStatus({})
      setStatus(res)
    } catch (err) {
      console.error('Failed to load Tailscale status:', err)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight flex items-center gap-2">
            <Waypoints className="w-6 h-6" /> Tailscale
          </h1>
          <p className="text-sm text-muted-foreground">Read-only tailnet node and peer status from this router</p>
        </div>
        <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-1.5">
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          Refresh
        </Button>
      </div>

      {!status?.available ? (
        <Card className="p-8 text-center text-sm text-muted-foreground">
          {loading ? 'Querying Tailscale…' : `Tailscale unavailable: ${status?.errorMessage || 'not running'}`}
        </Card>
      ) : (
        <>
          {status.self && (
            <Card>
              <CardHeader className="pb-2">
                <div className="flex items-center justify-between">
                  <CardTitle className="text-base">{status.self.hostName}</CardTitle>
                  <Badge variant="outline" className="border-emerald-500/30 bg-emerald-500/10 text-emerald-600">
                    {status.backendState || 'Running'}
                  </Badge>
                </div>
                <CardDescription className="font-mono text-xs">{status.self.dnsName}</CardDescription>
              </CardHeader>
              <CardContent className="flex flex-wrap gap-2 text-xs font-mono">
                {status.self.tailscaleIps.map((ip) => (
                  <Badge key={ip} variant="secondary">
                    {ip}
                  </Badge>
                ))}
                {status.self.os && <Badge variant="outline">{status.self.os}</Badge>}
              </CardContent>
            </Card>
          )}

          <Card>
            <CardHeader className="pb-2">
              <CardTitle className="text-sm">Peers ({status.peers.length})</CardTitle>
            </CardHeader>
            <CardContent className="p-0">
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Node</TableHead>
                      <TableHead>Tailscale IP</TableHead>
                      <TableHead>OS</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>Relay / Path</TableHead>
                      <TableHead className="text-right">Rx / Tx</TableHead>
                      <TableHead className="text-right">Last Seen</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {status.peers.map((p) => (
                      <TableRow key={p.dnsName || p.hostName}>
                        <TableCell>
                          <div className="font-medium text-sm flex items-center gap-1.5">
                            <span>{p.hostName}</span>
                            {p.exitNode && (
                              <Badge variant="outline" className="text-[10px] py-0 px-1">
                                exit
                              </Badge>
                            )}
                          </div>
                          <div className="text-[11px] font-mono text-muted-foreground">{p.dnsName}</div>
                        </TableCell>
                        <TableCell className="font-mono text-xs">{p.tailscaleIps[0] || '--'}</TableCell>
                        <TableCell className="text-xs">{p.os || '--'}</TableCell>
                        <TableCell>
                          {p.online ? (
                            <Badge variant="outline" className="text-[11px] border-emerald-500/30 text-emerald-600">
                              Online
                            </Badge>
                          ) : (
                            <Badge variant="secondary" className="text-[11px]">
                              Offline
                            </Badge>
                          )}
                        </TableCell>
                        <TableCell className="font-mono text-xs text-muted-foreground">
                          {p.curAddr || (p.relay ? `DERP:${p.relay}` : '--')}
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs">
                          {formatBytes(p.rxBytes)} / {formatBytes(p.txBytes)}
                        </TableCell>
                        <TableCell className="text-right font-mono text-xs text-muted-foreground">
                          {p.online ? 'now' : formatRelativeTime(p.lastSeenUnix)}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </CardContent>
          </Card>
        </>
      )}
    </div>
  )
}

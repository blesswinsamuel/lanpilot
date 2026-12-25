import { RefreshCw, Waypoints } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { InlineError } from '@/components/InlineError'
import { useTailscaleQuery } from '@/hooks/use-router-queries'
import { errorMessage } from '@/lib/helpers'
import { formatBytes, formatRelativeTime } from '@/lib/format'

export function TailscalePage() {
  const tsQuery = useTailscaleQuery()
  const status = tsQuery.data ?? null
  const loading = tsQuery.isFetching

  return (
    <div className="space-y-5">
      <PageHeader
        title="Tailscale"
        description="Read-only tailnet node and peer status from this router"
        actions={
          <Button variant="outline" size="sm" onClick={() => tsQuery.refetch()} disabled={loading}>
            <RefreshCw className={loading ? 'size-3.5 animate-spin' : 'size-3.5'} />
            Refresh
          </Button>
        }
      />

      {tsQuery.isError ? (
        <InlineError
          title="Failed to query Tailscale status"
          message={errorMessage(tsQuery.error)}
          onRetry={() => tsQuery.refetch()}
        />
      ) : !status?.available ? (
        <Card>
          <Empty className="py-12">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Waypoints />
              </EmptyMedia>
              <EmptyTitle>{loading ? 'Querying Tailscale…' : 'Tailscale unavailable'}</EmptyTitle>
              <EmptyDescription>
                {loading
                  ? 'Reading local tailscaled status.'
                  : status?.errorMessage || 'tailscaled is not running on this router.'}
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        </Card>
      ) : (
        <>
          {status.self && (
            <Card>
              <CardHeader className="flex flex-row items-start justify-between gap-2">
                <div className="min-w-0">
                  <CardTitle className="truncate text-base">{status.self.hostName}</CardTitle>
                  <CardDescription className="truncate font-mono text-xs">
                    {status.self.dnsName}
                  </CardDescription>
                </div>
                <StatusBadge tone="ok" label={status.backendState || 'Running'} pulse />
              </CardHeader>
              <CardContent className="flex flex-wrap gap-1.5 font-mono text-xs">
                {status.self.tailscaleIps.map((ip) => (
                  <Badge key={ip} variant="secondary" className="font-mono text-[11px]">
                    {ip}
                  </Badge>
                ))}
                {status.self.os && (
                  <Badge variant="outline" className="font-mono text-[11px]">
                    {status.self.os}
                  </Badge>
                )}
              </CardContent>
            </Card>
          )}

          <Card>
            <CardHeader>
              <CardTitle className="text-base">Peers ({status.peers.length})</CardTitle>
            </CardHeader>
            <CardContent className="p-0">
              {status.peers.length === 0 ? (
                <p className="py-8 text-center text-sm text-muted-foreground">No tailnet peers reported.</p>
              ) : (
                <>
                  <div className="hidden md:block">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead className="pl-4">Node</TableHead>
                          <TableHead>Tailscale IP</TableHead>
                          <TableHead>OS</TableHead>
                          <TableHead>Status</TableHead>
                          <TableHead>Path</TableHead>
                          <TableHead className="text-right">Rx / Tx</TableHead>
                          <TableHead className="pr-4 text-right">Last Seen</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {status.peers.map((p) => (
                          <TableRow key={p.dnsName || p.hostName}>
                            <TableCell className="pl-4">
                              <div className="flex items-center gap-1.5 text-sm font-medium">
                                <span>{p.hostName}</span>
                                {p.exitNode && (
                                  <Badge variant="outline" className="font-mono text-[10px]">
                                    exit
                                  </Badge>
                                )}
                              </div>
                              <div className="font-mono text-[11px] text-muted-foreground">{p.dnsName}</div>
                            </TableCell>
                            <TableCell className="font-mono text-xs">{p.tailscaleIps[0] || '--'}</TableCell>
                            <TableCell className="text-xs">{p.os || '--'}</TableCell>
                            <TableCell>
                              <StatusBadge
                                tone={p.online ? 'ok' : 'muted'}
                                label={p.online ? 'Online' : 'Offline'}
                                className="text-[11px]"
                              />
                            </TableCell>
                            <TableCell className="font-mono text-xs text-muted-foreground">
                              {p.curAddr || (p.relay ? `DERP:${p.relay}` : '--')}
                            </TableCell>
                            <TableCell className="text-right font-mono text-xs">
                              {formatBytes(p.rxBytes)} / {formatBytes(p.txBytes)}
                            </TableCell>
                            <TableCell className="pr-4 text-right font-mono text-xs text-muted-foreground">
                              {p.online ? 'now' : formatRelativeTime(p.lastSeenUnix)}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </div>

                  <div className="divide-y md:hidden">
                    {status.peers.map((p) => (
                      <div key={p.dnsName || p.hostName} className="space-y-1.5 px-3.5 py-3">
                        <div className="flex items-start justify-between gap-2">
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5 text-sm font-medium">
                              <span className="truncate">{p.hostName}</span>
                              {p.exitNode && (
                                <Badge variant="outline" className="font-mono text-[10px]">
                                  exit
                                </Badge>
                              )}
                            </div>
                            <div className="truncate font-mono text-[11px] text-muted-foreground">
                              {p.tailscaleIps[0] || '--'} · {p.os || '--'}
                            </div>
                          </div>
                          <StatusBadge
                            tone={p.online ? 'ok' : 'muted'}
                            label={p.online ? 'Online' : 'Offline'}
                            className="text-[10px]"
                          />
                        </div>
                        <div className="flex items-center justify-between font-mono text-[10px] text-muted-foreground">
                          <span className="truncate">
                            {p.curAddr || (p.relay ? `DERP:${p.relay}` : '--')}
                            {!p.online && p.lastSeenUnix > 0n ? ` · ${formatRelativeTime(p.lastSeenUnix)}` : ''}
                          </span>
                          <span className="shrink-0">
                            {formatBytes(p.rxBytes)} / {formatBytes(p.txBytes)}
                          </span>
                        </div>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </>
      )}
    </div>
  )
}

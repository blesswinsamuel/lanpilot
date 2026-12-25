import { useState, useMemo } from 'react'
import { Link } from 'react-router-dom'
import { Network, RefreshCw, Search } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { InlineError } from '@/components/InlineError'
import { useRootOutletContext } from '@/components/RootLayout'
import { useConnectionsQuery } from '@/hooks/use-router-queries'
import { errorMessage } from '@/lib/helpers'
import { formatBytes } from '@/lib/format'

export function ConnectionsPage() {
  const { devices } = useRootOutletContext()
  const [protocol, setProtocol] = useState('ALL')
  const [search, setSearch] = useState('')
  const [autoRefresh, setAutoRefresh] = useState(false)

  const knownIPs = useMemo(() => new Set(devices.map((d) => d.ipAddr).filter(Boolean)), [devices])

  const connQuery = useConnectionsQuery('', protocol === 'ALL' ? '' : protocol, 250, autoRefresh)
  const connections = connQuery.data ?? []
  const loading = connQuery.isFetching

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return connections
    return connections.filter((c) =>
      [c.srcIp, c.dstIp, c.srcHostname, c.dstHostname, String(c.dstPort), c.protocol, c.state]
        .join(' ')
        .toLowerCase()
        .includes(q)
    )
  }, [connections, search])

  const renderSrc = (ip: string, hostname: string, port: number) => {
    const label = hostname || ip
    return knownIPs.has(ip) ? (
      <>
        <Link to={`/devices/${encodeURIComponent(ip)}`} className="hover:underline">
          {label}
        </Link>
        <span className="text-muted-foreground">:{port}</span>
      </>
    ) : (
      <>
        <span>{label}</span>
        <span className="text-muted-foreground">:{port}</span>
      </>
    )
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="Connections"
        description={
          <>
            On-demand snapshot from <code className="font-mono text-xs">/proc/net/nf_conntrack</code>
            {connections.length > 0 ? ` · ${filtered.length} shown` : ''}
          </>
        }
        actions={
          <>
            <div className="flex items-center gap-2 rounded-md border bg-card px-2.5 h-8">
              <Switch id="auto-ct" size="sm" checked={autoRefresh} onCheckedChange={setAutoRefresh} />
              <Label htmlFor="auto-ct" className="cursor-pointer text-xs text-muted-foreground">
                Auto 5s
              </Label>
            </div>
            <Button variant="outline" size="sm" onClick={() => connQuery.refetch()} disabled={loading}>
              <RefreshCw className={loading ? 'size-3.5 animate-spin' : 'size-3.5'} />
              Refresh
            </Button>
          </>
        }
      />

      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <div className="relative flex-1 sm:max-w-md">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Filter IP, hostname, port, state…"
            className="h-8 pl-8 text-xs"
          />
        </div>
        <Select value={protocol} onValueChange={setProtocol}>
          <SelectTrigger size="sm" aria-label="Protocol filter" className="h-8 w-full sm:w-32 text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="ALL">All Protos</SelectItem>
            <SelectItem value="TCP">TCP</SelectItem>
            <SelectItem value="UDP">UDP</SelectItem>
            <SelectItem value="ICMP">ICMP</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {connQuery.isError && (
        <InlineError
          title="Failed to read conntrack"
          message={errorMessage(connQuery.error)}
          onRetry={() => connQuery.refetch()}
        />
      )}

      <Card>
        <CardContent className="p-0">
          {filtered.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Network />
                </EmptyMedia>
                <EmptyTitle>{loading ? 'Reading conntrack…' : 'No connections found'}</EmptyTitle>
                <EmptyDescription>Active routed flows appear here on refresh.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Proto</TableHead>
                      <TableHead>Source</TableHead>
                      <TableHead>Destination</TableHead>
                      <TableHead>State</TableHead>
                      <TableHead className="text-right">Sent</TableHead>
                      <TableHead className="pr-4 text-right">Recv</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((c) => {
                      const key = `${c.protocol}-${c.srcIp}:${c.srcPort}-${c.dstIp}:${c.dstPort}`
                      return (
                        <TableRow key={key}>
                          <TableCell className="pl-4">
                            <Badge variant="secondary" className="font-mono text-[10px]">
                              {c.protocol}
                            </Badge>
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            {renderSrc(c.srcIp, c.srcHostname, c.srcPort)}
                          </TableCell>
                          <TableCell className="font-mono text-xs">
                            {c.dstHostname ? `${c.dstHostname} (${c.dstIp})` : c.dstIp}
                            <span className="text-muted-foreground">:{c.dstPort}</span>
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
                {filtered.map((c) => {
                  const key = `${c.protocol}-${c.srcIp}:${c.srcPort}-${c.dstIp}:${c.dstPort}`
                  return (
                    <div key={key} className="space-y-1 px-3.5 py-2.5 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate font-mono font-medium">
                          {renderSrc(c.srcIp, c.srcHostname, c.srcPort)}
                        </span>
                        <Badge variant="secondary" className="shrink-0 font-mono text-[10px]">
                          {c.protocol}
                        </Badge>
                      </div>
                      <div className="truncate font-mono text-[11px] text-muted-foreground">
                        → {c.dstHostname || c.dstIp}:{c.dstPort}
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
    </div>
  )
}

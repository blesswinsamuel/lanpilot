import { useEffect, useState, useCallback, useMemo } from 'react'
import { Link } from 'react-router-dom'
import { Network, RefreshCw, Search } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { rpcClient } from '@/lib/client'
import { formatBytes } from '@/lib/format'
import type { ConnectionEntry } from '@/gen/lanpilot/v1/lanpilot_pb'

export function ConnectionsPage() {
  const [connections, setConnections] = useState<ConnectionEntry[]>([])
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [protocol, setProtocol] = useState('ALL')
  const [search, setSearch] = useState('')
  const [autoRefresh, setAutoRefresh] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await rpcClient.listConnections({
        protocol: protocol === 'ALL' ? '' : protocol,
        limit: 250,
      })
      setConnections(res.connections || [])
      setErrorMsg(res.errorMessage || null)
    } catch (err: any) {
      setErrorMsg(err?.message || 'Failed to query conntrack')
    } finally {
      setLoading(false)
    }
  }, [protocol])

  useEffect(() => {
    load()
  }, [load])

  useEffect(() => {
    if (!autoRefresh) return
    const id = setInterval(load, 5000)
    return () => clearInterval(id)
  }, [autoRefresh, load])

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
            <Button variant="outline" size="sm" onClick={load} disabled={loading}>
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
          <SelectTrigger size="sm" className="h-8 w-full sm:w-32 text-xs">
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

      {errorMsg && (
        <Alert variant="destructive">
          <AlertDescription>{errorMsg}</AlertDescription>
        </Alert>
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
                    {filtered.map((c, idx) => (
                      <TableRow key={idx}>
                        <TableCell className="pl-4">
                          <Badge variant="secondary" className="font-mono text-[10px]">
                            {c.protocol}
                          </Badge>
                        </TableCell>
                        <TableCell className="font-mono text-xs">
                          <Link
                            to={`/devices/${encodeURIComponent(c.srcIp)}`}
                            className="hover:underline"
                          >
                            {c.srcHostname || c.srcIp}
                          </Link>
                          <span className="text-muted-foreground">:{c.srcPort}</span>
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
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {filtered.map((c, idx) => (
                  <div key={idx} className="space-y-1 px-3.5 py-2.5 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <Link
                        to={`/devices/${encodeURIComponent(c.srcIp)}`}
                        className="truncate font-mono font-medium hover:underline"
                      >
                        {c.srcHostname || c.srcIp}:{c.srcPort}
                      </Link>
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
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

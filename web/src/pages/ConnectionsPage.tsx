import { useEffect, useState, useCallback, useMemo } from 'react'
import { Link } from 'react-router-dom'
import { Search, RefreshCw } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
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
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Active Connections</h1>
          <p className="text-sm text-muted-foreground">
            On-demand snapshot from <code className="font-mono text-xs">/proc/net/nf_conntrack</code> (not stored in SQLite)
          </p>
        </div>
        <div className="flex items-center gap-3">
          <div className="flex items-center gap-2">
            <Switch id="auto-ct" checked={autoRefresh} onCheckedChange={setAutoRefresh} />
            <Label htmlFor="auto-ct" className="text-xs text-muted-foreground">
              Auto (5s)
            </Label>
          </div>
          <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-1.5">
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            Refresh
          </Button>
        </div>
      </div>

      <div className="flex flex-col sm:flex-row gap-2">
        <Select value={protocol} onValueChange={setProtocol}>
          <SelectTrigger className="w-32 h-8 text-xs">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="ALL">All Protos</SelectItem>
            <SelectItem value="TCP">TCP</SelectItem>
            <SelectItem value="UDP">UDP</SelectItem>
            <SelectItem value="ICMP">ICMP</SelectItem>
          </SelectContent>
        </Select>
        <div className="relative flex-1 max-w-sm">
          <Search className="w-3.5 h-3.5 text-muted-foreground absolute left-2.5 top-2.5" />
          <Input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Filter by IP, hostname, port, state…"
            className="pl-8 h-8 text-xs"
          />
        </div>
      </div>

      {errorMsg && (
        <div className="p-3 bg-destructive/10 border border-destructive/20 text-destructive text-xs">
          {errorMsg}
        </div>
      )}

      <Card>
        <CardContent className="p-0">
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Proto</TableHead>
                  <TableHead>Source</TableHead>
                  <TableHead>Destination</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead className="text-right">Sent</TableHead>
                  <TableHead className="text-right">Recv</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.map((c, idx) => (
                  <TableRow key={idx}>
                    <TableCell>
                      <Badge variant="secondary" className="font-mono text-[10px]">
                        {c.protocol}
                      </Badge>
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      <Link to={`/devices/${encodeURIComponent(c.srcIp)}`} className="hover:underline">
                        {c.srcHostname ? `${c.srcHostname}` : c.srcIp}
                      </Link>
                      <span className="text-muted-foreground">:{c.srcPort}</span>
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {c.dstHostname ? `${c.dstHostname} (${c.dstIp})` : c.dstIp}
                      <span className="text-muted-foreground">:{c.dstPort}</span>
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">{c.state || '--'}</TableCell>
                    <TableCell className="text-right font-mono text-xs">{formatBytes(c.bytesSent)}</TableCell>
                    <TableCell className="text-right font-mono text-xs">{formatBytes(c.bytesRecv)}</TableCell>
                  </TableRow>
                ))}
                {filtered.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={6} className="text-center text-sm text-muted-foreground py-10">
                      {loading ? 'Loading connections…' : 'No connections found.'}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}

import { useEffect, useState, useCallback, useMemo } from 'react'
import { RefreshCw, ScrollText, Search } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { rpcClient } from '@/lib/client'
import { formatDateTime } from '@/lib/format'
import type { AuditEntry } from '@/gen/lanpilot/v1/lanpilot_pb'

export function AuditLogPage() {
  const [entries, setEntries] = useState<AuditEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [search, setSearch] = useState('')

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await rpcClient.listAuditLog({ limit: 200 })
      setEntries(res.entries || [])
    } catch (err) {
      console.error('Failed to load audit log:', err)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return entries
    return entries.filter((e) =>
      [e.actor, e.action, e.target, e.details].join(' ').toLowerCase().includes(q)
    )
  }, [entries, search])

  return (
    <div className="space-y-5">
      <PageHeader
        title="Audit Log"
        description="Control-plane changes, overrides, schedules, Wake-on-LAN, and reloads"
        actions={
          <Button variant="outline" size="sm" onClick={load} disabled={loading}>
            <RefreshCw className={loading ? 'size-3.5 animate-spin' : 'size-3.5'} />
            Refresh
          </Button>
        }
      />

      <div className="relative max-w-md">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Filter actor, action, target, details…"
          className="h-8 pl-8 text-xs"
        />
      </div>

      <Card>
        <CardContent className="p-0">
          {filtered.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ScrollText />
                </EmptyMedia>
                <EmptyTitle>{loading ? 'Loading audit log…' : 'No audit events'}</EmptyTitle>
                <EmptyDescription>Actions performed in LAN Pilot are recorded here.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="w-44 pl-4">Time</TableHead>
                      <TableHead className="w-24">Actor</TableHead>
                      <TableHead className="w-40">Action</TableHead>
                      <TableHead>Target</TableHead>
                      <TableHead className="pr-4">Details</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((e) => (
                      <TableRow key={String(e.id)}>
                        <TableCell className="pl-4 whitespace-nowrap font-mono text-xs text-muted-foreground">
                          {formatDateTime(e.timestampUnix)}
                        </TableCell>
                        <TableCell className="text-xs">{e.actor}</TableCell>
                        <TableCell>
                          <Badge variant="outline" className="font-mono text-[11px]">
                            {e.action}
                          </Badge>
                        </TableCell>
                        <TableCell className="font-mono text-xs">{e.target}</TableCell>
                        <TableCell className="pr-4 text-xs text-muted-foreground">{e.details}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {filtered.map((e) => (
                  <div key={String(e.id)} className="space-y-1 px-3.5 py-3 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <Badge variant="outline" className="font-mono text-[10px]">
                        {e.action}
                      </Badge>
                      <span className="font-mono text-[10px] text-muted-foreground">
                        {formatDateTime(e.timestampUnix)}
                      </span>
                    </div>
                    <div className="font-mono text-[11px] font-medium">{e.target}</div>
                    {e.details && <div className="text-[11px] text-muted-foreground">{e.details}</div>}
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

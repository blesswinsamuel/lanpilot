import { useEffect, useState, useCallback } from 'react'
import { RefreshCw, ScrollText } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { rpcClient } from '@/lib/client'
import { formatDateTime } from '@/lib/format'
import type { AuditEntry } from '@/gen/lanpilot/v1/lanpilot_pb'

export function AuditLogPage() {
  const [entries, setEntries] = useState<AuditEntry[]>([])
  const [loading, setLoading] = useState(true)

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

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight flex items-center gap-2">
            <ScrollText className="w-6 h-6" /> Audit Log
          </h1>
          <p className="text-sm text-muted-foreground">History of device changes, overrides, schedules, Wake-on-LAN, and reloads</p>
        </div>
        <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-1.5">
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          Refresh
        </Button>
      </div>

      <Card>
        <CardContent className="p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-44">Time</TableHead>
                <TableHead className="w-24">Actor</TableHead>
                <TableHead className="w-40">Action</TableHead>
                <TableHead>Target</TableHead>
                <TableHead>Details</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map((e) => (
                <TableRow key={String(e.id)}>
                  <TableCell className="font-mono text-xs whitespace-nowrap">{formatDateTime(e.timestampUnix)}</TableCell>
                  <TableCell className="text-xs">{e.actor}</TableCell>
                  <TableCell>
                    <Badge variant="outline" className="font-mono text-[11px]">
                      {e.action}
                    </Badge>
                  </TableCell>
                  <TableCell className="font-mono text-xs">{e.target}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">{e.details}</TableCell>
                </TableRow>
              ))}
              {entries.length === 0 && (
                <TableRow>
                  <TableCell colSpan={5} className="text-center text-sm text-muted-foreground py-10">
                    {loading ? 'Loading audit log…' : 'No audit events recorded yet.'}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
    </div>
  )
}

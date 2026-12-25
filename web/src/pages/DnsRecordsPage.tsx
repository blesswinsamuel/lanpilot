import { useState, useMemo } from 'react'
import { toast } from 'sonner'
import { Pencil, Plus, RefreshCw, Search, Server, Trash2 } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InlineError } from '@/components/InlineError'
import { EditDnsRecordModal } from '@/components/EditDnsRecordModal'
import { useDnsRecordsQuery } from '@/hooks/use-router-queries'
import { rpcClient } from '@/lib/client'
import { errorMessage } from '@/lib/helpers'
import type { ConfigDnsRecord } from '@/gen/lanpilot/v1/lanpilot_pb'

export function DnsRecordsPage() {
  const dnsQuery = useDnsRecordsQuery()
  const records = dnsQuery.data ?? []
  const loading = dnsQuery.isFetching
  const [search, setSearch] = useState('')
  const [modalOpen, setModalOpen] = useState(false)
  const [selectedRecord, setSelectedRecord] = useState<ConfigDnsRecord | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ConfigDnsRecord | null>(null)
  const [deleting, setDeleting] = useState(false)

  const fetchRecords = () => {
    dnsQuery.refetch()
  }

  const filtered = useMemo(() => {
    if (!search.trim()) return records
    const q = search.toLowerCase()
    return records.filter(
      (r) =>
        r.name.toLowerCase().includes(q) ||
        r.ip.toLowerCase().includes(q) ||
        r.aliases.some((a) => a.toLowerCase().includes(q))
    )
  }, [records, search])

  const confirmDelete = async () => {
    if (!deleteTarget) return
    setDeleting(true)
    try {
      await rpcClient.deleteConfigDnsRecord({ name: deleteTarget.name })
      toast.success(`Deleted DNS record "${deleteTarget.name}"`)
      setDeleteTarget(null)
      await fetchRecords()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to delete DNS record'))
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="DNS Records"
        description={
          <>
            Static host entries and wildcard aliases managed in{' '}
            <code className="font-mono text-xs">devices.yaml</code>
          </>
        }
        actions={
          <>
            <Button variant="outline" size="sm" onClick={fetchRecords} disabled={loading}>
              <RefreshCw className={loading ? 'size-3.5 animate-spin' : 'size-3.5'} />
              Refresh
            </Button>
            <Button
              size="sm"
              onClick={() => {
                setSelectedRecord(null)
                setModalOpen(true)
              }}
            >
              <Plus className="size-4" />
              Add Record
            </Button>
          </>
        }
      />

      <div className="relative max-w-md">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <Input
          placeholder="Search hostname, IP, alias…"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          className="h-8 pl-8 text-xs"
        />
      </div>

      {dnsQuery.isError && (
        <InlineError
          title="Failed to load DNS records"
          message={errorMessage(dnsQuery.error)}
          onRetry={fetchRecords}
        />
      )}

      <Card>
        <CardContent className="p-0">
          {filtered.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Server />
                </EmptyMedia>
                <EmptyTitle>{records.length === 0 ? 'No DNS records yet' : 'No matching records'}</EmptyTitle>
                <EmptyDescription>
                  {records.length === 0
                    ? 'Add static host records to resolve local services via dnsmasq.'
                    : 'Try clearing or broadening your search term.'}
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Host Name</TableHead>
                      <TableHead>Target IP</TableHead>
                      <TableHead>Aliases / FQDNs</TableHead>
                      <TableHead className="w-24 pr-4 text-right">Actions</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((rec) => (
                      <TableRow key={rec.name}>
                        <TableCell className="pl-4 font-mono text-sm font-medium">{rec.name}</TableCell>
                        <TableCell className="font-mono text-xs">{rec.ip}</TableCell>
                        <TableCell>
                          <div className="flex flex-wrap gap-1">
                            {rec.aliases.length === 0 ? (
                              <span className="text-xs text-muted-foreground">—</span>
                            ) : (
                              rec.aliases.map((alias) => (
                                <Badge key={alias} variant="secondary" className="font-mono text-[11px]">
                                  {alias}
                                </Badge>
                              ))
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="pr-4 text-right">
                          <div className="flex items-center justify-end gap-1">
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              onClick={() => {
                                setSelectedRecord(rec)
                                setModalOpen(true)
                              }}
                              title="Edit record"
                            >
                              <Pencil className="size-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              className="hover:text-destructive"
                              onClick={() => setDeleteTarget(rec)}
                              title="Delete record"
                            >
                              <Trash2 className="size-3.5" />
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {filtered.map((rec) => (
                  <div key={rec.name} className="space-y-2 px-3.5 py-3">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="truncate font-mono text-sm font-medium">{rec.name}</div>
                        <div className="font-mono text-[11px] text-muted-foreground">{rec.ip}</div>
                      </div>
                      <div className="flex shrink-0 items-center gap-1">
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          onClick={() => {
                            setSelectedRecord(rec)
                            setModalOpen(true)
                          }}
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon-xs"
                          className="hover:text-destructive"
                          onClick={() => setDeleteTarget(rec)}
                        >
                          <Trash2 className="size-3.5" />
                        </Button>
                      </div>
                    </div>
                    {rec.aliases.length > 0 && (
                      <div className="flex flex-wrap gap-1">
                        {rec.aliases.map((alias) => (
                          <Badge key={alias} variant="secondary" className="font-mono text-[10px]">
                            {alias}
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <EditDnsRecordModal
        isOpen={modalOpen}
        onClose={() => setModalOpen(false)}
        record={selectedRecord}
        onSaved={fetchRecords}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(o) => !o && setDeleteTarget(null)}
        title="Delete DNS record?"
        description={`Remove "${deleteTarget?.name}" (${deleteTarget?.ip}) from devices.yaml and reload dnsmasq?`}
        confirmLabel="Delete"
        destructive
        loading={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  )
}

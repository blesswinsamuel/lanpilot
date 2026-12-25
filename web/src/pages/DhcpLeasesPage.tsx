import { useState, useMemo } from 'react'
import { create } from '@bufbuild/protobuf'
import { FileText, Plus, RefreshCw, Search } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { InlineError } from '@/components/InlineError'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { useRootOutletContext } from '@/components/RootLayout'
import { useDhcpLeasesQuery } from '@/hooks/use-router-queries'
import { errorMessage } from '@/lib/helpers'
import { formatRelativeTime } from '@/lib/format'
import { DeviceSchema, type DhcpLeaseEntry, type Device } from '@/gen/lanpilot/v1/lanpilot_pb'

export function DhcpLeasesPage() {
  const { fetchAllData } = useRootOutletContext()
  const leasesQuery = useDhcpLeasesQuery()
  const leases = leasesQuery.data ?? []
  const loading = leasesQuery.isFetching
  const [search, setSearch] = useState('')
  const [onlyDynamic, setOnlyDynamic] = useState(false)
  const [promoteDevice, setPromoteDevice] = useState<Device | null>(null)

  const load = () => {
    leasesQuery.refetch()
  }

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return leases
      .filter((l) => (!onlyDynamic || !l.isConfigured))
      .filter((l) => {
        if (!q) return true
        return [l.ipAddr, l.macAddr, l.hostname, l.configName, l.vendor, l.vlan]
          .join(' ')
          .toLowerCase()
          .includes(q)
      })
      .sort((a, b) => {
        if (a.isConfigured !== b.isConfigured) return a.isConfigured ? 1 : -1
        return a.ipAddr.localeCompare(b.ipAddr, undefined, { numeric: true })
      })
  }, [leases, search, onlyDynamic])

  const handlePromote = (l: DhcpLeaseEntry) => {
    setPromoteDevice(
      create(DeviceSchema, {
        ipAddr: l.ipAddr,
        macAddr: l.macAddr,
        hostname: l.hostname,
        vendor: l.vendor,
        vlan: l.vlan,
        isConfigured: false,
      })
    )
  }

  const dynamicCount = useMemo(() => leases.filter((l) => !l.isConfigured).length, [leases])

  return (
    <div className="space-y-5">
      <PageHeader
        title="DHCP Leases"
        description={`${leases.length} active dnsmasq leases · ${dynamicCount} dynamic`}
        actions={
          <>
            <Button
              variant={onlyDynamic ? 'default' : 'outline'}
              size="sm"
              onClick={() => setOnlyDynamic((v) => !v)}
            >
              Dynamic only ({dynamicCount})
            </Button>
            <Button variant="outline" size="sm" onClick={load} disabled={loading}>
              <RefreshCw className={loading ? 'size-3.5 animate-spin' : 'size-3.5'} />
              Refresh
            </Button>
          </>
        }
      />

      <div className="relative max-w-md">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search IP, MAC, hostname, vendor…"
          className="h-8 pl-8 text-xs"
        />
      </div>

      {leasesQuery.isError && (
        <InlineError
          title="Failed to load DHCP leases"
          message={errorMessage(leasesQuery.error)}
          onRetry={load}
        />
      )}

      <Card>
        <CardContent className="p-0">
          {filtered.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <FileText />
                </EmptyMedia>
                <EmptyTitle>{loading ? 'Loading leases…' : 'No DHCP leases found'}</EmptyTitle>
                <EmptyDescription>Active dnsmasq assignments appear here.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">IP Address</TableHead>
                      <TableHead>MAC / Vendor</TableHead>
                      <TableHead>Hostname</TableHead>
                      <TableHead>Type</TableHead>
                      <TableHead>Expires</TableHead>
                      <TableHead className="pr-4 text-right">Action</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((l) => (
                      <TableRow key={`${l.macAddr}-${l.ipAddr}`}>
                        <TableCell className="pl-4 font-mono text-xs">{l.ipAddr}</TableCell>
                        <TableCell>
                          <div className="font-mono text-xs">{l.macAddr}</div>
                          {l.vendor && <div className="text-[11px] text-muted-foreground">{l.vendor}</div>}
                        </TableCell>
                        <TableCell className="text-sm">
                          <span className="inline-flex items-center gap-2">
                            <span>{l.configName || l.hostname || '—'}</span>
                            {l.vlan && (
                              <Badge variant="secondary" className="font-mono text-[10px]">
                                {l.vlan}
                              </Badge>
                            )}
                          </span>
                        </TableCell>
                        <TableCell>
                          {l.isConfigured ? (
                            <StatusBadge tone="ok" label="Static" className="text-[11px]" />
                          ) : (
                            <StatusBadge tone="warn" label="Dynamic" className="text-[11px]" />
                          )}
                        </TableCell>
                        <TableCell className="font-mono text-xs text-muted-foreground">
                          {l.expireUnix > 0n ? formatRelativeTime(l.expireUnix) : 'Never'}
                        </TableCell>
                        <TableCell className="pr-4 text-right">
                          {!l.isConfigured && (
                            <Button variant="outline" size="xs" onClick={() => handlePromote(l)}>
                              <Plus className="size-3" /> Reserve
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {filtered.map((l) => (
                  <div key={`${l.macAddr}-${l.ipAddr}`} className="space-y-2 px-3.5 py-3">
                    <div className="flex items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="truncate text-sm font-medium">
                          {l.configName || l.hostname || l.ipAddr}
                        </div>
                        <div className="truncate font-mono text-[11px] text-muted-foreground">
                          {l.ipAddr} · {l.macAddr}
                        </div>
                      </div>
                      {l.isConfigured ? (
                        <StatusBadge tone="ok" label="Static" className="text-[10px]" />
                      ) : (
                        <StatusBadge tone="warn" label="Dynamic" className="text-[10px]" />
                      )}
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-1.5 font-mono text-[10px] text-muted-foreground">
                        {l.vlan && (
                          <Badge variant="secondary" className="font-mono text-[10px]">
                            {l.vlan}
                          </Badge>
                        )}
                        <span>{l.expireUnix > 0n ? `Exp ${formatRelativeTime(l.expireUnix)}` : 'Never'}</span>
                      </div>
                      {!l.isConfigured && (
                        <Button variant="outline" size="xs" onClick={() => handlePromote(l)}>
                          <Plus className="size-3" /> Reserve
                        </Button>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <EditDeviceModal
        isOpen={Boolean(promoteDevice)}
        onClose={() => setPromoteDevice(null)}
        device={promoteDevice}
        onSaved={() => {
          load()
          fetchAllData()
        }}
      />
    </div>
  )
}

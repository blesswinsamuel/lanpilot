import { useEffect, useState, useCallback, useMemo } from 'react'
import { Search, RefreshCw, Plus } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { useRootOutletContext } from '@/components/RootLayout'
import { rpcClient } from '@/lib/client'
import { formatRelativeTime } from '@/lib/format'
import type { DhcpLeaseEntry, Device } from '@/gen/lanpilot/v1/lanpilot_pb'
import { create } from '@bufbuild/protobuf'
import { DeviceSchema } from '@/gen/lanpilot/v1/lanpilot_pb'

export function DhcpLeasesPage() {
  const { fetchAllData } = useRootOutletContext()
  const [leases, setLeases] = useState<DhcpLeaseEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [search, setSearch] = useState('')
  const [onlyDynamic, setOnlyDynamic] = useState(false)
  const [promoteDevice, setPromoteDevice] = useState<Device | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await rpcClient.listDhcpLeases({})
      setLeases(res.leases || [])
    } catch (err) {
      console.error('Failed to load DHCP leases:', err)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return leases
      .filter((l) => (!onlyDynamic || !l.isConfigured))
      .filter((l) => {
        if (!q) return true
        return [l.ipAddr, l.macAddr, l.hostname, l.configName, l.vendor, l.vlan].join(' ').toLowerCase().includes(q)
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
        isConfigured: false,
      })
    )
  }

  const dynamicCount = leases.filter((l) => !l.isConfigured).length

  return (
    <div className="space-y-5">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">DHCP Leases</h1>
          <p className="text-sm text-muted-foreground">
            {leases.length} active dnsmasq leases • {dynamicCount} dynamic / unconfigured
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            variant={onlyDynamic ? 'default' : 'outline'}
            size="sm"
            onClick={() => setOnlyDynamic((v) => !v)}
          >
            Dynamic only ({dynamicCount})
          </Button>
          <Button variant="outline" size="sm" onClick={load} disabled={loading} className="gap-1.5">
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            Refresh
          </Button>
        </div>
      </div>

      <div className="relative max-w-sm">
        <Search className="w-3.5 h-3.5 text-muted-foreground absolute left-2.5 top-2.5" />
        <Input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search IP, MAC, hostname, vendor…"
          className="pl-8 h-8 text-xs"
        />
      </div>

      <Card>
        <CardContent className="p-0">
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>IP Address</TableHead>
                  <TableHead>MAC / Vendor</TableHead>
                  <TableHead>Hostname</TableHead>
                  <TableHead>Type</TableHead>
                  <TableHead>Expires</TableHead>
                  <TableHead className="text-right">Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.map((l) => (
                  <TableRow key={`${l.macAddr}-${l.ipAddr}`}>
                    <TableCell className="font-mono text-xs">{l.ipAddr}</TableCell>
                    <TableCell>
                      <div className="font-mono text-xs">{l.macAddr}</div>
                      {l.vendor && <div className="text-[11px] text-muted-foreground">{l.vendor}</div>}
                    </TableCell>
                    <TableCell className="text-sm">
                      {l.configName || l.hostname || <span className="text-muted-foreground">—</span>}
                      {l.vlan && (
                        <Badge variant="secondary" className="ml-2 text-[10px] py-0 px-1.5 font-mono">
                          {l.vlan}
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell>
                      {l.isConfigured ? (
                        <Badge variant="outline" className="text-[11px] border-emerald-500/30 text-emerald-600">
                          Static
                        </Badge>
                      ) : (
                        <Badge variant="outline" className="text-[11px] border-amber-500/40 text-amber-600">
                          Dynamic
                        </Badge>
                      )}
                    </TableCell>
                    <TableCell className="font-mono text-xs text-muted-foreground">
                      {l.expireUnix > 0n ? formatRelativeTime(l.expireUnix) : 'Never'}
                    </TableCell>
                    <TableCell className="text-right">
                      {!l.isConfigured && (
                        <Button variant="outline" size="xs" onClick={() => handlePromote(l)} className="gap-1">
                          <Plus className="w-3 h-3" /> Make Static
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
                {filtered.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={6} className="text-center text-sm text-muted-foreground py-10">
                      {loading ? 'Loading leases…' : 'No DHCP leases found.'}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>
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

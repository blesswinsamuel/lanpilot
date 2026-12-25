import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { Laptop, Pencil, Plus, Power, Search } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { DeviceQuickPolicy } from '@/components/DeviceQuickPolicy'
import { useRootOutletContext } from '@/components/RootLayout'
import { useDnsRecordsQuery } from '@/hooks/use-router-queries'
import { rpcClient } from '@/lib/client'
import { errorMessage, isDeviceOnline } from '@/lib/helpers'
import { getDeviceCategory, isLocallyAdministeredMac } from '@/lib/device-icons'
import { formatBytes, formatRate, formatRelativeTime } from '@/lib/format'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

type FilterTab = 'all' | 'online' | 'unknown' | 'paused' | 'configured' | 'offline'
type SortKey = 'traffic' | 'name' | 'ip' | 'lastSeen'
const VALID_TABS: FilterTab[] = ['all', 'online', 'unknown', 'paused', 'configured', 'offline']

export function DevicesPage() {
  const { devices, fetchAllData, period } = useRootOutletContext()
  const dnsQuery = useDnsRecordsQuery()
  const [searchParams, setSearchParams] = useSearchParams()
  const rawTab = searchParams.get('filter') as FilterTab | null
  const tab: FilterTab = rawTab && VALID_TABS.includes(rawTab) ? rawTab : 'all'
  const [vlanFilter, setVlanFilter] = useState<string>('all')
  const [sortBy, setSortBy] = useState<SortKey>('traffic')
  const [search, setSearch] = useState('')
  const [modalOpen, setModalOpen] = useState(false)
  const [editingDevice, setEditingDevice] = useState<Device | null>(null)
  const [wakingMac, setWakingMac] = useState<string | null>(null)
  const wakeTimerRef = useRef<number | null>(null)

  useEffect(() => {
    return () => {
      if (wakeTimerRef.current !== null) window.clearTimeout(wakeTimerRef.current)
    }
  }, [])

  const handleTabChange = (v: string) => {
    const next = VALID_TABS.includes(v as FilterTab) ? (v as FilterTab) : 'all'
    setSearchParams(
      (prev) => {
        const p = new URLSearchParams(prev)
        if (next === 'all') p.delete('filter')
        else p.set('filter', next)
        return p
      },
      { replace: true }
    )
  }

  const dnsByIp = useMemo(() => {
    const map = new Map<string, { names: string[]; searchTerms: string[] }>()
    for (const rec of dnsQuery.data ?? []) {
      if (!rec.ip || !rec.name) continue
      let entry = map.get(rec.ip)
      if (!entry) {
        entry = { names: [], searchTerms: [] }
        map.set(rec.ip, entry)
      }
      if (!entry.names.includes(rec.name)) entry.names.push(rec.name)
      entry.searchTerms.push(rec.name, ...(rec.aliases ?? []))
    }
    return map
  }, [dnsQuery.data])

  const getExtraDnsNames = (d: Device): string[] => {
    const entry = dnsByIp.get(d.ipAddr)
    if (!entry) return []
    const existing = new Set(
      [d.hostname, d.configName, ...(d.configHostnames ?? [])]
        .filter(Boolean)
        .map((s) => s.toLowerCase())
    )
    return entry.names.filter((name) => !existing.has(name.toLowerCase()))
  }

  const renderDeviceName = (d: Device) => {
    const baseName = d.hostname || d.vendor || d.ipAddr
    const extra = getExtraDnsNames(d)
    if (extra.length === 0) return baseName
    return (
      <>
        {baseName}{' '}
        <span className="font-normal text-muted-foreground" title={extra.join(', ')}>
          ({extra[0]}{extra.length > 1 ? ` +${extra.length - 1}` : ''})
        </span>
      </>
    )
  }

  const vlans = useMemo(() => {
    const set = new Set<string>()
    for (const d of devices) {
      if (d.vlan) set.add(d.vlan)
    }
    return Array.from(set).sort()
  }, [devices])

  const counts = useMemo(() => {
    let online = 0
    let unknown = 0
    let paused = 0
    let configured = 0
    let offline = 0
    for (const d of devices) {
      const isOnline = isDeviceOnline(d)
      if (isOnline) online++
      else offline++
      if (!d.isConfigured) unknown++
      else configured++
      if (d.isPaused) paused++
    }
    return { all: devices.length, online, unknown, paused, configured, offline }
  }, [devices])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = devices.filter((d) => {
      const isOnline = d.status === 'active' || d.status === 'static'
      if (tab === 'online' && !isOnline) return false
      if (tab === 'offline' && isOnline) return false
      if (tab === 'unknown' && d.isConfigured) return false
      if (tab === 'configured' && !d.isConfigured) return false
      if (tab === 'paused' && !d.isPaused) return false
      if (vlanFilter !== 'all' && d.vlan !== vlanFilter) return false
      if (q) {
        const hay = [
          d.hostname,
          d.configName,
          d.ipAddr,
          d.macAddr,
          d.vendor,
          d.vlan,
          ...(d.effectiveTags || []),
          ...(dnsByIp.get(d.ipAddr)?.searchTerms || []),
        ]
          .join(' ')
          .toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })

    return list.sort((a, b) => {
      if (sortBy === 'traffic') {
        const av = Number(a.wan?.downloadBytes || 0) + Number(a.wan?.uploadBytes || 0)
        const bv = Number(b.wan?.downloadBytes || 0) + Number(b.wan?.uploadBytes || 0)
        return bv - av
      }
      if (sortBy === 'name') {
        return (a.hostname || a.ipAddr).localeCompare(b.hostname || b.ipAddr)
      }
      if (sortBy === 'ip') {
        return a.ipAddr.localeCompare(b.ipAddr, undefined, { numeric: true })
      }
      return Number(b.lastSeenUnix || 0) - Number(a.lastSeenUnix || 0)
    })
  }, [devices, tab, vlanFilter, search, sortBy, dnsByIp])

  const handleWake = async (d: Device) => {
    if (!d.macAddr) return
    setWakingMac(d.macAddr)
    try {
      const res = await rpcClient.wakeOnLan({
        macAddr: d.macAddr,
        ipAddr: d.ipAddr,
        interface: d.interface || '',
      })
      if (res.success) {
        toast.success(`Wake-on-LAN packet sent to ${d.hostname || d.macAddr}`)
      } else {
        toast.error(res.errorMessage || 'Wake-on-LAN failed')
      }
    } catch (err) {
      toast.error(errorMessage(err, 'Wake-on-LAN failed'))
    } finally {
      if (wakeTimerRef.current !== null) window.clearTimeout(wakeTimerRef.current)
      wakeTimerRef.current = window.setTimeout(() => setWakingMac(null), 800)
    }
  }

  const clearFilters = () => {
    handleTabChange('all')
    setVlanFilter('all')
    setSearch('')
  }

  const renderStatus = (d: Device) => {
    const isOnline = d.status === 'active' || d.status === 'static'
    if (d.isPaused) return <StatusBadge tone="warn" label="Paused" className="text-[11px]" />
    if (isOnline) return <StatusBadge tone="ok" label="Online" className="text-[11px]" />
    return (
      <div className="flex flex-col items-start gap-0.5">
        <StatusBadge tone="muted" label="Offline" className="text-[11px]" />
        {d.lastSeenUnix > 0n && (
          <span className="font-mono text-[10px] text-muted-foreground">
            {formatRelativeTime(d.lastSeenUnix)}
          </span>
        )}
      </div>
    )
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="Devices"
        description={`${counts.online} online · ${counts.all} total · Reservations synced to devices.yaml`}
        actions={
          <Button
            size="sm"
            onClick={() => {
              setEditingDevice(null)
              setModalOpen(true)
            }}
          >
            <Plus className="size-4" />
            Add Device
          </Button>
        }
      />

      {/* Filter bar */}
      <div className="space-y-3">
        <ScrollArea className="w-full whitespace-nowrap">
          <Tabs value={tab} onValueChange={handleTabChange}>
            <TabsList className="w-max">
              <TabsTrigger value="all">All ({counts.all})</TabsTrigger>
              <TabsTrigger value="online">Online ({counts.online})</TabsTrigger>
              <TabsTrigger
                value="unknown"
                className={counts.unknown > 0 ? 'data-[state=inactive]:text-[var(--status-warn)]' : ''}
              >
                Unknown ({counts.unknown})
              </TabsTrigger>
              <TabsTrigger value="paused">Paused ({counts.paused})</TabsTrigger>
              <TabsTrigger value="configured">Reserved ({counts.configured})</TabsTrigger>
              <TabsTrigger value="offline">Offline ({counts.offline})</TabsTrigger>
            </TabsList>
          </Tabs>
          <ScrollBar orientation="horizontal" />
        </ScrollArea>

        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <div className="relative flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search name, IP, MAC, vendor, tag…"
              className="h-8 pl-8 text-xs"
            />
          </div>
          <div className="flex items-center gap-2">
            <Select value={vlanFilter} onValueChange={setVlanFilter}>
              <SelectTrigger size="sm" className="h-8 flex-1 sm:w-36 text-xs">
                <SelectValue placeholder="All VLANs" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All VLANs</SelectItem>
                {vlans.map((v) => (
                  <SelectItem key={v} value={v}>
                    {v}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={sortBy} onValueChange={(v) => setSortBy(v as SortKey)}>
              <SelectTrigger size="sm" className="h-8 flex-1 sm:w-36 text-xs">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="traffic">Sort: Traffic</SelectItem>
                <SelectItem value="name">Sort: Name</SelectItem>
                <SelectItem value="ip">Sort: IP</SelectItem>
                <SelectItem value="lastSeen">Sort: Last seen</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>
      </div>

      <Card>
        <CardContent className="p-0">
          {filtered.length === 0 ? (
            <Empty className="py-12">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Laptop />
                </EmptyMedia>
                <EmptyTitle>No devices found</EmptyTitle>
                <EmptyDescription>No hosts match the active filter or search query.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button variant="outline" size="sm" onClick={clearFilters}>
                  Clear filters
                </Button>
              </EmptyContent>
            </Empty>
          ) : (
            <>
              {/* Desktop Table */}
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Device</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>Address</TableHead>
                      <TableHead>VLAN / Tags</TableHead>
                      <TableHead className="text-right">WAN ({period})</TableHead>
                      <TableHead className="pr-4 text-right">Actions</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filtered.map((d) => {
                      const isOnline = d.status === 'active' || d.status === 'static'
                      const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                      return (
                        <TableRow key={`${d.macAddr}-${d.ipAddr}`}>
                          <TableCell className="pl-4">
                            <Link
                              to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                              className="flex items-center gap-2.5 group"
                            >
                              <div className="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                                <Icon className="size-4" />
                              </div>
                              <div className="min-w-0">
                                <div className="truncate text-sm font-medium group-hover:underline">
                                  {renderDeviceName(d)}
                                </div>
                                <div className="truncate text-[11px] text-muted-foreground">
                                  {d.vendor || (d.isConfigured ? 'Static reservation' : 'Dynamic / ARP')}
                                </div>
                              </div>
                            </Link>
                          </TableCell>
                          <TableCell>{renderStatus(d)}</TableCell>
                          <TableCell className="font-mono text-xs">
                            <div>{d.ipAddr || '--'}</div>
                            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
                              <span>{d.macAddr || '--'}</span>
                              {d.macAddr && isLocallyAdministeredMac(d.macAddr) && (
                                <Badge variant="outline" className="px-1 py-0 text-[9px]">
                                  Private MAC
                                </Badge>
                              )}
                            </div>
                          </TableCell>
                          <TableCell>
                            <div className="flex max-w-[220px] flex-wrap gap-1">
                              {d.vlan && (
                                <Badge variant="secondary" className="font-mono text-[10px]">
                                  {d.vlan}
                                </Badge>
                              )}
                              {!d.isConfigured && (
                                <StatusBadge tone="warn" label="unconfigured" className="py-0 text-[10px]" />
                              )}
                              {(d.effectiveTags || [])
                                .filter((t) => t !== d.vlan && t !== 'paused')
                                .slice(0, 3)
                                .map((t) => (
                                  <Badge key={t} variant="outline" className="font-mono text-[10px]">
                                    {t}
                                  </Badge>
                                ))}
                            </div>
                          </TableCell>
                          <TableCell className="whitespace-nowrap text-right font-mono text-xs">
                            <div>↓ {formatBytes(d.wan?.downloadBytes)}</div>
                            <div className="text-muted-foreground">↑ {formatBytes(d.wan?.uploadBytes)}</div>
                            {((d.wan?.downloadBytesPerSec || 0) > 0 || (d.wan?.uploadBytesPerSec || 0) > 0) && (
                              <div className="text-[10px] text-[var(--chart-1)]">
                                {formatRate(d.wan?.downloadBytesPerSec)} / {formatRate(d.wan?.uploadBytesPerSec)}
                              </div>
                            )}
                          </TableCell>
                          <TableCell className="pr-4 text-right">
                            <div className="flex items-center justify-end gap-1">
                              <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                              {!isOnline && d.macAddr && (
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  className="size-7"
                                  disabled={wakingMac === d.macAddr}
                                  onClick={() => handleWake(d)}
                                  title="Wake-on-LAN"
                                >
                                  <Power className="size-3.5" />
                                </Button>
                              )}
                              <Button
                                variant="ghost"
                                size="icon-xs"
                                className="size-7"
                                onClick={() => {
                                  setEditingDevice(d)
                                  setModalOpen(true)
                                }}
                                title="Configure reservation"
                              >
                                <Pencil className="size-3.5" />
                              </Button>
                            </div>
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>

              {/* Mobile Stacked List */}
              <div className="divide-y md:hidden">
                {filtered.map((d) => {
                  const isOnline = d.status === 'active' || d.status === 'static'
                  const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                  return (
                    <div key={`${d.macAddr}-${d.ipAddr}`} className="space-y-2.5 px-3.5 py-3">
                      <div className="flex items-start justify-between gap-2.5">
                        <Link
                          to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                          className="flex min-w-0 flex-1 items-start gap-2.5"
                        >
                          <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
                            <Icon className="size-4" />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div className="truncate text-sm font-medium">
                              {renderDeviceName(d)}
                            </div>
                            <div className="truncate font-mono text-[11px] text-muted-foreground">
                              {d.ipAddr} · {d.macAddr}
                            </div>
                          </div>
                        </Link>
                        {d.isPaused ? (
                          <StatusBadge tone="warn" label="Paused" className="text-[10px]" />
                        ) : isOnline ? (
                          <StatusBadge tone="ok" label="Online" className="text-[10px]" />
                        ) : (
                          <StatusBadge tone="muted" label="Offline" className="text-[10px]" />
                        )}
                      </div>

                      <div className="flex items-center justify-between gap-2 pl-[42px]">
                        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                          {d.vlan && (
                            <Badge variant="secondary" className="font-mono text-[10px]">
                              {d.vlan}
                            </Badge>
                          )}
                          {!d.isConfigured && (
                            <StatusBadge tone="warn" label="new" className="py-0 text-[10px]" />
                          )}
                          <span className="font-mono text-[10px] text-muted-foreground">
                            ↓{formatBytes(d.wan?.downloadBytes)} ↑{formatBytes(d.wan?.uploadBytes)}
                          </span>
                        </div>

                        <div className="flex shrink-0 items-center gap-1">
                          <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                          {!isOnline && d.macAddr && (
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              className="size-7"
                              disabled={wakingMac === d.macAddr}
                              onClick={() => handleWake(d)}
                              title="Wake-on-LAN"
                            >
                              <Power className="size-3.5" />
                            </Button>
                          )}
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="size-7"
                            onClick={() => {
                              setEditingDevice(d)
                              setModalOpen(true)
                            }}
                            title="Configure"
                          >
                            <Pencil className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                    </div>
                  )
                })}
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <EditDeviceModal
        isOpen={modalOpen}
        onClose={() => setModalOpen(false)}
        device={editingDevice}
        onSaved={fetchAllData}
      />
    </div>
  )
}

import { useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Search, Plus, Pencil, Power, Wifi, WifiOff, Pause } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { EditDeviceModal } from '@/components/EditDeviceModal'
import { DeviceQuickPolicy } from '@/components/DeviceQuickPolicy'
import { useRootOutletContext } from '@/components/RootLayout'
import { rpcClient } from '@/lib/client'
import { getDeviceCategory } from '@/lib/device-icons'
import { formatBytes, formatRate, formatRelativeTime } from '@/lib/format'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

type FilterTab = 'all' | 'online' | 'unknown' | 'paused' | 'configured' | 'offline'

export function DevicesPage() {
  const { devices, fetchAllData, period } = useRootOutletContext()
  const [searchParams, setSearchParams] = useSearchParams()
  const initialTab = (searchParams.get('filter') as FilterTab) || 'all'
  const [tab, setTab] = useState<FilterTab>(initialTab)
  const [vlanFilter, setVlanFilter] = useState<string>('all')
  const [search, setSearch] = useState('')
  const [modalOpen, setModalOpen] = useState(false)
  const [editingDevice, setEditingDevice] = useState<Device | null>(null)
  const [wakingMac, setWakingMac] = useState<string | null>(null)

  const handleTabChange = (v: string) => {
    const next = v as FilterTab
    setTab(next)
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
      const isOnline = d.status === 'active' || d.status === 'static'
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
    return devices.filter((d) => {
      const isOnline = d.status === 'active' || d.status === 'static'
      if (tab === 'online' && !isOnline) return false
      if (tab === 'offline' && isOnline) return false
      if (tab === 'unknown' && d.isConfigured) return false
      if (tab === 'configured' && !d.isConfigured) return false
      if (tab === 'paused' && !d.isPaused) return false
      if (vlanFilter !== 'all' && d.vlan !== vlanFilter) return false
      if (q) {
        const hay = [d.hostname, d.configName, d.ipAddr, d.macAddr, d.vendor, d.vlan, ...(d.effectiveTags || [])]
          .join(' ')
          .toLowerCase()
        if (!hay.includes(q)) return false
      }
      return true
    })
  }, [devices, tab, vlanFilter, search])

  const handleWake = async (d: Device) => {
    if (!d.macAddr) return
    setWakingMac(d.macAddr)
    try {
      await rpcClient.wakeOnLan({
        macAddr: d.macAddr,
        ipAddr: d.ipAddr,
        interface: d.interface || '',
      })
    } finally {
      setTimeout(() => setWakingMac(null), 1200)
    }
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Devices</h1>
          <p className="text-sm text-muted-foreground">
            Inventory, DHCP reservations, Wake-on-LAN, and temporary access overrides
          </p>
        </div>
        <Button
          size="sm"
          onClick={() => {
            setEditingDevice(null)
            setModalOpen(true)
          }}
          className="gap-1.5 w-fit"
        >
          <Plus className="w-4 h-4" />
          Add Device
        </Button>
      </div>

      {/* Filters */}
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        <Tabs value={tab} onValueChange={handleTabChange}>
          <TabsList className="flex-wrap h-auto">
            <TabsTrigger value="all">All ({counts.all})</TabsTrigger>
            <TabsTrigger value="online">Online ({counts.online})</TabsTrigger>
            <TabsTrigger value="unknown" className={counts.unknown > 0 ? 'text-amber-600 dark:text-amber-400' : ''}>
              New / Unknown ({counts.unknown})
            </TabsTrigger>
            <TabsTrigger value="paused">Paused ({counts.paused})</TabsTrigger>
            <TabsTrigger value="configured">Configured ({counts.configured})</TabsTrigger>
            <TabsTrigger value="offline">Offline ({counts.offline})</TabsTrigger>
          </TabsList>
        </Tabs>

        <div className="flex items-center gap-2">
          <Select value={vlanFilter} onValueChange={setVlanFilter}>
            <SelectTrigger className="w-36 h-8 text-xs">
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

          <div className="relative flex-1 sm:w-64">
            <Search className="w-3.5 h-3.5 text-muted-foreground absolute left-2.5 top-2.5" />
            <Input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search name, IP, MAC, tag…"
              className="pl-8 h-8 text-xs"
            />
          </div>
        </div>
      </div>

      <Card>
        <CardContent className="p-0">
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Device</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>IP / MAC</TableHead>
                  <TableHead>VLAN / Tags</TableHead>
                  <TableHead className="text-right">WAN ({period})</TableHead>
                  <TableHead className="text-right">Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.map((d) => {
                  const isOnline = d.status === 'active' || d.status === 'static'
                  const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                  return (
                    <TableRow key={d.macAddr || d.ipAddr}>
                      <TableCell>
                        <Link
                          to={`/devices/${encodeURIComponent(d.ipAddr)}`}
                          className="flex items-center gap-2.5 group"
                        >
                          <div className="w-8 h-8 bg-muted flex items-center justify-center shrink-0">
                            <Icon className="w-4 h-4 text-muted-foreground" />
                          </div>
                          <div className="min-w-0">
                            <div className="font-medium text-sm group-hover:underline truncate">
                              {d.hostname || d.vendor || d.ipAddr}
                            </div>
                            <div className="text-[11px] text-muted-foreground truncate">
                              {d.vendor || (d.isConfigured ? 'Static reservation' : 'Dynamic lease / ARP')}
                            </div>
                          </div>
                        </Link>
                      </TableCell>
                      <TableCell>
                        {d.isPaused ? (
                          <Badge variant="outline" className="gap-1 border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400 text-[11px]">
                            <Pause className="w-3 h-3" /> Paused
                          </Badge>
                        ) : isOnline ? (
                          <Badge variant="outline" className="gap-1 border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 text-[11px]">
                            <Wifi className="w-3 h-3" /> Online
                          </Badge>
                        ) : (
                          <div className="flex flex-col">
                            <Badge variant="secondary" className="gap-1 text-[11px] w-fit">
                              <WifiOff className="w-3 h-3" /> Offline
                            </Badge>
                            {d.lastSeenUnix > 0n && (
                              <span className="text-[10px] text-muted-foreground mt-0.5">
                                {formatRelativeTime(d.lastSeenUnix)}
                              </span>
                            )}
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="font-mono text-xs">
                        <div>{d.ipAddr || '--'}</div>
                        <div className="text-[11px] text-muted-foreground">{d.macAddr || '--'}</div>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap gap-1 max-w-[220px]">
                          {d.vlan && (
                            <Badge variant="secondary" className="text-[10px] py-0 px-1.5 font-mono">
                              {d.vlan}
                            </Badge>
                          )}
                          {!d.isConfigured && (
                            <Badge variant="outline" className="text-[10px] py-0 px-1.5 border-amber-500/40 text-amber-600">
                              unconfigured
                            </Badge>
                          )}
                          {(d.effectiveTags || [])
                            .filter((t) => t !== d.vlan)
                            .slice(0, 3)
                            .map((t) => (
                              <Badge key={t} variant="outline" className="text-[10px] py-0 px-1.5 font-mono">
                                {t}
                              </Badge>
                            ))}
                        </div>
                      </TableCell>
                      <TableCell className="text-right font-mono text-xs whitespace-nowrap">
                        <div>↓ {formatBytes(d.wan?.downloadBytes)}</div>
                        <div className="text-muted-foreground">↑ {formatBytes(d.wan?.uploadBytes)}</div>
                        {((d.wan?.downloadBytesPerSec || 0) > 0 || (d.wan?.uploadBytesPerSec || 0) > 0) && (
                          <div className="text-[10px] text-emerald-600 dark:text-emerald-400">
                            {formatRate(d.wan?.downloadBytesPerSec)} / {formatRate(d.wan?.uploadBytesPerSec)}
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="text-right">
                        <div className="flex items-center justify-end gap-1">
                          <DeviceQuickPolicy device={d} onChanged={fetchAllData} compact />
                          {!isOnline && d.macAddr && (
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              className="h-7 w-7"
                              disabled={wakingMac === d.macAddr}
                              onClick={() => handleWake(d)}
                              title="Wake-on-LAN"
                            >
                              <Power className="w-3.5 h-3.5" />
                            </Button>
                          )}
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="h-7 w-7"
                            onClick={() => {
                              setEditingDevice(d)
                              setModalOpen(true)
                            }}
                            title="Configure reservation"
                          >
                            <Pencil className="w-3.5 h-3.5" />
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })}
                {filtered.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={6} className="text-center text-sm text-muted-foreground py-10">
                      No devices match the current filters.
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </div>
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

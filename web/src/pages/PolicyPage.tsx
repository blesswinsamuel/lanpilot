import { useEffect, useState, useCallback } from 'react'
import { Plus, Trash2, RefreshCw, Shield, Clock, Pause, CheckCircle2, AlertTriangle } from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from '@/components/ui/dialog'
import { useRootOutletContext } from '@/components/RootLayout'
import { rpcClient } from '@/lib/client'
import { DAY_LABELS, formatDaysShort, formatRelativeTime } from '@/lib/format'
import type {
  DeviceOverride,
  TagSchedule,
  NftablesSetStatus,
  ReloadStatus,
} from '@/gen/lanpilot/v1/lanpilot_pb'

export function PolicyPage() {
  const { fetchAllData, devices } = useRootOutletContext()
  const [overrides, setOverrides] = useState<DeviceOverride[]>([])
  const [schedules, setSchedules] = useState<TagSchedule[]>([])
  const [sets, setSets] = useState<NftablesSetStatus[]>([])
  const [reloadStatus, setReloadStatus] = useState<ReloadStatus | null>(null)
  const [reloading, setReloading] = useState(false)

  // Override dialog
  const [ovOpen, setOvOpen] = useState(false)
  const [ovTarget, setOvTarget] = useState('')
  const [ovTag, setOvTag] = useState('paused')
  const [ovAction, setOvAction] = useState('add')
  const [ovDuration, setOvDuration] = useState('3600')
  const [ovReason, setOvReason] = useState('')

  // Schedule dialog
  const [scOpen, setScOpen] = useState(false)
  const [scName, setScName] = useState('')
  const [scTargetType, setScTargetType] = useState('tag')
  const [scTargetValue, setScTargetValue] = useState('')
  const [scTag, setScTag] = useState('paused')
  const [scAction, setScAction] = useState('add')
  const [scStart, setScStart] = useState('21:00')
  const [scEnd, setScEnd] = useState('07:00')
  const [scDays, setScDays] = useState<number[]>([0, 1, 2, 3, 4, 5, 6])

  const load = useCallback(async () => {
    try {
      const [ovRes, scRes, setRes] = await Promise.all([
        rpcClient.listOverrides({}),
        rpcClient.listSchedules({}),
        rpcClient.listNftablesSets({}),
      ])
      setOverrides(ovRes.overrides || [])
      setSchedules(scRes.schedules || [])
      setSets(setRes.sets || [])
      setReloadStatus(setRes.reloadStatus || null)
    } catch (err) {
      console.error('Failed to load policies:', err)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  const handleReload = async () => {
    setReloading(true)
    try {
      const res = await rpcClient.reloadConfig({})
      if (res.reloadStatus) setReloadStatus(res.reloadStatus)
      await load()
      await fetchAllData()
    } finally {
      setReloading(false)
    }
  }

  const handleCreateOverride = async () => {
    const trimmed = ovTarget.trim()
    if (!trimmed) return
    const isMac = trimmed.includes(':')
    await rpcClient.createOverride({
      mac: isMac ? trimmed : '',
      ip: isMac ? '' : trimmed,
      tag: ovTag.trim(),
      action: ovAction,
      durationSeconds: BigInt(Number(ovDuration) || 0),
      reason: ovReason.trim(),
    })
    setOvOpen(false)
    setOvTarget('')
    setOvReason('')
    await load()
    await fetchAllData()
  }

  const handleUpsertSchedule = async () => {
    if (!scName.trim() || !scTargetValue.trim()) return
    await rpcClient.upsertSchedule({
      schedule: {
        $typeName: 'lanpilot.v1.TagSchedule',
        id: 0n,
        name: scName.trim(),
        targetType: scTargetType,
        targetValue: scTargetValue.trim(),
        tag: scTag.trim(),
        action: scAction,
        daysOfWeek: scDays,
        startTime: scStart,
        endTime: scEnd,
        enabled: true,
        activeNow: false,
        createdAtUnix: 0n,
      },
    })
    setScOpen(false)
    setScName('')
    setScTargetValue('')
    await load()
    await fetchAllData()
  }

  const toggleSchedule = async (sc: TagSchedule, enabled: boolean) => {
    await rpcClient.upsertSchedule({
      schedule: { ...sc, enabled },
    })
    await load()
    await fetchAllData()
  }

  const toggleDay = (day: number) => {
    setScDays((prev) => (prev.includes(day) ? prev.filter((d) => d !== day) : [...prev, day].sort()))
  }

  const hasReloadErr = Boolean(
    reloadStatus && (!reloadStatus.dnsmasqOk || !reloadStatus.nftablesOk || reloadStatus.configError)
  )

  return (
    <div className="space-y-5">
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">Access &amp; Policy</h1>
          <p className="text-sm text-muted-foreground">
            Runtime overrides, recurring schedules (stored in SQLite), and declarative nftables sets from <code className="font-mono text-xs">devices.yaml</code>
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={handleReload} disabled={reloading} className="gap-1.5 w-fit">
          <RefreshCw className={`w-3.5 h-3.5 ${reloading ? 'animate-spin' : ''}`} />
          Validate &amp; Reload
        </Button>
      </div>

      {/* Reload Status Summary */}
      {reloadStatus && (
        <Card className={hasReloadErr ? 'border-amber-500/40 bg-amber-500/5' : ''}>
          <CardContent className="p-3.5 flex flex-wrap items-center justify-between gap-3 text-xs">
            <div className="flex items-center gap-4 flex-wrap">
              <span className="flex items-center gap-1.5">
                {reloadStatus.dnsmasqOk ? (
                  <CheckCircle2 className="w-4 h-4 text-emerald-500" />
                ) : (
                  <AlertTriangle className="w-4 h-4 text-destructive" />
                )}
                <span>dnsmasq: {reloadStatus.dnsmasqOk ? 'OK' : 'Error'}</span>
              </span>
              <span className="flex items-center gap-1.5">
                {reloadStatus.nftablesOk ? (
                  <CheckCircle2 className="w-4 h-4 text-emerald-500" />
                ) : (
                  <AlertTriangle className="w-4 h-4 text-destructive" />
                )}
                <span>nftables: {reloadStatus.nftablesOk ? 'OK' : 'Error'}</span>
              </span>
              {reloadStatus.lastReloadUnix > 0n && (
                <span className="text-muted-foreground font-mono">
                  Last reload: {formatRelativeTime(reloadStatus.lastReloadUnix)}
                </span>
              )}
            </div>
            {(reloadStatus.dnsmasqError || reloadStatus.nftablesError || reloadStatus.configError) && (
              <div className="w-full text-destructive font-mono text-[11px] space-y-0.5">
                {reloadStatus.configError && <div>config: {reloadStatus.configError}</div>}
                {reloadStatus.dnsmasqError && <div>dnsmasq: {reloadStatus.dnsmasqError}</div>}
                {reloadStatus.nftablesError && <div>nftables: {reloadStatus.nftablesError}</div>}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      <Tabs defaultValue="overrides">
        <TabsList>
          <TabsTrigger value="overrides" className="gap-1.5">
            <Pause className="w-3.5 h-3.5" /> Overrides ({overrides.length})
          </TabsTrigger>
          <TabsTrigger value="schedules" className="gap-1.5">
            <Clock className="w-3.5 h-3.5" /> Schedules ({schedules.length})
          </TabsTrigger>
          <TabsTrigger value="sets" className="gap-1.5">
            <Shield className="w-3.5 h-3.5" /> nftables Sets ({sets.length})
          </TabsTrigger>
        </TabsList>

        {/* Overrides */}
        <TabsContent value="overrides" className="mt-4 space-y-3">
          <div className="flex justify-end">
            <Button size="sm" onClick={() => setOvOpen(true)} className="gap-1.5">
              <Plus className="w-4 h-4" /> Add Override
            </Button>
          </div>
          <Card>
            <CardContent className="p-0">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Target (MAC / IP)</TableHead>
                    <TableHead>Effect</TableHead>
                    <TableHead>Reason</TableHead>
                    <TableHead>Expires</TableHead>
                    <TableHead className="text-right">Action</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {overrides.map((ov) => {
                    const matched = devices.find(
                      (d) => (ov.mac && d.macAddr.toLowerCase() === ov.mac.toLowerCase()) || (ov.ip && d.ipAddr === ov.ip)
                    )
                    return (
                      <TableRow key={String(ov.id)}>
                        <TableCell>
                          <div className="font-medium text-sm">{matched?.hostname || ov.mac || ov.ip}</div>
                          <div className="text-[11px] font-mono text-muted-foreground">{ov.mac || ov.ip}</div>
                        </TableCell>
                        <TableCell>
                          <Badge variant={ov.tag === 'paused' && ov.action === 'add' ? 'destructive' : 'secondary'} className="font-mono text-xs">
                            {ov.action} {ov.tag}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">{ov.reason || '--'}</TableCell>
                        <TableCell className="font-mono text-xs">
                          {ov.expiresAtUnix > 0n ? formatRelativeTime(ov.expiresAtUnix) : 'Until removed'}
                        </TableCell>
                        <TableCell className="text-right">
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="hover:text-destructive"
                            onClick={async () => {
                              await rpcClient.deleteOverride({ id: ov.id })
                              await load()
                              await fetchAllData()
                            }}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </Button>
                        </TableCell>
                      </TableRow>
                    )
                  })}
                  {overrides.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={5} className="text-center text-sm text-muted-foreground py-8">
                        No active runtime overrides.
                      </TableCell>
                    </TableRow>
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>

        {/* Schedules */}
        <TabsContent value="schedules" className="mt-4 space-y-3">
          <div className="flex justify-end">
            <Button size="sm" onClick={() => setScOpen(true)} className="gap-1.5">
              <Plus className="w-4 h-4" /> Add Schedule
            </Button>
          </div>
          <Card>
            <CardContent className="p-0">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead>Target</TableHead>
                    <TableHead>Effect</TableHead>
                    <TableHead>Window</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead className="text-right">Enabled</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {schedules.map((sc) => (
                    <TableRow key={String(sc.id)}>
                      <TableCell className="font-medium text-sm">{sc.name}</TableCell>
                      <TableCell className="font-mono text-xs">
                        {sc.targetType}:{sc.targetValue}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline" className="font-mono text-xs">
                          {sc.action} {sc.tag}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-xs">
                        <div className="font-mono">
                          {sc.startTime} – {sc.endTime}
                        </div>
                        <div className="text-muted-foreground text-[11px]">{formatDaysShort(sc.daysOfWeek)}</div>
                      </TableCell>
                      <TableCell>
                        {sc.activeNow ? (
                          <Badge className="text-[10px] bg-emerald-500/15 text-emerald-600 border-emerald-500/30" variant="outline">
                            Active now
                          </Badge>
                        ) : (
                          <span className="text-xs text-muted-foreground">Idle</span>
                        )}
                      </TableCell>
                      <TableCell className="text-right">
                        <div className="flex items-center justify-end gap-2">
                          <Switch checked={sc.enabled} onCheckedChange={(v) => toggleSchedule(sc, v)} />
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="hover:text-destructive"
                            onClick={async () => {
                              await rpcClient.deleteSchedule({ id: sc.id })
                              await load()
                              await fetchAllData()
                            }}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                  {schedules.length === 0 && (
                    <TableRow>
                      <TableCell colSpan={6} className="text-center text-sm text-muted-foreground py-8">
                        No recurring schedules configured. Create one for bedtime pauses or maintenance windows.
                      </TableCell>
                    </TableRow>
                  )}
                </TableBody>
              </Table>
            </CardContent>
          </Card>
        </TabsContent>

        {/* nftables Sets */}
        <TabsContent value="sets" className="mt-4 grid grid-cols-1 md:grid-cols-2 gap-4">
          {sets.map((s) => (
            <Card key={s.name}>
              <CardHeader className="pb-2.5">
                <div className="flex items-center justify-between gap-2">
                  <CardTitle className="font-mono text-sm">@{s.name}</CardTitle>
                  <Badge variant="secondary" className="font-mono text-[10px]">
                    {s.elements.length} {s.elements.length === 1 ? 'member' : 'members'}
                  </Badge>
                </div>
                <CardDescription className="text-xs">
                  {s.description || `typeof ${s.nftTypeof}`}
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-2.5">
                <div className="flex flex-wrap gap-1.5 text-[10px]">
                  <Badge variant="outline" className="font-mono">
                    {s.nftTypeof}
                  </Badge>
                  {s.tags.map((t) => (
                    <Badge key={t} variant="secondary" className="font-mono">
                      tag:{t}
                    </Badge>
                  ))}
                  {s.devices.map((d) => (
                    <Badge key={d} variant="secondary" className="font-mono">
                      dev:{d}
                    </Badge>
                  ))}
                </div>
                <div className="border bg-muted/30 p-2 max-h-36 overflow-y-auto flex flex-wrap gap-1">
                  {s.elements.length === 0 ? (
                    <span className="text-xs text-muted-foreground">Empty set</span>
                  ) : (
                    s.elements.map((el) => (
                      <span key={el} className="font-mono text-[11px] bg-background border px-1.5 py-0.5">
                        {el}
                      </span>
                    ))
                  )}
                </div>
              </CardContent>
            </Card>
          ))}
          {sets.length === 0 && (
            <Card className="p-8 text-center text-sm text-muted-foreground md:col-span-2">
              No <code className="font-mono">nftables_sets</code> defined in <code className="font-mono">devices.yaml</code>.
            </Card>
          )}
        </TabsContent>
      </Tabs>

      {/* Add Override Dialog */}
      <Dialog open={ovOpen} onOpenChange={setOvOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add Temporary Override</DialogTitle>
            <DialogDescription>Override a device's tag membership in SQLite without touching devices.yaml.</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <div className="space-y-1">
              <Label>Device MAC or IP</Label>
              <Input value={ovTarget} onChange={(e) => setOvTarget(e.target.value)} placeholder="aa:bb:cc:dd:ee:ff or 10.100.10.12" className="font-mono text-xs" />
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <Label>Action</Label>
                <Select value={ovAction} onValueChange={setOvAction}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="add">add</SelectItem>
                    <SelectItem value="remove">remove</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1">
                <Label>Tag</Label>
                <Input value={ovTag} onChange={(e) => setOvTag(e.target.value)} placeholder="paused" className="font-mono text-xs" />
              </div>
            </div>
            <div className="space-y-1">
              <Label>Duration</Label>
              <Select value={ovDuration} onValueChange={setOvDuration}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="1800">30 minutes</SelectItem>
                  <SelectItem value="3600">1 hour</SelectItem>
                  <SelectItem value="7200">2 hours</SelectItem>
                  <SelectItem value="86400">24 hours</SelectItem>
                  <SelectItem value="0">Indefinite (until removed)</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>Reason (optional)</Label>
              <Input value={ovReason} onChange={(e) => setOvReason(e.target.value)} placeholder="Firmware update, bedtime, etc." />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOvOpen(false)}>Cancel</Button>
            <Button onClick={handleCreateOverride}>Apply Override</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Add Schedule Dialog */}
      <Dialog open={scOpen} onOpenChange={setScOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add Recurring Schedule</DialogTitle>
            <DialogDescription>Supports overnight windows (e.g. 21:00 to 07:00).</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <div className="space-y-1">
              <Label>Schedule Name</Label>
              <Input value={scName} onChange={(e) => setScName(e.target.value)} placeholder="Kids bedtime" />
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <Label>Target Type</Label>
                <Select value={scTargetType} onValueChange={setScTargetType}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="tag">Tag group</SelectItem>
                    <SelectItem value="device">Single device</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1">
                <Label>Target Value</Label>
                <Input value={scTargetValue} onChange={(e) => setScTargetValue(e.target.value)} placeholder={scTargetType === 'tag' ? 'kids' : 'device-id / MAC'} className="font-mono text-xs" />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <Label>Action</Label>
                <Select value={scAction} onValueChange={setScAction}>
                  <SelectTrigger><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="add">add</SelectItem>
                    <SelectItem value="remove">remove</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1">
                <Label>Tag</Label>
                <Input value={scTag} onChange={(e) => setScTag(e.target.value)} placeholder="paused" className="font-mono text-xs" />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1">
                <Label>Start Time (24h)</Label>
                <Input type="time" value={scStart} onChange={(e) => setScStart(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label>End Time (24h)</Label>
                <Input type="time" value={scEnd} onChange={(e) => setScEnd(e.target.value)} />
              </div>
            </div>
            <div className="space-y-1">
              <Label>Days</Label>
              <div className="flex flex-wrap gap-1.5">
                {DAY_LABELS.map((lbl, idx) => (
                  <button
                    key={lbl}
                    type="button"
                    onClick={() => toggleDay(idx)}
                    className={`px-2 py-1 text-xs border cursor-pointer ${
                      scDays.includes(idx) ? 'bg-primary text-primary-foreground border-primary' : 'bg-muted text-muted-foreground'
                    }`}
                  >
                    {lbl}
                  </button>
                ))}
              </div>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setScOpen(false)}>Cancel</Button>
            <Button onClick={handleUpsertSchedule}>Save Schedule</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

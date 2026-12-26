import { useState } from 'react'
import { toast } from 'sonner'
import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  Copy,
  FileCode2,
  Pause,
  Plus,
  RefreshCw,
  Shield,
  Trash2,
} from 'lucide-react'
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InlineError } from '@/components/InlineError'
import { useRootOutletContext } from '@/components/RootLayout'
import {
  useNftablesSetsQuery,
  useOverridesQuery,
  useRenderedConfigQuery,
  useSchedulesQuery,
} from '@/hooks/use-router-queries'
import { rpcClient } from '@/lib/client'
import { copyToClipboard, errorMessage, isMacAddress, isReloadStatusError } from '@/lib/helpers'
import { DAY_LABELS, formatDaysShort, formatRelativeTime } from '@/lib/format'
import type { TagSchedule } from '@/gen/lanpilot/v1/lanpilot_pb'

export function PolicyPage() {
  const { fetchAllData, devices } = useRootOutletContext()
  const overridesQuery = useOverridesQuery()
  const schedulesQuery = useSchedulesQuery()
  const setsQuery = useNftablesSetsQuery()
  const renderedQuery = useRenderedConfigQuery()

  const overrides = overridesQuery.data ?? []
  const schedules = schedulesQuery.data ?? []
  const sets = setsQuery.data?.sets ?? []
  const rendered = renderedQuery.data ?? null
  const reloadStatus = setsQuery.data?.reloadStatus ?? null
  const [reloading, setReloading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [deleting, setDeleting] = useState(false)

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
  const [scDays, setScDays] = useState<string[]>(['0', '1', '2', '3', '4', '5', '6'])

  const [deleteTarget, setDeleteTarget] = useState<
    { kind: 'override'; id: bigint; label: string } | { kind: 'schedule'; id: bigint; label: string } | null
  >(null)

  const load = async () => {
    await Promise.all([overridesQuery.refetch(), schedulesQuery.refetch(), setsQuery.refetch(), renderedQuery.refetch()])
  }

  const handleReload = async () => {
    setReloading(true)
    try {
      const res = await rpcClient.reloadConfig({})
      if (res.success) toast.success('dnsmasq and nftables validated & reloaded')
      else toast.error(res.errorMessage || 'Reload reported errors')
      await load()
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Reload failed'))
    } finally {
      setReloading(false)
    }
  }

  const resetOverrideDialog = () => {
    setOvTarget('')
    setOvTag('paused')
    setOvAction('add')
    setOvDuration('3600')
    setOvReason('')
  }

  const handleCreateOverride = async () => {
    const trimmed = ovTarget.trim()
    if (!trimmed || submitting) return
    setSubmitting(true)
    try {
      const isMac = isMacAddress(trimmed)
      await rpcClient.createOverride({
        mac: isMac ? trimmed : '',
        ip: isMac ? '' : trimmed,
        tag: ovTag.trim(),
        action: ovAction,
        durationSeconds: BigInt(Number(ovDuration) || 0),
        reason: ovReason.trim(),
      })
      toast.success(`Override applied (${ovAction} ${ovTag})`)
      setOvOpen(false)
      resetOverrideDialog()
      await load()
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to apply override'))
    } finally {
      setSubmitting(false)
    }
  }

  const resetScheduleDialog = () => {
    setScName('')
    setScTargetValue('')
    setScTag('paused')
    setScAction('add')
    setScStart('21:00')
    setScEnd('07:00')
    setScDays(['0', '1', '2', '3', '4', '5', '6'])
  }

  const handleUpsertSchedule = async () => {
    if (!scName.trim() || !scTargetValue.trim() || submitting) return
    if (scDays.length === 0) {
      toast.error('Select at least one day of the week')
      return
    }
    setSubmitting(true)
    try {
      await rpcClient.upsertSchedule({
        schedule: {
          $typeName: 'lanpilot.v1.TagSchedule',
          id: 0n,
          name: scName.trim(),
          targetType: scTargetType,
          targetValue: scTargetValue.trim(),
          tag: scTag.trim(),
          action: scAction,
          daysOfWeek: scDays.map(Number).sort((a, b) => a - b),
          startTime: scStart,
          endTime: scEnd,
          enabled: true,
          activeNow: false,
          createdAtUnix: 0n,
        },
      })
      toast.success(`Schedule "${scName.trim()}" saved`)
      setScOpen(false)
      resetScheduleDialog()
      await load()
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to save schedule'))
    } finally {
      setSubmitting(false)
    }
  }

  const toggleSchedule = async (sc: TagSchedule, enabled: boolean) => {
    try {
      await rpcClient.upsertSchedule({
        schedule: { ...sc, enabled },
      })
      await load()
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Failed to update schedule'))
    }
  }

  const confirmDelete = async () => {
    if (!deleteTarget || deleting) return
    setDeleting(true)
    try {
      if (deleteTarget.kind === 'override') {
        await rpcClient.deleteOverride({ id: deleteTarget.id })
        toast.success('Override removed')
      } else {
        await rpcClient.deleteSchedule({ id: deleteTarget.id })
        toast.success('Schedule deleted')
      }
      setDeleteTarget(null)
      await load()
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Delete failed'))
    } finally {
      setDeleting(false)
    }
  }

  const hasReloadErr = isReloadStatusError(reloadStatus)
  const loadError = overridesQuery.error || schedulesQuery.error || setsQuery.error

  return (
    <div className="space-y-5">
      <PageHeader
        title="Access & Policy"
        description={
          <>
            Runtime overrides, schedules (SQLite), and nftables sets from{' '}
            <code className="font-mono text-xs">devices.yaml</code>
          </>
        }
        actions={
          <Button variant="outline" size="sm" onClick={handleReload} disabled={reloading}>
            <RefreshCw className={reloading ? 'size-3.5 animate-spin' : 'size-3.5'} />
            Validate &amp; Reload
          </Button>
        }
      />

      {reloadStatus && (
        <Alert className={hasReloadErr ? 'border-[var(--status-warn)]/40 bg-[var(--status-warn)]/5' : ''}>
          {hasReloadErr ? (
            <AlertTriangle className="size-4 text-[var(--status-warn)]" />
          ) : (
            <CheckCircle2 className="size-4 text-[var(--status-ok)]" />
          )}
          <AlertDescription className="space-y-1.5 text-xs">
            <div className="flex flex-wrap items-center gap-x-5 gap-y-1">
              <span className="font-medium text-foreground">
                dnsmasq: {reloadStatus.dnsmasqOk ? 'OK' : 'Error'}
              </span>
              <span className="font-medium text-foreground">
                nftables: {reloadStatus.nftablesOk ? 'OK' : 'Error'}
              </span>
              {reloadStatus.lastReloadUnix > 0n && (
                <span className="font-mono text-muted-foreground">
                  Last reload {formatRelativeTime(reloadStatus.lastReloadUnix)}
                </span>
              )}
            </div>
            {(reloadStatus.configError || reloadStatus.dnsmasqError || reloadStatus.nftablesError) && (
              <div className="space-y-0.5 font-mono text-[11px] text-destructive">
                {reloadStatus.configError && <div>config: {reloadStatus.configError}</div>}
                {reloadStatus.dnsmasqError && <div>dnsmasq: {reloadStatus.dnsmasqError}</div>}
                {reloadStatus.nftablesError && <div>nftables: {reloadStatus.nftablesError}</div>}
              </div>
            )}
          </AlertDescription>
        </Alert>
      )}

      {loadError && (
        <InlineError
          title="Failed to load policy state"
          message={errorMessage(loadError)}
          onRetry={load}
        />
      )}

      <Tabs defaultValue="overrides">
        <TabsList>
          <TabsTrigger value="overrides">
            <Pause className="size-3.5" /> Overrides ({overrides.length})
          </TabsTrigger>
          <TabsTrigger value="schedules">
            <Clock className="size-3.5" /> Schedules ({schedules.length})
          </TabsTrigger>
          <TabsTrigger value="sets">
            <Shield className="size-3.5" /> Sets ({sets.length})
          </TabsTrigger>
          <TabsTrigger value="config">
            <FileCode2 className="size-3.5" /> Config
          </TabsTrigger>
        </TabsList>

        {/* Overrides */}
        <TabsContent value="overrides" className="mt-4 space-y-3">
          <div className="flex justify-end">
            <Button size="sm" onClick={() => setOvOpen(true)}>
              <Plus className="size-4" /> Add Override
            </Button>
          </div>
          <Card>
            <CardContent className="p-0">
              {overrides.length === 0 ? (
                <Empty className="py-10">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <Pause />
                    </EmptyMedia>
                    <EmptyTitle>No active overrides</EmptyTitle>
                    <EmptyDescription>
                      Temporarily pause a device or grant internet access without editing devices.yaml.
                    </EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <>
                  <div className="hidden md:block">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead className="pl-4">Target</TableHead>
                          <TableHead>Effect</TableHead>
                          <TableHead>Reason</TableHead>
                          <TableHead>Expires</TableHead>
                          <TableHead className="pr-4 text-right">Action</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {overrides.map((ov) => {
                          const matched = devices.find(
                            (d) =>
                              (ov.mac && d.macAddr.toLowerCase() === ov.mac.toLowerCase()) ||
                              (ov.ip && d.ipAddr === ov.ip)
                          )
                          return (
                            <TableRow key={String(ov.id)}>
                              <TableCell className="pl-4">
                                <div className="text-sm font-medium">{matched?.hostname || ov.mac || ov.ip}</div>
                                <div className="font-mono text-[11px] text-muted-foreground">{ov.mac || ov.ip}</div>
                              </TableCell>
                              <TableCell>
                                {ov.tag === 'paused' && ov.action === 'add' ? (
                                  <StatusBadge tone="warn" label={`${ov.action} ${ov.tag}`} className="font-mono text-xs" />
                                ) : (
                                  <Badge variant="secondary" className="font-mono text-xs">
                                    {ov.action} {ov.tag}
                                  </Badge>
                                )}
                              </TableCell>
                              <TableCell className="text-xs text-muted-foreground">{ov.reason || '—'}</TableCell>
                              <TableCell className="font-mono text-xs">
                                {ov.expiresAtUnix > 0n ? formatRelativeTime(ov.expiresAtUnix) : 'Until removed'}
                              </TableCell>
                              <TableCell className="pr-4 text-right">
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  className="hover:text-destructive"
                                  onClick={() =>
                                    setDeleteTarget({
                                      kind: 'override',
                                      id: ov.id,
                                      label: `${ov.action} ${ov.tag} on ${matched?.hostname || ov.mac || ov.ip}`,
                                    })
                                  }
                                >
                                  <Trash2 className="size-3.5" />
                                </Button>
                              </TableCell>
                            </TableRow>
                          )
                        })}
                      </TableBody>
                    </Table>
                  </div>

                  <div className="divide-y md:hidden">
                    {overrides.map((ov) => {
                      const matched = devices.find(
                        (d) =>
                          (ov.mac && d.macAddr.toLowerCase() === ov.mac.toLowerCase()) ||
                          (ov.ip && d.ipAddr === ov.ip)
                      )
                      return (
                        <div key={String(ov.id)} className="flex items-start justify-between gap-2 px-3.5 py-3">
                          <div className="min-w-0 space-y-1">
                            <div className="truncate text-sm font-medium">{matched?.hostname || ov.mac || ov.ip}</div>
                            <div className="flex flex-wrap items-center gap-1.5">
                              <StatusBadge
                                tone={ov.tag === 'paused' && ov.action === 'add' ? 'warn' : 'info'}
                                label={`${ov.action} ${ov.tag}`}
                                className="font-mono text-[10px]"
                              />
                              <span className="font-mono text-[10px] text-muted-foreground">
                                {ov.expiresAtUnix > 0n ? `Exp ${formatRelativeTime(ov.expiresAtUnix)}` : 'Indefinite'}
                              </span>
                            </div>
                            {ov.reason && <div className="text-[11px] text-muted-foreground">{ov.reason}</div>}
                          </div>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="shrink-0 hover:text-destructive"
                            onClick={() =>
                              setDeleteTarget({
                                kind: 'override',
                                id: ov.id,
                                label: `${ov.action} ${ov.tag}`,
                              })
                            }
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      )
                    })}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* Schedules */}
        <TabsContent value="schedules" className="mt-4 space-y-3">
          <div className="flex justify-end">
            <Button size="sm" onClick={() => setScOpen(true)}>
              <Plus className="size-4" /> Add Schedule
            </Button>
          </div>
          <Card>
            <CardContent className="p-0">
              {schedules.length === 0 ? (
                <Empty className="py-10">
                  <EmptyHeader>
                    <EmptyMedia variant="icon">
                      <Clock />
                    </EmptyMedia>
                    <EmptyTitle>No schedules configured</EmptyTitle>
                    <EmptyDescription>
                      Create recurring windows for bedtime pauses or scheduled access.
                    </EmptyDescription>
                  </EmptyHeader>
                </Empty>
              ) : (
                <>
                  <div className="hidden md:block">
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead className="pl-4">Name</TableHead>
                          <TableHead>Target</TableHead>
                          <TableHead>Effect</TableHead>
                          <TableHead>Window</TableHead>
                          <TableHead>Status</TableHead>
                          <TableHead className="pr-4 text-right">Enabled</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {schedules.map((sc) => (
                          <TableRow key={String(sc.id)}>
                            <TableCell className="pl-4 text-sm font-medium">{sc.name}</TableCell>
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
                              <div className="text-[11px] text-muted-foreground">
                                {formatDaysShort(sc.daysOfWeek)}
                              </div>
                            </TableCell>
                            <TableCell>
                              {sc.activeNow ? (
                                <StatusBadge tone="ok" label="Active now" className="text-[11px]" />
                              ) : (
                                <span className="text-xs text-muted-foreground">Idle</span>
                              )}
                            </TableCell>
                            <TableCell className="pr-4 text-right">
                              <div className="flex items-center justify-end gap-2">
                                <Switch checked={sc.enabled} onCheckedChange={(v) => toggleSchedule(sc, v)} />
                                <Button
                                  variant="ghost"
                                  size="icon-xs"
                                  className="hover:text-destructive"
                                  onClick={() =>
                                    setDeleteTarget({ kind: 'schedule', id: sc.id, label: sc.name })
                                  }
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
                    {schedules.map((sc) => (
                      <div key={String(sc.id)} className="space-y-2 px-3.5 py-3">
                        <div className="flex items-center justify-between gap-2">
                          <div className="min-w-0">
                            <div className="truncate text-sm font-medium">{sc.name}</div>
                            <div className="font-mono text-[11px] text-muted-foreground">
                              {sc.targetType}:{sc.targetValue} → {sc.action} {sc.tag}
                            </div>
                          </div>
                          <Switch checked={sc.enabled} onCheckedChange={(v) => toggleSchedule(sc, v)} />
                        </div>
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
                            <span className="font-mono">
                              {sc.startTime}–{sc.endTime}
                            </span>
                            <span>{formatDaysShort(sc.daysOfWeek)}</span>
                            {sc.activeNow && <StatusBadge tone="ok" label="Active" className="py-0 text-[10px]" />}
                          </div>
                          <Button
                            variant="ghost"
                            size="icon-xs"
                            className="hover:text-destructive"
                            onClick={() =>
                              setDeleteTarget({ kind: 'schedule', id: sc.id, label: sc.name })
                            }
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </TabsContent>

        {/* nftables Sets */}
        <TabsContent value="sets" className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-2">
          {sets.map((s) => (
            <Card key={s.name}>
              <CardHeader>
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
              <CardContent className="space-y-3">
                <div className="flex flex-wrap gap-1">
                  <Badge variant="outline" className="font-mono text-[10px]">
                    {s.nftTypeof}
                  </Badge>
                  {s.tags.map((t) => (
                    <Badge key={t} variant="secondary" className="font-mono text-[10px]">
                      tag:{t}
                    </Badge>
                  ))}
                  {s.devices.map((d) => (
                    <Badge key={d} variant="secondary" className="font-mono text-[10px]">
                      dev:{d}
                    </Badge>
                  ))}
                </div>
                <div className="flex max-h-36 flex-wrap gap-1 overflow-y-auto rounded-md border bg-muted/30 p-2">
                  {s.elements.length === 0 ? (
                    <span className="text-xs text-muted-foreground">Empty set</span>
                  ) : (
                    s.elements.map((el) => (
                      <span
                        key={el}
                        className="rounded-sm border bg-background px-1.5 py-0.5 font-mono text-[11px]"
                      >
                        {el}
                      </span>
                    ))
                  )}
                </div>
              </CardContent>
            </Card>
          ))}
          {sets.length === 0 && (
            <Card className="md:col-span-2">
              <Empty className="py-12">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <Shield />
                  </EmptyMedia>
                  <EmptyTitle>No nftables sets configured</EmptyTitle>
                  <EmptyDescription>
                    Define <code className="font-mono">nftables_sets</code> in{' '}
                    <code className="font-mono">devices.yaml</code> to inspect live set membership.
                  </EmptyDescription>
                </EmptyHeader>
              </Empty>
            </Card>
          )}
        </TabsContent>

        {/* Rendered Config Inspector */}
        <TabsContent value="config" className="mt-4 space-y-4">
          {[
            { label: 'nftables-sets.nft', content: rendered?.nftablesSets || '' },
            { label: 'dnsmasq.dhcp-hosts', content: rendered?.dnsmasqDhcpHosts || '' },
            { label: 'dnsmasq.hosts', content: rendered?.dnsmasqHosts || '' },
            { label: 'dnsmasq.addresses', content: rendered?.dnsmasqAddresses || '' },
            { label: 'devices.yaml', content: rendered?.devicesYaml || '' },
          ].map((file) => (
            <Card key={file.label}>
              <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
                <CardTitle className="font-mono text-xs">{file.label}</CardTitle>
                <Button
                  variant="ghost"
                  size="xs"
                  onClick={() => void copyToClipboard(file.content, file.label)}
                  disabled={!file.content}
                >
                  <Copy className="size-3" /> Copy
                </Button>
              </CardHeader>
              <CardContent>
                <pre className="max-h-60 overflow-auto rounded-md border bg-muted/30 p-3 font-mono text-[11px] leading-relaxed">
                  {file.content || '# (empty)'}
                </pre>
              </CardContent>
            </Card>
          ))}
        </TabsContent>
      </Tabs>

      {/* Add Override Dialog */}
      <Dialog
        open={ovOpen}
        onOpenChange={(open) => {
          if (submitting) return
          setOvOpen(open)
          if (!open) resetOverrideDialog()
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Add Temporary Override</DialogTitle>
            <DialogDescription>
              Override tag membership in SQLite without editing devices.yaml.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <div className="space-y-1.5">
              <Label>Device MAC or IP</Label>
              <Input
                value={ovTarget}
                onChange={(e) => setOvTarget(e.target.value)}
                list="policy-device-options"
                placeholder="Select a device or paste MAC / IP"
                className="font-mono text-xs"
              />
              <datalist id="policy-device-options">
                {devices.map((d) => (
                  <option key={d.macAddr || d.ipAddr} value={d.macAddr || d.ipAddr}>
                    {d.hostname || d.configName || d.ipAddr}
                  </option>
                ))}
              </datalist>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>Action</Label>
                <Select value={ovAction} onValueChange={setOvAction}>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="add">add</SelectItem>
                    <SelectItem value="remove">remove</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>Tag</Label>
                <Input
                  value={ovTag}
                  onChange={(e) => setOvTag(e.target.value)}
                  placeholder="paused"
                  className="font-mono text-xs"
                />
              </div>
            </div>
            <div className="space-y-1.5">
              <Label>Duration</Label>
              <Select value={ovDuration} onValueChange={setOvDuration}>
                <SelectTrigger className="w-full">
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
            <div className="space-y-1.5">
              <Label>Reason (optional)</Label>
              <Input
                value={ovReason}
                onChange={(e) => setOvReason(e.target.value)}
                placeholder="Firmware update, bedtime, etc."
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOvOpen(false)} disabled={submitting}>
              Cancel
            </Button>
            <Button onClick={handleCreateOverride} disabled={!ovTarget.trim() || submitting}>
              {submitting ? 'Applying…' : 'Apply Override'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Add Schedule Dialog */}
      <Dialog
        open={scOpen}
        onOpenChange={(open) => {
          if (submitting) return
          setScOpen(open)
          if (!open) resetScheduleDialog()
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Add Recurring Schedule</DialogTitle>
            <DialogDescription>Supports overnight windows (e.g. 21:00 to 07:00).</DialogDescription>
          </DialogHeader>
          <div className="space-y-3 text-sm">
            <div className="space-y-1.5">
              <Label>Schedule Name</Label>
              <Input
                value={scName}
                onChange={(e) => setScName(e.target.value)}
                placeholder="Kids bedtime"
              />
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>Target Type</Label>
                <Select value={scTargetType} onValueChange={setScTargetType}>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="tag">Tag group</SelectItem>
                    <SelectItem value="device">Single device</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>Target Value</Label>
                <Input
                  value={scTargetValue}
                  onChange={(e) => setScTargetValue(e.target.value)}
                  placeholder={scTargetType === 'tag' ? 'kids' : 'device-id / MAC'}
                  className="font-mono text-xs"
                />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>Action</Label>
                <Select value={scAction} onValueChange={setScAction}>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="add">add</SelectItem>
                    <SelectItem value="remove">remove</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="space-y-1.5">
                <Label>Tag</Label>
                <Input
                  value={scTag}
                  onChange={(e) => setScTag(e.target.value)}
                  placeholder="paused"
                  className="font-mono text-xs"
                />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label>Start (24h)</Label>
                <Input type="time" value={scStart} onChange={(e) => setScStart(e.target.value)} />
              </div>
              <div className="space-y-1.5">
                <Label>End (24h)</Label>
                <Input type="time" value={scEnd} onChange={(e) => setScEnd(e.target.value)} />
              </div>
            </div>
            <div className="space-y-1.5">
              <Label>Days</Label>
              <ToggleGroup
                type="multiple"
                variant="outline"
                size="sm"
                spacing={1}
                value={scDays}
                onValueChange={setScDays}
                className="flex-wrap"
              >
                {DAY_LABELS.map((lbl, idx) => (
                  <ToggleGroupItem key={lbl} value={String(idx)} className="px-2.5 text-xs">
                    {lbl}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setScOpen(false)} disabled={submitting}>
              Cancel
            </Button>
            <Button onClick={handleUpsertSchedule} disabled={!scName.trim() || !scTargetValue.trim() || submitting}>
              {submitting ? 'Saving…' : 'Save Schedule'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(o) => !o && !deleting && setDeleteTarget(null)}
        title={deleteTarget?.kind === 'override' ? 'Remove override?' : 'Delete schedule?'}
        description={`Remove "${deleteTarget?.label}"? This takes effect on the next reconciliation cycle.`}
        confirmLabel={deleteTarget?.kind === 'override' ? 'Remove' : 'Delete'}
        destructive
        loading={deleting}
        onConfirm={confirmDelete}
      />
    </div>
  )
}

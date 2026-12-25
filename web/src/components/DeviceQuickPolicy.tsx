import { useState } from 'react'
import { toast } from 'sonner'
import { Pause, Play, ShieldCheck, ShieldOff } from 'lucide-react'
import { Button } from './ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from './ui/dropdown-menu'
import { rpcClient } from '@/lib/client'
import { secondsUntilTomorrowMorning } from '@/lib/format'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

interface DeviceQuickPolicyProps {
  device: Device
  onChanged: () => void
  compact?: boolean
}

export function DeviceQuickPolicy({ device, onChanged, compact = false }: DeviceQuickPolicyProps) {
  const [busy, setBusy] = useState(false)

  const pauseOverride = device.activeOverrides?.find((o) => o.tag === 'paused' && o.action === 'add')
  const allowOverride = device.activeOverrides?.find((o) => o.tag === 'allow_internet' && o.action === 'add')
  const hasBaseAllow = device.tags?.includes('allow_internet')
  const isIotLike = device.vlan === 'iot' || device.vlan === 'cameras'
  const label = device.hostname || device.ipAddr

  const createOverride = async (
    tag: string,
    action: 'add' | 'remove',
    durationSeconds: number,
    reason: string,
    successMsg: string
  ) => {
    setBusy(true)
    try {
      await rpcClient.createOverride({
        mac: device.macAddr,
        ip: device.ipAddr,
        tag,
        action,
        durationSeconds: BigInt(durationSeconds),
        reason,
      })
      toast.success(successMsg)
      onChanged()
    } catch (err: any) {
      toast.error(err?.message || 'Failed to apply override')
    } finally {
      setBusy(false)
    }
  }

  const removeOverride = async (id: bigint, successMsg: string) => {
    setBusy(true)
    try {
      await rpcClient.deleteOverride({ id })
      toast.success(successMsg)
      onChanged()
    } catch (err: any) {
      toast.error(err?.message || 'Failed to remove override')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
      {device.isPaused && pauseOverride ? (
        <Button
          variant="outline"
          size={compact ? 'icon-xs' : 'sm'}
          disabled={busy}
          onClick={() => removeOverride(pauseOverride.id, `Resumed ${label}`)}
          className={
            compact
              ? 'size-7 border-[var(--status-warn)]/40 bg-[var(--status-warn)]/10 text-[var(--status-warn)] hover:bg-[var(--status-warn)]/20'
              : 'border-[var(--status-warn)]/40 bg-[var(--status-warn)]/10 text-[var(--status-warn)] hover:bg-[var(--status-warn)]/20'
          }
          title="Resume internet access"
        >
          <Play className="size-3.5" />
          {!compact && <span>Resume</span>}
        </Button>
      ) : (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size={compact ? 'icon-xs' : 'sm'}
              disabled={busy}
              className={compact ? 'size-7' : undefined}
              title="Pause internet"
            >
              <Pause className="size-3.5" />
              {!compact && <span>Pause</span>}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-44">
            <DropdownMenuLabel className="text-xs">Pause internet for</DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onClick={() =>
                createOverride('paused', 'add', 1800, 'Quick pause (30m)', `Paused ${label} for 30m`)
              }
            >
              30 minutes
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride('paused', 'add', 3600, 'Quick pause (1h)', `Paused ${label} for 1h`)
              }
            >
              1 hour
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride('paused', 'add', 7200, 'Quick pause (2h)', `Paused ${label} for 2h`)
              }
            >
              2 hours
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride(
                  'paused',
                  'add',
                  secondsUntilTomorrowMorning(7),
                  'Until tomorrow 07:00',
                  `Paused ${label} until 7 AM`
                )
              }
            >
              Until tomorrow (7 AM)
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onClick={() =>
                createOverride('paused', 'add', 0, 'Manual pause', `Paused ${label} until resumed`)
              }
            >
              Until resumed
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}

      {isIotLike && allowOverride ? (
        <Button
          variant="outline"
          size={compact ? 'icon-xs' : 'sm'}
          disabled={busy}
          onClick={() => removeOverride(allowOverride.id, `Revoked temp allow for ${label}`)}
          className={
            compact
              ? 'size-7 border-[var(--status-ok)]/40 bg-[var(--status-ok)]/10 text-[var(--status-ok)] hover:bg-[var(--status-ok)]/20'
              : 'border-[var(--status-ok)]/40 bg-[var(--status-ok)]/10 text-[var(--status-ok)] hover:bg-[var(--status-ok)]/20'
          }
          title="Revoke temporary internet access"
        >
          <ShieldOff className="size-3.5" />
          {!compact && <span>Revoke Allow</span>}
        </Button>
      ) : isIotLike && !hasBaseAllow ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="ghost"
              size={compact ? 'icon-xs' : 'sm'}
              disabled={busy}
              className={compact ? 'size-7' : undefined}
              title="Temporarily allow internet"
            >
              <ShieldCheck className="size-3.5" />
              {!compact && <span>Temp Allow</span>}
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-48">
            <DropdownMenuLabel className="text-xs">Allow internet for</DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onClick={() =>
                createOverride(
                  'allow_internet',
                  'add',
                  900,
                  'Firmware / setup (15m)',
                  `Allowed ${label} for 15m`
                )
              }
            >
              15 minutes
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride(
                  'allow_internet',
                  'add',
                  1800,
                  'Firmware / setup (30m)',
                  `Allowed ${label} for 30m`
                )
              }
            >
              30 minutes
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride(
                  'allow_internet',
                  'add',
                  3600,
                  'Firmware / setup (1h)',
                  `Allowed ${label} for 1h`
                )
              }
            >
              1 hour
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() =>
                createOverride(
                  'allow_internet',
                  'add',
                  86400,
                  'Temporary allow (24h)',
                  `Allowed ${label} for 24h`
                )
              }
            >
              24 hours
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </div>
  )
}

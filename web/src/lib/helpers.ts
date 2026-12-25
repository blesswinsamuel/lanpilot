import { ConnectError, Code } from '@connectrpc/connect'
import { toast } from 'sonner'
import type { Device, ReloadStatus } from '@/gen/lanpilot/v1/lanpilot_pb'

export function errorMessage(err: unknown, fallback = 'Unexpected error'): string {
  if (err instanceof ConnectError) {
    return err.rawMessage || err.message || fallback
  }
  if (err instanceof Error && err.message) {
    return err.message
  }
  return fallback
}

export function isUnauthenticatedError(err: unknown): boolean {
  return err instanceof ConnectError && err.code === Code.Unauthenticated
}

export function isDeviceOnline(d: Pick<Device, 'status'>): boolean {
  return d.status === 'active' || d.status === 'static'
}

export function isMacAddress(value: string): boolean {
  return /^([0-9a-fA-F]{2}[:-]){5}[0-9a-fA-F]{2}$/.test(value.trim())
}

export type StatusTone = 'ok' | 'warn' | 'err' | 'muted'

export function wanStatusMeta(status?: string): { tone: StatusTone; label: string } {
  if (status === 'down') return { tone: 'err', label: 'WAN Down' }
  if (status === 'degraded') return { tone: 'warn', label: 'WAN Degraded' }
  if (status === 'operational') return { tone: 'ok', label: 'WAN Online' }
  return { tone: 'muted', label: 'WAN Unknown' }
}

export function isReloadStatusError(rs?: ReloadStatus | null): boolean {
  if (!rs) return false
  return rs.dnsmasqOk === false || rs.nftablesOk === false || Boolean(rs.configError)
}

/**
 * Copy text to clipboard with an execCommand fallback for plain HTTP router origins
 * where navigator.clipboard is unavailable.
 */
export async function copyToClipboard(text: string, label = 'value'): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      toast.success(`Copied ${label}`)
      return true
    }
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    if (!ok) throw new Error('Copy command failed')
    toast.success(`Copied ${label}`)
    return true
  } catch {
    toast.error(`Failed to copy ${label}`)
    return false
  }
}

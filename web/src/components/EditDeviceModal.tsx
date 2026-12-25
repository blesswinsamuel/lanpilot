import { useState, useEffect } from 'react'
import { toast } from 'sonner'
import { AlertCircle, Check, Plus, Trash2, X } from 'lucide-react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { rpcClient } from '@/lib/client'
import { errorMessage } from '@/lib/helpers'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

interface EditDeviceModalProps {
  isOpen: boolean
  onClose: () => void
  device?: Device | null
  onSaved: () => void
}

const COMMON_TAGS = ['allow_internet', 'cast_target', 'kiosk', 'paused']
const COMMON_VLANS = ['trusted', 'iot', 'cameras', 'management', 'guest', 'lan']

export function EditDeviceModal({ isOpen, onClose, device, onSaved }: EditDeviceModalProps) {
  const [name, setName] = useState('')
  const [mac, setMac] = useState('')
  const [ip, setIp] = useState('')
  const [vlan, setVlan] = useState('')
  const [hostnamesStr, setHostnamesStr] = useState('')
  const [tags, setTags] = useState<string[]>([])
  const [newTagInput, setNewTagInput] = useState('')
  const [isSaving, setIsSaving] = useState(false)
  const [isDeleting, setIsDeleting] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isConfigured = Boolean(device?.isConfigured || device?.configId || device?.configName)

  useEffect(() => {
    if (!isOpen) return
    if (device) {
      setName(device.configName || device.hostname || '')
      setMac(device.macAddr || '')
      setIp(device.ipAddr || '')
      setVlan(device.vlan || 'trusted')
      setHostnamesStr(
        device.configHostnames && device.configHostnames.length > 0
          ? device.configHostnames.join(', ')
          : device.hostname || ''
      )
      setTags(device.tags ? [...device.tags] : [])
    } else {
      setName('')
      setMac('')
      setIp('')
      setVlan('trusted')
      setHostnamesStr('')
      setTags([])
    }
    setNewTagInput('')
    setError(null)
    setConfirmOpen(false)
  }, [isOpen, device])

  const handleAddTag = (tagToAdd?: string) => {
    const t = (tagToAdd || newTagInput).trim().toLowerCase()
    if (!t) return
    if (!tags.includes(t)) {
      setTags([...tags, t])
    }
    setNewTagInput('')
  }

  const handleRemoveTag = (tagToRemove: string) => {
    setTags(tags.filter((t) => t !== tagToRemove))
  }

  const deviceId =
    device?.configId ||
    (name ? name.toLowerCase().replace(/[^a-z0-9_-]/g, '-') : mac.replace(/:/g, '-'))

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)

    if (!mac.trim() && !ip.trim()) {
      setError('At least a MAC or IP address is required.')
      return
    }

    setIsSaving(true)
    try {
      const hostnames = hostnamesStr
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)

      await rpcClient.upsertConfigDevice({
        originalId: device?.configId || '',
        device: {
          $typeName: 'lanpilot.v1.ConfigDevice',
          id: deviceId,
          name: name.trim(),
          mac: mac.trim().toLowerCase(),
          vlan: vlan.trim().toLowerCase(),
          ip: ip.trim(),
          hostnames,
          tags,
        },
      })
      toast.success(`Saved reservation for ${name.trim() || ip.trim() || mac.trim()}`)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Failed to save device reservation'))
    } finally {
      setIsSaving(false)
    }
  }

  const handleDelete = async () => {
    if (!deviceId) return
    setIsDeleting(true)
    try {
      await rpcClient.deleteConfigDevice({ id: deviceId })
      toast.success(`Removed reservation for ${name || mac || deviceId}`)
      setConfirmOpen(false)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Failed to delete device reservation'))
      setConfirmOpen(false)
    } finally {
      setIsDeleting(false)
    }
  }

  return (
    <>
      <Dialog open={isOpen} onOpenChange={(open) => !open && !isSaving && !isDeleting && onClose()}>
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>
              {isConfigured ? 'Edit Device Reservation' : 'Reserve Device'}
            </DialogTitle>
            <DialogDescription>
              Saved to <code className="font-mono text-xs">devices.yaml</code> and applied to dnsmasq
              and nftables.
            </DialogDescription>
          </DialogHeader>

          {error && (
            <Alert variant="destructive">
              <AlertCircle className="size-4" />
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}

          <form onSubmit={handleSave} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="dev-name">Friendly Name</Label>
              <Input
                id="dev-name"
                placeholder="e.g. Living Room Apple TV"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="dev-mac">MAC Address</Label>
                <Input
                  id="dev-mac"
                  placeholder="00:11:22:33:44:55"
                  value={mac}
                  onChange={(e) => setMac(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="dev-ip">IP Address</Label>
                <Input
                  id="dev-ip"
                  placeholder="10.100.1.50"
                  value={ip}
                  onChange={(e) => setIp(e.target.value)}
                  className="font-mono text-xs"
                />
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="dev-vlan">VLAN / Segment</Label>
              <div className="flex flex-wrap gap-1.5">
                {COMMON_VLANS.map((v) => (
                  <Button
                    key={v}
                    type="button"
                    size="xs"
                    variant={vlan === v ? 'default' : 'outline'}
                    onClick={() => setVlan(v)}
                    className="font-mono text-[11px]"
                  >
                    {v}
                  </Button>
                ))}
              </div>
              <Input
                id="dev-vlan"
                placeholder="trusted, iot, cameras…"
                value={vlan}
                onChange={(e) => setVlan(e.target.value)}
                className="font-mono text-xs"
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="dev-hosts">DNS Hostnames</Label>
              <Input
                id="dev-hosts"
                placeholder="apple-tv, living-room"
                value={hostnamesStr}
                onChange={(e) => setHostnamesStr(e.target.value)}
                className="font-mono text-xs"
              />
              <p className="text-[11px] text-muted-foreground">Comma-separated aliases for local DNS.</p>
            </div>

            <div className="space-y-2">
              <Label>Policy Tags</Label>
              <div className="flex flex-wrap gap-1.5">
                {COMMON_TAGS.map((commonTag) => {
                  const isSelected = tags.includes(commonTag)
                  return (
                    <Button
                      key={commonTag}
                      type="button"
                      size="xs"
                      variant={isSelected ? 'secondary' : 'outline'}
                      onClick={() =>
                        isSelected ? handleRemoveTag(commonTag) : handleAddTag(commonTag)
                      }
                      className="font-mono text-[11px]"
                    >
                      {isSelected && <Check className="size-3" />}
                      {commonTag}
                    </Button>
                  )
                })}
              </div>

              <div className="flex gap-2">
                <Input
                  placeholder="Custom tag (e.g. server, lab)…"
                  value={newTagInput}
                  onChange={(e) => setNewTagInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault()
                      handleAddTag()
                    }
                  }}
                  className="font-mono text-xs"
                />
                <Button type="button" variant="outline" size="icon" onClick={() => handleAddTag()}>
                  <Plus className="size-4" />
                </Button>
              </div>

              {tags.length > 0 && (
                <div className="flex flex-wrap gap-1.5 rounded-md border bg-muted/30 p-2">
                  {tags.map((t) => (
                    <Badge key={t} variant="secondary" className="gap-1 font-mono text-[11px]">
                      <span>{t}</span>
                      <button
                        type="button"
                        onClick={() => handleRemoveTag(t)}
                        className="hover:text-destructive"
                        aria-label={`Remove tag ${t}`}
                      >
                        <X className="size-3" />
                      </button>
                    </Badge>
                  ))}
                </div>
              )}
            </div>

            <DialogFooter className="flex-row items-center justify-between sm:justify-between">
              {isConfigured ? (
                <Button
                  type="button"
                  variant="destructive"
                  size="sm"
                  onClick={() => setConfirmOpen(true)}
                  disabled={isDeleting || isSaving}
                >
                  <Trash2 className="size-3.5" />
                  Delete
                </Button>
              ) : (
                <div />
              )}

              <div className="flex items-center gap-2">
                <Button type="button" variant="outline" size="sm" onClick={onClose} disabled={isSaving}>
                  Cancel
                </Button>
                <Button type="submit" size="sm" disabled={isSaving || isDeleting}>
                  <Check className="size-3.5" />
                  {isSaving ? 'Saving…' : 'Save & Apply'}
                </Button>
              </div>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="Delete reservation?"
        description={`Remove "${name || mac || deviceId}" from devices.yaml and reload dnsmasq/nftables?`}
        confirmLabel="Delete"
        destructive
        loading={isDeleting}
        onConfirm={handleDelete}
      />
    </>
  )
}

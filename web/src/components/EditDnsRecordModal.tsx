import { useState, useEffect } from 'react'
import { toast } from 'sonner'
import { AlertCircle, Check, Trash2 } from 'lucide-react'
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
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { rpcClient } from '@/lib/client'
import { errorMessage } from '@/lib/helpers'
import type { ConfigDnsRecord } from '@/gen/lanpilot/v1/lanpilot_pb'

interface EditDnsRecordModalProps {
  isOpen: boolean
  onClose: () => void
  record?: ConfigDnsRecord | null
  onSaved: () => void
}

export function EditDnsRecordModal({ isOpen, onClose, record, onSaved }: EditDnsRecordModalProps) {
  const [name, setName] = useState('')
  const [ip, setIp] = useState('')
  const [aliasesStr, setAliasesStr] = useState('')
  const [isSaving, setIsSaving] = useState(false)
  const [isDeleting, setIsDeleting] = useState(false)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const isEditing = Boolean(record?.name)

  useEffect(() => {
    if (!isOpen) return
    if (record) {
      setName(record.name || '')
      setIp(record.ip || '')
      setAliasesStr(record.aliases?.join(', ') || '')
    } else {
      setName('')
      setIp('')
      setAliasesStr('')
    }
    setError(null)
    setConfirmOpen(false)
  }, [isOpen, record])

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setError(null)

    if (!name.trim()) {
      setError('Record hostname is required.')
      return
    }
    if (!ip.trim()) {
      setError('IP address is required.')
      return
    }

    setIsSaving(true)
    try {
      const aliases = aliasesStr
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)

      await rpcClient.upsertConfigDnsRecord({
        originalName: record?.name || '',
        record: {
          $typeName: 'lanpilot.v1.ConfigDnsRecord',
          name: name.trim().toLowerCase(),
          ip: ip.trim(),
          aliases,
        },
      })
      toast.success(`Saved DNS record "${name.trim().toLowerCase()}"`)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Failed to save DNS record'))
    } finally {
      setIsSaving(false)
    }
  }

  const handleDelete = async () => {
    if (!record?.name) return
    setIsDeleting(true)
    try {
      await rpcClient.deleteConfigDnsRecord({ name: record.name })
      toast.success(`Deleted DNS record "${record.name}"`)
      setConfirmOpen(false)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorMessage(err, 'Failed to delete DNS record'))
      setConfirmOpen(false)
    } finally {
      setIsDeleting(false)
    }
  }

  return (
    <>
      <Dialog open={isOpen} onOpenChange={(open) => !open && !isSaving && !isDeleting && onClose()}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{isEditing ? 'Edit DNS Record' : 'Add DNS Record'}</DialogTitle>
            <DialogDescription>
              Written to <code className="font-mono text-xs">devices.yaml</code> and reloaded into
              dnsmasq immediately.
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
              <Label htmlFor="dns-name">Host Name</Label>
              <Input
                id="dns-name"
                placeholder="e.g. photos, vaultwarden, nas"
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={isEditing}
                className="font-mono text-xs"
              />
              {isEditing && (
                <p className="text-[11px] text-muted-foreground">
                  Host name is the unique key and cannot be renamed directly.
                </p>
              )}
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="dns-ip">Target IP Address</Label>
              <Input
                id="dns-ip"
                placeholder="e.g. 10.100.1.200"
                value={ip}
                onChange={(e) => setIp(e.target.value)}
                className="font-mono text-xs"
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="dns-aliases">Aliases / FQDNs</Label>
              <Input
                id="dns-aliases"
                placeholder="photos.home.lan, *.home.example.com"
                value={aliasesStr}
                onChange={(e) => setAliasesStr(e.target.value)}
                className="font-mono text-xs"
              />
              <p className="text-[11px] text-muted-foreground">
                Comma-separated names. Entries starting with <code className="font-mono">*.</code>{' '}
                render as dnsmasq wildcard <code className="font-mono">address=</code> entries.
              </p>
            </div>

            <DialogFooter className="flex-row items-center justify-between sm:justify-between">
              {isEditing ? (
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
                  {isSaving ? 'Saving…' : 'Save Record'}
                </Button>
              </div>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="Delete DNS record?"
        description={`Remove "${record?.name}" from devices.yaml and reload dnsmasq?`}
        confirmLabel="Delete"
        destructive
        loading={isDeleting}
        onConfirm={handleDelete}
      />
    </>
  )
}

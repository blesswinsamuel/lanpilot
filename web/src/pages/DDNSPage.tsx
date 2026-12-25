import { useState } from 'react'
import { toast } from 'sonner'
import { Copy, ExternalLink, Globe, RefreshCw } from 'lucide-react'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { PageHeader } from '@/components/PageHeader'
import { StatusBadge } from '@/components/StatusBadge'
import { formatDateTime, formatRelativeTime } from '@/lib/format'
import { rpcClient } from '@/lib/client'
import { copyToClipboard, errorMessage } from '@/lib/helpers'
import { useRootOutletContext } from '@/components/RootLayout'
import type { DDNSHistoryRecord } from '@/gen/lanpilot/v1/lanpilot_pb'

export function DDNSPage() {
  const { ddns, fetchAllData } = useRootOutletContext()
  const [isSyncing, setIsSyncing] = useState(false)

  const handleCopy = (label: string, text: string) => {
    if (!text) return
    void copyToClipboard(text, label)
  }

  const handleForceSync = async () => {
    setIsSyncing(true)
    try {
      const res = await rpcClient.syncDDNS({ force: true })
      if (res.success) {
        toast.success(res.message || 'DDNS synchronized')
      } else {
        toast.error(res.message || 'Failed to sync DDNS')
      }
      await fetchAllData()
    } catch (err) {
      toast.error(errorMessage(err, 'Sync request failed'))
    } finally {
      setIsSyncing(false)
    }
  }

  const isEnabled = ddns?.enabled ?? false
  const status = ddns?.lastSyncStatus || (isEnabled ? 'pending' : 'disabled')
  const provider = ddns?.provider || 'none'
  const domains: string[] = ddns?.domains || []
  const ipv4 = ddns?.currentIpv4 || ''
  const ipv6 = ddns?.currentIpv6 || ''
  const lastSyncUnix = Number(ddns?.lastSyncUnix || 0)
  const lastMessage = ddns?.lastSyncMessage || ''
  const intervalSec = Number(ddns?.checkIntervalSeconds || 300)
  const history: DDNSHistoryRecord[] = ddns?.history || []

  const statusTone =
    status === 'success'
      ? 'ok'
      : status === 'failure'
      ? 'err'
      : status === 'pending'
      ? 'warn'
      : 'muted'

  return (
    <div className="space-y-5">
      <PageHeader
        title="Dynamic DNS"
        description="Keep public DNS records synchronized with your router's WAN IP"
        badge={
          <StatusBadge
            tone={statusTone}
            label={status === 'success' ? 'Synchronized' : status === 'failure' ? 'Failed' : status}
            className="capitalize"
          />
        }
        actions={
          <Button onClick={handleForceSync} disabled={isSyncing || !isEnabled} size="sm">
            <RefreshCw className={isSyncing ? 'size-3.5 animate-spin' : 'size-3.5'} />
            {isSyncing ? 'Syncing…' : 'Sync Now'}
          </Button>
        }
      />

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Card size="sm">
          <CardContent className="space-y-1">
            <div className="text-xs text-muted-foreground">Public IPv4 (A)</div>
            <div className="flex items-center justify-between gap-2">
              <span className="truncate font-mono text-base font-semibold">
                {ipv4 || <span className="text-sm font-normal text-muted-foreground">Not detected</span>}
              </span>
              {ipv4 && (
                <Button variant="ghost" size="icon-xs" onClick={() => handleCopy('IPv4', ipv4)}>
                  <Copy className="size-3.5 text-muted-foreground" />
                </Button>
              )}
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1">
            <div className="text-xs text-muted-foreground">Public IPv6 (AAAA)</div>
            <div className="flex items-center justify-between gap-2">
              <span className="truncate font-mono text-xs font-semibold" title={ipv6 || undefined}>
                {ipv6 || <span className="font-normal text-muted-foreground">None</span>}
              </span>
              {ipv6 && (
                <Button variant="ghost" size="icon-xs" onClick={() => handleCopy('IPv6', ipv6)}>
                  <Copy className="size-3.5 text-muted-foreground" />
                </Button>
              )}
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1">
            <div className="text-xs text-muted-foreground">Provider</div>
            <div className="font-mono text-base font-semibold capitalize">{provider}</div>
            <div className="truncate text-[11px] text-muted-foreground" title={lastMessage || undefined}>
              {lastMessage || (isEnabled ? 'Running on schedule' : 'DDNS_PROVIDER not configured')}
            </div>
          </CardContent>
        </Card>

        <Card size="sm">
          <CardContent className="space-y-1">
            <div className="text-xs text-muted-foreground">Last Sync</div>
            <div className="font-mono text-base font-semibold">
              {lastSyncUnix > 0 ? formatRelativeTime(lastSyncUnix) : '--'}
            </div>
            <div className="text-[11px] text-muted-foreground">
              {isEnabled ? `Every ${Math.round(intervalSec / 60)}m` : 'Paused'}
            </div>
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Configured Domains</CardTitle>
          <CardDescription>
            Hostnames updated via <span className="font-medium capitalize text-foreground">{provider}</span>
          </CardDescription>
        </CardHeader>
        <CardContent>
          {domains.length > 0 ? (
            <div className="flex flex-wrap gap-2">
              {domains.map((dom) => (
                <a
                  key={dom}
                  href={`https://${dom}`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1.5 rounded-md border bg-muted/30 px-2.5 py-1.5 font-mono text-xs transition-colors hover:bg-muted"
                >
                  <span>{dom}</span>
                  <ExternalLink className="size-3 text-muted-foreground" />
                </a>
              ))}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              No domains configured. Set <code className="font-mono text-xs">DDNS_DOMAINS</code> to enable updates.
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Sync History</CardTitle>
          <CardDescription>Recent update attempts recorded in SQLite</CardDescription>
        </CardHeader>
        <CardContent className="p-0">
          {history.length === 0 ? (
            <Empty className="py-10">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <Globe />
                </EmptyMedia>
                <EmptyTitle>No DDNS history yet</EmptyTitle>
                <EmptyDescription>Update logs appear here after the first sync cycle.</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <>
              <div className="hidden md:block">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead className="pl-4">Timestamp</TableHead>
                      <TableHead>Provider</TableHead>
                      <TableHead>IPv4</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead className="pr-4">Message</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {history.map((record) => (
                      <TableRow key={String(record.id)}>
                        <TableCell className="pl-4 whitespace-nowrap font-mono text-xs">
                          {formatDateTime(Number(record.timestampUnix || 0))}
                        </TableCell>
                        <TableCell className="font-mono text-xs capitalize">
                          {record.provider || '--'}
                        </TableCell>
                        <TableCell className="font-mono text-xs">{record.ipv4 || '--'}</TableCell>
                        <TableCell>
                          <StatusBadge
                            tone={record.status === 'success' ? 'ok' : 'err'}
                            label={record.status}
                            className="text-[11px]"
                          />
                        </TableCell>
                        <TableCell
                          className="max-w-[300px] truncate pr-4 text-xs text-muted-foreground"
                          title={record.message}
                        >
                          {record.message || '--'}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>

              <div className="divide-y md:hidden">
                {history.map((record) => (
                  <div key={String(record.id)} className="space-y-1 px-3.5 py-3 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {formatDateTime(Number(record.timestampUnix || 0))}
                      </span>
                      <StatusBadge
                        tone={record.status === 'success' ? 'ok' : 'err'}
                        label={record.status}
                        className="text-[10px]"
                      />
                    </div>
                    <div className="font-mono text-[11px]">
                      {record.ipv4 || '--'} · <span className="capitalize">{record.provider || '--'}</span>
                    </div>
                    {record.message && <div className="text-[11px] text-muted-foreground">{record.message}</div>}
                  </div>
                ))}
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  )
}

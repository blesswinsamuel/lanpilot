import { useEffect, useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTheme } from 'next-themes'
import {
  Activity,
  FileText,
  Globe,
  Laptop,
  LayoutDashboard,
  Moon,
  Network,
  RefreshCw,
  ScrollText,
  Server,
  Shield,
  Sun,
  Waypoints,
} from 'lucide-react'
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from '@/components/ui/command'
import { getDeviceCategory } from '@/lib/device-icons'
import type { Device } from '@/gen/lanpilot/v1/lanpilot_pb'

interface CommandPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  devices: Device[]
  onRefresh: () => void
  onReloadConfig: () => void
}

const navRoutes = [
  { to: '/overview', label: 'Overview', icon: LayoutDashboard, keywords: 'home dashboard cpu memory wan' },
  { to: '/devices', label: 'Devices', icon: Laptop, keywords: 'clients hosts inventory mac ip' },
  { to: '/connections', label: 'Connections', icon: Network, keywords: 'conntrack sockets tcp udp' },
  { to: '/leases', label: 'DHCP Leases', icon: FileText, keywords: 'dnsmasq dynamic static' },
  { to: '/dns', label: 'DNS Records', icon: Server, keywords: 'hosts alias cname wildcard' },
  { to: '/policy', label: 'Access & Policy', icon: Shield, keywords: 'nftables override schedule pause' },
  { to: '/health', label: 'Internet Health', icon: Activity, keywords: 'wan latency jitter ping outage' },
  { to: '/tailscale', label: 'Tailscale', icon: Waypoints, keywords: 'vpn tailnet peers derp' },
  { to: '/ddns', label: 'DDNS', icon: Globe, keywords: 'dynamic dns cloudflare duckdns' },
  { to: '/audit', label: 'Audit Log', icon: ScrollText, keywords: 'history changes events' },
]

export function CommandPalette({
  open,
  onOpenChange,
  devices,
  onRefresh,
  onReloadConfig,
}: CommandPaletteProps) {
  const navigate = useNavigate()
  const { resolvedTheme, setTheme } = useTheme()
  const [query, setQuery] = useState('')

  useEffect(() => {
    if (!open) setQuery('')
  }, [open])

  const filteredDevices = useMemo(() => {
    const q = query.trim().toLowerCase()
    const matches = q
      ? devices.filter((d) => {
          const hay = `${d.hostname} ${d.configName} ${d.ipAddr} ${d.macAddr} ${d.vendor} ${d.vlan}`.toLowerCase()
          return hay.includes(q)
        })
      : devices
    return matches.slice(0, 60)
  }, [devices, query])

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        onOpenChange(!open)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, onOpenChange])

  const run = (fn: () => void) => {
    onOpenChange(false)
    fn()
  }

  return (
    <CommandDialog
      open={open}
      onOpenChange={onOpenChange}
      title="Quick Jump"
      description="Jump to pages, devices, or router actions"
    >
      <Command>
        <CommandInput
          placeholder="Jump to a page, device, IP, or action…"
          value={query}
          onValueChange={setQuery}
        />
        <CommandList className="max-h-[65vh]">
          <CommandEmpty>No matching pages or devices.</CommandEmpty>

          <CommandGroup heading="Pages">
            {navRoutes.map((item) => {
              const Icon = item.icon
              return (
                <CommandItem
                  key={item.to}
                  value={`${item.label} ${item.keywords}`}
                  onSelect={() => run(() => navigate(item.to))}
                >
                  <Icon className="text-muted-foreground" />
                  <span>{item.label}</span>
                </CommandItem>
              )
            })}
          </CommandGroup>

          <CommandSeparator />

          <CommandGroup heading="Actions">
            <CommandItem value="refresh data sync now" onSelect={() => run(onRefresh)}>
              <RefreshCw className="text-muted-foreground" />
              <span>Refresh live data</span>
              <CommandShortcut>↻</CommandShortcut>
            </CommandItem>
            <CommandItem value="reload config validate dnsmasq nftables" onSelect={() => run(onReloadConfig)}>
              <Shield className="text-muted-foreground" />
              <span>Validate &amp; reload dnsmasq / nftables</span>
            </CommandItem>
            <CommandItem
              value="view unknown new devices filter"
              onSelect={() => run(() => navigate('/devices?filter=unknown'))}
            >
              <Laptop className="text-muted-foreground" />
              <span>Review new / unknown devices</span>
            </CommandItem>
            <CommandItem
              value="toggle theme dark light mode"
              onSelect={() => run(() => setTheme(resolvedTheme === 'dark' ? 'light' : 'dark'))}
            >
              {resolvedTheme === 'dark' ? (
                <Sun className="text-muted-foreground" />
              ) : (
                <Moon className="text-muted-foreground" />
              )}
              <span>Switch to {resolvedTheme === 'dark' ? 'light' : 'dark'} theme</span>
            </CommandItem>
          </CommandGroup>

          {devices.length > 0 && (
            <>
              <CommandSeparator />
              <CommandGroup heading={`Devices (${devices.length})`}>
                {filteredDevices.map((d) => {
                  const { icon: Icon } = getDeviceCategory(d.hostname, d.vendor)
                  const label = d.hostname || d.configName || d.vendor || d.ipAddr
                  return (
                    <CommandItem
                      key={d.macAddr || d.ipAddr}
                      value={`${label} ${d.ipAddr} ${d.macAddr} ${d.vendor || ''} ${d.vlan || ''}`}
                      onSelect={() => run(() => navigate(`/devices/${encodeURIComponent(d.ipAddr)}`))}
                    >
                      <Icon className="text-muted-foreground" />
                      <span className="truncate flex-1">{label}</span>
                      <span className="font-mono text-[11px] text-muted-foreground shrink-0">
                        {d.ipAddr}
                      </span>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            </>
          )}
        </CommandList>
      </Command>
    </CommandDialog>
  )
}

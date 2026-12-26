import { NavLink, useLocation } from 'react-router-dom'
import { useTheme } from 'next-themes'
import {
  Activity,
  FileText,
  Globe,
  Laptop,
  LayoutDashboard,
  LogOut,
  Monitor,
  Moon,
  Network,
  Radio,
  Router,
  ScrollText,
  Server,
  Shield,
  Sun,
  Waypoints,
} from 'lucide-react'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  SidebarSeparator,
  useSidebar,
} from '@/components/ui/sidebar'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Button } from '@/components/ui/button'
import { StatusDot } from '@/components/StatusBadge'
import { wanStatusMeta } from '@/lib/helpers'
import { cn } from '@/lib/utils'

interface AppSidebarProps {
  interfaceName?: string
  subnetCidr?: string
  isConnected: boolean
  devicesCount: number
  unknownCount: number
  activeOverridesCount: number
  internetStatus?: string
  ddnsEnabled?: boolean
  ddnsStatus?: string
  authEnabled: boolean
  onLogout: () => void
}

interface NavItem {
  to: string
  label: string
  icon: React.ElementType
  badge?: string
  badgeTone?: 'warn' | 'muted'
  dotTone?: 'ok' | 'warn' | 'err' | 'muted'
}

export function AppSidebar({
  interfaceName,
  subnetCidr,
  isConnected,
  devicesCount,
  unknownCount,
  activeOverridesCount,
  internetStatus,
  ddnsEnabled,
  ddnsStatus,
  authEnabled,
  onLogout,
}: AppSidebarProps) {
  const { pathname } = useLocation()
  const { setOpenMobile, state } = useSidebar()
  const { theme, setTheme } = useTheme()

  const groups: { title: string; items: NavItem[] }[] = [
    {
      title: 'Monitor',
      items: [
        { to: '/overview', label: 'Overview', icon: LayoutDashboard },
        {
          to: '/devices',
          label: 'Devices',
          icon: Laptop,
          badge: unknownCount > 0 ? `${unknownCount}` : devicesCount > 0 ? `${devicesCount}` : undefined,
          badgeTone: unknownCount > 0 ? ('warn' as const) : ('muted' as const),
        },
        { to: '/connections', label: 'Connections', icon: Network },
      ],
    },
    {
      title: 'Network',
      items: [
        { to: '/leases', label: 'DHCP Leases', icon: FileText },
        { to: '/dns', label: 'DNS Records', icon: Server },
        {
          to: '/policy',
          label: 'Access & Policy',
          icon: Shield,
          badge: activeOverridesCount > 0 ? `${activeOverridesCount}` : undefined,
          badgeTone: 'warn' as const,
        },
      ],
    },
    {
      title: 'System',
      items: [
        {
          to: '/health',
          label: 'Internet Health',
          icon: Activity,
          dotTone: wanStatusMeta(internetStatus).tone,
        },
        { to: '/tailscale', label: 'Tailscale', icon: Waypoints },
        {
          to: '/ddns',
          label: 'DDNS',
          icon: Globe,
          dotTone: ddnsEnabled
            ? ddnsStatus === 'success'
              ? ('ok' as const)
              : ddnsStatus === 'failure'
              ? ('err' as const)
              : ('warn' as const)
            : undefined,
        },
        { to: '/events', label: 'Events', icon: Radio },
        { to: '/audit', label: 'Audit Log', icon: ScrollText },
      ],
    },
  ]

  const ThemeIcon = theme === 'light' ? Sun : theme === 'dark' ? Moon : Monitor

  return (
    <Sidebar collapsible="icon" variant="sidebar">
      <SidebarHeader className="h-14 justify-center px-3">
        <NavLink
          to="/overview"
          onClick={() => setOpenMobile(false)}
          className="flex items-center gap-2.5 overflow-hidden"
        >
          <div className="flex size-7 shrink-0 items-center justify-center rounded-md bg-primary text-primary-foreground shadow-xs">
            <Router className="size-4" />
          </div>
          <div className="grid flex-1 text-left leading-tight group-data-[collapsible=icon]:hidden">
            <span className="truncate text-sm font-semibold tracking-tight">LAN Pilot</span>
            <span className="truncate font-mono text-[10px] text-muted-foreground">
              {[interfaceName, subnetCidr].filter(Boolean).join(' · ') || 'Router Control Plane'}
            </span>
          </div>
        </NavLink>
      </SidebarHeader>

      <SidebarSeparator className="mx-0" />

      <SidebarContent className="gap-0">
        {groups.map((group) => (
          <SidebarGroup key={group.title} className="py-2">
            <SidebarGroupLabel className="text-[10px] font-medium uppercase tracking-wider text-muted-foreground/80">
              {group.title}
            </SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                {group.items.map((item) => {
                  const Icon = item.icon
                  const isActive =
                    item.to === '/devices'
                      ? pathname === '/devices' || pathname.startsWith('/devices/')
                      : pathname === item.to

                  return (
                    <SidebarMenuItem key={item.to}>
                      <SidebarMenuButton asChild isActive={isActive} tooltip={item.label}>
                        <NavLink to={item.to} onClick={() => setOpenMobile(false)}>
                          <Icon className="size-4" />
                          <span>{item.label}</span>
                        </NavLink>
                      </SidebarMenuButton>
                      {item.badge !== undefined && (
                        <SidebarMenuBadge
                          className={cn(
                            'font-mono text-[10px]',
                            item.badgeTone === 'warn'
                              ? 'rounded-sm bg-[var(--status-warn)]/15 px-1.5 text-[var(--status-warn)]'
                              : 'text-muted-foreground'
                          )}
                        >
                          {item.badge}
                        </SidebarMenuBadge>
                      )}
                      {item.badge === undefined && item.dotTone && (
                        <SidebarMenuBadge className="pointer-events-none">
                          <StatusDot tone={item.dotTone} />
                        </SidebarMenuBadge>
                      )}
                    </SidebarMenuItem>
                  )
                })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ))}
      </SidebarContent>

      <SidebarSeparator className="mx-0" />

      <SidebarFooter className="p-2">
        <div
          className={cn(
            'flex items-center gap-1',
            state === 'collapsed' ? 'flex-col' : 'justify-between px-1'
          )}
        >
          <div className="flex items-center gap-2 text-xs text-muted-foreground group-data-[collapsible=icon]:hidden">
            <StatusDot tone={isConnected ? 'ok' : 'err'} />
            <span>{isConnected ? 'Live' : 'Offline'}</span>
          </div>
          <div className={cn('flex items-center gap-0.5', state === 'collapsed' && 'flex-col')}>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon-sm" title="Theme" aria-label="Change theme">
                  <ThemeIcon className="size-3.5" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent side="top" align="end" className="w-32">
                <DropdownMenuItem onClick={() => setTheme('light')}>
                  <Sun className="size-3.5" /> Light
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => setTheme('dark')}>
                  <Moon className="size-3.5" /> Dark
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => setTheme('system')}>
                  <Monitor className="size-3.5" /> System
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            {authEnabled && (
              <Button variant="ghost" size="icon-sm" onClick={onLogout} title="Sign out" aria-label="Sign out">
                <LogOut className="size-3.5" />
              </Button>
            )}
          </div>
        </div>
      </SidebarFooter>

      <SidebarRail />
    </Sidebar>
  )
}

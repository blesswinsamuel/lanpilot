import { useEffect, useState, useCallback, useMemo } from 'react'
import { Outlet, NavLink, useOutletContext, useSearchParams } from 'react-router-dom'
import {
  LayoutDashboard,
  Laptop,
  Network,
  FileText,
  Server,
  Shield,
  Activity,
  Globe,
  ScrollText,
  Waypoints,
  RefreshCw,
  Moon,
  Sun,
  LogOut,
  Menu,
  AlertTriangle,
  Radio,
} from 'lucide-react'
import { Button } from './ui/button'
import { Badge } from './ui/badge'
import { Sheet, SheetContent, SheetTrigger } from './ui/sheet'
import { Separator } from './ui/separator'
import { LoginPage } from './LoginPage'
import { rpcClient, setOnUnauthenticated } from '@/lib/client'
import { cn } from '@/lib/utils'
import { type Period, isPeriod, getPeriodRange, PERIODS } from '@/lib/period'
import type {
  GetOverviewResponse,
  Device,
  GetInternetHealthResponse,
  GetDDNSStatusResponse,
  GetSystemHealthResponse,
} from '@/gen/lanpilot/v1/lanpilot_pb'

export interface RootOutletContext {
  overview: GetOverviewResponse | null
  devices: Device[]
  health: GetInternetHealthResponse | null
  ddns: GetDDNSStatusResponse | null
  systemHealth: GetSystemHealthResponse | null
  isLive: boolean
  isRefreshing: boolean
  error: string | null
  fetchAllData: () => Promise<void>
  period: Period
  setPeriod: (period: Period) => void
  fromUnix: number
  toUnix: number
}

export function useRootOutletContext() {
  return useOutletContext<RootOutletContext>()
}

interface NavItem {
  to: string
  label: string
  icon: React.ElementType
  badge?: number | string
  badgeVariant?: 'default' | 'warn' | 'dot-ok' | 'dot-err' | 'dot-warn'
}

export function RootLayout() {
  const [authChecked, setAuthChecked] = useState(false)
  const [authEnabled, setAuthEnabled] = useState(false)
  const [authenticated, setAuthenticated] = useState(false)

  const [isDark, setIsDark] = useState(true)
  const [mobileNavOpen, setMobileNavOpen] = useState(false)

  const [searchParams, setSearchParams] = useSearchParams()
  const periodParam = searchParams.get('period')
  const period: Period = periodParam === '24h' ? '1d' : isPeriod(periodParam) ? periodParam : '1d'

  const handlePeriodChange = useCallback(
    (newPeriod: Period) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          next.set('period', newPeriod)
          return next
        },
        { replace: true }
      )
    },
    [setSearchParams]
  )

  const [overview, setOverview] = useState<GetOverviewResponse | null>(null)
  const [devices, setDevices] = useState<Device[]>([])
  const [health, setHealth] = useState<GetInternetHealthResponse | null>(null)
  const [ddns, setDdns] = useState<GetDDNSStatusResponse | null>(null)
  const [systemHealth, setSystemHealth] = useState<GetSystemHealthResponse | null>(null)
  const [isRefreshing, setIsRefreshing] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const checkAuth = useCallback(async () => {
    try {
      const st = await rpcClient.getAuthStatus({})
      setAuthEnabled(st.authEnabled)
      setAuthenticated(st.authenticated)
    } catch {
      setAuthenticated(true)
    } finally {
      setAuthChecked(true)
    }
  }, [])

  useEffect(() => {
    setOnUnauthenticated(() => {
      setAuthEnabled(true)
      setAuthenticated(false)
    })
    checkAuth()
    return () => setOnUnauthenticated(null)
  }, [checkAuth])

  const fetchAllData = useCallback(
    async (isManual = false) => {
      if (!authenticated) return
      if (isManual) setIsRefreshing(true)
      try {
        const { fromUnix: from, toUnix: to } = getPeriodRange(period)
        const [ov, dev, hl, ddnsRes, sysRes] = await Promise.all([
          rpcClient.getOverview({ fromUnix: BigInt(from), toUnix: BigInt(to) }),
          rpcClient.listDevices({ fromUnix: BigInt(from), toUnix: BigInt(to) }),
          rpcClient.getInternetHealth({}),
          rpcClient.getDDNSStatus({}).catch(() => null),
          rpcClient.getSystemHealth({}).catch(() => null),
        ])
        setOverview(ov)
        setDevices(dev.devices || [])
        setHealth(hl)
        if (ddnsRes) setDdns(ddnsRes)
        if (sysRes) setSystemHealth(sysRes)
        setError(null)
      } catch (err: any) {
        setError(err?.message || 'Failed to connect to lanpilot service')
      } finally {
        if (isManual) setIsRefreshing(false)
      }
    },
    [period, authenticated]
  )

  useEffect(() => {
    if (!authChecked || !authenticated) return
    fetchAllData(false)
    const interval = setInterval(() => fetchAllData(false), 15000)
    return () => clearInterval(interval)
  }, [authChecked, authenticated, fetchAllData])

  const handleManualRefresh = useCallback(() => fetchAllData(true), [fetchAllData])

  const handleLogout = async () => {
    try {
      await rpcClient.logout({})
    } finally {
      setAuthenticated(false)
    }
  }

  const toggleTheme = () => {
    const root = document.documentElement
    if (isDark) {
      root.classList.remove('dark')
      setIsDark(false)
    } else {
      root.classList.add('dark')
      setIsDark(true)
    }
  }

  const { fromUnix, toUnix } = useMemo(() => getPeriodRange(period), [period])
  const isConnected = !error && !!overview

  const unknownCount = useMemo(
    () => devices.filter((d) => !d.isConfigured && (d.status === 'active' || d.status === 'static')).length,
    [devices]
  )

  const reloadHasError = Boolean(
    systemHealth?.reloadStatus &&
      (!systemHealth.reloadStatus.dnsmasqOk ||
        !systemHealth.reloadStatus.nftablesOk ||
        systemHealth.reloadStatus.configError)
  )

  const navGroups: { title: string; items: NavItem[] }[] = useMemo(
    () => [
      {
        title: 'Monitor',
        items: [
          { to: '/overview', label: 'Overview', icon: LayoutDashboard },
          {
            to: '/devices',
            label: 'Devices',
            icon: Laptop,
            badge: unknownCount > 0 ? `${unknownCount} new` : devices.length || undefined,
            badgeVariant: unknownCount > 0 ? 'warn' : 'default',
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
            badge: systemHealth?.activeOverridesCount || undefined,
            badgeVariant: systemHealth?.activeOverridesCount ? 'warn' : 'default',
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
            badgeVariant:
              overview?.internetStatus === 'down'
                ? 'dot-err'
                : overview?.internetStatus === 'degraded'
                ? 'dot-warn'
                : 'dot-ok',
          },
          { to: '/tailscale', label: 'Tailscale', icon: Waypoints },
          {
            to: '/ddns',
            label: 'DDNS',
            icon: Globe,
            badgeVariant: ddns?.enabled
              ? ddns.lastSyncStatus === 'success'
                ? 'dot-ok'
                : ddns.lastSyncStatus === 'failure'
                ? 'dot-err'
                : 'dot-warn'
              : undefined,
          },
          { to: '/audit', label: 'Audit Log', icon: ScrollText },
        ],
      },
    ],
    [unknownCount, devices.length, systemHealth?.activeOverridesCount, overview?.internetStatus, ddns]
  )

  const outletContext: RootOutletContext = useMemo(
    () => ({
      overview,
      devices,
      health,
      ddns,
      systemHealth,
      isLive: isConnected,
      isRefreshing,
      error,
      fetchAllData: handleManualRefresh,
      period,
      setPeriod: handlePeriodChange,
      fromUnix,
      toUnix,
    }),
    [overview, devices, health, ddns, systemHealth, isConnected, isRefreshing, error, handleManualRefresh, period, handlePeriodChange, fromUnix, toUnix]
  )

  if (!authChecked) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background text-sm text-muted-foreground">
        Loading LAN Pilot…
      </div>
    )
  }

  if (authEnabled && !authenticated) {
    return (
      <LoginPage
        onSuccess={() => {
          setAuthenticated(true)
        }}
      />
    )
  }

  const sidebarContent = (onNavigate?: () => void) => (
    <div className="flex flex-col h-full bg-sidebar text-sidebar-foreground">
      {/* Brand */}
      <div className="h-14 px-4 flex items-center gap-2.5 border-b border-sidebar-border shrink-0">
        <div className="w-7 h-7 bg-sidebar-primary text-sidebar-primary-foreground flex items-center justify-center">
          <Activity className="w-4 h-4" />
        </div>
        <div className="min-w-0">
          <div className="font-semibold text-sm leading-none tracking-tight truncate">LAN Pilot</div>
          <div className="text-[11px] text-muted-foreground font-mono mt-0.5 truncate">
            {overview?.interfaceName || 'lan'} • {overview?.lanSubnetCidr || '10.100.0.0/16'}
          </div>
        </div>
      </div>

      {/* Nav Groups */}
      <nav className="flex-1 overflow-y-auto px-2.5 py-3 space-y-5">
        {navGroups.map((group) => (
          <div key={group.title}>
            <div className="px-2.5 mb-1.5 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
              {group.title}
            </div>
            <div className="space-y-0.5">
              {group.items.map((item) => {
                const Icon = item.icon
                return (
                  <NavLink
                    key={item.to}
                    to={item.to}
                    onClick={onNavigate}
                    className={({ isActive }) =>
                      cn(
                        'flex items-center justify-between gap-2 px-2.5 py-1.5 text-sm transition-colors',
                        isActive
                          ? 'bg-sidebar-accent text-sidebar-accent-foreground font-medium'
                          : 'text-muted-foreground hover:bg-sidebar-accent/50 hover:text-sidebar-foreground'
                      )
                    }
                  >
                    <span className="flex items-center gap-2.5 min-w-0">
                      <Icon className="w-4 h-4 shrink-0" />
                      <span className="truncate">{item.label}</span>
                    </span>
                    {item.badge !== undefined && (
                      <span
                        className={cn(
                          'text-[10px] font-mono px-1.5 py-0.5 shrink-0',
                          item.badgeVariant === 'warn'
                            ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400 font-semibold'
                            : 'bg-muted text-muted-foreground'
                        )}
                      >
                        {item.badge}
                      </span>
                    )}
                    {item.badge === undefined && item.badgeVariant?.startsWith('dot-') && (
                      <span
                        className={cn(
                          'w-1.5 h-1.5 rounded-full shrink-0',
                          item.badgeVariant === 'dot-ok' && 'bg-emerald-500',
                          item.badgeVariant === 'dot-warn' && 'bg-amber-500',
                          item.badgeVariant === 'dot-err' && 'bg-destructive'
                        )}
                      />
                    )}
                  </NavLink>
                )
              })}
            </div>
          </div>
        ))}
      </nav>

      {/* Footer */}
      <div className="p-2.5 border-t border-sidebar-border flex items-center justify-between gap-1 shrink-0">
        <div className="flex items-center gap-1.5 px-2 text-xs text-muted-foreground">
          <span
            className={cn(
              'w-1.5 h-1.5 rounded-full',
              isConnected ? 'bg-emerald-500' : 'bg-destructive'
            )}
          />
          <span>{isConnected ? 'Connected' : 'Offline'}</span>
        </div>
        <div className="flex items-center gap-1">
          <Button
            variant="ghost"
            size="icon"
            className="h-7 w-7"
            onClick={toggleTheme}
            title="Toggle theme"
          >
            {isDark ? <Sun className="w-3.5 h-3.5 text-amber-400" /> : <Moon className="w-3.5 h-3.5" />}
          </Button>
          {authEnabled && (
            <Button
              variant="ghost"
              size="icon"
              className="h-7 w-7"
              onClick={handleLogout}
              title="Sign out"
            >
              <LogOut className="w-3.5 h-3.5" />
            </Button>
          )}
        </div>
      </div>
    </div>
  )

  return (
    <div className="min-h-screen bg-background flex">
      {/* Desktop Sidebar */}
      <aside className="hidden lg:flex lg:w-60 lg:shrink-0 lg:flex-col border-r border-sidebar-border sticky top-0 h-screen">
        {sidebarContent()}
      </aside>

      {/* Main Content Area */}
      <div className="flex-1 min-w-0 flex flex-col">
        {/* Top Bar */}
        <header className="h-14 border-b bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/60 sticky top-0 z-40 px-4 flex items-center justify-between gap-3 shrink-0">
          <div className="flex items-center gap-2">
            <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
              <SheetTrigger asChild>
                <Button variant="ghost" size="icon" className="lg:hidden h-8 w-8">
                  <Menu className="w-4 h-4" />
                </Button>
              </SheetTrigger>
              <SheetContent side="left" className="p-0 w-60">
                {sidebarContent(() => setMobileNavOpen(false))}
              </SheetContent>
            </Sheet>

            <Badge
              variant={overview?.internetStatus === 'down' ? 'destructive' : 'outline'}
              className={cn(
                'gap-1.5 text-xs font-normal',
                overview?.internetStatus === 'degraded' &&
                  'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400',
                overview?.internetStatus !== 'down' &&
                  overview?.internetStatus !== 'degraded' &&
                  'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
              )}
            >
              <Radio className="w-3 h-3" />
              <span className="hidden sm:inline">
                {overview?.internetStatus === 'degraded'
                  ? 'Internet Degraded'
                  : overview?.internetStatus === 'down'
                  ? 'Internet Offline'
                  : 'Internet Online'}
              </span>
            </Badge>

            {reloadHasError && (
              <NavLink to="/policy">
                <Badge variant="destructive" className="gap-1 text-xs font-normal cursor-pointer">
                  <AlertTriangle className="w-3 h-3" />
                  Reload Error
                </Badge>
              </NavLink>
            )}
          </div>

          <div className="flex items-center gap-2">
            {/* Global Period Selector */}
            <div className="flex items-center bg-muted p-0.5 border border-border/50 shrink-0">
              {PERIODS.map((p) => (
                <button
                  key={p}
                  type="button"
                  onClick={() => handlePeriodChange(p)}
                  className={cn(
                    'px-2 py-0.5 text-xs font-mono font-medium transition-colors cursor-pointer',
                    period === p
                      ? 'bg-background text-foreground shadow-xs font-semibold'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  {p}
                </button>
              ))}
            </div>

            <Separator orientation="vertical" className="h-5 hidden sm:block" />

            <Button
              variant="outline"
              size="icon"
              className="h-8 w-8"
              onClick={handleManualRefresh}
              disabled={isRefreshing}
              title="Refresh"
            >
              <RefreshCw className={cn('w-3.5 h-3.5', isRefreshing && 'animate-spin')} />
            </Button>
          </div>
        </header>

        {/* Page Body */}
        <main className="flex-1 p-4 md:p-6 max-w-7xl w-full mx-auto space-y-5">
          {error && (
            <div className="p-3 bg-destructive/10 border border-destructive/20 text-destructive text-sm flex items-center justify-between">
              <span>Connection error: {error}</span>
              <Button variant="ghost" size="sm" onClick={handleManualRefresh}>
                Retry
              </Button>
            </div>
          )}

          {reloadHasError && (
            <div className="p-3 bg-amber-500/10 border border-amber-500/30 text-amber-700 dark:text-amber-300 text-xs flex items-start justify-between gap-3">
              <div className="space-y-0.5">
                <div className="font-semibold flex items-center gap-1.5">
                  <AlertTriangle className="w-3.5 h-3.5" />
                  Last config reload reported errors
                </div>
                {systemHealth?.reloadStatus?.configError && <div>Config: {systemHealth.reloadStatus.configError}</div>}
                {systemHealth?.reloadStatus?.dnsmasqError && <div>dnsmasq: {systemHealth.reloadStatus.dnsmasqError}</div>}
                {systemHealth?.reloadStatus?.nftablesError && <div>nftables: {systemHealth.reloadStatus.nftablesError}</div>}
              </div>
              <NavLink to="/policy" className="underline whitespace-nowrap">
                Inspect Policy
              </NavLink>
            </div>
          )}

          <Outlet context={outletContext} />
        </main>
      </div>
    </div>
  )
}

import { useEffect, useState, useCallback, useMemo } from 'react'
import { Outlet, NavLink, useOutletContext, useSearchParams, useLocation } from 'react-router-dom'
import { toast } from 'sonner'
import {
  Activity,
  AlertTriangle,
  Laptop,
  LayoutDashboard,
  Menu,
  RefreshCw,
  Search,
  Shield,
} from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Separator } from '@/components/ui/separator'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { Kbd } from '@/components/ui/kbd'
import { SidebarInset, SidebarProvider, SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { AppSidebar } from '@/components/AppSidebar'
import { CommandPalette } from '@/components/CommandPalette'
import { StatusBadge } from '@/components/StatusBadge'
import { LoginPage } from '@/components/LoginPage'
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

const ROUTE_TITLES: Record<string, string> = {
  '/overview': 'Overview',
  '/devices': 'Devices',
  '/connections': 'Connections',
  '/leases': 'DHCP Leases',
  '/dns': 'DNS Records',
  '/policy': 'Access & Policy',
  '/health': 'Internet Health',
  '/tailscale': 'Tailscale',
  '/ddns': 'DDNS',
  '/audit': 'Audit Log',
}

function MobileBottomNav({ unknownCount }: { unknownCount: number }) {
  const { setOpenMobile } = useSidebar()
  const { pathname } = useLocation()

  const items = [
    { to: '/overview', label: 'Overview', icon: LayoutDashboard },
    { to: '/devices', label: 'Devices', icon: Laptop, dot: unknownCount > 0 },
    { to: '/policy', label: 'Policy', icon: Shield },
    { to: '/health', label: 'Health', icon: Activity },
  ]

  return (
    <nav className="fixed inset-x-0 bottom-0 z-40 border-t bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/80 md:hidden pb-[env(safe-area-inset-bottom)]">
      <div className="grid h-14 grid-cols-5">
        {items.map((item) => {
          const Icon = item.icon
          const active =
            item.to === '/devices'
              ? pathname === '/devices' || pathname.startsWith('/devices/')
              : pathname === item.to
          return (
            <NavLink
              key={item.to}
              to={item.to}
              className={cn(
                'relative flex flex-col items-center justify-center gap-0.5 text-[10px] font-medium transition-colors',
                active ? 'text-primary' : 'text-muted-foreground'
              )}
            >
              <span className="relative">
                <Icon className="size-4.5" />
                {item.dot && (
                  <span className="absolute -right-1 -top-0.5 size-2 rounded-full bg-[var(--status-warn)] ring-2 ring-background" />
                )}
              </span>
              <span>{item.label}</span>
            </NavLink>
          )
        })}
        <button
          type="button"
          onClick={() => setOpenMobile(true)}
          className="flex flex-col items-center justify-center gap-0.5 text-[10px] font-medium text-muted-foreground transition-colors active:text-foreground"
        >
          <Menu className="size-4.5" />
          <span>More</span>
        </button>
      </div>
    </nav>
  )
}

export function RootLayout() {
  const [authChecked, setAuthChecked] = useState(false)
  const [authEnabled, setAuthEnabled] = useState(false)
  const [authenticated, setAuthenticated] = useState(false)
  const [cmdOpen, setCmdOpen] = useState(false)

  const { pathname } = useLocation()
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

  const handleReloadConfig = useCallback(async () => {
    const id = toast.loading('Validating and reloading config…')
    try {
      const res = await rpcClient.reloadConfig({})
      if (res.success) {
        toast.success('dnsmasq and nftables reloaded', { id })
      } else {
        toast.error(res.errorMessage || 'Reload reported errors', { id })
      }
      await fetchAllData(false)
    } catch (err: any) {
      toast.error(err?.message || 'Reload failed', { id })
    }
  }, [fetchAllData])

  const handleLogout = async () => {
    try {
      await rpcClient.logout({})
    } finally {
      setAuthenticated(false)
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

  const currentSectionTitle = pathname.startsWith('/devices/')
    ? 'Device Detail'
    : ROUTE_TITLES[pathname] || 'LAN Pilot'

  const wanTone =
    overview?.internetStatus === 'down'
      ? 'err'
      : overview?.internetStatus === 'degraded'
      ? 'warn'
      : 'ok'

  const wanLabel =
    overview?.internetStatus === 'down'
      ? 'WAN Down'
      : overview?.internetStatus === 'degraded'
      ? 'WAN Degraded'
      : 'WAN Online'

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
    [
      overview,
      devices,
      health,
      ddns,
      systemHealth,
      isConnected,
      isRefreshing,
      error,
      handleManualRefresh,
      period,
      handlePeriodChange,
      fromUnix,
      toUnix,
    ]
  )

  if (!authChecked) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background text-sm text-muted-foreground">
        Connecting to LAN Pilot…
      </div>
    )
  }

  if (authEnabled && !authenticated) {
    return <LoginPage onSuccess={() => setAuthenticated(true)} />
  }

  return (
    <SidebarProvider>
      <AppSidebar
        interfaceName={overview?.interfaceName}
        subnetCidr={overview?.lanSubnetCidr}
        isConnected={isConnected}
        devicesCount={devices.length}
        unknownCount={unknownCount}
        activeOverridesCount={systemHealth?.activeOverridesCount || 0}
        internetStatus={overview?.internetStatus}
        ddnsEnabled={ddns?.enabled}
        ddnsStatus={ddns?.lastSyncStatus}
        authEnabled={authEnabled}
        onLogout={handleLogout}
      />

      <SidebarInset className="min-w-0">
        <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background/95 px-3 backdrop-blur supports-[backdrop-filter]:bg-background/80 sm:px-5">
          <div className="flex min-w-0 items-center gap-2">
            <SidebarTrigger className="shrink-0" />
            <Separator orientation="vertical" className="mr-1 h-4" />
            <span className="truncate text-sm font-medium md:hidden">{currentSectionTitle}</span>
            <StatusBadge
              tone={wanTone}
              label={wanLabel}
              pulse={wanTone === 'ok'}
              className="hidden sm:inline-flex"
            />
            {reloadHasError && (
              <NavLink to="/policy" className="hidden sm:inline-flex">
                <StatusBadge tone="err" label="Reload Error" />
              </NavLink>
            )}
          </div>

          <div className="flex items-center gap-1.5 sm:gap-2">
            {/* Command Palette trigger */}
            <Button
              variant="outline"
              size="sm"
              onClick={() => setCmdOpen(true)}
              className="h-8 gap-2 text-muted-foreground sm:w-44 sm:justify-between lg:w-56"
            >
              <span className="flex items-center gap-1.5">
                <Search className="size-3.5" />
                <span className="hidden sm:inline text-xs">Jump to…</span>
              </span>
              <Kbd className="hidden sm:inline-flex">⌘K</Kbd>
            </Button>

            {/* Period selector: Select on mobile, ToggleGroup on md+ */}
            <Select value={period} onValueChange={(v) => handlePeriodChange(v as Period)}>
              <SelectTrigger size="sm" className="h-8 w-[68px] font-mono text-xs md:hidden">
                <SelectValue />
              </SelectTrigger>
              <SelectContent align="end">
                {PERIODS.map((p) => (
                  <SelectItem key={p} value={p} className="font-mono text-xs">
                    {p}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <ToggleGroup
              type="single"
              variant="outline"
              size="sm"
              spacing={0}
              value={period}
              onValueChange={(v) => v && handlePeriodChange(v as Period)}
              className="hidden md:inline-flex"
            >
              {PERIODS.map((p) => (
                <ToggleGroupItem key={p} value={p} className="h-8 px-2.5 font-mono text-[11px]">
                  {p}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>

            <Button
              variant="outline"
              size="icon"
              className="size-8 shrink-0"
              onClick={handleManualRefresh}
              disabled={isRefreshing}
              title="Refresh"
            >
              <RefreshCw className={cn('size-3.5', isRefreshing && 'animate-spin')} />
            </Button>
          </div>
        </header>

        <main className="mx-auto w-full max-w-7xl flex-1 space-y-5 p-3.5 pb-20 sm:p-5 md:p-6 md:pb-8">
          {error && (
            <Alert variant="destructive">
              <AlertTriangle className="size-4" />
              <AlertTitle>Connection lost</AlertTitle>
              <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
                <span>{error}</span>
                <Button variant="outline" size="xs" onClick={handleManualRefresh}>
                  Retry
                </Button>
              </AlertDescription>
            </Alert>
          )}

          {reloadHasError && (
            <Alert className="border-[var(--status-warn)]/40 bg-[var(--status-warn)]/5">
              <AlertTriangle className="size-4 text-[var(--status-warn)]" />
              <AlertTitle className="text-[var(--status-warn)]">Last config reload reported errors</AlertTitle>
              <AlertDescription className="space-y-1 text-xs">
                {systemHealth?.reloadStatus?.configError && (
                  <div className="font-mono">config: {systemHealth.reloadStatus.configError}</div>
                )}
                {systemHealth?.reloadStatus?.dnsmasqError && (
                  <div className="font-mono">dnsmasq: {systemHealth.reloadStatus.dnsmasqError}</div>
                )}
                {systemHealth?.reloadStatus?.nftablesError && (
                  <div className="font-mono">nftables: {systemHealth.reloadStatus.nftablesError}</div>
                )}
                <NavLink to="/policy" className="inline-block underline underline-offset-4">
                  Inspect Access &amp; Policy
                </NavLink>
              </AlertDescription>
            </Alert>
          )}

          <Outlet context={outletContext} />
        </main>

        <MobileBottomNav unknownCount={unknownCount} />
      </SidebarInset>

      <CommandPalette
        open={cmdOpen}
        onOpenChange={setCmdOpen}
        devices={devices}
        onRefresh={handleManualRefresh}
        onReloadConfig={handleReloadConfig}
      />
    </SidebarProvider>
  )
}

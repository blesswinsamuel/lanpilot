import { Suspense, lazy, useEffect, useState, useCallback, useMemo } from 'react'
import { Outlet, NavLink, useOutletContext, useSearchParams, useLocation } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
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
import { Skeleton } from '@/components/ui/skeleton'
import { Kbd } from '@/components/ui/kbd'
import { SidebarInset, SidebarProvider, SidebarTrigger, useSidebar } from '@/components/ui/sidebar'
import { AppSidebar } from '@/components/AppSidebar'
import { StatusBadge } from '@/components/StatusBadge'

const CommandPalette = lazy(() =>
  import('@/components/CommandPalette').then((m) => ({ default: m.CommandPalette }))
)
import { LoginPage } from '@/components/LoginPage'
import { ErrorBoundary } from '@/components/ErrorBoundary'
import { rpcClient, setOnUnauthenticated } from '@/lib/client'
import { errorMessage, isDeviceOnline, isReloadStatusError, wanStatusMeta } from '@/lib/helpers'
import { cn } from '@/lib/utils'
import { type Period, isPeriod, PERIODS } from '@/lib/period'
import {
  queryKeys,
  useAuthStatusQuery,
  useDDNSQuery,
  useDevicesQuery,
  useInternetHealthQuery,
  useOverviewQuery,
  useSystemHealthQuery,
} from '@/hooks/use-router-queries'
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
  isLoading: boolean
  isRefreshing: boolean
  error: string | null
  fetchAllData: () => Promise<void>
  period: Period
  setPeriod: (period: Period) => void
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
  '/events': 'Events',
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
    <nav
      aria-label="Primary"
      className="fixed inset-x-0 bottom-0 z-40 border-t bg-background/95 backdrop-blur supports-[backdrop-filter]:bg-background/80 md:hidden pb-[env(safe-area-inset-bottom)]"
    >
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
          aria-label="Open navigation menu"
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
  const qc = useQueryClient()
  const [cmdOpen, setCmdOpen] = useState(false)
  const [forcedLoggedOut, setForcedLoggedOut] = useState(false)
  const [isRefreshing, setIsRefreshing] = useState(false)

  const { pathname } = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const periodParam = searchParams.get('period')
  const period: Period = isPeriod(periodParam) ? periodParam : '1d'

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

  const authQuery = useAuthStatusQuery()
  const authEnabled = forcedLoggedOut ? true : (authQuery.data?.authEnabled ?? false)
  const authenticated = forcedLoggedOut ? false : (authQuery.data?.authenticated ?? false)
  const canPoll = authQuery.isSuccess && authenticated

  useEffect(() => {
    setOnUnauthenticated(() => {
      setForcedLoggedOut(true)
    })
    return () => setOnUnauthenticated(null)
  }, [])

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setCmdOpen((prev) => !prev)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const onHealthRoute = pathname === '/health'
  const onDdnsRoute = pathname === '/ddns'
  const needsDevices =
    pathname === '/overview' ||
    pathname === '/devices' ||
    pathname.startsWith('/devices/') ||
    pathname === '/policy' ||
    cmdOpen

  // Core queries: scoped cleanly so routes only poll the endpoints they render.
  const overviewQuery = useOverviewQuery(period, canPoll)
  const devicesQuery = useDevicesQuery(period, canPoll && needsDevices)
  const healthQuery = useInternetHealthQuery(canPoll && onHealthRoute)
  const ddnsQuery = useDDNSQuery(canPoll && onDdnsRoute)
  const systemHealthQuery = useSystemHealthQuery(canPoll)

  const overview = overviewQuery.data ?? null
  const devices = devicesQuery.data ?? []
  const health = healthQuery.data ?? null
  const ddns = ddnsQuery.data ?? null
  const systemHealth = systemHealthQuery.data ?? null

  const error = overviewQuery.error
    ? errorMessage(overviewQuery.error, 'Failed to connect to lanpilot service')
    : devicesQuery.error
    ? errorMessage(devicesQuery.error, 'Failed to load devices')
    : null

  const fetchAllData = useCallback(async () => {
    await qc.invalidateQueries()
  }, [qc])

  const handleManualRefresh = useCallback(async () => {
    setIsRefreshing(true)
    try {
      await qc.invalidateQueries()
    } finally {
      setIsRefreshing(false)
    }
  }, [qc])

  const handleReloadConfig = useCallback(async () => {
    const id = toast.loading('Validating and reloading config…')
    try {
      const res = await rpcClient.reloadConfig({})
      if (res.success) {
        toast.success('dnsmasq and nftables reloaded', { id })
      } else {
        toast.error(res.errorMessage || 'Reload reported errors', { id })
      }
      await qc.invalidateQueries({ queryKey: queryKeys.systemHealth })
      await qc.invalidateQueries({ queryKey: queryKeys.nftablesSets })
    } catch (err) {
      toast.error(errorMessage(err, 'Reload failed'), { id })
    }
  }, [qc])

  const handleLogout = async () => {
    try {
      await rpcClient.logout({})
    } finally {
      setForcedLoggedOut(true)
      qc.clear()
    }
  }

  const isConnected = !error && !!overview

  const unknownCount = useMemo(() => {
    if (needsDevices && devicesQuery.data) {
      return devices.filter((d) => !d.isConfigured && isDeviceOnline(d)).length
    }
    return systemHealth?.unknownDevicesCount ?? 0
  }, [needsDevices, devicesQuery.data, devices, systemHealth?.unknownDevicesCount])

  const devicesCount =
    needsDevices && devicesQuery.data ? devices.length : (overview?.connectedDevicesCount ?? 0)

  const ddnsEnabled = ddns?.enabled ?? systemHealth?.ddnsEnabled ?? false
  const ddnsStatus = ddns?.lastSyncStatus ?? systemHealth?.ddnsStatus ?? ''

  const reloadHasError = isReloadStatusError(systemHealth?.reloadStatus)

  const currentSectionTitle = pathname.startsWith('/devices/')
    ? 'Device Detail'
    : ROUTE_TITLES[pathname] || 'LAN Pilot'

  const wan = wanStatusMeta(overview?.internetStatus)

  const outletContext: RootOutletContext = useMemo(
    () => ({
      overview,
      devices,
      health,
      ddns,
      systemHealth,
      isLive: isConnected,
      isLoading: overviewQuery.isLoading || devicesQuery.isLoading,
      isRefreshing,
      error,
      fetchAllData,
      period,
      setPeriod: handlePeriodChange,
    }),
    [
      overview,
      devices,
      health,
      ddns,
      systemHealth,
      isConnected,
      overviewQuery.isLoading,
      devicesQuery.isLoading,
      isRefreshing,
      error,
      fetchAllData,
      period,
      handlePeriodChange,
    ]
  )

  if (authQuery.isLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background text-sm text-muted-foreground">
        Connecting to LAN Pilot…
      </div>
    )
  }

  if (authQuery.isError && !forcedLoggedOut) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background p-6">
        <div className="w-full max-w-md space-y-3">
          <Alert variant="destructive">
            <AlertTriangle className="size-4" />
            <AlertTitle>Unable to reach LAN Pilot</AlertTitle>
            <AlertDescription className="space-y-3">
              <p className="text-xs">{errorMessage(authQuery.error, 'Network error while checking session.')}</p>
              <Button variant="outline" size="sm" onClick={() => authQuery.refetch()}>
                Retry
              </Button>
            </AlertDescription>
          </Alert>
        </div>
      </div>
    )
  }

  if (authEnabled && !authenticated) {
    return (
      <LoginPage
        onSuccess={() => {
          setForcedLoggedOut(false)
          qc.invalidateQueries({ queryKey: queryKeys.authStatus })
        }}
      />
    )
  }

  return (
    <SidebarProvider>
      <AppSidebar
        interfaceName={overview?.interfaceName}
        subnetCidr={overview?.lanSubnetCidr}
        isConnected={isConnected}
        devicesCount={devicesCount}
        unknownCount={unknownCount}
        activeOverridesCount={systemHealth?.activeOverridesCount || 0}
        internetStatus={overview?.internetStatus}
        ddnsEnabled={ddnsEnabled}
        ddnsStatus={ddnsStatus}
        authEnabled={authEnabled}
        onLogout={handleLogout}
      />

      <SidebarInset className="min-w-0">
        <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center justify-between gap-2 border-b bg-background/95 px-3 backdrop-blur supports-[backdrop-filter]:bg-background/80 sm:px-5">
          <div className="flex min-w-0 items-center gap-2">
            <SidebarTrigger className="shrink-0" aria-label="Toggle sidebar" />
            <Separator orientation="vertical" className="mr-1 h-4" />
            <span className="truncate text-sm font-medium md:hidden">{currentSectionTitle}</span>
            <StatusBadge
              tone={wan.tone}
              label={wan.label}
              pulse={wan.tone === 'ok'}
              className="hidden sm:inline-flex"
            />
            {reloadHasError && (
              <NavLink to="/policy" className="hidden sm:inline-flex">
                <StatusBadge tone="err" label="Reload Error" />
              </NavLink>
            )}
          </div>

          <div className="flex items-center gap-1.5 sm:gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => setCmdOpen(true)}
              aria-label="Open quick jump palette"
              className="h-8 gap-2 text-muted-foreground sm:w-44 sm:justify-between lg:w-56"
            >
              <span className="flex items-center gap-1.5">
                <Search className="size-3.5" />
                <span className="hidden sm:inline text-xs">Jump to…</span>
              </span>
              <Kbd className="hidden sm:inline-flex">⌘K</Kbd>
            </Button>

            <Select value={period} onValueChange={(v) => handlePeriodChange(v as Period)}>
              <SelectTrigger size="sm" aria-label="Time period" className="h-8 w-[68px] font-mono text-xs md:hidden">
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
              aria-label="Time period"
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
              aria-label="Refresh data"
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
              <AlertTitle>Connection issue</AlertTitle>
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

          <ErrorBoundary>
            <Suspense
              fallback={
                <div className="space-y-4">
                  <Skeleton className="h-10 w-56" />
                  <Skeleton className="h-48 w-full" />
                </div>
              }
            >
              <Outlet context={outletContext} />
            </Suspense>
          </ErrorBoundary>
        </main>

        <MobileBottomNav unknownCount={unknownCount} />
      </SidebarInset>

      {cmdOpen && (
        <Suspense fallback={null}>
          <CommandPalette
            open={cmdOpen}
            onOpenChange={setCmdOpen}
            devices={devices}
            onRefresh={handleManualRefresh}
            onReloadConfig={handleReloadConfig}
          />
        </Suspense>
      )}
    </SidebarProvider>
  )
}

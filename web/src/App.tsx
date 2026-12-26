import { Suspense, lazy } from 'react'
import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom'
import { QueryClientProvider } from '@tanstack/react-query'
import { ThemeProvider } from 'next-themes'
import { TooltipProvider } from './components/ui/tooltip'
import { Toaster } from './components/ui/sonner'
import { Skeleton } from './components/ui/skeleton'
import { ErrorBoundary } from './components/ErrorBoundary'
import { RootLayout } from './components/RootLayout'
import { queryClient } from './lib/queryClient'

const OverviewPage = lazy(() => import('./pages/OverviewPage').then((m) => ({ default: m.OverviewPage })))
const DevicesPage = lazy(() => import('./pages/DevicesPage').then((m) => ({ default: m.DevicesPage })))
const DeviceDetailPage = lazy(() => import('./pages/DeviceDetailPage').then((m) => ({ default: m.DeviceDetailPage })))
const DhcpLeasesPage = lazy(() => import('./pages/DhcpLeasesPage').then((m) => ({ default: m.DhcpLeasesPage })))
const ConnectionsPage = lazy(() => import('./pages/ConnectionsPage').then((m) => ({ default: m.ConnectionsPage })))
const PolicyPage = lazy(() => import('./pages/PolicyPage').then((m) => ({ default: m.PolicyPage })))
const InternetHealthPage = lazy(() => import('./pages/InternetHealthPage').then((m) => ({ default: m.InternetHealthPage })))
const TailscalePage = lazy(() => import('./pages/TailscalePage').then((m) => ({ default: m.TailscalePage })))
const DDNSPage = lazy(() => import('./pages/DDNSPage').then((m) => ({ default: m.DDNSPage })))
const DnsRecordsPage = lazy(() => import('./pages/DnsRecordsPage').then((m) => ({ default: m.DnsRecordsPage })))
const AuditLogPage = lazy(() => import('./pages/AuditLogPage').then((m) => ({ default: m.AuditLogPage })))
const EventsPage = lazy(() => import('./pages/EventsPage').then((m) => ({ default: m.EventsPage })))
const NotFoundPage = lazy(() => import('./pages/NotFoundPage').then((m) => ({ default: m.NotFoundPage })))

function PageFallback() {
  return (
    <div className="space-y-4">
      <Skeleton className="h-10 w-56" />
      <Skeleton className="h-48 w-full" />
      <Skeleton className="h-64 w-full" />
    </div>
  )
}

export function App() {
  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <ThemeProvider attribute="class" defaultTheme="dark" enableSystem disableTransitionOnChange>
          <TooltipProvider delayDuration={150}>
            <BrowserRouter>
              <Suspense fallback={<PageFallback />}>
                <Routes>
                  <Route path="/" element={<RootLayout />}>
                    <Route index element={<Navigate to="/overview" replace />} />
                    <Route path="overview" element={<OverviewPage />} />
                    <Route path="devices" element={<DevicesPage />} />
                    <Route path="devices/:ip" element={<DeviceDetailPage />} />
                    <Route path="leases" element={<DhcpLeasesPage />} />
                    <Route path="connections" element={<ConnectionsPage />} />
                    <Route path="dns" element={<DnsRecordsPage />} />
                    <Route path="policy" element={<PolicyPage />} />
                    <Route path="health" element={<InternetHealthPage />} />
                    <Route path="tailscale" element={<TailscalePage />} />
                    <Route path="ddns" element={<DDNSPage />} />
                    <Route path="audit" element={<AuditLogPage />} />
                    <Route path="events" element={<EventsPage />} />
                    <Route path="*" element={<NotFoundPage />} />
                  </Route>
                </Routes>
              </Suspense>
            </BrowserRouter>
            <Toaster position="bottom-right" />
          </TooltipProvider>
        </ThemeProvider>
      </QueryClientProvider>
    </ErrorBoundary>
  )
}

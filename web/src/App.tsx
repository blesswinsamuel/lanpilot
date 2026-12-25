import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom'
import { ThemeProvider } from 'next-themes'
import { TooltipProvider } from './components/ui/tooltip'
import { Toaster } from './components/ui/sonner'
import { RootLayout } from './components/RootLayout'
import { OverviewPage } from './pages/OverviewPage'
import { DevicesPage } from './pages/DevicesPage'
import { DeviceDetailPage } from './pages/DeviceDetailPage'
import { DhcpLeasesPage } from './pages/DhcpLeasesPage'
import { ConnectionsPage } from './pages/ConnectionsPage'
import { PolicyPage } from './pages/PolicyPage'
import { InternetHealthPage } from './pages/InternetHealthPage'
import { TailscalePage } from './pages/TailscalePage'
import { DDNSPage } from './pages/DDNSPage'
import { DnsRecordsPage } from './pages/DnsRecordsPage'
import { AuditLogPage } from './pages/AuditLogPage'
import { NotFoundPage } from './pages/NotFoundPage'

export function App() {
  return (
    <ThemeProvider attribute="class" defaultTheme="dark" enableSystem disableTransitionOnChange>
      <TooltipProvider delayDuration={150}>
        <BrowserRouter>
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
              <Route path="*" element={<NotFoundPage />} />
            </Route>
          </Routes>
        </BrowserRouter>
        <Toaster position="bottom-right" />
      </TooltipProvider>
    </ThemeProvider>
  )
}

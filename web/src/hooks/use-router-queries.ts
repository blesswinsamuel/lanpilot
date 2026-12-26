import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { rpcClient } from '@/lib/client'
import { getPeriodRange, type Period } from '@/lib/period'

export const POLL_INTERVAL_MS = 15_000

export const queryKeys = {
  authStatus: ['authStatus'] as const,
  overview: (period: Period) => ['overview', period] as const,
  devices: (period: Period) => ['devices', period] as const,
  deviceDetail: (ip: string, period: Period) => ['deviceDetail', ip, period] as const,
  internetHealth: ['internetHealth'] as const,
  ddns: ['ddns'] as const,
  systemHealth: ['systemHealth'] as const,
  dhcpLeases: ['dhcpLeases'] as const,
  dnsRecords: ['dnsRecords'] as const,
  connections: (ipFilter: string, protocol: string, limit: number) =>
    ['connections', ipFilter, protocol, limit] as const,
  tailscale: ['tailscale'] as const,
  nftablesSets: ['nftablesSets'] as const,
  overrides: ['overrides'] as const,
  schedules: ['schedules'] as const,
  auditLog: (limit: number) => ['auditLog', limit] as const,
  renderedConfig: ['renderedConfig'] as const,
  events: (limit: number, kind: string) => ['events', limit, kind] as const,
  timeSeries: (period: Period, scope: string, targetIp?: string) =>
    ['timeSeries', period, scope, targetIp ?? ''] as const,
}

export function useAuthStatusQuery() {
  return useQuery({
    queryKey: queryKeys.authStatus,
    queryFn: ({ signal }) => rpcClient.getAuthStatus({}, { signal }),
    staleTime: 30_000,
    retry: 1,
  })
}

export function useOverviewQuery(period: Period, enabled = true) {
  return useQuery({
    queryKey: queryKeys.overview(period),
    queryFn: ({ signal }) => {
      const { fromUnix, toUnix } = getPeriodRange(period)
      return rpcClient.getOverview({ fromUnix: BigInt(fromUnix), toUnix: BigInt(toUnix) }, { signal })
    },
    enabled,
    placeholderData: keepPreviousData,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useDevicesQuery(period: Period, enabled = true) {
  return useQuery({
    queryKey: queryKeys.devices(period),
    queryFn: async ({ signal }) => {
      const { fromUnix, toUnix } = getPeriodRange(period)
      const res = await rpcClient.listDevices(
        { fromUnix: BigInt(fromUnix), toUnix: BigInt(toUnix) },
        { signal }
      )
      return res.devices ?? []
    },
    enabled,
    placeholderData: keepPreviousData,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useDeviceDetailQuery(ip: string | undefined, period: Period, enabled = true) {
  return useQuery({
    queryKey: queryKeys.deviceDetail(ip ?? '', period),
    queryFn: async ({ signal }) => {
      const { fromUnix, toUnix } = getPeriodRange(period)
      const res = await rpcClient.getDevice(
        { ipAddr: ip!, fromUnix: BigInt(fromUnix), toUnix: BigInt(toUnix) },
        { signal }
      )
      return res.device ?? null
    },
    enabled: enabled && Boolean(ip),
    placeholderData: keepPreviousData,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useInternetHealthQuery(enabled = true) {
  return useQuery({
    queryKey: queryKeys.internetHealth,
    queryFn: ({ signal }) => rpcClient.getInternetHealth({}, { signal }),
    enabled,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useDDNSQuery(enabled = true) {
  return useQuery({
    queryKey: queryKeys.ddns,
    queryFn: ({ signal }) => rpcClient.getDDNSStatus({}, { signal }),
    enabled,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useSystemHealthQuery(enabled = true) {
  return useQuery({
    queryKey: queryKeys.systemHealth,
    queryFn: ({ signal }) => rpcClient.getSystemHealth({}, { signal }),
    enabled,
    refetchInterval: POLL_INTERVAL_MS,
  })
}

export function useDhcpLeasesQuery() {
  return useQuery({
    queryKey: queryKeys.dhcpLeases,
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listDhcpLeases({}, { signal })
      return res.leases ?? []
    },
  })
}

export function useDnsRecordsQuery() {
  return useQuery({
    queryKey: queryKeys.dnsRecords,
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listConfigDnsRecords({}, { signal })
      return res.records ?? []
    },
  })
}

export function useConnectionsQuery(ipFilter: string, protocol: string, limit: number, autoRefresh: boolean) {
  return useQuery({
    queryKey: queryKeys.connections(ipFilter, protocol, limit),
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listConnections(
        { ipFilter: ipFilter.trim(), protocol, limit },
        { signal }
      )
      return res.connections ?? []
    },
    refetchInterval: autoRefresh ? 5_000 : false,
  })
}

export function useTailscaleQuery() {
  return useQuery({
    queryKey: queryKeys.tailscale,
    queryFn: ({ signal }) => rpcClient.getTailscaleStatus({}, { signal }),
  })
}

export function useNftablesSetsQuery() {
  return useQuery({
    queryKey: queryKeys.nftablesSets,
    queryFn: ({ signal }) => rpcClient.listNftablesSets({}, { signal }),
  })
}

export function useOverridesQuery() {
  return useQuery({
    queryKey: queryKeys.overrides,
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listOverrides({}, { signal })
      return res.overrides ?? []
    },
  })
}

export function useSchedulesQuery() {
  return useQuery({
    queryKey: queryKeys.schedules,
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listSchedules({}, { signal })
      return res.schedules ?? []
    },
  })
}

export function useAuditLogQuery(limit = 200) {
  return useQuery({
    queryKey: queryKeys.auditLog(limit),
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listAuditLog({ limit }, { signal })
      return res.entries ?? []
    },
  })
}

export function useRenderedConfigQuery() {
  return useQuery({
    queryKey: queryKeys.renderedConfig,
    queryFn: ({ signal }) => rpcClient.getRenderedConfig({}, { signal }),
  })
}

export function useEventsQuery(limit = 100, kind = '') {
  return useQuery({
    queryKey: queryKeys.events(limit, kind),
    queryFn: async ({ signal }) => {
      const res = await rpcClient.listEvents({ limit, kind }, { signal })
      return res.events ?? []
    },
  })
}

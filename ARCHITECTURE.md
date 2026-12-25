# Architecture & Scope

`lanpilot` is a lightweight **identity, observability, and intent-based policy control plane** for Linux routers and gateways.

## What `lanpilot` owns

1. **Device identity & inventory**
   - Combines `/proc/net/arp`, active `dnsmasq` DHCP leases, and configured static entries in `devices.yaml`.
   - Surfaces new/unconfigured devices in the UI so they can be promoted to static reservations or paused.
   - `devices.yaml` is **UI-owned and editable externally** (watched with `fsnotify`), making it easy to version control in git.
2. **Observability**
   - eBPF TC ingress/egress counters (`BPF_MAP_TYPE_LRU_PERCPU_HASH`, 16,384 entries per CPU) sampled into an embedded SQLite TSDB (`WITHOUT ROWID` samples, 7-day retention with chunked cleanup and orphan series pruning).
   - On-demand active connection inspection via `/proc/net/nf_conntrack` (never persisted to SQLite).
   - Lightweight router system health (CPU load, memory, disk free, max thermal zone, uptime, interface link states).
   - Internet reachability probes (ICMP, DNS, HTTP, TCP) with latency, jitter, packet loss, and outage history.
   - Read-only Tailscale status (`tailscale status --json`).
3. **Intent-based network policy**
   - Renders `dnsmasq.dhcp-hosts`, `dnsmasq.hosts`, `dnsmasq.addresses` (wildcard entries), and `nftables-sets.nft`.
   - Maps **generic device tags or explicit device IDs** to named `nftables` sets declared under `nftables_sets` in `devices.yaml` (no hardcoded personal device IDs).
   - Stores **runtime overrides** (e.g., *Pause for 2 hours*, *Allow IoT internet for 30 minutes*) and **recurring tag schedules** (e.g., bedtime pause windows) in SQLite — keeping `devices.yaml` clean and git-friendly.
   - Dry-run validates `dnsmasq` (`--test`) and `nftables` (`nft -c -f`) before reloading, atomically updates kernel sets (`flush set` / `add element`), and surfaces reload errors in the UI.
4. **Operational helpers**
   - Built-in Wake-on-LAN (UDP port 9 magic packet).
   - Built-in Dynamic DNS (Cloudflare, DuckDNS, generic HTTP).
   - Control-plane audit log stored in SQLite.
   - Simple password-based session auth (`AUTH_PASSWORD` / `AUTH_PASSWORD_FILE`) with signed `HttpOnly` cookies and non-wildcard CORS (`CORS_ALLOWED_ORIGINS`).

## What `lanpilot` deliberately delegates (and does not build)

- **Raw firewall rules:** Keep the `nftables` ruleset skeleton declarative and version-controlled (e.g. NixOS + git). Do not build a generic raw `nftables` rule editor inside `lanpilot`. Instead, reference named sets (`@paused_devices`, `@iot_devices_requiring_internet`, etc.) populated by `lanpilot`.
- **DNS adblocking & filtering:** Run **AdGuard Home** or **Blocky** alongside `dnsmasq` rather than reimplementing blocklist engines, query logs, and DoH/DoT handling inside `lanpilot`.
- **Complex parental controls / DPI:** Naive router-level parental controls are easily bypassed by MAC randomization, DoH, VPNs, and cellular fallback. Keep controls focused on simple time-boxed pause/allow overrides and recurring schedules backed by `nftables` sets.
- **IPv6 flow attribution:** Currently `ebpf-collector.c` tracks per-device IPv4 flows and buckets IPv6 packets generically as `"ipv6"`. On IPv4-only routers (where `ip6 filter` drops forwarding), this has no practical impact. Revisit only if enabling dual-stack LAN routing.

## Configuration Overview

### `devices.yaml`

```yaml
version: 1
nftables_sets:
  - name: iot_devices_requiring_internet
    type: mac
    nft_typeof: "ether saddr"
    tags: [allow_internet]
    description: IoT/camera devices allowed WAN access
  - name: paused_devices
    type: mac
    nft_typeof: "ether saddr"
    tags: [paused]
    description: Devices paused via temporary overrides or schedules
  - name: home_assistant_ips
    type: ip
    nft_typeof: "ip daddr"
    devices: [home-assistant]
devices:
  - id: mac-studio
    name: Mac Studio
    mac: 9c:76:0e:38:6c:30
    vlan: trusted
    ip: 10.100.10.10
    hostnames: [mac-studio]
    tags: [trusted]
dns_records:
  - name: homelab-ingress
    ip: 10.100.20.210
    aliases: ["*.home.example.com"]
```

### Runtime Overrides vs `devices.yaml`

| Concern | Source of Truth |
| --- | --- |
| Static reservations, VLANs, hostnames, base tags, DNS records, `nftables_sets` definitions | `devices.yaml` (UI-editable + external edits + git) |
| Temporary pause/allow overrides, recurring schedules, audit log, traffic history, outages, DDNS history | SQLite (`DB_PATH`) |
| Firewall rules, NAT, routing, Tailscale, dnsmasq base config | Host OS / NixOS declarative config |

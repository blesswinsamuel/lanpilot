# AGENTS.md

Guidance for AI coding agents and contributors working in this repository.
Read this before making changes.

## What this project is

`lanpilot` is a lightweight LAN control plane and observability daemon for Linux routers and gateways. It manages DHCP and DNS (`dnsmasq`) from `devices.yaml`, populates configurable `nftables` sets with runtime overrides and schedules stored in SQLite, performs dynamic DNS updates (Cloudflare/DuckDNS/generic HTTP), provides Wake-on-LAN (UDP port 9), and exposes on-demand conntrack, Tailscale status, and router system health. For observability it collects eBPF traffic counters (`BPF_MAP_TYPE_LRU_HASH`) at TC ingress/egress, does ARP-based device discovery with `dnsmasq` DHCP lease resolution, and runs ICMP/DNS/HTTP/TCP internet reachability checks. It runs a Connect-RPC service (with optional password session auth) backed by an embedded SQLite database and serves an embedded React SPA.

See [ARCHITECTURE.md](ARCHITECTURE.md) for scope and design boundaries:
- Keep raw `nftables` firewall rules declarative in git/NixOS; `lanpilot` only manages set membership (`nftables_sets` + SQLite overrides/schedules).
- Delegate DNS adblocking/filtering to AdGuard Home or Blocky instead of building a sinkhole inside `lanpilot`.
- `devices.yaml` is UI-owned and externally editable; runtime overrides, schedules, and audit logs live in SQLite.
- Prometheus metrics and Kea DHCP lease parsing have been intentionally removed.

## Essential Commands

### Go Backend
```bash
go test ./...                       # run all unit tests
GOARCH=amd64 go test ./...          # run tests targeting amd64 (eBPF stubs/collectors)
go build ./...                      # build all packages
task go-build                       # build Linux amd64 binary
```

### Protobuf & Code Generation
```bash
task buf-generate                   # generate protobuf and Connect-RPC definitions
task go-generate                    # regenerate eBPF artifacts via Docker
```

### Web UI (Frontend)
The web application is located in `web/` (React 19 + Vite 8 + TypeScript + Tailwind CSS v4). It is embedded into the Go binary at `internal/web/dist/`.

```bash
cd web && bun install               # install frontend dependencies (or task web-install)
cd web && bun run dev               # start Vite dev server on :9157 (or task web-dev)
cd web && bun run build             # typecheck & build frontend
task web-build                      # builds web frontend and syncs to internal/web/dist/
```

## Frontend & shadcn/ui Guidelines

- **Always use shadcn CLI tooling**: All UI component primitives in `web/src/components/ui/` **must** be generated using the official shadcn tooling (`bunx --bun shadcn@latest add <component>`). **Never hand-edit or manually write files inside `web/src/components/ui/`.**
- **Theme & Configuration**: The project uses the `radix-nova` style with a `zinc` base palette, `lucide` icons, Tailwind CSS v4 with OKLCH variables, and bundled offline fonts (`Inter Variable` + `JetBrains Mono Variable`). Theme tokens live in `web/src/index.css` (single `:root` and `.dark` definition; `--radius: 0.5rem`; precision steel-blue primary accent + semantic status tokens `--status-ok`, `--status-warn`, `--status-err`). Do not load external Google Fonts since the router dashboard must remain crisp when WAN is offline.
- **Adding components**: To add a new UI primitive, navigate to `web/` and run:
  ```bash
  bunx --bun shadcn@latest add <component-name>
  ```
  Or with `--overwrite` if updating existing ones:
  ```bash
  bunx --bun shadcn@latest add <component-name> --overwrite
  ```
- **Configuration**: Configuration lives in `web/components.json`. It specifies the Vite template, Tailwind CSS v4 configuration, path aliases (`@/components/ui`, `@/lib/utils`), and Lucide icons.
- **Custom Utilities vs shadcn `utils.ts`**: shadcn CLI overwrites `web/src/lib/utils.ts` during initialization and preset application (keeping only `export { cn } from "cn"`). Therefore, domain utilities and formatters must live in `web/src/lib/format.ts` (or other files), not in `utils.ts`.
- **Custom Styling**: Do not modify generated component primitives in `web/src/components/ui/`. Instead, use standard variants and compose styling via `className` and `cn(...)` in application components. Prefer shadcn `Dialog` / `AlertDialog` / `Sheet` / `Sidebar` / `Command` / `ToggleGroup` / `Sonner` over hand-rolled overlays, `window.confirm`, or custom toggles.
- **Package Manager**: Use `bun` for frontend package management and script execution in `web/`.

## Repo Structure

```
cmd/lanpilot/                 # Thin CLI entrypoint (loads config, runs app.Run)
internal/
  app/                        # errgroup-managed daemon lifecycle, HTTP server, gzip middleware
  config/                     # Single typed Config struct (env + *_FILE secrets + validation)
  events/                     # In-process pub/sub EventBus (device joins, WAN transitions, alerts)
  notify/                     # Optional webhook notifier (ntfy / Discord / generic JSON)
  auth/                       # Password + API token + SQLite session revocation + per-IP rate limit
  store/                      # Embedded SQLite store with typed exact-delta tables & retention
  collector/                  # Linux kernel/OS collectors (ebpf, neigh, dhcp, conntrack, syshealth, tailscale, oui)
  probe/                      # Internet reachability checker, ICMP ping, DNS lookup, TCP check, WoL
  ddns/                       # Dynamic DNS manager + providers (Cloudflare, DuckDNS, Generic)
  policy/                     # devices.yaml, dnsmasq/nftables renderers, strict checks, exact-edge scheduler, watcher
  device/                     # Domain service merging neigh, dhcp, config, usage, live rates, and policy
  sampler/                    # Exact per-flow delta sampler + bounded in-memory peer matrix
  api/                        # Thin Connect-RPC handlers delegating to domain services
  web/                        # Embedded web SPA assets (dist/) and HTTP handler with security/cache headers
proto/                        # Protobuf definitions
gen/go/                       # Generated Go protobuf/Connect code (do not edit)
web/                          # React SPA frontend (Vite, Tailwind, shadcn/ui, Connect-RPC, TanStack Query)
  src/
    components/ui/            # shadcn/ui components (generated via shadcn CLI)
    components/               # Domain-specific UI shell, modals, ErrorBoundary, InlineError
    hooks/                    # TanStack Query hooks
    gen/                      # Generated TypeScript protobuf/Connect code (do not edit)
    lib/                      # Connect-RPC client, queryClient, helpers, formatters
Taskfile.yaml                 # Task runner commands
```

## Conventions

- **Target & Testing Environment**: There is no local testing; testing and deployment are done directly on the Linux router (`task deploy-dev`, `ssh root@router`). Target Linux environments directly (processes run with capabilities `CAP_NET_ADMIN CAP_NET_RAW CAP_BPF CAP_PERFMON`). Do not write mock fallbacks or bypasses for non-root local dev environments unless explicitly requested.
- **No Backwards Compatibility**: When refactoring or redesigning features, do not maintain legacy backwards compatibility, obsolete proto fields, deprecated metric aliases, or old environment variables. Build clean, modern implementations directly.
- Run tests (`go test ./...`) and web build (`cd web && bun run build`) before committing.
- Follow conventional commits: `feat:`, `fix:`, `chore:`, `docs:`, `refactor:`, `test:`.
- Check `git status` after changes and maintain a clean commit history.

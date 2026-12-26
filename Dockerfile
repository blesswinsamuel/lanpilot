FROM --platform=$BUILDPLATFORM oven/bun:1-slim AS web-builder
WORKDIR /web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web ./
RUN bun run build

FROM --platform=amd64 golang:1.26-bookworm AS go-builder

RUN apt-get update && apt-get install -y --no-install-recommends \
    clang \
    llvm \
    libbpf-dev \
    && rm -rf /var/lib/apt/lists/* \
    && ln -sf /usr/include/x86_64-linux-gnu/asm/ /usr/include/asm

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY gen ./gen
COPY internal ./internal
COPY --from=web-builder /web/dist ./internal/web/dist
RUN go generate ./internal/collector/ebpf/...

COPY cmd ./cmd
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /bin/lanpilot ./cmd/lanpilot

FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --home-dir /var/lib/lanpilot --create-home --shell /usr/sbin/nologin lanpilot

COPY --from=go-builder /bin/lanpilot /usr/local/bin/lanpilot

USER lanpilot
WORKDIR /var/lib/lanpilot
EXPOSE 9156

ENTRYPOINT ["/usr/local/bin/lanpilot"]

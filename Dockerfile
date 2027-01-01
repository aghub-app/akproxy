FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS frontend
WORKDIR /src/frontend
RUN npm install -g pnpm@12.16.1
COPY frontend/package.json frontend/pnpm-lock.yaml frontend/pnpm-workspace.yaml ./
RUN --mount=type=cache,target=/pnpm/store pnpm install --store-dir /pnpm/store --frozen-lockfile
COPY frontend/ ./
COPY internal/i18n/errors.json /src/internal/i18n/errors.json
COPY taste/akproxy/ /src/taste/akproxy/
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY *.go ./
COPY internal/ internal/
COPY --from=frontend /src/frontend/dist/ frontend/dist/
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG REVISION
# With CGO off, gtk3 excludes Wails 3.2's optional Linux WebKit dlopen probe.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -mod=readonly -trimpath -tags server,gtk3 \
    -ldflags="-s -w -X main.version=${VERSION} -X main.buildRevision=${REVISION}" -o /akproxy .

FROM rust:1.100.0-bookworm AS engine
WORKDIR /src/engine
COPY engine/Cargo.toml engine/Cargo.lock ./
COPY engine/src src
RUN cargo build --release --locked

# Scarf's !cgo loader uses purego, so even a server without a VM needs glibc.
FROM debian:bookworm-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata wget \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g 10001 akproxy && useradd -M -u 10001 -g 10001 -d /data akproxy \
    && mkdir -p /data && chown akproxy:akproxy /data
COPY --from=server /akproxy /usr/local/bin/akproxy
ENV HOME=/data XDG_CONFIG_HOME=/data WAILS_SERVER_HOST=0.0.0.0 AKPROXY_HOST=0.0.0.0
USER 10001:10001
VOLUME ["/data"]
EXPOSE 8080 8317
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${WAILS_SERVER_PORT:-8080}/health" || exit 1
ENTRYPOINT ["/usr/local/bin/akproxy"]

FROM runtime AS plugins
COPY --from=engine /src/engine/target/release/libakplugins.so /usr/local/bin/

# Keep the default image independent of Cargo and the native VM.
FROM runtime AS default

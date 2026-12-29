FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS frontend
WORKDIR /src/frontend
RUN npm install -g pnpm@12.16.1
COPY frontend/package.json frontend/pnpm-lock.yaml frontend/pnpm-workspace.yaml ./
RUN --mount=type=cache,target=/pnpm/store pnpm install --store-dir /pnpm/store --frozen-lockfile
COPY frontend/ ./
COPY taste/akproxy/ /src/taste/akproxy/
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.26.10-alpine AS server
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

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 akproxy && adduser -S -D -H -u 10001 -G akproxy akproxy \
    && mkdir -p /data && chown akproxy:akproxy /data
COPY --from=server /akproxy /usr/local/bin/akproxy
ENV HOME=/data XDG_CONFIG_HOME=/data WAILS_SERVER_HOST=0.0.0.0 AKPROXY_HOST=0.0.0.0
USER 10001:10001
VOLUME ["/data"]
EXPOSE 8080 8317
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${WAILS_SERVER_PORT:-8080}/health" || exit 1
ENTRYPOINT ["/usr/local/bin/akproxy"]

# ==============================================================================
# Savvy - Multi-Stage Dockerfile (Optimized)
# ==============================================================================
# Targets:
#   - backend-dev: Go API with Air hot reload
#   - frontend-dev: Vite dev server
#   - production-build: Production image with embedded frontend
#   - production: Minimal image with GitHub release binary
# ==============================================================================

# ==============================================================================
# BASE STAGE - Shared dependencies for dev targets
# ==============================================================================
FROM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d AS base-dev

# Install build tools and utilities
RUN apk add --no-cache \
    git \
    build-base \
    curl \
    ca-certificates

WORKDIR /app

# ==============================================================================
# BACKEND-DEV STAGE (Go API with Air Hot Reload)
# ==============================================================================
FROM base-dev AS backend-dev

# Install Air for hot reload
RUN go install github.com/air-verse/air@v1.61.1

# Copy Go dependencies (layer caching optimization)
COPY go.mod go.sum ./
RUN go mod download && go mod verify

# Copy Air configuration
COPY .air.toml ./

# Create non-root user
RUN addgroup -g 1000 appuser && \
    adduser -D -u 1000 -G appuser appuser && \
    mkdir -p /app/tmp /home/appuser/.cache && \
    chown -R appuser:appuser /app /go /home/appuser

USER appuser

EXPOSE 8080

ENV VERSION=dev \
    GO_ENV=development \
    CGO_ENABLED=1 \
    PORT=8080

HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD curl -f http://localhost:8080/health || exit 1

CMD ["/go/bin/air", "-c", ".air.toml"]

# ==============================================================================
# FRONTEND-DEV STAGE (Vite Dev Server with HMR)
# ==============================================================================
FROM node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS frontend-dev

# Install wget for healthcheck, su-exec to drop the dev server to the dde
# user (dde's overlay forces the container to start as root; see CMD below)
# and git for the @sbaerlocher/design git dependency
RUN apk add --no-cache wget su-exec git

# Node >= 25 no longer bundles Corepack; Corepack fetches the pnpm version
# pinned in client/package.json (packageManager). COREPACK_HOME sits outside
# HOME so the dde user finds the same pnpm as the build. The pnpm store lives
# in the node_modules volume, so installs as root (build) and as the dde user
# (`dde project:exec`) share one store.
ENV COREPACK_HOME=/usr/local/share/corepack \
    COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
    pnpm_config_store_dir=/app/client/node_modules/.pnpm-store
RUN npm install -g corepack@0.36.0 && corepack enable

WORKDIR /app/client

# Install dependencies (cached layer)
COPY client/package.json client/pnpm-lock.yaml client/pnpm-workspace.yaml ./
RUN corepack install && pnpm install --frozen-lockfile

# Copy source (watch syncs changes at runtime)
COPY client/ ./

RUN chown -R node:node /app

USER node

EXPOSE 5173

ENV NODE_ENV=development

HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:5173 || exit 1

# dde's runtime overlay forces the container to start as root (user 0:0) and
# overrides the entrypoint, but preserves this CMD. Drop the dev server to the
# dde user via su-exec so it owns the Vite caches it creates in node_modules and
# `dde project:exec` (same uid) can write them. sh -c defers $DDE_UID/$DDE_GID
# expansion to runtime, where dde injects the host uid/gid into the container.
# Corepack writes to its cache on every pnpm call, so COREPACK_HOME is handed to
# the dde user first; a read-only cache fails pnpm with ERR_SQLITE_ERROR.
CMD ["sh", "-c", "chown -R \"$DDE_UID:$DDE_GID\" \"$COREPACK_HOME\" && exec su-exec \"$DDE_UID:$DDE_GID\" pnpm run dev -- --host 0.0.0.0"]

# ==============================================================================
# FRONTEND BUILDER STAGE (Build SvelteKit)
# ==============================================================================
FROM node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS frontend-builder

WORKDIR /app/client

# git fetches the @sbaerlocher/design git dependency
RUN apk add --no-cache git

# Node >= 25 no longer bundles Corepack; Corepack fetches the pnpm version
# pinned in client/package.json (packageManager).
ENV COREPACK_HOME=/usr/local/share/corepack \
    COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN npm install -g corepack@0.36.0 && corepack enable

# Copy package files (layer caching optimization)
COPY client/package.json client/pnpm-lock.yaml client/pnpm-workspace.yaml ./

# Install dependencies and clean existing build artifacts
RUN corepack install && \
    pnpm install --frozen-lockfile --prefer-offline && \
    rm -rf build/ .svelte-kit/ node_modules/.vite/

# Copy frontend source
COPY client/ ./

# Build SvelteKit app (output: build/)
# This matches the local build process (vite build)
RUN pnpm run build

# Verify build output exists
RUN ls -la build/ && echo "✅ Frontend build complete"

# ==============================================================================
# GO BUILDER STAGE (Build Go Binaries)
# ==============================================================================
FROM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d AS go-builder

ARG VERSION=dev

# Install build dependencies
RUN apk add --no-cache git build-base ca-certificates

WORKDIR /app

# Copy Go dependencies (layer caching optimization)
COPY go.mod go.sum ./
RUN go mod download && go mod verify

# Clean any existing embedded assets to ensure fresh build
RUN rm -rf ./internal/assets/client

# Copy built frontend from previous stage
COPY --from=frontend-builder /app/client/build ./internal/assets/client

# Verify frontend assets were copied successfully
RUN ls -la ./internal/assets/client && \
    echo "✅ Frontend assets embedded successfully"

# Copy Go source code
COPY cmd/ ./cmd/
COPY internal/ ./internal/

# Build Go binaries with embedded frontend
# CGO_ENABLED=0 for static binary (smaller, more portable)
# -tags production enables embedded frontend assets
RUN CGO_ENABLED=0 GOOS=linux go build \
    -tags production \
    -ldflags="-w -s -X main.version=${VERSION}" \
    -trimpath \
    -o /app/savvy \
    ./cmd/server && \
    CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-w -s" \
    -trimpath \
    -o /app/seed \
    ./cmd/seed && \
    CGO_ENABLED=0 GOOS=linux go build \
    -tags production \
    -ldflags="-w -s" \
    -trimpath \
    -o /app/e2e \
    ./cmd/e2e

# ==============================================================================
# PRODUCTION BUILD STAGE (Distroless Production Image)
# ==============================================================================
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS production-build

LABEL org.opencontainers.image.title="savvy"
LABEL org.opencontainers.image.description="Digital customer card, voucher and gift card management system with sharing functionality"
LABEL org.opencontainers.image.source="https://github.com/sbaerlocher/savvy"
LABEL org.opencontainers.image.licenses="MIT"

WORKDIR /app

# Copy binaries from builder
COPY --from=go-builder --chown=nonroot:nonroot /app/savvy /app/savvy
COPY --from=go-builder --chown=nonroot:nonroot /app/seed /app/seed
COPY --from=go-builder --chown=nonroot:nonroot /app/e2e /app/e2e

# Use nonroot user (uid:65532)
USER nonroot:nonroot

EXPOSE 3000

ENV GO_ENV=production \
    SERVER_PORT=3000

# Note: Distroless doesn't support shell-based healthchecks
# Use Docker Compose or Kubernetes liveness probes instead

ENTRYPOINT ["/app/savvy"]

# ==============================================================================
# PRODUCTION STAGE (GitHub Release Binary)
# ==============================================================================
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS release-builder

ARG TARGETARCH
ARG VERSION

RUN apk add --no-cache curl tar ca-certificates && \
    ARCH=$(case ${TARGETARCH} in \
    amd64) echo "x86_64" ;; \
    arm64) echo "arm64" ;; \
    *) echo ${TARGETARCH} ;; \
    esac) && \
    curl -fsSL "https://github.com/sbaerlocher/savvy/releases/download/${VERSION}/savvy_Linux_${ARCH}.tar.gz" -o /tmp/savvy.tar.gz && \
    tar -xzf /tmp/savvy.tar.gz -C /tmp savvy && \
    chmod +x /tmp/savvy

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab AS production

LABEL org.opencontainers.image.title="savvy"
LABEL org.opencontainers.image.description="Digital customer card, voucher and gift card management system with sharing functionality"
LABEL org.opencontainers.image.source="https://github.com/sbaerlocher/savvy"
LABEL org.opencontainers.image.licenses="MIT"

COPY --from=release-builder --chown=nonroot:nonroot /tmp/savvy /savvy

USER nonroot:nonroot

EXPOSE 3000

ENTRYPOINT ["/savvy"]

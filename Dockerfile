# Umbra container image.
#
# Both build stages run on the build machine's own architecture
# (--platform=$BUILDPLATFORM) and Go cross-compiles for the target, so
# amd64 and arm64 images build quickly without emulation.
#
# The final image has only the static binary: no shell, no package manager,
# no curl. The healthcheck uses `umbra healthcheck`.

# --- Web UI ---------------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY api/openapi.yaml /src/api/openapi.yaml
# Vite writes into ../internal/ui/dist (see web/vite.config.ts).
RUN mkdir -p /src/internal/ui && npm run build

# --- Go binary ------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
# go.mod points anacrolix/torrent at the patched copy here.
COPY third_party ./third_party
RUN go mod download
COPY . .
COPY --from=web /src/internal/ui/dist ./internal/ui/dist
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
# CGO off: a fully static binary. GOAMD64 stays at the default (v1), so it
# runs on CPUs without AVX2 such as some virtual machines.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X github.com/saltglass/umbra/internal/buildinfo.Version=${VERSION}" \
      -o /out/umbra ./cmd/umbra
# An empty data folder for the runtime image (it has no shell to make one).
RUN mkdir -p /out/config

# --- Runtime --------------------------------------------------------------
# distroless/static: CA certificates and time zones, nothing else. Runs as
# an unprivileged user by default; compose can override it (user: "977:988").
FROM gcr.io/distroless/static-debian13:nonroot
ARG VERSION=dev
LABEL org.opencontainers.image.title="Umbra" \
      org.opencontainers.image.description="A self-hosted BitTorrent client with a web interface." \
      org.opencontainers.image.licenses="GPL-3.0-only" \
      org.opencontainers.image.source="https://github.com/saltglass/umbra" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/umbra /umbra
# Owned by the image's unprivileged user, so a fresh volume is writable.
# A bind mount keeps its own owner: make it writable by the user the
# container runs as.
COPY --from=build --chown=65532:65532 /out/config /config
ENV UMBRA_DATA_DIR=/config \
    UMBRA_PORT=7979
VOLUME /config
EXPOSE 7979
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["/umbra", "healthcheck"]
ENTRYPOINT ["/umbra"]
CMD ["serve"]

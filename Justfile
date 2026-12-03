# Umbra task runner. Run `just` to list recipes.
# CLAUDE.md's command list is kept in step with this file.

version := `git describe --tags --always --dirty 2>/dev/null || echo dev`
ldflags := "-s -w -X github.com/saltglass/umbra/internal/buildinfo.Version=" + version
image_name := "ghcr.io/saltglass/umbra"

default:
    @just --list

# Backend (live reload, :7980) plus the Vite dev server at http://localhost:7979
dev: web-deps
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'kill 0' EXIT
    UMBRA_PORT=7980 UMBRA_LOOPBACK_ONLY=true go tool air &
    (cd web && npm run dev) &
    wait

# Like `just dev`, with its own data folder (tmp/demo/data) filled with ~30
# made-up torrents that really download and seed, on 127.0.0.1 only. Sign
# in as demo / umbra-demo. Downloads use real disk space (about 3 GB at
# first, then ~3.5 GB an hour) up to 10 GB, where the seeders slow to a
# trickle; `just demo-reset` starts over.
# `just demo 0.0.0.0` lets other devices on the network open it too (the
# engine still stays on 127.0.0.1; the demo password is weak, so only on a
# network you trust).
demo host="localhost": web-deps
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'kill 0' EXIT
    mkdir -p tmp/demo
    UMBRA_PORT=7980 UMBRA_LOOPBACK_ONLY=true UMBRA_DATA_DIR="{{justfile_directory()}}/tmp/demo/data" go tool air &
    (cd web && npm run dev -- --host {{host}}) &
    go run ./tools/demo -api http://127.0.0.1:7980 -dir tmp/demo &
    wait

# The dev stack (M3; dev/stack/compose.yaml): a real qBittorrent with
# Radarr, Sonarr, Prowlarr and Homepage driving it, and Umbra beside it, on
# made-up releases. Torrent traffic stays on a Docker network with no route
# out. Open http://127.0.0.1:7990 (qBittorrent), :7991 (Umbra), :7992
# (Radarr), :7993 (Sonarr), :7994 (Prowlarr), :7996 (Homepage); every
# account is dev / umbra-dev-stack. First start: a few minutes (images).
dev-stack:
    @docker info >/dev/null 2>&1 || colima start
    docker compose -f dev/stack/compose.yaml up -d --build
    docker compose -f dev/stack/compose.yaml logs -f setup

# Record what one app (radarr, sonarr, prowlarr, autobrr, cross-seed,
# homepage) says to qBittorrent, as testdata/qbt/<app>/<flow>.jsonl,
# replacing an earlier recording of that flow. Without a flow, stop
# recording the app. Passwords and session IDs are left out.
dev-stack-record app flow="":
    @docker compose -f dev/stack/compose.yaml exec proxy wget -qO- --post-data= "http://localhost:8100/flow?caller={{app}}&flow={{flow}}" \
        || { echo "Refused: check the app's and flow's names, and that the apps use qBittorrent (recordings are its answers; \`just dev-stack-use qbittorrent\`)."; exit 1; }

# Ask cross-seed to look for one of qBittorrent's torrents (by its info
# hash) on the fake indexer's other tracker, and add any match
dev-stack-cross-seed hash:
    @docker compose -f dev/stack/compose.yaml exec proxy wget -qO- --post-data="infoHash={{hash}}" "http://cross-seed:2468/api/webhook?apikey=umbradevstackcrossseed0000000005"

# Point the dev stack's apps at Umbra (with its app password) or back at
# qBittorrent: `just dev-stack-use umbra` / `just dev-stack-use qbittorrent`.
# Umbra stands in under the name "qBittorrent" in each app's settings.
# For the few seconds between giving the apps their new password and
# moving the proxy, their sign-ins fail; the order makes them fail at
# Umbra, which locks nobody out, never at qBittorrent, which bans the
# proxy's address after five.
dev-stack-use client:
    #!/usr/bin/env bash
    set -euo pipefail
    stack="docker compose -f dev/stack/compose.yaml"
    case "{{client}}" in umbra|qbittorrent) ;; *) echo "dev-stack-use takes umbra or qbittorrent"; exit 2;; esac
    $stack build setup umbra
    $stack run --rm --no-deps prep
    $stack up -d --no-deps umbra
    moveProxy() {
        $stack run --rm --no-deps prep
        $stack up -d --no-deps --force-recreate proxy cross-seed homepage
    }
    if [ "{{client}}" = umbra ]; then
        $stack run --rm --no-deps setup setup -use umbra -apps=false
        moveProxy
        $stack run --rm --no-deps setup setup
    else
        $stack run --rm --no-deps setup setup -use qbittorrent
        moveProxy
    fi

# The dev stack with Umbra (:7991), Radarr (:7992) and Sonarr (:7993)
# open to the network, not just this computer (dev/stack/lan.yaml says
# what that exposes). `just dev-stack` closes them again.
dev-stack-lan:
    @docker info >/dev/null 2>&1 || colima start
    docker compose -f dev/stack/compose.yaml -f dev/stack/lan.yaml up -d --build

# Ask the dev stack's qBittorrent and Umbra the same questions (reads
# only) through qBittorrent's API and show where the answers differ;
# torrents are compared where both have the same one. Exit code 1 means a
# difference that matters: a status code, a missing field, another type.
qbt-compare:
    go run ./tools/qbtcompare

# Stop the dev stack, keeping its data
dev-stack-down:
    docker compose -f dev/stack/compose.yaml down

# Stop the dev stack and delete its data (all made up: the apps' settings,
# downloads and test videos; only the stack's own volumes)
dev-stack-reset:
    docker compose -f dev/stack/compose.yaml down --volumes

# Delete the demo's data folder (only tmp/demo; `just dev`'s data is untouched)
demo-reset:
    chmod -R u+w tmp/demo 2>/dev/null || true
    rm -rf tmp/demo

# Run all Go and frontend tests
test: web-deps
    go test -race ./...
    cd third_party/anacrolix-torrent && go test -race . -run 'TestTrackerPeersReachTorrentReAddedAfterDrop|TestModifyTrackersStopsRemovedAndStartsNew|TestReannounce|TestDroppingATorrentDoesNotStallOtherAnnounces|TestReAddAfterTheDroppedTorrentWasCollected|TestTorrentDownloadRateLimiter|TestTorrentUploadRateLimiter|TestALatePieceCheckOfADroppedTorrentDoesNotPanic|TestDisallowingDataDownloadKeepsPendingPiecesAndRequestOrderInAgreement' -count=1
    cd third_party/anacrolix-torrent && go test -race ./storage -run 'TestAPieceWithAnEmptyFileInsideIt|TestClosingATorrentLetsGoOfItsFiles' -count=1
    cd web && npm test

# Lint everything; must be clean before every commit
# Go is linted as the Linux build that CI and the container use, so a Mac
# doesn't pass code that fails there (some syscall types differ by OS).
lint: web-deps
    GOOS=linux golangci-lint run ./...
    cd web && npm run lint

# Format all code
fmt: web-deps
    golangci-lint fmt ./...
    go mod tidy
    cd web && npm run fmt

# Regenerate code from api/openapi.yaml (never edit generated files)
gen: web-deps
    go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
    cd web && npm run gen

# Build the production binary, with the web UI embedded, into ./bin/umbra
build: web-deps
    cd web && npm run build
    CGO_ENABLED=0 go build -trimpath -ldflags '{{ldflags}}' -o bin/umbra ./cmd/umbra

# Build the binary for one desktop system, with the web UI embedded, into
# ./bin/umbra-<os>-<arch> (.exe on Windows): `just build-desktop darwin arm64`,
# `windows amd64` or `linux amd64`. The desktop apps (umbra-macos,
# umbra-desktop) ship it as a helper. (`just --list` shows the last line.)
# Build one desktop system's binary into ./bin/umbra-<os>-<arch>[.exe]
build-desktop os arch: web-deps
    #!/usr/bin/env bash
    set -euo pipefail
    case "{{os}}-{{arch}}" in darwin-arm64|windows-amd64|linux-amd64) ;; *) echo "build-desktop takes darwin arm64, windows amd64 or linux amd64"; exit 2;; esac
    ext=""
    if [ "{{os}}" = windows ]; then ext=".exe"; fi
    (cd web && npm run build)
    GOOS={{os}} GOARCH={{arch}} CGO_ENABLED=0 go build -trimpath -ldflags '{{ldflags}}' -o "bin/umbra-{{os}}-{{arch}}${ext}" ./cmd/umbra

# The macOS (Apple silicon) binary: `just build-desktop darwin arm64`
build-mac: (build-desktop "darwin" "arm64")

# Check that everything compiles for Windows: go vet, and every package's
# tests built (not run; running them on Windows is for later). Needs no
# Windows machine.
# Check that Umbra and its tests compile for Windows (go vet, test builds)
test-windows:
    #!/usr/bin/env bash
    set -uo pipefail
    export GOOS=windows GOARCH=amd64
    dir="$(mktemp -d)"
    trap 'rm -rf "$dir"' EXIT
    failed=0
    go vet ./... || failed=1
    # `go test -c` takes one package at a time (and builds nothing for one
    # without tests). Every package is tried, so one problem doesn't hide
    # the rest.
    for pkg in $(go list ./...); do
        go test -c -o "$dir/${pkg//\//_}.test.exe" "$pkg" || failed=1
    done
    if [ "$failed" = 0 ]; then
        echo "ok: vet and test builds for windows/amd64"
    else
        echo "FAILED: Umbra doesn't yet compile (or vet clean) for windows/amd64; see above"
    fi
    exit "$failed"

# Build the container image for amd64 and arm64 (checks both build; loads
# nothing). `just image-local` builds and loads one for this machine.
image:
    docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION={{version}} -t {{image_name}}:{{version}} .

# Build the container image for this machine and load it into Docker
image-local:
    docker buildx build --load --build-arg VERSION={{version}} -t {{image_name}}:dev .

# Install the web app's dependencies when package-lock.json changes
web-deps:
    #!/usr/bin/env bash
    set -euo pipefail
    cd web
    if [ ! -d node_modules ] || [ package-lock.json -nt node_modules/.package-lock.json ]; then
        npm ci
    fi

# Measure the engine's memory with 100 made-up seeding torrents, small and
# real-sized (about 40 minutes; loopback only, nothing leaves the computer).
# The test needs Linux, so it runs in a Go container. It is compiled once at
# the start, so editing code meanwhile can't affect it. Results in tmp/load/.
# LOAD_RUNS="n:seeds[:peers],..." and LOAD_SETTLE=2m pick other runs; see
# internal/engine/load_test.go.
load:
    @docker info >/dev/null 2>&1 || colima start
    mkdir -p tmp/load
    docker run --rm -v "{{justfile_directory()}}:/src" -v umbra-load-gocache:/root/.cache -v umbra-load-gomod:/go/pkg/mod -w /src \
        -e LOAD_RUNS -e LOAD_SETTLE golang:1.27 sh -c '\
        go test -c -tags loadtest -o tmp/load/engine.test ./internal/engine && \
        LOAD_OUT=/src/tmp/load/small tmp/load/engine.test -test.run "^TestLoadEngine$" -test.count=1 -test.v -test.timeout 0 && \
        LOAD_OUT=/src/tmp/load/real LOAD_REAL=1 tmp/load/engine.test -test.run "^TestLoadEngine$" -test.count=1 -test.v -test.timeout 0'

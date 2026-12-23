# Umbra

A self-hosted BitTorrent client with a web interface, and a drop-in
replacement for qBittorrent.

- Owner: Dan. GPL-3.0 (`LICENSE`). Public at github.com/saltglass/umbra
  (also the Go module path), since 0.1.0 (2026-11-03).
- Dan is not a developer. Claude writes nearly all of the code, so the code,
  tests and docs must explain themselves.
- **Status:** M0 and M1 (engine) done 2026-10-28 (docs/m1-plan.md). M2,
  the web UI, done 2026-10-29 (docs/m2-plan.md). M3, the qBittorrent API,
  done 2026-10-30 (docs/m3-plan.md). M4, limits and seeding, done
  2026-10-31 (docs/m4-plan.md). M5, reliable VPN tests and a
  forwarded port, done 2026-10-31 (docs/m5-plan.md). M6, rounding out
  for the first release, done 2026-11-01 (docs/m6-plan.md). Deployed
  for real use 2026-11-03. **M7, a look of its own** (the Paper look,
  themable with fonts), done 2026-11-03 (docs/m7-plan.md). **M9, saved
  VPNs and switching when one is down**, done 2026-11-05
  (docs/m9-plan.md). **M8, creating torrents with uploads**, built
  2026-11-07 (docs/m8-plan.md); its check on a real server is still to
  come. **M10, saving files to your computer** (a finished file, or a
  torrent as a zip), built 2026-11-09 (docs/m10-plan.md); its check on a
  real server is still to come. `PLAN.md` is the plan. **umbra-desktop M0** (the helper's window
  sign-in, Host check and Windows build check, planned 2026-12-03; its
  docs/m0-plan.md, steps A1 to A3) is in progress.
- Dan's own instance (deployment, hosts, history of decisions) goes in the
  git-ignored `CLAUDE.local.md`. Nothing private goes in this file.

## Origin, and independence

Umbra's engine began as a one-time copy of the built-in torrent client from
Reelkeeper, another of Dan's projects (Reelkeeper commit `6ea92f1`). **Umbra
is a separate project.** It doesn't depend on Reelkeeper, import its code,
share a module with it, sync changes with it, or test against it, and
Reelkeeper doesn't depend on Umbra. The two copies of the engine go their
own ways.

Reelkeeper's lessons are written down in this file (see "The engine") so
nobody needs to look at Reelkeeper to understand Umbra.

## Product principles

- **Depth over breadth.** A feature ships complete (engine, API, UI, tests,
  error states, sensible defaults, help text) or it doesn't ship.
- **Fewer, better settings.** qBittorrent has hundreds of options; most
  people touch ten. Every setting needs a reason and a good default; rare
  ones go behind "Show advanced". Don't copy a qBittorrent option just
  because it exists.
- **Safe by default.** Never open a port on anyone's router, never leak
  traffic outside the VPN when one is set, never break a private tracker's
  rules, never delete data without saying so first.
- **A drop-in for qBittorrent.** Anything that talks to qBittorrent's Web
  API (Radarr, Sonarr, Prowlarr, autobrr, cross-seed, dashboards) should work
  against Umbra unchanged.

## Scope

See PLAN.md for the milestone order. In short:

- **v1:** add torrents (file, magnet, URL), download and seed, queueing,
  categories and tags, per-file selection and priority, speed limits (global,
  per torrent, scheduled alternative limits), share limits (ratio, seed time),
  a full web UI with live updates, the qBittorrent-compatible API, a
  WireGuard VPN with a kill switch (and opt-in port forwarding of a port
  set on the VPN provider's website), auth (local, OIDC, API key, bypass
  list), email notifications, a watch folder, a backup made by hand, and
  creating torrents (from the server's files or an upload; M8), and
  saving finished files to the person's computer (M10). No
  import from qBittorrent: switching is by hand (README).
- **Later:** asking the VPN provider for a port (NAT-PMP; design in
  docs/m5-plan.md), RSS auto-download, sequential download,
  multiple users.
- **Non-goals:** searching indexers, managing media libraries, streaming or
  playback, UPnP/NAT-PMP on the user's router, auto-updating, Kubernetes
  manifests, Postgres or any database besides SQLite. The desktop apps are
  separate projects: `umbra-macos` (a native Mac interface) and
  `umbra-desktop` (Windows and Linux: a Tauri shell showing this web
  page). Both run this server as a helper process. The *desktop mode* of
  the web page lives here (`web/src/platform/`: what differs in the app's
  window; `window.ts`, which turns a browser's habits off there; and
  `shell.ts`, the three things it may ask the app for;
  umbra-desktop M1, in progress); the shells don't. Tauri's package is only
  ever loaded with `import()`, so a browser never gets it.

## Stack

- **Backend: Go** (latest stable, pinned in `go.mod`), single static binary,
  `CGO_ENABLED=0`, runs on CPUs without AVX2.
- **Engine:** anacrolix/torrent (MPL-2.0). WireGuard: wireguard-go (MIT),
  userspace only, so the container needs no extra privileges.
- **HTTP:** chi. Logging: `log/slog`.
- **Database:** SQLite only (`modernc.org/sqlite`, pure Go) for settings,
  users and history. The engine keeps its own torrent records (bbolt) and
  anacrolix's piece-completion database in `<data folder>/engine/`.
- **Frontend:** React + TypeScript (Vite), TanStack Query, Router and
  Virtual (the list draws only the rows on screen, since lists can hold
  thousands; its columns, sort and widths are Umbra's own code, in
  `components/torrents/`, rather than TanStack Table, whose v9 rewrite
  wasn't needed for a grid of rows), Tailwind with shadcn/ui; built assets
  embedded in the binary.
- **API contract:** `api/openapi.yaml` is the source of truth for the native
  API; oapi-codegen (Go) and openapi-typescript (TS). Never hand-edit
  generated code. The qBittorrent-compatible API is not in the OpenAPI file;
  its contract is the recorded traffic in `testdata/qbt/`.
- **Live updates:** Server-Sent Events.
- **Tooling:** golangci-lint and Biome, `go test` and Vitest, `just`.

## Commands

If one is missing or wrong, fix the Justfile and this list together.

- `just dev`: Vite dev server at http://localhost:7979 plus the Go server
  with live reload (air) on :7980
- `just demo`: like `just dev`, with its own data folder (`tmp/demo/data`)
  and ~30 made-up torrents that really download and seed on 127.0.0.1
  (`tools/demo`); sign in as demo / umbra-demo. It fills up to 10 GB of
  disk, then its seeders slow to a trickle. `just demo 0.0.0.0` opens
  it to other devices on the network. `just demo-reset` starts over
- `just test`: all Go tests (with the race detector) and frontend tests
- `just lint`: must be clean before every commit (golangci-lint on the
  Linux build, as CI runs it; Biome; tsc)
- `just fmt`: format all code
- `just gen`: regenerate Go and TS code from `api/openapi.yaml`
- `just build`: production binary with the UI embedded, in `bin/umbra`
- `just build-desktop <os> <arch>`: the same for the desktop apps'
  helper: `darwin arm64`, `windows amd64` or `linux amd64`, in
  `bin/umbra-<os>-<arch>` (`.exe` on Windows). `just build-mac` is
  `build-desktop darwin arm64`
- `just test-windows`: `go vet` and every package's tests built (not run)
  for `windows/amd64`, so a change that breaks the Windows build shows up
  on the Mac
- `just image` / `just image-local`: container image for amd64+arm64 /
  for this machine, loaded into Docker
- `just load`: the engine's memory with 100 made-up seeding torrents, small
  and real-sized (~40 min, in a Linux container, loopback only; results in
  `tmp/load/`)
- Single Go test: `go test ./internal/auth -run TestName`
- Single frontend test: `cd web && npx vitest run src/pages/LoginPage.test.tsx`
- Enable the pre-commit hook in a fresh clone:
  `git config core.hooksPath .githooks`
- **Releasing:** give the version its dated section in `CHANGELOG.md`,
  then tag and push it (`git tag v0.2.0 && git push origin v0.2.0`).
  `.github/workflows/release.yml` checks it, pushes the image to
  `ghcr.io/saltglass/umbra` (the version, its minor and `latest`) and
  makes the GitHub release with that section and Linux binaries.

- `just dev-stack`: the dev stack (`dev/stack/compose.yaml`, M3): a real
  qBittorrent driven by Radarr, Sonarr, Prowlarr, autobrr, cross-seed and
  Homepage, Umbra beside it, on made-up releases. qBittorrent at
  http://127.0.0.1:7990, Umbra :7991, Radarr :7992, Sonarr :7993,
  Prowlarr :7994, Homepage :7996, autobrr :7997; every account dev /
  umbra-dev-stack. Torrent traffic is on a Docker network with no route
  out; only the *arr apps reach the internet, for metadata. `just
  dev-stack-down` stops it, `just dev-stack-reset` deletes its data.
  `just dev-stack-lan` opens Umbra, Radarr and Sonarr to the network
  (`dev/stack/lan.yaml`: they then answer anyone on it, with the public
  dev password or none); `just dev-stack` closes them again
- `just dev-stack-record <app> <flow>`: record what one app says to
  qBittorrent into `testdata/qbt/<app>/<flow>.jsonl` (no flow: stop);
  `just dev-stack-cross-seed <hash>` asks cross-seed to search. The flows
  are listed in `testdata/qbt/README.md`
- `just dev-stack-use umbra` / `just dev-stack-use qbittorrent`: point
  the stack's apps at Umbra (with its app password; it downloads to
  `/downloads/umbra`) or back at qBittorrent. Recording works only with
  qBittorrent
- `just qbt-compare`: ask the stack's qBittorrent and Umbra the same
  reads and show where their answers differ (`tools/qbtcompare`); exit
  code 1 for a missing field, another JSON type or status

**Development never joins real swarms:** `just dev` sets
`UMBRA_LOOPBACK_ONLY=true`: nothing beyond 127.0.0.1 is reached (the
engine, the "what IP do peers see" check, a .torrent's web address, email all go
through `engine.LoopbackNetwork`, and a VPN server elsewhere is refused),
and the DHT and peer exchange are off. Running `umbra serve` by hand without it uses the real settings,
whose defaults have the DHT on.

## Layout

Built so far:

- `cmd/umbra/`: entry point; `serve`, `healthcheck`, `reset-auth`,
  `restore`, `version`
- `internal/backup/`: System → Backup's file (the settings database, the
  engine's records and good pieces as JSON, the .torrent files; not the
  secret key) and `umbra restore` into an empty data folder, or
  `umbra restore --replace` over a stopped Umbra (the Mac app's restore:
  all or nothing, the old data kept in `before-restore-<date>` inside
  the data folder, refused for a newer Umbra's backup or another key)
- `internal/api/`: native REST API (`/api/v1`). Handlers only. Types are
  generated into `internal/api/gen`. `publicOperations` must match the
  spec's `security: []` (a test checks).
- `internal/auth/`: accounts, sessions, API key, bypass list, client IPs
  behind trusted proxies, single sign-on (`sso.go`: OIDC with PKCE, linked
  once to the account; its tests use a fake Authentik in
  `internal/api/sso_test.go`), the desktop window's tickets and sessions
  (`desktop.go`; its routes are `internal/api/desktop.go`)
- `internal/settings/`: settings groups stored as JSON rows, cached in
  memory; credentials sealed with `internal/secrets`
- `internal/prefs/`: per-user UI preferences (columns, theme, panel height)
- `internal/store/`: SQLite and goose migrations (`migrations/`);
  `storetest` gives tests a fresh database
- `internal/events/`: Server-Sent Events broker (`GET /api/v1/events`)
- `internal/logs/`: the Logs page's last 5,000 lines (a slog handler in
  front of stdout); `redact.go` hides secrets from every log line
- `internal/server/`, `internal/ui/`: routing, `/ping`, the embedded web app
- `internal/engine/`: the torrent engine (from Reelkeeper's built-in client
  at 6ea92f1). Knows nothing about HTTP, users or the UI. `files.go`
  (choosing files), `movable.go` (moving files while loaded),
  `details.go` (trackers, peers), `tracker_edit.go` (editing trackers in
  place, reannounce), `pending.go` (magnets waiting in the Add dialog:
  unlisted, downloading nothing until confirmed), `transfer.go` (totals),
  `share.go` (each torrent's part of the speed limits), `goals.go` (a
  torrent's limits in force, from itself, its category or Settings →
  Seeding, and stopping at a seed goal), `space.go` (downloads wait
  while they'd take their disk below the space kept free), `download.go`
  (which file on disk a download may send, M10: by number, complete,
  never through a link out of the folder), `vpn*.go` (WireGuard
  and kill switch), `load_test.go` (`just load`)
- `internal/torrents/`: runs the engine for the server: settings → engine
  config, the VPN plan and kill-switch states, the "what IP do peers see"
  check, the slow-mode schedule, the top bar's totals, fetching a
  .torrent from a web address through the engine's network (`fetch.go`), the
  watch folder (`watch.go`, looked at every 5 seconds), creating
  torrents (M8: `create.go`, one at a time in the background, only from
  the download and category folders; `folders.go`, the folder browser;
  `upload.go`, resumable uploads in 8 MB chunks through a hidden staging
  folder), and
  the rules both APIs share (`rules.go`: adding, moving, categories, a
  torrent's state)
- `internal/api/feed.go`: the live torrent list (snapshot, then deltas;
  a snapshot that takes a change sends it to every open stream first),
  and the list of torrents being made (`creations`)
- `internal/api/create.go`: `/folders`, `/creations`, `/uploads` (M8)
- `internal/api/download.go`: saving files to the person's computer
  (M10): one file with ranges, or a torrent as a zip; always an
  attachment, never a page (`attachment`). `internal/zipstream/`: the
  zip, made while it's sent, files stored, its exact size worked out
  first (its test checks that against Go's archive/zip, past 4 GB)
- `internal/notify/`: Settings → Notifications' emails (M6): the SMTP
  sender (`mail.go`, through an `engine.Network`: the OS's, or loopback
  only in development; never the VPN) and the watcher that decides what
  to tell, once each (`watch.go`)
- `tools/demo/`: `just demo`'s catalogue and leecher (`-token` or
  `UMBRA_DEMO_TOKEN` lets it drive an app's helper; it starts one held for
  a VPN without it, only if Umbra reports `loopbackOnly`); its tracker,
  seeders and made-up torrents (all zeros, so nothing is stored to seed
  them) are in `tools/internal/swarm/`, shared with the dev stack
- `tools/stack/`, `dev/stack/`: the dev stack: its swarm (test-pattern
  videos, two made-up private trackers, a fake Torznab indexer), the
  apps' first settings (`prep`), connecting them (`setup`), the proxy
  every app reaches its download client through (one port each), which
  records (`record.go`), and which client that is (`client.go`, kept in
  the stack's state volume)
- `tools/qbtcompare/`: `just qbt-compare`
- `internal/qbt/`: qBittorrent's Web API v2 (`/api/v2`), translation only
  (the rules are `internal/torrents/rules.go`). Signing in with the app
  password (`session.go`), the torrent list in qBittorrent's 69 fields and
  states (`torrent.go`), `sync/maindata` (`maindata.go`), the changing
  calls (`writes.go`, `settings.go`: apps may change only speed limits,
  queue sizes and the default folder), qBittorrent's default preferences
  (`preferences.json`). `contract_test.go` replays each caller's flows in
  order; the tests' engine reaches nothing but loopback (the recordings
  name the stack's tracker)
- `testdata/qbt/`: the recorded qBittorrent traffic, the qBittorrent
  API's contract (its README lists the flows; `reference/` has answers
  fetched by hand for what no caller asked)
- `web/`: React app. Theme tokens in `src/styles/tokens.css`, Tailwind
  mapping in `src/styles/globals.css`, API types in `src/api/schema.d.ts`
  (generated). Building blocks (shadcn on Radix, styled to the design) in
  `src/components/ui/`; every one of them, dark and light side by side, at
  `/dev/components` in `just dev` only (`?open=menu|popover|dialog|sheet|toast`
  opens one, for a screenshot). The main screen is `src/pages/TorrentsPage.tsx`, its pieces in
  `components/shell/`, `components/torrents/`, `components/detail/` and
  `components/dialogs/` (a torrent's and a category's Limits dialogs in
  `LimitsDialog.tsx`; Create torrent in `CreateDialog.tsx`, its uploads,
  which outlive the dialog, in `hooks/creations.ts`; saving files to
  this computer in `hooks/download.ts`, which asks the server first so a
  refusal is a toast, not a page); the live list in
  `hooks/feed.ts`. Settings,
  Logs and Backup in `pages/settings/`, `pages/LogsPage.tsx` and
  `pages/BackupPage.tsx`, their rows and boxes
  in `components/settings/`. Below 768px wide the main screen draws
  `components/phone/` instead (cards, a full-screen detail). Sizes and speeds
  count in 1024s (`lib/format.ts`), as qBittorrent and the speed limits do

Still to come:

- Asking the VPN provider for a port (NAT-PMP, "Later").
- `testdata/`: small made-up torrents

## Core design

### The engine

These rules came from hard-won bugs. Each is pinned by a test; the tests
come across with the engine and must keep passing.

- **Every socket comes from one `Network`.** Nothing in the engine may dial,
  listen or resolve a name any other way (no `net.Dial`,
  `http.DefaultClient`, `net.DefaultResolver`). A test reads the source for
  them. This is what makes the VPN airtight.
- **No port mapping on the user's router, ever.** UPnP, NAT-PMP to the
  local gateway, WebTorrent, web seeds and anacrolix's automatic DHT
  announcing stay off in the client config; a test pins each. (Port
  forwarding *from the VPN provider*, through the tunnel, is a separate,
  opt-in feature: see "VPN".)
- **Private torrents never use the DHT or peer exchange.** anacrolix
  ignored the private flag (BEP 27) until v1.62.0, so the engine enforces
  it itself, and still does as a second guard
  (`TestPrivateTorrentsNeverUseTheDHTOrPeerExchange`).
- **Pause in place, never drop-and-re-add.** anacrolix keeps tracker state
  per (tracker, info hash) for the life of a client and sends later announce
  results to the first torrent added; a torrent dropped and re-added to the
  same client never gets tracker peers again
  (`TestAnacrolixGivesAReAddedTorrentItsTrackerPeers` now pins the fix,
  upstream's since #1081; the engine keeps its workaround anyway). Pause, queue and
  seed rotation *park* a torrent; anything that must drop one (recheck, move,
  removal) marks it stale so the client is rebuilt before it runs again.
- **Stalled downloads are reconnected, never dropped** (`stall.go`, Dan
  2026-10-28). anacrolix now and then loses a request and a connection
  stays open with nothing arriving. A running download with peers that
  have pieces and nothing received for 2 minutes gets its connections
  closed, and the same peers dialed again once they're gone (anacrolix
  forgets a peer once its connection closes, and doesn't redial it
  itself; tests' `unstick` does the same). If that brought nothing, it tries once more
  a minute later, then every 5 minutes; if data came, the next stall is
  a new one, handled at once (Dan, 2026-11-05; Intel CI found a download
  left stuck for minutes after a second lost request). Tests
  on loopback must guard with `unstick` for the same reason.
- **Tracker failure messages** (for "unregistered" etc.) come from
  anacrolix's "announced" log line, pinned by `TestTrackerMessages`. An
  anacrolix version bump must keep it passing.
- **Memory.** anacrolix keeps per-piece records for every torrent it holds,
  about 1 MB per torrent in the original measurement. A budget is set after
  M1's measurement; the load test guards it.
- **Every rate limiter gets its burst from Umbra, never 0** (2026-11-02).
  With a burst of 0 anacrolix works one out as
  `int(float64(math.MaxInt))`, out of range: MaxInt on ARM, MinInt on
  Intel/AMD. A negative burst has no tokens, and anacrolix then refuses
  every connection (on an Intel server every torrent stayed at 0 peers;
  the Mac was fine). Pinned by `TestTheClientsLimitersHaveABurstOfTheirOwn`.
- **ARM passing proves nothing for Intel.** The Mac and Colima are ARM,
  and Go under amd64 emulation there crashes in crypto code, so its
  results can't be trusted. GitHub Actions (`.github/workflows/ci.yml`)
  runs the whole suite on Intel/AMD on every push, and
  `.forgejo/workflows/ci.yml` does the same before a release on a
  self-hosted Forgejo runner labelled `umbra-ci` (slow, so it sets
  `UMBRA_SKIP_SLOW_TESTS`, which today skips only zipstream's 8 GB zip
  test; GitHub runs it).

### VPN

- With a VPN config, the only OS socket is WireGuard's UDP socket to the VPN
  server. **No fallback to the normal network.** One exception, outside
  the engine (Dan, 2026-10-29): a .torrent file's web address on a
  private IP (an indexer on the home network) is fetched directly; names
  are still looked up through the VPN (`torrents/fetch.go`). If the VPN can't be built,
  the engine starts *held* (no sockets), never unprotected.
- **Saved VPNs** (M9, docs/m9-plan.md): several configs, each sealed on
  its own with its own forwarded port; one is in use
  (`settings.VPN.Current`). Switching when it's down
  (`torrents/failover.go`, opt-in) only ever changes which saved one is
  in use, through the settings, like choosing one by hand; it goes round
  the list for ever and never switches back by itself.
- Kill-switch states: `connecting` (no handshake yet, nothing runs),
  `connected` (handshake in the last 180 s), `down` (handshake went stale,
  the tunnel failed, or the IP check shows the real address), `held` (VPN
  removed, or none set up yet under `UMBRA_HOLD_UNTIL_VPN`, or the saved
  one unusable; stays stopped until the user adds or fixes one or chooses
  "Start without VPN"). While
  not connected, every torrent stops and the anacrolix client and all its
  sockets are closed; paused flags are never touched.
- **Held, and why** (`heldReason` in the API: `vpnRemoved`, `noVpnYet`,
  `vpnUnusable`). `noVpnYet` is the Mac app's: with
  `UMBRA_HOLD_UNTIL_VPN`, an install with no saved VPN and no
  `settings.VPN.ChoseNoVPN` (set by "Start without VPN", kept across
  restarts) is held from the engine's first start (`torrents/vpn.go`
  `planFor`). An older install that never stored the choice reads as
  "never chosen", so it is held too: when in doubt, hold. Without the
  variable, or with a VPN saved, nothing changes.
- **A held engine fetches nothing** (`torrents/fetch.go`): a held engine
  with no working VPN has the computer's own network, so a `.torrent`
  file's web address (Add dialog, qBittorrent API) is refused while held,
  for every reason, with words for each (`heldFetchError`). Before
  2026-11-13 such fetches went out on the real address.
- **The VPN config is a secret** (it holds the private key): stored sealed,
  never in an API answer, log line or error. The API shows only a summary
  with the public key.
- **Port forwarding is opt-in** (Dan, 2026-10-28), and never touches the
  local network. Built in M5: a port set on the provider's website
  (Settings → VPN → "Forwarded port"; tested with AirVPN
  since 2026-10-31), listened on at the tunnel's address only; changing it
  restarts the engine. Tunnel connections keep their addresses once
  closed: gVisor forgets them, and anacrolix asks after closing one it
  doesn't want (a crash AirVPN's port test found). **The tunnel opens
  each port once and keeps it open for its life** (`portListener`,
  2026-11-02): Listen hands out a handle. Once peers had connected, the
  userspace network kept a closed port for minutes ("port is in use"),
  and the engine listens again after every kill-switch return and every
  re-added removed torrent, so nothing ran until a restart. wireguard-go has
  no SO_REUSEADDR. Pinned by
  `TestVPNKillSwitchWithAPeerOnTheForwardedPort`. Asking the provider
  for a port (NAT-PMP to its gateway *inside* the tunnel, renewed before
  it expires) is "Later", designed in docs/m5-plan.md.

### qBittorrent compatibility

- Implement Web API v2 (`/api/v2/...`) as qBittorrent 5.3 speaks it (and
  report v5.3.0: cross-seed picks its calls by the version): cookie login
  (`SID`), HTTP Basic and Bearer (Radarr, Sonarr and Prowlarr sign every
  request), form-encoded bodies, its JSON field names and types, its
  status codes, and `sync/maindata` with incremental `rid` updates.
- The contract is **recorded traffic** from a real qBittorrent in the dev
  stack, stored in `testdata/qbt/` and replayed in tests. Match it exactly;
  extra fields are fine, missing ones are not.
- Which endpoints matter is decided by real callers: Radarr/Sonarr,
  Prowlarr, autobrr, cross-seed and dashboard widgets.
- Preferences with no Umbra equivalent are accepted and ignored, never
  errors, so callers that set them keep working.

### Authentication

Local login (argon2id, server-side sessions), bypass list (IPs/CIDRs), OIDC
with PKCE (tested against Authentik, optional group claim, toggle to disable
local login), API key, trusted proxies for `X-Forwarded-For` (only believed
from a trusted proxy, or anyone could spoof a bypass IP), and
`umbra reset-auth` for recovery. The qBittorrent API takes only the **app
password** (Settings → Security, any username), by login, Basic or Bearer,
plus the bypass list like qBittorrent; never the account's password, the
API key or a web session. Wrong app passwords lock nobody out (128 random
bits; apps on one host share an address). Every mode is tested, including
spoofed headers. Never weaken auth to make something work.

### Config

- Env vars are bootstrap only: `UMBRA_DATA_DIR`, `UMBRA_PORT` (default
  **7979**), `UMBRA_URL_BASE`, `UMBRA_SECRET_KEY`, `UMBRA_RESET_AUTH`.
- Six more exist for the desktop apps (umbra-macos, umbra-desktop) and are off unless set:
  `UMBRA_LISTEN` (host:port to listen on, e.g. `127.0.0.1:0` for a free
  port; unset = every interface on `UMBRA_PORT`), `UMBRA_ADDR_FILE` (file
  Umbra writes its real address to once ready: the web port opens first,
  then serve waits up to `engineStartWait`, 10 s, for the engine's first
  start, failed or not, before it answers anyone or writes the file), `UMBRA_LAUNCH_TOKEN` (32+
  chars; header `X-Umbra-Launch-Token` is the owner with no sign-in;
  only with a loopback `UMBRA_LISTEN`, only from loopback connections,
  never on the qBittorrent API, never logged),
  `UMBRA_EXIT_WITH_PARENT=true` (shut down cleanly when stdin closes),
  `UMBRA_HOLD_UNTIL_VPN=true` (with no VPN saved and no recorded
  "Start without VPN", the engine starts held: see "VPN") and
  `UMBRA_SHARE_ANYWHERE=true` (needs `UMBRA_LAUNCH_TOKEN`; the launch
  token's holder, and no one else, may make a torrent from a file or
  folder anywhere on the computer and seed it in place; never the data
  folder, anything in it, or a folder holding it).
- While a launch token is set, every request whose `Host` isn't
  `127.0.0.1:<port>` or `localhost:<port>` (`[::1]:<port>` on an IPv6
  listener) gets 421, `<port>` being the one the connection arrived on:
  this stops DNS rebinding. The bypass list is ignored in both APIs.
- umbra-desktop signs its window in with `POST /api/v1/auth/desktop-ticket`
  (the launch token in the header only): a ticket of 32 random bytes,
  good once, for 30 s, at most 8 waiting. The window opens
  `GET /desktop/start?ticket=…`, which sets the usual `umbra_session`
  cookie (a browser-session cookie) and answers 303 to the URL base.
  That is a desktop session: `ViaLaunch` with `Identity.Desktop`,
  loopback only, in memory only (never in the database or a backup), ending
  when Umbra stops or on sign-out, at most 64. It never opens `/api/v2` and
  can't mint tickets. A bad ticket gets an "Open Umbra from its app" page
  (403). Both routes exist only with a launch token. Tickets are hidden in
  logs.
- The peer port (TCP+UDP) is a setting, separate from the web port.
- Everything else lives in the database and is edited in the UI.
- `GET /ping`: unauthenticated, no external calls, for healthchecks. The
  image has no curl; it uses `umbra healthcheck`.

### UI

- **The visual spec** (M7, Dan 2026-11-03): the "Paper and ink" mockup
  and `docs/m7-plan.md`, on top of the Claude Design canvas "Umbra Web
  UI" (private to Dan) for layout and copy; `docs/ui-plan.md` turns it into components and API calls.
  PLAN.md → "UI design" is the feature list. Keep the mockups' copy word
  for word; don't add qBittorrent features one by one.
- **One look** (warm paper, ink and vermilion; light and dark), with each
  person's accent, three fonts and corner style on top
  (`web/src/lib/look.ts`; Settings → Appearance, saved in preferences).
  The second look, Classic, was removed in 0.2.0 (Dan, 2026-11-04): don't
  bring back looks or presets. The palettes live only in
  `web/src/styles/tokens.css` (dark is the base, `.light` overrides);
  fonts and radii come from `--ff-*` and `--r-*`. No hard-coded colours
  in components: use the tokens (`bg-accent/15` and the like for tints).
  Any accent is nudged until it's visible and its text readable;
  `look.test.ts` checks every palette's contrast. No gradients: `--grad`
  is the accent, flat. New installs start light.
- No requests to outside services from the browser: fonts are bundled.
- Main view is the torrent list (sortable, filterable, searchable,
  virtualized, user-chosen columns saved on the server, bulk actions), a
  sidebar of filters, and a **bottom** detail panel (General, Trackers,
  Peers, Files). Progress is a line under each torrent's name (M7); no
  piece map, no speed graph.
- The top bar shows the VPN status **with the public IP peers see**.
- Works on a phone.
- Branding: the Umbra mark (`icons/umbra-icon.svg`, a shield with an
  eclipse; drawn in `components/Logo.tsx`) in the accent colour (the
  person's own too), its eclipse `--logo-shadow`. The favicon and app
  icons keep the mark's original violet and cyan.

## Working rules for Claude

- **Explain in plain English.** Before each milestone or large feature,
  write a short plan with its size (small / medium / large, and why) and get
  Dan's OK. Afterwards, summarize what changed and how to see it working.
- **Tests are the safety net.** The engine, VPN, auth and qBittorrent
  compatibility get tests before or alongside the code.
- `just lint` and `just test` pass before anything is called done.
- **Dependencies:** prefer the standard library; a new dependency needs a
  stated reason in the commit message.
- **Commits:** small, conventional (`feat:`, `fix:`, ...).
- **Never touch real services from tests or development:** no real
  trackers, no public swarms, no one's production qBittorrent. Tests use a
  local tracker and seeders on loopback and a WireGuard test server; the dev
  stack has peer discovery off.
- **Stay independent of Reelkeeper:** no imports, shared modules, or code
  syncing in either direction.
- **Check visual changes at device scale 1**, in dark and light.

## Gotchas

- **Umbra builds against plain anacrolix/torrent v1.66.2** (since
  2026-12-17, docs/anacrolix-1.66-plan.md). Until then it carried a
  patched copy in `third_party/` (docs/anacrolix-upgrade-plan.md); its
  last three changes are upstream now, Umbra's own pull requests:
  #1275 (`ModifyTrackers` for regular trackers), #1276 (`Reannounce()`)
  and #1288 (`Torrent.SetRateLimiters`). The copy's tests that upstream
  doesn't have passed against v1.66.2 (10 runs each, race detector) and
  are kept in git history (`git show f7d1e86:third_party/anacrolix-torrent/`).
  v1.64.0 split anacrolix's client lock into several: if the engine ever
  deadlocks or races, look there first.
- **No tracker is asked more than once a minute** (anacrolix since
  v1.62.0), whatever it asks for. Tests can't wait for regular announces:
  ask with `Reannounce`, or use a tracker that refuses (retried after
  `FailedAnnounceMinInterval`). A parked torrent keeps the peers it knew
  and dials them when it runs again (`parkRunning`): anacrolix forgets a
  peer once its connection closes.
- **Speed limits are shared per torrent** (`engine/share.go`, M4): each
  running torrent has its own limiters (`Torrent.SetRateLimiters`),
  and each beat the engine shares the global limits out between them; the
  client's own limiters stay unlimited (a client-wide one in debt stops
  every torrent opening connections). A torrent's limiter is never
  `rate.Inf`: going from Inf to a number can leave golang.org/x/time/rate
  with NaN tokens, and then it never limits again.
- **Moves keep the torrent loaded** (`engine/movable.go`). Never go back to
  dropping a torrent to move it: a dropped torrent needs a new client
  (tracker-blind bug), which interrupts every other torrent.

- **The container's data folder.** The image runs as uid 65532 and ships
  `/config` owned by it, so a named volume just works. A bind mount keeps
  its host owner: make it writable by the container's user (or set
  `user:`). Umbra stops at startup with a plain message if it can't write.
- **Headless Chrome won't go below 500 px wide**, so a 400 px screenshot
  looks cut off. Check phone layouts at 500 px or with device emulation.

- **NFS ownership can be fixed by the server** (all-squash), so chown and
  chmod may fail or be ignored. Non-fatal; don't retry.
- **Bypass list behind a reverse proxy:** every proxied request comes from
  the proxy's IP. Never put the proxy's IP or a server subnet in the list.
- **CPUs without AVX2** (common in VMs): Go's default amd64 build is fine;
  don't raise `GOAMD64`.

## Decisions (2026-11-01, Dan)

- M5 done (200 clean runs of the VPN tests on the Mac and in Linux;
  AirVPN's port test reached Umbra through the tunnel).
- No import from qBittorrent. Someone switching adds the `.torrent` files
  with the same folders; Umbra checks the files and seeds them. The
  README says how.
- M6 done (the checkpoint: switching by hand, the watch folder and a
  restore in the dev stack; an email through a real mail service;
  Dan read the README).
- M6: email notifications only (no webhook); a watch folder now (Umbra
  stands alone, not only behind Radarr and Sonarr); no scheduled backups,
  a button instead. After M6, Umbra is deployed locally for testing.

## Decisions (2026-10-31, Dan)

- M4 done (Checkpoint 2 in the dev stack: Radarr's grab stopped at its
  seed ratio and was imported and removed; a download waited for disk
  space and started once the level came down).
- A finished torrent whose files have gone is "Files missing" (amber, not
  an error), with "Download again" and "Remove". It never downloads again
  by itself: a network disk that drops out would start every torrent over.

## Decisions (2026-10-30, Dan)

- The apps sign in to the qBittorrent API with an app password of their
  own (one for all apps), not the account's password: it stays out of
  every app's settings and off the network.
- `sync/maindata` is built though none of the recorded callers used it
  (phone apps and other web UIs do).
- M4 (docs/m4-plan.md): at a seed goal a torrent is only ever stopped,
  never removed: removing takes the person, or an app's call to remove it
  (which takes its files over), so nothing is left on disk unknown. An
  app asking for removal at the goal gets the torrent stopped. One level for disk
  space: Settings → Downloads' warning level also holds new downloads.
  No default seed goals. The IP blocklist moves to "Later".

## Decisions (2026-10-29, Dan)

- Single sign-on is linked once to the account (Settings → Security, while
  signed in with the password); other Authentik users are refused.
  Password sign-in can only be turned off once it's linked.
- .torrent web addresses on private IPs are fetched directly, not through
  the VPN (see "VPN").
- Checkpoint 1: the main screen's layout stands; no "Downloaded" column
  in the Trackers tab; the disk banner warns below a level set in
  Settings → Downloads (default 5 GB, 0 is off).

## Decisions (2026-10-28, Dan)

- Memory budget: 200 MB for 100 real-sized torrents (measured ~100 MB idle,
  ~170 MB uploading; docs/m1-plan.md).
- Changing a category never moves files; partial skipped files accepted.
- Stall safeguard in the engine (reconnect, never drop).

- Public, GPL-3.0.
- Web port 7979.
- Independent of Reelkeeper in both directions.
- VPN-provider port forwarding: opt-in.
- SQLite only.

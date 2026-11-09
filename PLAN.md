# Umbra: plan

Drafted 2026-10-28; decisions settled the same day (see CLAUDE.md). The one
still open is the memory budget, set after M1.

## What Umbra is

A complete BitTorrent client with a web interface, and a drop-in
replacement for qBittorrent. It starts from a one-time copy of the small
torrent engine inside Reelkeeper and is its own project from then on.

It keeps what was good about that engine: one static binary, a VPN with a
real kill switch built in, no ports opened on the router, private trackers
respected. It adds what you'd expect from a full client: categories and
tags, choosing files, per-torrent limits, a proper torrent list with detail
views, and qBittorrent's API so other apps already know how to talk to it.

## Starting point

The copied engine is about 10,600 lines, roughly half of it tests:

| Comes with the copy | Umbra adds |
|---|---|
| Add, start, stop, remove, queue order | Categories **and** tags (the original had one label) |
| Download/seed slot limits, global speed caps | Per-torrent speed and share limits, scheduled "alt" speeds |
| Persistent records, piece-completion database | Per-file selection and priority |
| Recheck, move between folders | Peers, trackers and pieces views; editing trackers |
| WireGuard VPN, kill switch, "what IP do peers see" check | Opt-in port forwarding from the VPN provider |
| Private-torrent enforcement, tracker error messages | Scale to thousands of torrents (~1 MB RAM each today) |
| Test harness: local tracker, seeders, WireGuard test server | qBittorrent API, full UI, auth |

The copy is taken once, at Reelkeeper commit `6ea92f1`, with Reelkeeper's
names stripped out. Nothing is synced back or forth afterwards.

**The biggest risk is memory.** The engine holds about 1 MB per torrent
(anacrolix keeps per-piece records), fine for ~100 torrents. A real seeding
client may hold 500–2,000, and the homelab has almost no spare RAM. M1
measures it before any UI is built and we pick a fix if needed (ideas: keep
long-idle seeds "cold" and load them only when an announce or a peer needs
them; smaller piece records). If nothing gets to a sane budget, we learn
that in M1, not at the end.

## Milestones

Each one ends usable and tested. Sizes are rough.

### M0 · Foundation (medium) — done 2026-10-28
Go module, Justfile, lint, CI, Dockerfile (distroless static, nonroot,
healthcheck), `serve` / `healthcheck` / `reset-auth`, SQLite store with
migrations, settings, auth (local login, API key, bypass list, trusted
proxies; OIDC in M2), the empty React shell with theme and sign-in.
*Done when:* the container starts on :7979, you can sign in, `/ping` works.

### M1 · The engine, and a scale check (large) — done 2026-10-28
- Bring the engine into `internal/engine` with all its tests, renamed and
  green.
- Add categories (each with a default save folder) and free-form tags.
- Add per-file selection and priority (skip / normal / high).
- Load test: **measure RAM at 100 torrents** (Dan, 2026-10-28); agree a
  budget with Dan; fix if over.
*Done when:* the engine runs headless in tests with categories, tags and
file selection, and its memory cost at scale is known and agreed.

### M2 · The web UI (large) — done 2026-10-29
Built to the Claude Design canvas and `docs/ui-plan.md` (component tree,
tokens, API calls, build order). Started right after M0 against a dev-only
mock API, in parallel with M1; switched to the real engine when M1 lands.
- Torrent list, sidebar, bottom detail panel, top bar and status bar.
- Add dialog, everyday actions, safe remove, plain-English errors,
  keyboard shortcuts, browser notification on finish.
- The settings pages, the Logs page.
- Incomplete-downloads folder (see the engine note under "UI design").
- Live updates over SSE; phone layout; OIDC sign-in.
*Done when:* Dan can run Umbra day to day from the browser without missing
anything he uses in qBittorrent.

### M3 · qBittorrent-compatible API (medium–large) — done 2026-10-30
See docs/m3-plan.md. Apps sign in with an app password of their own;
README → "Use Umbra instead of qBittorrent" says what to enter and what
Umbra leaves out.
- Record real traffic from qBittorrent 5.x in the dev stack for each kind
  of caller: Radarr/Sonarr, Prowlarr, autobrr, cross-seed, dashboard
  widgets.
- Implement `/api/v2`: auth, app, torrents, sync/maindata (incremental),
  categories, tags, transfer. Unknown preferences accepted and ignored.
*Done when:* Radarr and Sonarr in the dev stack, set up with Umbra as
"qBittorrent", grab, track, and remove downloads with no difference from
the real thing.

### M4 · Limits and seeding policy (medium) — done 2026-10-31
See docs/m4-plan.md.
- **Fair sharing of the speed limit.** Inherited from Reelkeeper's engine:
  under a shared download limit one torrent can take nearly all of it for
  many seconds while another crawls (found in M1 by TestVPNKillSwitch).
- Per-torrent and per-category speed limits; scheduled alternative speeds.
- Share limits: ratio, seed time, inactive seed time, then stop (never
  remove: Dan, 2026-10-30).
  Per category, overridable per torrent.
- "Keep N GB free": hold new downloads that wouldn't fit.

### M5 · Reliable VPN tests, and a forwarded port (medium) — done 2026-10-31
See docs/m5-plan.md. The VPN, its kill switch and Settings → VPN work
(M1, M2). M5 makes the VPN tests that download through the test tunnel
pass every time on a busy machine (about 2% of runs failed alongside the
other engine tests), and listens on a port the VPN provider forwards,
created on its website (AirVPN and others; Dan, 2026-10-31), checked
with Dan's AirVPN. Asking the provider for a port (NAT-PMP) is "Later".

### M6 · Rounding out for the first release (medium) — done 2026-11-01
See docs/m6-plan.md. No import from qBittorrent (Dan, 2026-11-01): someone
switching does it by hand, and the README says how (Umbra already
recognises files on disk, so nothing downloads again).
- Email notifications on finish, errors, the VPN down and low disk.
- A watch folder (`.torrent` and `.magnet` files, category by subfolder).
- A backup by hand (System → Backup); `umbra restore`.
- The README for the public release: install, reverse proxy, single
  sign-on, switching from qBittorrent, backups, upgrading; CHANGELOG.md.
*Done when:* a qBittorrent torrent in the dev stack switches by hand as
the README says, emails arrive, the watch folder adds a torrent, and a
backup restores. Then Umbra is deployed locally for testing.

### M7 · A look of its own (medium) — done 2026-11-03
See docs/m7-plan.md. The Paper look (Classic, a second look, was removed
in 0.2.0), each person's accent, three fonts and corners in Settings → Appearance; new
installs start light. Fonts bundled; every palette's contrast tested.

### M8 · Creating torrents, with uploads (large) — built 2026-11-07
See docs/m8-plan.md. Tabled 2026-11-03, taken up again with uploads from
the browser (resumable, into the default or a category's folder) for an
Umbra on another machine. Built and tested 2026-11-07; the check on a
real server (an upload through the public address, dropped part way)
is still to come. Found on the way: anacrolix couldn't read a piece with
an empty file inside it (the patch's change 9).

### M9 · Saved VPNs, and switching when one is down (medium) — done 2026-11-05
See docs/m9-plan.md. Several WireGuard configs saved, each with its own
forwarded port; switch between them by hand, or (opt-in) when the one in
use has been down for a set time, going round the list. Never outside the
VPN. Deployed on Dan's server the same day: the old config upgraded with
its forwarded port, and switching between two providers worked.

### M10 · Saving files to your computer (medium) — built 2026-11-09
See docs/m10-plan.md. A finished file, or a finished torrent as a zip
(stored, its exact size known so the browser shows progress), downloaded
from the web page. Signed in only, only the torrent's own complete
files, never shown as a page. Single files resume; a zip can't. On by
default, with a switch in Settings → Security. Built and tested
2026-11-09; the check on a real server is still to come.

### Later (designed for, not built)
RSS auto-download rules, sequential download, multiple
users with roles, BitTorrent v2 hybrid torrents in the UI, asking the VPN
provider for a port (NAT-PMP).

## UI design

Agreed with Dan 2026-10-28. Simple over configurable: the things people
actually change (speeds, active-torrent limits, visible columns) are easy
to reach; the rest has fixed, sensible defaults.

```
+----------------------------------------------------------------------------+
| Umbra  [ Search...      ]  Down 4.2 MB/s  Up 1.1 MB/s  [Alt]  VPN 185.x.x.x |
+--------------+-------------------------------------------------------------+
| STATUS       | [+ Add]  Pause Resume Remove                    ... Columns |
| All      128 | Name                    Size   Progress         Down  Up ETA |
| Downloading 3| > Some.Linux.ISO        4.2 GB ########.. 81%  3.1M  0   2m |
| Seeding   112| > Another.Thing         900 MB ########## Seed  0   220K  - |
| Errors     2 | ...                                                         |
| CATEGORIES   +-------------------------------------------------------------+
| TAGS         | General | Trackers | Peers | Files                    _  x  |
| TRACKERS     | ###########................ 34% - 10.5 of 31 GB - ETA 41m   |
+--------------+-------------------------------------------------------------+
| Free 412 GB - Port 51413 open via VPN - DHT 312 nodes - Session totals     |
+----------------------------------------------------------------------------+
```

**Top bar:** search; total speeds (click to set limits in a small popover);
alt-speed toggle; **VPN status with the public IP peers see** next to it
(green "VPN 185.x.x.x" when connected, red when down or held). The IP comes
from the "what IP do peers see" check, asked through the tunnel; it is
refreshed when the tunnel reconnects and at a slow interval otherwise, never
fast enough to hammer the service. With no VPN set up, the indicator reads
"No VPN" and no IP is looked up.

**Sidebar:** filters by status (All, Downloading, Seeding, Paused, Queued,
Errors), category, tag and tracker, with counts. No saved searches.

**List:** sortable, resizable columns with a progress **bar** (no piece
map). A Columns menu shows, hides and reorders columns; the choice is
saved per user on the server. Selecting rows turns the toolbar into bulk
actions; right-click gives the same actions.
- Default columns: Name, Size, Progress, Status, Down, Up, ETA, Ratio,
  Category, Tags, Added.
- Optional: Seeds, Peers, Downloaded, Uploaded, Seed time, Tracker, Save
  path, Completed, Queue position.

**Detail panel: at the bottom**, resizable and collapsible, like
qBittorrent.
- General: progress bar and the facts (folder, dates, ratio, seeds/peers,
  hash with copy).
- Trackers: status of each in plain English; reannounce, add, edit,
  remove.
- Peers: address, client, progress, speeds, encrypted or not.
- Files: folder tree with checkboxes, priority, a progress bar per file.
- Not included: piece map, HTTP Sources (web seeds are off), Speed graph.

**Status bar:** free disk space, whether peers can connect in, DHT nodes,
session totals.

**Phone:** torrents as cards (name, progress bar, status, speeds); filters
as a dropdown; details open full-screen.

**Adding:** drop a .torrent or paste a magnet anywhere on the page to open
the Add dialog (category picks the folder, tags, start paused, file
picker). For magnets the file picker fills in when the details arrive;
"Add now" doesn't wait. A duplicate offers to merge its trackers into the
existing torrent. Umbra can register as the browser's magnet handler.

**Actions:** pause/resume, force start, remove, recheck, move, reannounce,
queue order, copy magnet/hash/name, export .torrent. Remove defaults to
keeping files and shows the size that "Remove and delete files" would
delete.

**Errors:** plain-English reasons on each torrent and an Errors filter; a
banner for problems affecting everything (VPN down, disk nearly full).

**Keyboard:** `/` search, `a` add, `space` pause/resume, `Del` remove,
arrows and `Enter` to move and open details.

**Notifications:** a browser notification when a download finishes, while
the page is open (email is M6).

**Settings pages:**

| Page | Contents |
|---|---|
| Downloads | Default folder; **incomplete-downloads folder** (optional); watch folder (optional); disk space kept free; categories (name → folder); what to do when a torrent finishes (as built: moved out of the incomplete folder, seed goals in Settings → Seeding, an email from Settings → Notifications) |
| Speed | Download/upload limits; alt-speed limits and schedule |
| Queue | Max active downloads, seeds, total |
| Seeding | Default ratio, seed-time and inactive goals; a torrent stops at one |
| Connection | Peer port; DHT and PEX (public torrents only); VPN port forwarding (opt-in) |
| VPN | Config upload, status, kill switch, IP check, forwarded port |
| Notifications | Email: mail server, a test email, which events |
| Security | Password, OIDC, API key, bypass list |

Fixed defaults instead of settings: encryption (prefer encrypted, allow
plain), connection limits, disk cache.

**System → Logs:** the client's own log, filterable by level and torrent,
mainly for tracker problems. Secrets never appear in it. **System →
Backup:** download a backup; putting it back is `umbra restore`.

**Engine note for the incomplete folder.** Moving a finished torrent's
files must not drop and re-add it in the running client (the tracker-blind
bug in CLAUDE.md), and rebuilding the whole client on every completion
would interrupt every other torrent. M1 works out how: most likely the
storage layer moves the files and repoints the torrent in place. Moves
across filesystems (e.g. local disk → NFS) are copied, verified, then the
original removed; the torrent keeps seeding from the incomplete folder
until the copy is verified.

**Later:** asking the VPN provider for a port (NAT-PMP to the
provider's gateway inside the tunnel, renewed before expiry, used as the
listen port; never the local network; docs/m5-plan.md has the design), an IP blocklist (a list file the user points at; moved from
M4 by Dan, 2026-10-30), RSS, renaming files inside a torrent, a
statistics page, more languages. **Not at all:** piece map, search
plugins, anonymous mode, speed graph.

## Testing

- Engine: a local tracker and seeders on loopback, made-up torrents, a
  WireGuard test server. **Never a public swarm or real tracker.**
- `testdata/qbt/`: recorded qBittorrent requests and responses, replayed
  against Umbra.
- Dev stack (docker compose): a real qBittorrent to record from and
  compare with, Radarr and Sonarr pointed at Umbra, peer discovery off.
- Load test from M1 on, run before each release.

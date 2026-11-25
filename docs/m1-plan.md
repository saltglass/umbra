# M1 plan: the engine, and a scale check

Written 2026-10-28; approved by Dan the same day, with these answers:

- **No automatic move** when a torrent's category changes.
- **Partial skipped files are accepted** for v1 (documented).
- **The memory test measures 100 torrents only**, not 1,000 and 3,000.

## Size: large

**Why it's large:**
- It moves about 10,600 lines of code and tests and reshapes them.
- It adds three things the original engine never had: categories as a real
  setting, choosing which files to download, and moving finished downloads
  between folders without disturbing other torrents.
- It includes a memory test that takes about 1.5 hours per run.

Expect it to take several sittings, with two stops to check in with you
(marked **Checkpoint**).

## What M1 delivers

When M1 is done:

- `umbra serve` runs the torrent engine.
- You can add a torrent through the API (a magnet link or a .torrent file).
  It downloads and seeds. You can pause, resume and remove it.
- `GET /api/v1/torrents`, `/transfer` and the live-update stream return
  real data instead of "not built yet". So when the M2 screens switch from
  sample data to the real engine, nothing changes on their side.
- Every safety rule in CLAUDE.md ("The engine", "VPN") still has its test,
  and those tests pass.
- We know what memory costs at 100 torrents, and we've agreed a budget.

There's no new UI in M1. The screens are M2, which runs alongside on sample
data.

## Steps

### 1. Bring the engine over, unchanged in behaviour
- Copy Reelkeeper's `internal/download/builtin` (at `6ea92f1`) into
  `internal/engine`, along with its WireGuard test server (`vpntest`).
- Replace the two things it borrowed from Reelkeeper: its torrent-state
  type and its package names.
- Every test comes across and passes before anything else changes. That
  includes:
  - the pinned bugs: tracker-blind re-add, private torrents kept off the
    DHT, tracker messages;
  - the "no stray sockets" source check;
  - all the VPN and kill-switch tests.
- The engine keeps its records in `<data folder>/engine/`.

### 2. Measure memory first
- Bring over the load test as `just load`.
- It only runs on Linux, so on the Mac it runs inside a Docker container.
  Everything stays on loopback; nothing touches the internet.
- Measure 100 seeding torrents, both small and real-sized (Dan: 100 only).

**Checkpoint 1:** I bring you the numbers and options for a budget before
building features on top. Doing this first means a memory problem shapes
the design rather than being found at the end.

Options if it's too high, cheapest first:
1. **Don't load seeds nobody is asking for.** Load long-idle finished
   torrents into the engine only when they need to announce or a peer
   wants them. This is safe because the "tracker-blind" bug only hits a
   torrent that is dropped and added *again*; one that hasn't been loaded
   yet is fine.
2. **Smaller per-piece records** for finished torrents.
3. **Document a limit** instead, as Reelkeeper did. This is the weakest
   option for a client whose whole job is long-term seeding.

### 3. Categories and tags become settings, not ownership
- In Reelkeeper every engine call was scoped to "Reelkeeper's category". In
  Umbra a torrent's category is just an attribute that can be changed.
- Every action takes torrent hashes only.
- New engine actions: set category, add or remove tags, force start
  (skips the queue), reannounce.
- Categories are stored in Umbra's database, each with a default save
  folder. A torrent added with a category saves there unless a folder is
  given.
- Plus the detail data the M2 tabs need:
  - Trackers: status in plain English, seeds and peers, next announce.
  - Peers: address, client, encrypted or not, incoming or outgoing,
    progress, speeds.
  - Files: per-file progress.

### 4. Choosing files and their priority
- Each file can be set to Skip, Normal or High, either when adding or
  later.
- This uses anacrolix's own file priorities. The choices are saved with
  the torrent's records, so they survive a restart.
- Size, progress and ETA count only the chosen files. A torrent is
  "finished" when its chosen files are done.

### 5. Moving files without dropping the torrent
This step is needed for **Move** and for the **incomplete-downloads
folder**.

**The problem:** today, moving a torrent drops it from the engine. After
that, the whole engine has to be rebuilt before the torrent can run again,
which interrupts every other torrent.

**The plan:**
- A small storage layer sits between anacrolix and the disk. It can be
  pointed at a new folder while the torrent stays loaded.
- To move, the engine:
  1. parks the torrent;
  2. closes its files;
  3. moves them (on another disk: copies, checks, then deletes the
     originals);
  4. repoints the storage;
  5. resumes the torrent.
- Two tests prove it: a moved torrent still gets tracker peers afterwards,
  and other torrents keep running throughout.
- The incomplete folder uses the same move, triggered when a download
  finishes. Until the copy is checked, the torrent keeps seeding from the
  incomplete folder.

This is the riskiest step, so I'll try it out first in a small test before
building on it.

**If it can't be done cleanly:** moves fall back to rebuilding the engine.
Several moves arriving together get batched into one rebuild, so the
interruption is a few seconds at most. I'd tell you before going that way.

### 6. Settings, and running the engine in `umbra serve`
- New settings groups, stored like Security is, each with defaults and
  checks:
  - Downloads: default folder, incomplete folder.
  - Speed: limits, slow-mode limits and schedule.
  - Queue: max active downloads, seeds and total.
  - Connection: peer port, DHT, peer exchange.
  - VPN: the sealed config.
  The pages to edit them come in M2 and M5. In M1 the defaults apply, and
  the API can change them.
- The part of Reelkeeper that started and stopped the engine and set up
  the VPN comes over too:
  - The kill-switch states.
  - "Start without VPN".
  - The "what IP do peers see" check, which feeds the top bar's VPN
    address.
- The engine starts with `umbra serve` and saves its records on shutdown.

### 7. The API side
- **Live updates:** `GET /torrents`, `GET /transfer`, and the live-update
  stream: a full list when a browser connects, then about once a second
  only what changed.
- **Transfer data:**
  - free space on the download disk;
  - "Incoming connections: working" once peers have connected in recently
    (no outside checker);
  - DHT nodes;
  - session totals.
- **Actions:** add, pause, resume and remove get their endpoints now, so the
  engine can be tried with curl. The rest arrive with the M2 screens that
  use them.

### 8. Fix memory if Checkpoint 1 said so
**Checkpoint 2:** I run the load test again and show you the new numbers.

## Two questions for you

1. **Does changing a torrent's category move its files?**
   qBittorrent's default doesn't: the category's folder is only used when
   the torrent is added, and moving is a separate "Move to…". Radarr and
   Sonarr expect that behaviour.
   *Suggestion:* no automatic move.

2. **Skipped files can leave small partial files on disk.**
   A piece can straddle the end of a file you want and the start of one you
   skipped. anacrolix then writes the part of the skipped file that's in
   that piece, so a few MB of it can appear on disk. qBittorrent hides
   these in a hidden ".parts" file.
   *Suggestion:* accept it for v1 and note it in the docs. Revisit only if
   it bothers you.

## Not in M1

- Any new screens (M2).
- Per-torrent speed limits and share limits (M4).
- The VPN settings page and port forwarding (M5).
- The qBittorrent-compatible API (M3).

## Where M1 stands (2026-10-28)

Built and tested: steps 1–7. Committed in three parts (engine copied
unchanged; categories, file choice, force start, moves; host, settings
API, live feed).

**Step 5 worked on the first approach.** No fallback to rebuilding the
engine was needed: moved torrents stay loaded, and other torrents aren't
touched. Tests pin it, including a tracker-only torrent finishing after a
move.

### Checkpoint 1: memory at 100 torrents

`just load`, Linux container, loopback only. "Memory" is the figure a
container's memory limit counts (anonymous memory), not the file cache.

| 100 torrents | Seeding, nobody downloading | 4 peers downloading at 40 MB/s |
|---|---|---|
| Small (~720 pieces each) | 52–55 MB | 92 MB |
| Real-sized (5–40 GB, ~1,570 pieces each) | 96–99 MB | 169 MB (peak 176) |

About 1 MB per real-sized torrent, the same as Reelkeeper measured; almost
all of it is anacrolix's per-piece records. The rest of Umbra (web server,
SQLite) adds roughly 25 MB.

**Measured again 2026-11-25, after the anacrolix upgrade** (upstream master
`86c739b7`, docs/anacrolix-upgrade-plan.md), the same test:

| 100 torrents | Seeding, 25 slots | Seeding, no limit | 4 peers downloading at 40 MB/s |
|---|---|---|---|
| Small (~720 pieces each) | 30 MB (was 59) | 35 MB (was 75) | 49 MB (was 99) |
| Real-sized (~1,570 pieces each) | 46 MB (was 102) | 59 MB (was 122) | 75 MB (was 170), CPU 10% (was 27%) |

anacrolix's per-piece records shrank (v1.62.0); about half a MB per
real-sized torrent now. The budget below is unchanged, and now has room to
spare.

**Agreed budget (Dan, 2026-10-28):** 200 MB for 100 real-sized torrents while uploading,
so a 256 MB container limit has headroom. At 100 torrents that's met
without any memory work, so step 8 isn't needed. "Don't load idle seeds
until needed" stays the first fix if the count grows well past 100.

### Changed or left out, and why

- **Reannounce isn't built.** anacrolix 1.61 can't announce on demand, and
  its ModifyTrackers leaves the trackers it stops registered, so they
  never announce again. Editing trackers (M2's Trackers tab) needs the same
  answer, so both move to M2.
- **Max active total** (in the original settings list) is left out: the
  design never drew a Queue page, and downloads + seeds limits cover it.
  Easy to add if wanted.
- **"Incoming connections"** counts any connection that reaches the peer
  port in the last 30 minutes (no outside port checker, as agreed).
- **New: `UMBRA_LOOPBACK_ONLY=true`**, used by `just dev`, so development
  never joins the public DHT. (While testing by hand, one run started with
  the default settings and reached the DHT's bootstrap servers for a few
  seconds before I stopped it. No torrent was shared.)
- **Added: a stall safeguard** (Dan, 2026-10-28). Chasing a rare
  kill-switch test failure showed anacrolix's known lost-request stall
  (connected to a seeder with every piece, zero bytes in 30 s; no data
  ever reached storage, so not the new storage layer). Real downloads
  with one seeder could hang the same way, so the engine now closes a
  stalled download's connections after 2 minutes (never drops it). The
  VPN tests now guard with `unstick`, as the others always did.
- **Found: unfair sharing of a speed limit** between torrents (inherited);
  added to M4. The kill-switch test no longer depends on even sharing.

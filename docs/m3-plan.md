# M3 plan: the qBittorrent-compatible API

Written 2026-10-29, after Checkpoint 3 of M2; approved by Dan the same
day, going with the suggestions to the questions at the end:

- **The apps sign in** with the account's username and either its
  password (while password sign-in is on) or the API key. *Changed at
  Checkpoint 1: with an app password of their own (step 3).*
- **Only Radarr, Sonarr and Prowlarr reach the internet** in the dev
  stack, for their metadata lookups; the torrent side has no route out.
- **Share limits and per-torrent speed limits** sent before M4 are stored
  and reported back; M4 acts on them.
- **"Skip hash check" is ignored:** Umbra checks the data anyway.

Apps that already know how to drive qBittorrent (Radarr, Sonarr,
Prowlarr, autobrr, cross-seed, dashboard widgets) should drive Umbra the
same way: you pick "qBittorrent" in the app, enter Umbra's address, and
nothing else changes. That means answering qBittorrent's Web API v2
(`/api/v2/...`) the way qBittorrent 5.x does: the same addresses, form
fields, JSON field names and types, status codes and cookie.

## Size: large

PLAN.md says medium–large; it's large. **Why:**
- qBittorrent's API has about 45 addresses the callers use, each with
  its own quirks (form-encoded bodies, `|`-separated hash lists, plain
  "Ok." answers), and `sync/maindata`, which sends only what changed
  since the caller's last request.
- To match qBittorrent, we first need a real qBittorrent and the real
  callers to record: a dev stack of about ten containers and a small
  recording proxy.
- A few things callers send have no home in Umbra yet (see step 5).

Expect several sittings and three checkpoints.

## How we know it matches: recordings, not documentation

qBittorrent's API documentation is incomplete and sometimes wrong, and
each caller uses its own corner of it. So the contract is **what really
goes over the wire**:

1. A dev stack runs a real qBittorrent 5.x and the callers, on made-up
   torrents.
2. A recording proxy sits between each caller and qBittorrent and saves
   every request and answer to `testdata/qbt/<caller>/`. It removes
   passwords and session cookies first. (The torrents are made up and the
   passwords are dev-only, so the recordings can be public.)
3. Tests replay each caller's requests against Umbra. For each one they
   check that Umbra gives the same status code and every field the
   recording has, with the same JSON type. Extra fields are fine; missing
   ones fail the test. Values are compared where they don't depend on
   timing (states, categories, tags, sizes, paths).
4. `just qbt-compare` sends the same requests to the stack's qBittorrent
   and Umbra side by side and shows the differences, for checking by eye.

What the recordings show the callers use decides what gets built. An
address nobody calls isn't built.

## Never touching real services

- The torrents come from the demo's made-up catalogue, seeded by its
  seeders through its tracker, all inside the stack.
- qBittorrent, Umbra, the tracker and the seeders share a Docker network
  with **no route to the internet** (`internal: true`). Even a wrong
  setting can't make them join a real swarm. qBittorrent also has the
  DHT, peer exchange, local discovery and UPnP off, and so does Umbra.
- The only indexer the apps know is a small fake one in the stack that
  lists the made-up releases.
- Radarr and Sonarr can't add a film or series without looking it up on
  their own metadata servers; see question 2.
- Nothing is tested against anyone's real qBittorrent, nor against
  Reelkeeper.

## Steps

### 1. The dev stack (medium)
- `dev/stack/compose.yaml` and `just dev-stack` / `just dev-stack-down`.
- In the stack, each image pinned to an exact version:
  - qBittorrent 5.x;
  - Radarr, Sonarr and Prowlarr;
  - autobrr and cross-seed;
  - Homepage (a dashboard with a qBittorrent widget);
  - the demo's tracker and seeders;
  - a fake Torznab indexer;
  - Umbra, built from this checkout.
- The made-up releases include a few short test-pattern videos made with
  ffmpeg when the stack starts, named like films and episodes, so Radarr
  and Sonarr have something they can import. The other made-up torrents
  are all zeros, and Radarr and Sonarr would refuse to import those.
- The fake indexer lists each release under two trackers, so cross-seed
  finds matches.
- The apps come up already set up: an API key each, the indexer added,
  and qBittorrent as the download client. A `just dev-stack-reset`
  starts over.

*Built 2026-10-29.* `just dev-stack` brings up qBittorrent 5.3.0,
Radarr, Sonarr, Prowlarr, Homepage, Umbra, the swarm and the proxy
(`tools/stack`), set up and connected. Checked: nothing on the torrent
network reaches the internet; Radarr grabbed a film from the fake
indexer, qBittorrent downloaded it from the swarm and Radarr imported it.
autobrr and cross-seed join in step 2, with their flows. Found on the way:
Umbra's Dockerfile hadn't built since the anacrolix patch (fixed), and the
demo's tracker sent an empty "failure reason", which qBittorrent takes for
a failure (fixed).

### 2. Record (small to medium)
- Recording in the stack's proxy (`tools/stack proxy`), which already
  gives each caller its own port, so each recording says who made it.
  `just dev-stack-record <caller> <flow>` starts one.
- Run each caller's everyday flows through it:
  - **Radarr and Sonarr:** testing the connection, grabbing, following
    progress, finishing, importing, removing (with and without data).
  - **Prowlarr:** testing the connection, sending a grab.
  - **autobrr:** pushing a release, its active-download and speed checks,
    reannounce. (It has no free-space check for qBittorrent, as the plan
    first said.)
  - **cross-seed:** searching the client's torrents, then adding a match
    with existing data.
  - **Homepage:** its widget.
- `testdata/qbt/README.md` lists the flows, so they can be re-recorded
  when qBittorrent changes.

**Checkpoint 1:** I show you which addresses and fields the callers
actually use and what that leaves out, before building.

*Recorded 2026-10-30* (`testdata/qbt/`, 18 flows). The callers used 15
addresses; their code can reach about 10 more, built too and tested by
hand. Radarr, Sonarr and Prowlarr send HTTP Basic auth on every request
and never call `auth/login`; Radarr 6 can send a qBittorrent API key as
`Authorization: Bearer`. **Checkpoint 1 (Dan, 2026-10-30):** build
`sync/maindata` although none of the six called it (phone apps and
alternative web UIs do); the qBittorrent API accepts the account's
password or Umbra's API key through `auth/login`, HTTP Basic, or (the
key) Bearer. *Changed the same day (Dan):* not the account's password or
the API key but an **app password** of their own, made by Umbra, shown in
Settings → Security, opening only `/api/v2`. It keeps the account's
password out of the apps and off the network.

### 3. One set of rules for both APIs (small)
Some rules live in the native API's handlers today: the category's
folder when adding, the checks on a folder before moving, when a torrent
counts as "unregistered", turning the engine's states into the UI's.
They move to `internal/torrents`, so the native API and the qBittorrent
API both call the same code. `internal/qbt` stays translation only. The
existing tests prove nothing changed.

*Done 2026-10-30* (`internal/torrents/rules.go`): `Add`, `SetCategory`,
`Move`, `CleanTags`, and `Rows`/`StateOf`, a torrent's state in words
both APIs map from (the qBittorrent API needs finer ones, such as
missing files apart from errors).

### 4. `internal/qbt`: signing in and reading (medium)
- **Signing in** (`auth/login`, `auth/logout`). It returns the `SID`
  cookie, and failed attempts are slowed down by Umbra's existing
  limiter. The bypass list and trusted proxies work as they do for the
  web UI. Which password it takes is question 1.
- **Cross-site protection, as qBittorrent has.** A request carrying an
  `Origin` or `Referer` from another site is refused. Without this, any
  web page open in a browser on a bypassed address could control Umbra.
  Tested with spoofed headers, like the rest of auth.
- **`app/*`:** version, API version, build info, and preferences.
  Preferences are read from Umbra's settings; qBittorrent options with
  no Umbra equivalent get qBittorrent's default.
- **Reading torrents:** `torrents/info` (with its filters, sorting and
  paging), `properties`, `files`, `trackers`, `categories`, `tags`,
  `transfer/info`.
- **`sync/maindata`:** the full list first, then only what changed
  since the caller's `rid`. Like the UI's live list, it is built on the
  engine's snapshots. A test with 2,000 made-up torrents keeps it quick.
- **States:** Umbra's states mapped to qBittorrent's (`downloading`,
  `stalledDL`, `metaDL`, `queuedUP`, `stoppedUP`, `missingFiles`,
  `error`, …).

*Done 2026-10-30.* Signing in with the app password by any of the three
ways, sessions in memory (an hour unused, all ended by a new app
password), the bypass list, another site's page refused, `app/*`, the
reads listed above and `sync/maindata`. Two changes from this plan:
- No lockout for wrong app passwords. qBittorrent's ban locked every app
  in the dev stack out for an hour (they share the proxy's address, as
  apps on one host share theirs), and the app password's 128 random bits
  can't be guessed anyway. Wrong ones are logged once a minute.
- `sync/maindata` keeps its recent views for all callers, not per
  session: Radarr and friends sign every request and have none.
The contract test replays every recorded read; `testdata/qbt/reference/`
adds qBittorrent's answers for the reads no caller made.

### 5. `internal/qbt`: changing things, and what Umbra lacks (medium)
- **Adding** by link or file, with the options the recordings show
  (category, tags, folder, start paused). A web address is fetched the
  way the Add dialog fetches it: through the VPN, unless it's on the home
  network.
- **Remove** (with or without files). Stop and start, and their older
  names pause and resume: qBittorrent 5 renamed them, and older callers
  still send the old ones.
- **Recheck, reannounce, change folder, category, tags.**
- **Creating and deleting categories and tags.** A category made by an
  app (Radarr makes its own) shows up in Settings → Downloads like any
  other.
- **Trackers, file priorities, queue order.**
- **Slow mode on and off.**
- `app/setPreferences` changes only the settings Umbra has: speed
  limits, queue sizes and the default folder. It never touches sign-in,
  the bypass list, the VPN, peer discovery or the listen port, whatever
  is sent; those are accepted and ignored.
- What callers may send that Umbra can't do yet:
  - **Share limits** (`setShareLimits`, ratio and seed time) and
    **per-torrent speed limits**: M4 builds them. Question 3.
  - **"Skip hash check"** (cross-seed sends it): question 4.
  - **Content layout** (subfolder or not, on add): built only if the
    recordings show a caller needs it.
  - **Sequential download, first and last pieces first, super seeding,
    renaming:** answered "Ok." with no effect, noted once in the log.
    They're "Later" or not planned.
- **Not offered:** RSS and search (`rss/*`, `search/*`). They answer as
  a qBittorrent without those features does.

*Done 2026-10-30.* Everything above, with qBittorrent 5.3's answers for
the mistakes (asked of the dev stack's qBittorrent by hand). Share limits
and per-torrent speed limits are kept with the torrent in the engine
(`engine/limits.go`) and reported back; M4 acts on them. Categories apps
make are Settings → Downloads' own; tags made ahead of use (cross-seed)
are kept in memory until a torrent has them. `app/setPreferences`
changes only speed limits, queue sizes and the default folder.
Content layout isn't built: callers only send "Original", Umbra's own
behaviour. The contract test now replays each caller's flows in order,
adding the same .torrent files, so the torrents are the recorded ones.

### 6. Radarr and Sonarr, end to end (medium)
- Point the stack's Radarr and Sonarr at Umbra instead of qBittorrent and
  run the same flows as step 2. They must grab, follow progress, import
  and remove, with nothing in their logs or health checks that the real
  qBittorrent doesn't cause.
- Run Prowlarr, autobrr, cross-seed and Homepage against Umbra the same
  way.
- `just qbt-compare` shows no differences that matter.

*Done 2026-10-30; Checkpoint 2 passed the same day* (Dan watched Radarr
grab The General through Umbra, over the home VPN with `just
dev-stack-lan`). `just dev-stack-use umbra`
gives every app Umbra's app password and leads their proxy ports to
Umbra (`just dev-stack-use qbittorrent` goes back; recording is refused
while the apps use Umbra, since recordings are qBittorrent's answers).
In the stack Umbra downloads to `/downloads/umbra`, away from
qBittorrent's files. Every flow ran against Umbra: each app's Test
passes, Radarr grabbed, followed and imported four films (one with
Force Start, top priority, a seed ratio and a post-import category: the
same calls in the same order as the recording), Sonarr imported the
season pack and removed it from its queue with the files, Prowlarr's
grab, autobrr's push, its reannouncing on the tracker that refuses the
release, cross-seed's start-up and search-and-inject, and Homepage's
widget. Nothing in the apps' logs or health checks that qBittorrent
doesn't cause too (only "Allowed Hosts", the stack's own). Two gaps,
both M4's: a torrent isn't stopped at its seed ratio, so Radarr's
"remove completed" (seed ratio 0) never removes it; and seeding
torrents aren't queued at qBittorrent's 3-at-a-time default
(Umbra's own is 25). `just qbt-compare` found two real differences, both
fixed: finished torrents reported one piece short (`pieces_have`), and
magnet links lacked the size (`xl`). What it still shows are the two
clients' own settings and folders, and qBittorrent's extra tracker
endpoints (one per network interface).

**Checkpoint 2:** you watch Radarr and Sonarr drive Umbra in the dev
stack, and see their downloads in Umbra's own UI at the same time.

### 7. Finish (small)
- README: "Use Umbra instead of qBittorrent". What to enter in Radarr,
  Sonarr and friends, and which qBittorrent features Umbra leaves out.
- The security tests for `/api/v2`, all in one place: no password, a
  wrong password, the bypass list, a spoofed `X-Forwarded-For`, another
  site's `Origin`, and an expired `SID`.
- CLAUDE.md, PLAN.md and `api/openapi.yaml`'s note updated.

*Done 2026-10-30.* The README has the section, with what to enter in
each app and the differences that matter. The security tests are in
`internal/qbt/security_test.go`; besides the cases above, every address
is walked to check it refuses a caller with nothing, a wrong app password
is refused however it's sent, a hundred wrong tries don't lock out the
right one, and no answer holds the app password, the API key or the
account's password.

**Checkpoint 3:** M3 done, ready for M4 (limits and seeding). *Passed
2026-10-30.*

## Questions for you

1. **Which password the qBittorrent API takes.** The apps need a
   username and password, but you may turn password sign-in off once
   single sign-on is linked.
   *Suggestion:* the account's username with either its password (while
   password sign-in is on) or the API key from Settings → Security (always).
   The API key already gives full control through Umbra's own API, and it
   keeps the apps working on a single-sign-on-only setup. The bypass list
   works as well, as in qBittorrent.

2. **Radarr's and Sonarr's metadata lookups.** They can't add a film or
   series without asking their own metadata servers (on the internet).
   *Suggestion:* give only the Radarr, Sonarr and Prowlarr containers a
   way out to the internet, for those lookups. The torrent side
   (qBittorrent, Umbra, tracker, seeders, indexer) stays on the network
   with no route out, so no torrent traffic can leave the stack.
   *Alternative:* no internet at all, and no Radarr/Sonarr end-to-end test.
   The recordings would then have to come from a short session with
   their lookups allowed once.

3. **Share limits and per-torrent speed limits before M4.** Radarr and
   Sonarr send a seed ratio and seed time when the indexer asks for them,
   and they read them back to decide when a finished download can be
   removed.
   *Suggestion:* store what's sent and report it back from M3, and start
   acting on it in M4. Ignoring it now would lose the values sent before
   M4 lands.

4. **"Skip hash check" on add.** cross-seed adds a torrent for data that's
   already on disk and asks qBittorrent not to check it.
   *Suggestion:* check anyway. It's slower on a big file and a slow disk,
   but if the data doesn't match, skipping the check would mean seeding
   broken data to a private tracker. Finished pieces start seeding as
   soon as they're checked.

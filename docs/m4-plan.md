# M4 plan: limits and seeding

Written 2026-10-30, after Checkpoint 3 of M3; Dan answered the
questions at the end the same day:

1. At a seed goal: **Stop** (the default) or **Remove, keeping the
   files**, which is fine since the app that asked for the download moves
   or removes the files itself. No "remove with files". *Changed after
   step 2 (Dan, 2026-10-30): a torrent is never removed at a goal, only
   stopped. Removing takes the person, or an app's call to remove it
   (which takes the files over), so nothing is left on disk unknown.*
2. **One level** for disk space (the warning level also holds downloads).
3. The IP blocklist moves to **"Later"**.
4. **No** default seed goals.

M4 makes Umbra obey the limits it already keeps. Today the speed limits
are shared badly between torrents, a torrent's own speed limit is stored
but not enforced, and nothing stops a torrent at its seed ratio or seeding
time (so Radarr's "remove completed" never removes anything). After M4:

- every running torrent gets a fair part of the speed limit;
- a torrent, or a whole category, can have its own speed limit;
- a torrent stops when it reaches its seed ratio or
  seeding time, set globally, per category, or per torrent;
- a new download waits instead of filling the disk.

**Size: medium–large.** The fair sharing and per-torrent speed limits need
a change inside anacrolix (it only knows one limit for everything), and
speed tests are slow and fiddly to make reliable. The rest is ordinary
work across the engine, settings, both APIs and the UI.

## Steps

### 1. Fair sharing and per-torrent speed limits (medium–large)

**The problem.** anacrolix has one "bucket" of download allowance and one
of upload for the whole client. Every connection grabs from it, so a
torrent with fast peers can take nearly all of it for many seconds while
another crawls (found in M1; written down in CLAUDE.md).

**The fix.** Each running torrent gets a bucket of its own, in front of
the client's. Several times a second the engine shares the global limit
out between the torrents that want it: equal parts, and what one doesn't
use goes to the others. A torrent's own limit, or its category's, caps its
bucket. With no limits set, nothing changes and nothing is slowed.

This means extending Umbra's patched copy of anacrolix (a few places read
the client's buckets: downloading from peers, uploading to them, web
seeds). The change goes into `PATCHES.md` and `umbra.patch` with its own
tests, like the earlier ones, and isn't offered upstream without asking
you.

**Tests,** on loopback with the test seeders: two and five torrents under
one limit each get their share (within a margin, over a minute); a
torrent's own limit holds; the total never goes over the global limit;
slow mode and its schedule still work; a limit changed while downloading
takes effect within a couple of seconds.

**Checkpoint 1:** in `just demo`, you set a download limit and watch the
torrents share it evenly, then give one torrent its own limit.

### 2. Share limits: stop at a goal (medium)

- **Settings → Seeding** (the page planned in PLAN.md, built in the style
  of Speed and VPN, not drawn in the design): a seed ratio, a seeding
  time and an "inactive for" time, each off by default; and what to do at
  the goal (see question 1).
- **Per category** (Settings → Downloads, each category's row): its own
  goals and speed limits, or the global ones.
- **Per torrent**: what the apps send (Radarr's seed ratio) and what you
  set in the UI (step 3). A torrent's own beats its category's, which
  beats the global ones.
- The engine checks every running seed about once a minute and acts on
  the first goal reached, with a line in the log saying which goal.
  Private trackers' rules come first: a torrent never stops before a goal
  you set, only at or after it.
- The qBittorrent API reports the goals and the action the way 5.3 does
  (`max_ratio`, `max_seeding_time`, `share_limit_action`), so Radarr's
  "remove completed" works. Checked again in the dev stack: Radarr's
  `remove-completed` flow must remove His Girl Friday as it did with
  qBittorrent.

*Done 2026-10-30.* As above, with these choices: Settings → Seeding's
goals are each off unless set, seeding time is entered in hours; at a
goal a torrent is only stopped (the "Remove it" choice was taken out the
same day, see question 1); a
category's goals follow Settings → Seeding unless set, and can be "none"
for that category; a torrent started again by hand after stopping at a
goal seeds on until its goals change. The categories' limits are stored
and acted on, and editing them in the UI comes with step 3 (the same form
as a torrent's Limits dialog). Checked in the dev stack: Radarr grabbed
His Girl Friday with seed ratio 0, Umbra stopped it the moment it
finished, and Radarr imported it and removed it with its files, as with
qBittorrent.

### 3. Limits in the UI (small–medium)

- **A "Limits…" dialog** from a torrent's right-click menu (and the phone's
  detail screen): download and upload speed, seed ratio, seeding time,
  each "Use the category's" or its own. Works on several selected torrents
  at once. Not drawn in the design; built with its dialog parts.
- The detail panel's General tab shows the limits in force and where they
  come from ("Ratio 2.0, from the category radarr").

*Done 2026-10-30.* The Limits dialog opens from a torrent's right-click
menu and the phone's ⋯ menu (several torrents at once: it shows the first
one's and saves only what's changed, for all of them). Each seed goal is
"As the category …" / "As Settings → Seeding" (with what that gives),
"No goal for this torrent", or its own; speeds are in MB/s like Settings →
Speed, empty following the category. Categories get the same dialog from
a button on their row in Settings → Downloads, with a one-line summary of
their limits under the row. The General tab's "Limits" fact lists what's
in force and where each comes from ("Ratio 2 (the category radarr)"), and
a torrent stopped at a goal says which under its progress. API: GET
/torrents/{hash}/limits, PUT /torrents/limits (only the fields given
change). Checked in dark and light at device scale 1, and at 500 px.

### 4. Keep space free (small)

A download that would take the disk below a level waits, shown as
"Waiting for disk space" with the space it needs, and starts by itself
once there's room. Checked against the free space of the folder each
torrent saves to (they can be on different disks). See question 2.

*Done 2026-10-30.* Settings → Downloads' level is now "Keep this much disk
space free" (default 5 GB, 0 off): below it the banner warns, and a
download starts only when all it still has to write fits above it, after
what the other downloads on that disk still have to write. Until then it
shows "Waiting for disk space" with a line saying why ("Needs 5.0 GB;
16.9 GB free, 5.0 GB kept free and 9.6 GB for other downloads"), counts
under Queued, takes no download slot, and starts by itself. Force start
skips the queue, not this. A running download carries on until its disk
actually reaches the level (judged afresh each beat, one near the edge
would start and stop over and over), then waits until all it needs fits.
Free space is measured every 5 seconds outside the engine's lock, since a
network disk can hang. The qBittorrent API reports it as queuedDL. On a
Mac, anacrolix's files take their whole size at the first write, so a
download's space is counted twice while it runs and others wait longer
than they need; Linux fills files as data arrives.

### 5. Finish (small)

The README's qBittorrent section and CLAUDE.md updated (seed limits are
acted on now), the old "shared speed limits aren't fair" gotcha removed,
`just load` run again to check the memory budget still holds with a bucket
per torrent.

*Memory, 2026-10-31* (`just load`, with a pair of limiters per running
torrent): 100 real-sized torrents use 102 MB idle with 25 seeding (98 MB in
M1), 122 MB with all 100 running (101 MB; the live heap is the same 82 MB,
the rest is garbage not yet collected) and 170 MB uploading to 4 peers (171
MB). The 200 MB budget holds. The busy-port fix: the top bar keeps saying
what the VPN is doing, and a banner says the engine can't run and why, with
"Change the port" when another program has it.

**Checkpoint 2:** M4 done. You watch Radarr in the dev stack remove a
film once it reaches its seed ratio, and a download wait for disk space.

*Passed 2026-10-31.* In the dev stack, Radarr grabbed His Girl Friday with
seed ratio 0; Umbra stopped it at the goal, and Radarr imported it and
removed it. With the level above the free space, Radarr's next grab
waited for disk space, and started once the level came back down. Two
things were fixed at the checkpoint: a connected seed counted as a peer
too ("Peers 1 of 0"), and a torrent whose files an app had deleted showed
a red error; it's now "Files missing", in amber, with "Download again" and
"Remove".

Also fixed on the way (small, found in M3): when the engine can't start
because its port is taken, the top bar says "VPN is down" instead of the
real reason.

## Questions for you

1. **What can happen at a seed goal?** Suggested: **Stop** (the default)
   or **Remove the torrent, keeping its files**. qBittorrent also offers
   "remove with its files"; Umbra would leave that out, since it deletes
   data without asking (and Radarr removes files itself when it's done).
2. **"Keep space free": one number or two?** Suggested: **one.** Settings →
   Downloads already warns below a level (5 GB by default). That same
   level would also make new downloads wait: "Below this, Umbra warns you
   and new downloads wait." 0 turns both off.
3. **The IP blocklist** (PLAN.md lists it for M4). Suggested: **move it to
   "Later".** It blocks known-bad peer addresses, but behind your VPN and
   on private trackers it buys very little, and every setting needs a
   reason. Say if you want it now: it's small (anacrolix can read the usual
   list files).
4. **Default seed goals for new installs.** Suggested: **none** (seed until
   you or an app stops it), as qBittorrent does. Private trackers usually
   want long seeding, and Radarr/Sonarr send their own goals anyway.

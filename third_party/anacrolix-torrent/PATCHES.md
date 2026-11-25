# Umbra's patched copy of anacrolix/torrent

Upstream: github.com/anacrolix/torrent **master at `86c739b7`**
(2026-11-25, Go version `v1.63.1-0.20261125125528-86c739b721f0`; MPL-2.0,
`LICENSE`). Umbra builds against this copy (`replace` in Umbra's go.mod).
Umbra's go.mod also *requires* that version: Go names a replaced module
by the version required, and that name is what peers see in the client's
version and trackers in its user agent (they saw "v1.61.0" until
2026-11-25, as the require line hadn't moved).
The exact changes are in `umbra.patch`; regenerate it after any change,
from the repository's root, with `a/` and `b/` links so the patch names no
folder on anyone's machine:

    tmp=$(mktemp -d)
    ln -s "$(go env GOMODCACHE)/github.com/anacrolix/torrent@v1.63.1-0.20261125125528-86c739b721f0" "$tmp/a"
    ln -s "$PWD/third_party/anacrolix-torrent" "$tmp/b"
    (cd "$tmp" && diff -ruN --exclude=PATCHES.md --exclude=umbra.patch a/ b/) \
      > third_party/anacrolix-torrent/umbra.patch

Why master and not a release (docs/anacrolix-upgrade-plan.md): v1.62.0 and
v1.63.0 fix remote crashes from malicious peers, trackers and torrents,
and master, after v1.63.0, has upstream's own fixes for five of our
patches. Move to v1.64.0 when it's out.

Upstream takes pull requests (`CONTRIBUTING.md`, `AGENTS.md`); the changes
below that are still ours are offered there (Dan, 2026-11-25). If upstream
takes one, the next upgrade drops it here.

## The changes still ours

3. **`Torrent.ModifyTrackers` works for regular trackers**
   (`torrent.go`, `client-tracker-announcer.go`). Upstream stops and forgets
   only the WebSocket trackers removed. A regular (HTTP or UDP) tracker
   removed was still announced to, and one removed and added back was
   never started again. Now kept trackers carry on untouched, removed ones
   are sent "stopped" and forgotten, new ones start. Upstream also compared
   the URLs it was given with its keys, which are normalized (`udp://` is
   kept as `udp4://` and `udp6://`); this matches them as
   `startScrapingTracker` makes them. A removed tracker whose announce is
   under way is left to that announce to finish, which then sends stopped:
   forgetting it at once would leave the announce's result with no state.
4. **New `Torrent.Reannounce()`** (`reannounce.go`,
   `client-tracker-announcer.go`): every regular tracker is asked now with
   a regular announce, whatever its interval; a failed tracker keeps its
   retry delay.
7. **Rate limiters per torrent** (2026-10-30, M4; `torrent_rate.go`,
   `client.go`, `peerconn.go`, `torrent.go`). Upstream has one download and
   one upload limiter for the whole client, which every connection draws
   from, so a torrent with fast peers takes nearly all of a limit while
   another crawls. New `Torrent.SetRateLimiters(down, up)` gives a torrent
   limiters of its own, checked as well as the client's: on every read
   from its peers (a reader in front of the client's, which charges a read
   in pieces no larger than the burst at that moment, as the caller may
   shrink it while the read waits), on every chunk it uploads, and in the
   largest request it accepts. Not before opening connections: anacrolix
   decides that only when something happens (a peer added, a connection
   closed) and doesn't ask again when a limiter refills, so a torrent in
   debt at that moment would be left with none. For the same reason Umbra
   leaves the client's limiters unlimited and shares its global limits out
   between the torrents' own (`internal/engine/share.go`): upstream refuses
   every torrent new connections while the client's download limiter is in
   debt, which it is whenever torrents download at the limit.

And one file left out: upstream's `go.work` and `go.work.sum` (its
development workspace, which would pull its other modules into the tests
run in this folder).

## Fixed upstream (dropped 2026-11-25)

Each one's test is kept, and passes on upstream's code:

1. A torrent dropped and added again gets its tracker's peers: master,
   #1081 (`b0c70dce`).
2. Dropping a torrent no longer stalls every other announce: master,
   #1081 (dormant entries are removed).
5. The data race reading `trackerClients` after releasing the client
   lock: v1.62.0, #1059/#1128/#1200 (`ef9bed06`), the same fix.
6. A garbage-collected torrent doesn't hold up the next one of its info
   hash: master, #1081 (a re-added torrent's old error is cleared).
8. A late piece check of a dropped torrent doesn't crash: master,
   `f601c604`.
9. A piece with an empty file inside it is read and written whole:
   master, #1248 (`7b78033e`).
10. Closing a torrent lets go of its files: v1.62.0, #1062 (`e8c5742d`).
    Upstream's differs from ours: its `Close` waits for a read still under
    way on a file, and a read after `Close` fails ("file already closed").
    Umbra reads finished files from disk itself (M10), so only anacrolix's
    own short reads (a piece check, a piece sent to a peer) can be open at
    a close; the engine's kill-switch, move, recheck and removal tests
    pass with it (2026-11-25).
11. A paused or queued torrent no longer trips the library's self-check:
    v1.62.0, `533f575a` (the check is skipped while data download is
    disallowed, where ours kept the two records in agreement).

## Tests

`tracker_lifecycle_test.go` (1–4, 6, 8), `torrent_rate_test.go` (7),
`torrent_disallow_test.go` (11), `storage/file-zero-length_test.go` (9),
`storage/file-close-releases_test.go` (10). Written with upstream's
`go-quicktest/qt`, so this copy's go.mod is upstream's.

No tracker is asked more than once a minute since v1.62.0, whatever it
asks for, so the tracker tests don't wait for regular announces: they use
`Reannounce`, a new torrent's first announce, or a tracker that refuses
every announce (retried after `FailedAnnounceMinInterval`, set to 200 ms).
`TestDroppingATorrentDoesNotStallOtherAnnounces` is the last kind: it
fails on v1.63.0 (3 of 3 runs) and passes here.

`just test` runs them all on every run.

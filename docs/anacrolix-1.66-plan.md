# Moving to anacrolix/torrent v1.66.2, without our own copy (medium)

Plan, 2026-12-17. **Under way since 2026-12-17** (Dan's OK), on the
branch `anacrolix-1.66`. Progress:

- Steps 1 to 3 done: Umbra builds on v1.66.2 with no change to its code
  (only `engine.Version()` and comments that named the copy).
  `third_party/` is gone from the Dockerfiles, CI, the Justfile and lint.
- Step 5 done: every one of the copy's tests that upstream lacks passes
  against a clean v1.66.2, 10 runs each with the race detector, so no
  regression upstream to report.

## Why

Umbra builds against our patched copy of anacrolix/torrent: upstream's
master at `86c739b7` (2026-11-25), plus three changes of our own
(`third_party/anacrolix-torrent`, `PATCHES.md`). The last upgrade
(docs/anacrolix-upgrade-plan.md) said to move once v1.64.0 was out.
Upstream has since released v1.64.0 (2026-11-30), v1.65.0 (2026-12-09),
v1.66.0 (2026-12-10) and **v1.66.2** (2026-12-16): 61 commits.

**All three of our changes are now upstream**, with the same names and
arguments Umbra calls:

| # | Our change | Upstream | Umbra's callers |
|---|---|---|---|
| 3 | `ModifyTrackers` works for regular trackers | #1275 (`5548cc3`) | `engine/tracker_edit.go` |
| 4 | `Torrent.Reannounce()` | #1276 (`0e23527`) | `engine/tracker_edit.go`, `api/torrents.go`, `qbt/writes.go` |
| 7 | `Torrent.SetRateLimiters(down, up)` | #1288 (`e9c2358`), practically our code | `engine/run.go` |

So Umbra can go back to the plain released module: delete
`third_party/anacrolix-torrent` and the `replace` line in go.mod.

What else comes with it:

- **Security fixes for a client on public swarms:** no panic or
  over-allocation on a malformed v2 info (#1312); file paths checked
  harder (`ToSafeFilePath` refuses non-local paths, #1300; letter case on
  Windows, #1298, which matters for umbra-desktop); no files written at
  the piece-completion database's paths (#1302); a v2 file tree's memory
  bounded (#1301); bencode errors quote less of their input (#1305);
  WebTorrent offers checked (`97c9cac`).
- **pion/dtls 3.1.16 and pion/stun 3.1.7**, which clears 9 of the 17
  govulncheck findings. They are WebTorrent code, which Umbra keeps off,
  so this tidies the report more than it closes a real hole.
- **#1317:** a client download limiter in debt no longer blocks incoming
  and seeding connections, and dials are retried when it refills. Umbra
  already avoids the problem (the client's limiters stay unlimited,
  `engine/share.go`), so this is a second guard.
- **#1314:** dormant announce keys are forgotten so they can't stall the
  announce timer. That's close to our old patch 2.
- Storage fixes for files longer than the torrent (#1330, #1335), and
  padding files no longer stored (#1306).

## The risk

**v1.64.0 split the client's single lock into several** (`effd680`,
"per-domain locks"). Umbra uses only anacrolix's public API, but the
engine depends on how things happen in time: parking and resuming,
the stall reconnect (`stall.go`), the kill switch closing the whole
client, moves while loaded, and reading tracker messages from the
"announced" log line (`TestTrackerMessages`). A lock change can bring
races or deadlocks that show up only under load or on Intel.

Smaller things to check:

- bencode now skips unexported struct fields when decoding (`ec7648e`).
  Umbra decodes with bencode in 17 places; any struct that relied on
  filling an unexported field would silently stop.
- v2 single-file torrents are now single files, not folders (`4145709`).
  A v2 torrent added before the upgrade could appear to have moved.
  That's rare (few v2 torrents exist), but worth a look in the dev stack.
- Super-seeding (#1319) is opt-in. Leave it off.

## Our tests that upstream doesn't have

Our copy carries tests for every patch. Upstream has its own for
`Reannounce` (2), the rate limiters (2) and `ModifyTrackers`
(`client-tracker_test.go`). Eight of ours have no test of the same name
upstream:

- `TestTrackerPeersReachTorrentReAddedAfterDrop`
- `TestModifyTrackersStopsRemovedAndStartsNew`
- `TestReAddAfterTheDroppedTorrentWasCollected`
- `TestDroppingATorrentDoesNotStallOtherAnnounces`
- `TestALatePieceCheckOfADroppedTorrentDoesNotPanic`
- `TestDisallowingDataDownloadKeepsPendingPiecesAndRequestOrderInAgreement`
- `TestAPieceWithAnEmptyFileInsideIt`
- `TestClosingATorrentLetsGoOfItsFiles`

`TestModifyTrackers…` overlaps with upstream's own test, in a
different form.

They test anacrolix's internals, so they can't simply move into Umbra.
The plan:

1. Run all of them once against a clean v1.66.2 checkout (copied in,
   not committed). Any that fails is a regression upstream: report it
   there, and hold the upgrade if it touches Umbra.
2. Where Umbra's engine tests don't already cover the behaviour through
   the public API, add an engine test that does. Umbra's
   `TestAnacrolixGivesAReAddedTorrentItsTrackerPeers` already covers the
   first one.
3. Offer the rest upstream as a test-only pull request, so they keep
   running there.

## Steps

1. Branch `anacrolix-1.66` off `next`.
2. go.mod: require `github.com/anacrolix/torrent v1.66.2`, remove the
   `replace`, `go get` the anacrolix modules it asks for (dht, generics,
   utp and the rest), `go mod tidy`. Delete `third_party/anacrolix-torrent`.
3. Build, `just lint`, `just test-windows`. Fix whatever the API changes
   break (none expected).
4. `just test` with `-race`, then the engine, VPN and tracker tests 50
   times each on the Mac (`-count=50`), and 10 times in a Linux container.
5. Run our patch tests against v1.66.2, as above.
6. `just load`: memory for 100 seeding torrents must stay within the
   200 MB budget.
7. `just demo` and the dev stack: add, pause, resume, move, recheck,
   speed limits, edit trackers, reannounce, Radarr and Sonarr grabs.
   (One Umbra at a time.)
8. Push to `next` for the Intel run on the Forgejo runner, and the
   GitHub CI run with the slow tests.
9. Docs: CLAUDE.md's Gotchas ("Umbra builds against a patched
   anacrolix") and Stack, the rate-limiter and Reannounce notes that
   name "the anacrolix patch's change 7", CHANGELOG. Mark
   docs/anacrolix-upgrade-plan.md as finished.
10. Deploy a test build to apps-qbit and watch a few days of real
    swarms before the release.

## Size: medium

Most of the code change is deleting things. The time goes into steps 4
to 8, proving that the lock split didn't disturb the engine's timing,
on ARM and on Intel. If a deadlock or race appears, it grows to large:
then we'd stay on our copy and report it upstream.

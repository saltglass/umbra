# Upgrading anacrolix/torrent (medium)

Plan, 2026-11-25. **Under way since 2026-11-25** (Dan: "do whatever you
feel necessary. Submit pull requests as well"), on the branch
`anacrolix-upgrade`. Where the work differs from this plan:

- **Patch 3 is a flag, not a missing map entry.** Treating "the torrent
  has no entry for this tracker" as "removed" broke upstream's own
  `TestReAddForcesFreshStartedAnnounce`; an explicit `trackerRemoved` on
  the announce state, cleared when the tracker is added back, doesn't.
- **A parked torrent keeps its peers.** Four engine tests failed: they
  had passed only because the test tracker re-announced every second, and
  no tracker is asked more than once a minute now. A paused torrent had
  never kept the peers it knew (anacrolix forgets a peer once its
  connection closes), so on resume it waited for the tracker. The engine
  now keeps them (`parkRunning`) and dials them on resume; the rotation
  test asks with `Reannounce`.
- **Local peer discovery** is set off explicitly and pinned, with
  `ListenPacket` and the HTTPS certificate check.
- **Offered upstream:** pull requests #1275 (patch 3) and #1276 (patch
  4), issue #1277 (patch 7). Upstream's `CONTRIBUTING.md` asks for no
  issue first; patch 7 got one anyway, as it reshapes rate limiting.

Umbra builds against our own patched copy of anacrolix/torrent v1.61.0
(`third_party/anacrolix-torrent`, its changes in `PATCHES.md`). Upstream has
since released v1.62.0 (2026-11-10) and v1.63.0 (2026-11-17). Between them
they fix remote crashes and resource exhaustion that malicious peers,
trackers and crafted torrents can cause (six security advisories, now
public), and they cut the memory each piece takes. Umbra sits on public
swarms all day, so it should get these fixes soon.

**Upstream has fixed most of our patches.** v1.63.0 fixed three. Upstream's
master branch, after v1.63.0, has fixed five more: #1081 (merged
2026-11-24) and its follow-up are its fix for a dropped and re-added
torrent's announces, and #1248 (2026-11-20) fixes the empty-file read. So
the upgrade is based on master (below), and only three patches are left to
carry, maybe four.

**Size: medium.** The patches left are small and in code that changed less,
but the VPN and kill-switch tests still need many runs, on the Mac and on
Intel, before the new library can be trusted.

## What happens to each patch

Checked 2026-11-25: upstream's changelog, code and recent merges read, and
our patch tests run against a clean v1.63.0 and against master (commit
`c7d45076`, 2026-11-24).

| # | Patch | v1.63.0 | master | Plan |
|---|---|---|---|---|
| 1 | A re-added torrent gets its tracker's peers | Not fixed | **Fixed** (#1081) | Drop |
| 2 | Dropping a torrent doesn't stall other announces | Not fixed | **Fixed** (#1081) | Drop |
| 3 | `ModifyTrackers` works | Only for WebSocket trackers | Same | **Keep** |
| 4 | `Reannounce()` | Not there | Not there | **Keep** |
| 5 | Data race on the tracker list | **Fixed, the same way** | Fixed | Drop |
| 6 | A collected torrent doesn't delay the next one | Not fixed | **Fixed** (#1081 clears the old error) | Drop |
| 7 | Speed limiters for each torrent | Not there | Not there | **Keep** |
| 8 | A late piece check of a dropped torrent doesn't crash | Not needed (no patch 2) | **Fixed** (follow-up to #1081) | Drop |
| 9 | A piece with an empty file inside it | Not fixed | **Fixed** (#1248) | Drop |
| 10 | Closing a torrent lets go of its files | **Fixed, differently** | Same | Try upstream's; keep ours if a test fails |
| 11 | A paused torrent doesn't trip the self-check | **Fixed, differently** | Same | Drop |

On master every dropped patch's test passes, and the tests of 3 (and of 4
and 7, which don't build without them) fail. One correction to our tests:
upstream now waits at least a minute between announces, whatever the
tracker asks. Our tracker tests ask for one second, so patch 2's test
failed on master until that minimum was lowered for the test run. The
tests must be adapted to the minute, not the library.

All of our tests stay, including those of the dropped patches. They're the
proof that upstream's fixes do what ours did, and they'll catch it if a
later release breaks one again.

**Patch 10 in more detail.** Upstream's `Close` now unmaps and closes every
file, as ours does, but it differs in two ways:

- It **waits for any read still open** on a file before closing it. Our
  test, which keeps a read open across the close, hung until Go's
  10-minute timeout.
- A **read after closing fails** ("file already closed"). With ours, a late
  piece check can still read the file.

Umbra's own reads (saving files to a computer, M10) go to the disk
directly, not through anacrolix. So the only reads open at a close are
anacrolix's own short ones: checking a piece, or sending one to a peer.
Upstream also stopped checking new pieces after a close in v1.62.0. So
upstream's version may well be fine for us. It has to pass these tests,
run many times: the kill-switch tests (the client is closed while pieces
are checked), move, recheck and removal, and
`TestARemovedTorrentLetsGoOfItsDeletedFiles` on Linux. If it fails any of
them, our behaviour goes back on top of upstream's `Close`.

## Which upstream version

**Master at a fixed commit (recommended), then the next release.** Basing
on v1.63.0 would mean rewriting five patches that upstream has just fixed
itself, and throwing the work away at the next release. Waiting for that
release (likely v1.64.0; the last two came a week apart) would leave Umbra
on v1.61.0 while the advisories are public.

A commit of master is less tried than a release, but Umbra never takes
anacrolix unchecked: the copy is pinned in `third_party/` and goes through
every test below. When v1.64.0 is out, Umbra moves to it, a small step from
the same code. Master merges several fixes a day, so the commit is chosen
when the work starts, and the CHANGELOG names it.

## Fork, issues or pull requests

**We already have a fork.** The copy in `third_party/` is one: Umbra builds
only against it, and nothing changes there unless we change it. A separate
fork repository wouldn't make the builds any safer, and would be one more
thing to keep in step. So the copy stays as it is. (Opening a pull request
on GitHub does need a fork there, under `saltglass`, but only to send the
change from. Umbra never builds from it.)

**Upstream's rules** (`CONTRIBUTING.md`, added 2026-11-24, and the pull
request template): no issue is needed first. They ask only that each pull
request has **"Allow edits from maintainers"** ticked, so they can rebase it
and push small fixes. GitHub offers that only on forks owned by a personal
account, and `saltglass` is one. The template asks for what the change does
and why. In practice most outside pull requests are merged with no issue
behind them: 15 of the last 20 merged, several within a day or two.

What to offer:

1. **Patch 3**, `ModifyTrackers` for regular trackers: a pull request with
   its test. Upstream fixed it for WebSocket trackers but not for regular
   ones, so they're likely to want it.
2. **Patches 4 and 7** are features, not bugs. Upstream doesn't ask for an
   issue first, but a feature they might not want is better asked about
   first, so: an issue for each, saying what Umbra uses it for, and a pull
   request only if they want it.
3. **Patch 10**, only if we keep ours: an issue, since it's a question of
   what `Close` should do rather than a plain bug.

None of the offers are urgent. They're sent after the upgrade, against
upstream's code as it is then. Each is public under Dan's GitHub account,
so **Dan reads and OKs each one before it's sent** (CLAUDE.md: "ask Dan
first"). Nothing in them is about Dan's own setup. If upstream takes one,
the next upgrade drops that patch; if not, the patch stays here.

## Steps

1. **Branch** `anacrolix-upgrade` from `next`.
2. **A clean copy** of upstream master at the chosen commit into
   `third_party/anacrolix-torrent`, with `PATCHES.md` kept. The old patch
   stays in git history for reference.
3. **Our tests first:** all of them added to the clean copy, with the
   tracker tests adapted to the one-minute minimum. The dropped patches'
   tests must pass, and patch 3's must fail.
4. **The three patches left, one commit each:** 7, 3, then 4, each making
   its test pass. Then patch 10's decision (above). `PATCHES.md` and
   `umbra.patch` are brought up to date at the end, with the dropped
   patches listed as fixed upstream (and where).
5. **Umbra's own code**, for the API changes:
   - `PieceCompletion.Set` now takes `g.Option[bool]` (four calls:
     `engine/backup.go`, `ops.go`, `verify.go`).
   - uTP now comes from `anacrolix/go-utp`. Check that Umbra's own use
     (`utp.NewSocketFromPacketConn` in `engine/engine.go`) still matches
     the uTP that anacrolix uses.
   - The anacrolix dependencies (dht, generics, log) move to what the new
     copy asks for.
6. **New upstream features, pinned off.** Local peer discovery (BEP 14)
   reaches the home network, so it must stay off under the "no local
   network" rule. It's off unless set (`LocalServiceDiscovery` nil). A test
   pins it beside the UPnP and web-seed pins. The "every socket from one
   `Network`" test must cover the new code (local peer discovery, the UDP
   tracker socket now shared by every tracker).
7. **Behaviour changes, checked one by one:**
   - **HTTPS trackers' certificates are now checked.** Keep that (safe by
     default) and add no setting. A tracker with a bad certificate shows
     its error in the Trackers tab, and the CHANGELOG says so.
   - **File storage no longer overwrites existing files it didn't create,
     and refuses a file path that leads through a link out of the
     torrent's folder.** Check: switching from qBittorrent by hand (same
     folders, files checked then seeded), seeding in place
     (`UMBRA_SHARE_ANYWHERE`), a file of the wrong size, "Files missing" →
     "Download again", and moving while downloading.
   - **Failing trackers are retried less and less often**, up to 30
     minutes, and **no tracker is asked more than once a minute.** Check
     both against the "unregistered" message (`TestTrackerMessages`), the
     stall safeguard and Reannounce. A failed tracker must still keep its
     delay.
   - **Upstream now honours the private flag.** Umbra keeps its own guard
     and its test (`TestPrivateTorrentsNeverUseTheDHTOrPeerExchange`).
   - **The "announced" log line** that tracker messages come from is still
     there. `TestTrackerMessages` proves it.
8. **Tests:**
   - `just lint` and `just test`.
   - The anacrolix module under `-race`, three times on the Mac and once in
     Linux. The results should match the clean copy (only `fs`, which needs
     FUSE, and `possum` fail, as before).
   - The patch tests, 30 times in a row under `-race`.
   - The VPN and kill-switch tests 100 times, on their own and alongside
     the others.
   - `just load`: memory should come down. Record the new numbers in
     docs/m1-plan.md and lower the budget if they allow.
   - Then a push to `next` for the Intel run.
9. **Dev stack checkpoint:** Radarr and Sonarr grab, import and remove;
   the two made-up private trackers; cross-seed; `just qbt-compare`.
10. **Release** (CHANGELOG with the behaviour changes above and the
    upstream commit), deploy to apps-qbit, and watch it for a few days:
    peers, the trackers' messages, memory, and a VPN switch.
11. **When v1.64.0 is out:** move to it, run steps 3 and 8 again.
12. **Offer patch 3 upstream, and ask about 4 and 7** (see above), each
    read by Dan first.

## Decided (Dan, 2026-11-25)

1. Go ahead, based on upstream master at a fixed commit (`86c739b7`).
2. Offer the changes upstream, without showing each one first ("Submit
   pull requests as well").
3. Patch 10: left to Claude ("do whatever you feel necessary"):
   upstream's version, as long as the engine's tests pass with it.

# Umbra's patched copy of anacrolix/torrent

Upstream: github.com/anacrolix/torrent **v1.61.0** (MPL-2.0, `LICENSE`).
Umbra builds against this copy (`replace` in Umbra's go.mod). The exact
changes are in `umbra.patch`; regenerate it after any change:

    diff -ruN --exclude=PATCHES.md --exclude=umbra.patch \
      "$(go env GOMODCACHE)/github.com/anacrolix/torrent@v1.61.0" \
      third_party/anacrolix-torrent > ...

Decided with Dan 2026-10-28 (M2, option a): fix it here, test it
extensively, and only then offer it upstream (ask Dan before sending
anything). Not offered yet.

## The changes (client-tracker-announcer.go, torrent.go, reannounce.go; 7: torrent_rate.go, client.go, peerconn.go; 8: client-tracker-announcer.go; 9: storage/file-torrent-io.go; 10: storage/file-torrent.go, storage/file-io-mmap.go; 11: torrent.go, torrent-piece-request-order.go)

1. **A torrent dropped and added again gets its tracker's peers.** The
   announce dispatcher remembered which Torrent to give announce results to
   only the first time it saw a (tracker, info hash) pair, so results kept
   going to the dropped Torrent. `addKey` now always points at the current
   one, and a key whose last announce was "stopped" starts again with
   "started".
2. **Dropping a torrent no longer stalls every other announce.** A finished
   entry (its torrent dropped and "stopped" sent) kept a zero next-announce
   time, which became the dispatcher timer's deadline, so the timer never
   fired again for any tracker. Such entries are now forgotten once idle
   (`forgetIfIdle`); their announce state is kept.
3. **`Torrent.ModifyTrackers` works.** It used to call a no-op Stop on every
   tracker and leave them registered, so removed trackers kept being
   announced to, and a tracker removed and added back was never announced
   to again. Now kept trackers carry on untouched, removed ones are sent
   "stopped" and dropped, new ones start.
4. **New `Torrent.Reannounce()`**: every regular tracker is asked now with a
   regular announce, whatever its interval; a failed tracker keeps its
   retry delay.
5. **Data race fixed:** an announce read `trackerClients` after releasing
   the client lock while a new tracker could be added to it.
6. **A collected torrent doesn't hold up the next one** (2026-10-29). The
   dispatcher holds dropped torrents by a weak pointer and skips their
   "stopped" announce once they are garbage collected. It recorded the
   skip as a tracker error, so a torrent of the same infohash added later
   waited out the error back-off (a minute) before announcing at all. The
   skipped key's history is now forgotten instead, and the next torrent
   starts with "started". Found when Umbra's
   `TestAnacrolixGivesAReAddedTorrentItsTrackerPeers` failed once in a
   full run.

7. **Rate limiters per torrent** (2026-10-30, M4). Upstream has one
   download and one upload limiter for the whole client, which every
   connection draws from, so a torrent with fast peers takes nearly all of
   a limit while another crawls. New `Torrent.SetRateLimiters(down, up)`
   gives a torrent limiters of its own, checked as well as the client's:
   on every read from its peers (a reader in front of the client's, which
   charges a read in pieces no larger than the burst at that moment, as
   the caller may shrink it while the read waits), on every chunk it
   uploads, and in the largest request it accepts. Not before opening
   connections: anacrolix decides that only when something happens (a
   peer added, a connection closed) and doesn't ask again when a limiter
   refills, so a torrent in debt at that moment would be left with none.
   For the same reason Umbra leaves the client's limiters unlimited and
   shares its global limits out between the torrents' own
   (`internal/engine/share.go`): upstream refuses every torrent new
   connections while the client's download limiter is in debt, which it
   is whenever torrents download at the limit.

8. **A late piece check of a dropped torrent doesn't crash** (2026-10-31,
   M5, Dan approved). Change 2's `forgetIfIdle` forgets a dropped
   torrent's entries once it has left the swarm. A piece hashed after the
   drop (the client closing while a piece is checked: Umbra closes it when
   the VPN drops, and rebuilds it after a removal, recheck or move) then
   updates the torrent's announcing once more, and that update treated a
   missing entry as impossible: `panicif` took the whole process down.
   It now skips an entry that was forgotten, which can only be a dropped
   torrent's; for a live torrent a missing entry is still a panic.
   Skipping the whole update for a dropped torrent would be wrong: the
   drop itself runs it, and that schedules the "stopped" announce. Found
   by Umbra's `TestVPNKillSwitch`, one run in about a hundred.

9. **A piece with an empty file inside it is read and written whole**
   (2026-11-07, M8, Dan approved). The file storage reads and writes a
   piece file by file, and an empty file between two others is one of
   them. The default file io maps each file into memory, and an empty
   file can't be mapped ("mapping file: invalid argument"), so the read
   stopped there: the piece never checked as good, and the torrent
   stayed at "downloading" for ever with every file on disk. Zero-length
   parts are now skipped, reading and writing (there's nothing in them).
   An empty file at the very start of a torrent was never a problem.
   Found when a torrent Umbra had made, with an empty file, didn't pass
   a recheck.
10. **Closing a torrent lets go of its files** (2026-11-08, Dan approved).
   The default file io maps each file into memory and keeps it mapped
   and open for as long as the io lives, and its torrent's `Close` did
   nothing, so that was for ever: a torrent removed with its files kept
   their disk space until Umbra exited (on apps-qbit's network share, a
   9.3 GB hidden `.nfs` file), and every torrent dropped to pause, move
   or recheck kept its file handles. `Close` now drops the io's own
   reference to each mapped file; it's unmapped and closed at once, or
   when the last handle still reading it is done. A read after `Close`
   (a late piece check, change 8) still works, and maps that file again
   until the process exits, as before.
11. **A paused or queued torrent no longer trips the library's self-check**
   (2026-11-13, Dan approved). The library keeps two records of the
   pieces a torrent still wants: the pending pieces and the piece request
   order. `DisallowDataDownload` (how Umbra parks a paused or queued
   torrent) made the request order count none of them but left the
   pending pieces as they were; `AllowDataDownload` updates both. The
   library's own check that the two agree
   (`checkPendingPiecesMatchesRequestOrder`, run now and then, most often
   soon after start) then panicked, which ends the whole process. Found
   when it stopped the engine tests on the Intel runner. Disallowing now
   updates every piece's priority too, with the follow-up actions held
   until the update is whole (run halfway, they hit the same check). The
   check's comparison is split into its own function so a test can run
   it every time; the check still panics as before.

## Tests (tracker_lifecycle_test.go; 7: torrent_rate_test.go; 9: storage/file-zero-length_test.go; 10: storage/file-close-releases_test.go; 11: torrent_disallow_test.go)

Each fails on pristine v1.61.0 and passes here:
`TestTrackerPeersReachTorrentReAddedAfterDrop`,
`TestModifyTrackersStopsRemovedAndStartsNew`, `TestReannounce`,
`TestDroppingATorrentDoesNotStallOtherAnnounces`,
`TestReAddAfterTheDroppedTorrentWasCollected` (change 6; it makes the
collection certain rather than waiting for one),
`TestALatePieceCheckOfADroppedTorrentDoesNotPanic` (change 8: it panics
every time without the change, on a forgotten entry, so it passes on
pristine v1.61.0, which never forgets one) (plus
`TestReannounceWithNothingToDo`). Change 7: `TestTorrentDownloadRateLimiter`
and `TestTorrentUploadRateLimiter` (on pristine v1.61.0 they don't build:
`SetRateLimiters` isn't there); change 9: `TestAPieceWithAnEmptyFileInsideIt`
(pristine: "read 10000 of 32768 bytes: mapping file: invalid argument");
change 10: `TestClosingATorrentLetsGoOfItsFiles` (pristine: "film.mkv
still open after Close"), and Umbra's engine test
`TestARemovedTorrentLetsGoOfItsDeletedFiles` (Linux only; pristine:
"mapped: …/movie.mkv (deleted)"); change 11:
`TestDisallowingDataDownloadKeepsPendingPiecesAndRequestOrderInAgreement`
(pristine: "piece request order has {} and pending pieces has
{0,1,2,3,4,5,6}"); 10 runs each under `-race`, every one
3.7–3.9 s limited against about 0.02 s for the torrent without a limit.

Checked 2026-10-28: the five tests 30 times in a row under `-race`; the
whole module under `-race` three times on macOS and once on Linux, with the
same results as unpatched v1.61.0 (only `fs`, which needs FUSE, and
`storage/possum`, which needs a native library, fail, before and after).
`just test` runs the patch's tests on every run.

Corrected 2026-10-29: two of the tests failed now and then (about 1 run
in 50 to 100, more on a busy machine) waiting for a dropped torrent's "stopped"
announce. The dispatcher reaches a dropped torrent only through a weak
pointer and, by upstream's design, skips "stopped" once the torrent has
been garbage collected; the tests no longer used the torrent after
dropping it, so it could be collected first. They now keep it alive
(`runtime.KeepAlive`): 300 runs of the first and 30 of all five, under
`-race`, without a failure. In real use a skipped "stopped" only means the
tracker forgets the peer later.

Umbra's engine tests with it (correcting commit 282da73, whose message
says they passed 20 times: that run hit its time limit and wasn't
checked). Tracker, recheck, hold, pause, move, VPN and stall tests, 10
rounds under `-race`: every non-VPN test passed every time, patched and
pristine. The VPN tests that move data through the test tunnel timed out
now and then when run alongside the others (6 of 300 runs patched, 6 of
290 pristine); run on their own they passed 90 of 90 both ways. So the
patch doesn't cause it: the test tunnel is too slow on a busy machine.

package torrent

import (
	"testing"
	"time"

	"github.com/go-quicktest/qt"
)

// A torrent whose data download is disallowed (Umbra parks a paused or
// queued torrent this way) must pass the library's own self-check, which
// compares its pending pieces with its piece request order. In v1.61.0 it
// panicked now and then with "piece request order has {} and pending
// pieces has {...}", taking down the whole process; Umbra patched it
// (change 11), and upstream has since skipped the check while download is
// disallowed (533f575a). The check runs here every time rather than now and
// then.
func TestDisallowingDataDownloadKeepsPendingPiecesAndRequestOrderInAgreement(t *testing.T) {
	cl := trackerTestClient(t)
	to := addWanting(t, cl, otherTorrent(t, string(make([]byte, 100<<10))))
	eventuallyTrue(t, 5*time.Second, "pieces pending", func() bool {
		cl.lock()
		defer cl.unlock()
		return to.haveInfo() && to._pendingPieces.GetCardinality() == uint64(to.numPieces())
	})
	check := func(when string) {
		cl.lock()
		defer cl.unlock()
		mustNotPanic(t, when, to.assertPendingPiecesMatchRequestOrder)
	}
	check("before disallowing")
	to.DisallowDataDownload()
	check("after disallowing")
	to.AllowDataDownload()
	check("after allowing again")
	cl.lock()
	qt.Assert(t, qt.IsFalse(to._pendingPieces.IsEmpty()), qt.Commentf("pieces pending again"))
	cl.unlock()
}

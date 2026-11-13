package torrent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A torrent whose data download is disallowed (Umbra parks a paused or
// queued torrent this way) must keep its pending pieces and its piece request
// order in agreement. Unfixed, disallowing changed what counts as requestable
// without updating the pending pieces, so the library's own self-check
// (amortized, so only now and then) panicked with "piece request order has {}
// and pending pieces has {...}", taking down the whole process.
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
		require.Empty(t, to.pendingPiecesRequestOrderMismatch(), when)
	}
	check("before disallowing")
	to.DisallowDataDownload()
	check("after disallowing")
	to.AllowDataDownload()
	check("after allowing again")
	cl.lock()
	require.False(t, to._pendingPieces.IsEmpty(), "pieces pending again")
	cl.unlock()
}

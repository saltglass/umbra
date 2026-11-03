package engine

import (
	"testing"

	"golang.org/x/time/rate"
)

// The client's own limiters come with a burst, so anacrolix never works one
// out itself: it would convert float64(math.MaxInt) to int, which on
// Intel/AMD comes out negative, and a limiter with a negative burst has no
// tokens, so anacrolix refused every connection (an Intel server; the Mac,
// ARM, was fine).
func TestTheClientsLimitersHaveABurstOfTheirOwn(t *testing.T) {
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	cfg := e.clientConfig()
	for name, l := range map[string]*rate.Limiter{"upload": cfg.UploadRateLimiter, "download": cfg.DownloadRateLimiter} {
		if l.Limit() != rate.Inf {
			t.Errorf("the %s limiter limits (%v): the speed limits belong to the torrents' own", name, l.Limit())
		}
		if l.Burst() <= 0 {
			t.Errorf("the %s limiter's burst is %d: anacrolix would work one out, negative on amd64", name, l.Burst())
		}
		if l.Tokens() <= 0 {
			t.Errorf("the %s limiter has no tokens: anacrolix would take no connections", name)
		}
	}
}

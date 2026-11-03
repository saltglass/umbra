package main

import "testing"

// A demo torrent's info hash must never change: an existing demo folder
// would otherwise hold torrents the demo no longer seeds. (The titles were
// all made up on 2026-11-03, for screenshots; demo folders from before
// then need `just demo-reset`.)
func TestDemoTorrentsKeepTheirInfoHashes(t *testing.T) {
	const name = "A.Ballad.for.Lowtown.1963.1080p.Remux.mkv"
	for _, it := range catalog {
		if it.name != name {
			continue
		}
		got := it.metaInfo("http://127.0.0.1:7981/announce").HashInfoBytes().HexString()
		if want := "e6db3f9440a510dc6f41113c3612ce47eae01bbb"; got != want {
			t.Fatalf("%s's info hash is %s, was %s", name, got, want)
		}
		return
	}
	t.Fatalf("%s isn't in the catalog", name)
}

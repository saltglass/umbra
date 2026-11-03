package main

import "testing"

// A demo torrent's info hash must never change: an existing demo folder
// would otherwise hold torrents the demo no longer seeds.
func TestDemoTorrentsKeepTheirInfoHashes(t *testing.T) {
	for _, it := range catalog {
		if it.name != "Charade.1963.1080p.Remux.mkv" {
			continue
		}
		got := it.metaInfo("http://127.0.0.1:7981/announce").HashInfoBytes().HexString()
		if want := "c3ffd14879dec57bc4f1bc6cb0a62208073bc07c"; got != want {
			t.Fatalf("Charade's info hash is %s, was %s", got, want)
		}
		return
	}
	t.Fatal("Charade isn't in the catalog")
}

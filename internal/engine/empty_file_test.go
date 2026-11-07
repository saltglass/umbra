package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// A torrent with an empty file between two others (inside a piece) finishes:
// its files are checked and it seeds. anacrolix couldn't read such a piece
// (the patch's change 9), so it stayed at "downloading" for ever with every
// file on disk.
func TestATorrentWithAnEmptyFileInsideAPieceFinishes(t *testing.T) {
	c := makeContent(t, "WithEmpty.2020", contentOpts{})
	if err := os.WriteFile(filepath.Join(c.root, "Subs", "zz.nfo"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{PieceLength: 32 << 10}
	if err := info.BuildFromFilePath(c.root); err != nil {
		t.Fatal(err)
	}
	if info.Files[1].Length != 0 || info.Files[0].Length%info.PieceLength == 0 {
		t.Fatalf("the empty file isn't inside a piece: %+v", info.Files)
	}
	b, err := bencode.Marshal(&metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info)})
	if err != nil {
		t.Fatal(err)
	}
	e, _ := openEngine(t, &loopbackNet{}, engineOpts{})
	hash, err := e.Add(AddRequest{Torrent: b, Category: cat, SavePath: c.parent})
	if err != nil {
		t.Fatal(err)
	}
	st := waitFor(t, e, hash, "being checked and finished", 20*time.Second, func(s Status) bool { return s.Progress >= 1 })
	if !sharing(st.State) {
		t.Errorf("finished as %s", st.State)
	}
}

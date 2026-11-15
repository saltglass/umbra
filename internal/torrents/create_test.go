package torrents

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// shareFolder makes a folder to share in the download folder: sizes that
// don't fit pieces, an empty file, a subfolder, plus what must be left out
// (a hidden file, a hidden folder, a link to a file outside).
func shareFolder(t *testing.T, s *Service, name string) string {
	t.Helper()
	root := filepath.Join(s.DefaultFolder(s.settings.Downloads()), name)
	write(t, filepath.Join(root, "film.mkv"), bytes.Repeat([]byte("film"), 50_001))
	write(t, filepath.Join(root, "Subs", "en.srt"), bytes.Repeat([]byte("sub"), 3_333))
	write(t, filepath.Join(root, "empty.txt"), nil)
	write(t, filepath.Join(root, ".DS_Store"), []byte("mac"))
	write(t, filepath.Join(root, ".git", "HEAD"), []byte("ref"))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	write(t, outside, []byte("not for sharing"))
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	return root
}

// waitCreation waits for a creation to finish (done or failed).
func waitCreation(t *testing.T, s *Service, id string) Creation {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range s.Creations() {
			if c.ID == id && (c.State == CreationDone || c.State == CreationFailed) {
				return c
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("creation %s never finished: %+v", id, s.Creations())
	return Creation{}
}

func fieldProblem(t *testing.T, err error, field string) string {
	t.Helper()
	ve, ok := validation.As(err)
	if !ok || ve[field] == "" {
		t.Fatalf("want a problem with %s, got %v", field, err)
	}
	return ve[field]
}

func TestACreatedTorrentHasTheRightPiecesAndSeedsAtOnce(t *testing.T) {
	s, _ := watchService(t)
	root := shareFolder(t, s, "Shared.2020")

	c, err := s.Create(CreateRequest{
		Path: root, Trackers: [][]string{{"udp://tracker.example:6969/announce", ""}, {"https://other.example/announce"}},
		Private: true, Comment: "made in a test", Source: "TEST", PieceLength: 32 << 10, Seed: true,
		Category: "movies", Tags: []string{"mine"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Files != 3 || c.Size != 200_004+9_999 || c.Pieces != 7 {
		t.Errorf("planned %d files, %d bytes, %d pieces", c.Files, c.Size, c.Pieces)
	}
	done := waitCreation(t, s, c.ID)
	if done.State != CreationDone || done.Error != "" || !done.Seeding || done.Read != done.Size {
		t.Fatalf("finished: %+v", done)
	}

	data, name, err := s.CreationTorrent(c.ID)
	if err != nil || name != "Shared.2020" {
		t.Fatalf("torrent %q: %v", name, err)
	}
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range info.UpvertedFiles() {
		paths = append(paths, strings.Join(f.BestPath(), "/"))
	}
	if strings.Join(paths, ",") != "Subs/en.srt,empty.txt,film.mkv" {
		t.Errorf("files %v: hidden files and links must be left out", paths)
	}
	if info.Private == nil || !*info.Private || info.Source != "TEST" || mi.Comment != "made in a test" {
		t.Errorf("private %v, source %q, comment %q", info.Private, info.Source, mi.Comment)
	}
	if mi.Announce != "udp://tracker.example:6969/announce" || len(mi.AnnounceList) != 2 || mi.AnnounceList[1][0] != "https://other.example/announce" {
		t.Errorf("trackers %q %v", mi.Announce, mi.AnnounceList)
	}

	// The same pieces as anacrolix's own builder, from the same files.
	clean := filepath.Join(t.TempDir(), "Shared.2020")
	for _, p := range paths {
		b, _ := os.ReadFile(filepath.Join(root, p))
		write(t, filepath.Join(clean, p), b)
	}
	want := metainfo.Info{PieceLength: 32 << 10}
	if err := want.BuildFromFilePath(clean); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.Pieces, want.Pieces) {
		t.Error("the pieces differ from anacrolix's own")
	}

	// Seeding at once, from where the files are, in the category asked for.
	hash := mi.HashInfoBytes().HexString()
	st, ok := listed(t, s, "Shared.2020")
	if !ok || st.Hash != hash || done.Hash != hash {
		t.Fatalf("not listed: %+v", st)
	}
	if st.Progress < 1 || st.State == engine.StateChecking || st.SavePath != filepath.Dir(root) || st.Category != "movies" {
		t.Errorf("listed as %s at %.2f in %s (%s)", st.State, st.Progress, st.SavePath, st.Category)
	}
	// Made from the person's own files, seeded where they are: marked so,
	// since deleting them would delete their originals.
	if !st.OwnFiles {
		t.Error("a torrent made and seeded here isn't marked as the person's own files")
	}
	// And the pieces really are good: checking them all finds them so.
	e := mustEngine(t, s.Host)
	if err := e.Recheck(hash); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, _ := listed(t, s, "Shared.2020")
		if st.State != engine.StateChecking && st.Progress >= 1 {
			break
		}
		if time.Now().After(deadline) {
			files, _ := e.Files(hash)
			t.Fatalf("after a recheck: %s at %.2f: %+v", st.State, st.Progress, files)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestOneFileMakesASingleFileTorrent(t *testing.T) {
	s, _ := watchService(t)
	p := filepath.Join(s.DefaultFolder(s.settings.Downloads()), "notes.txt")
	write(t, p, bytes.Repeat([]byte("n"), 1000))
	c, err := s.Create(CreateRequest{Path: p})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitCreation(t, s, c.ID); done.State != CreationDone || done.Seeding {
		t.Fatalf("%+v", done)
	}
	data, _, _ := s.CreationTorrent(c.ID)
	mi, _ := metainfo.Load(bytes.NewReader(data))
	info, _ := mi.UnmarshalInfo()
	if info.Length != 1000 || len(info.Files) != 0 || info.Name != "notes.txt" || info.Private != nil {
		t.Errorf("%+v", info)
	}
	if _, ok := listed(t, s, "notes.txt"); ok {
		t.Error("listed without Seed")
	}
}

func TestOnlyTheDownloadFoldersCanBeShared(t *testing.T) {
	s, _ := watchService(t)
	def := s.DefaultFolder(s.settings.Downloads())
	shareFolder(t, s, "Inside")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "elsewhere", "a.txt"), []byte("a"))
	if err := os.Symlink(filepath.Join(outside, "elsewhere"), filepath.Join(def, "LinkOut")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(def, "Inside"), filepath.Join(def, "LinkIn")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(def, ".hidden", "a.txt"), []byte("a"))
	if err := os.MkdirAll(filepath.Join(def, "Empty", ".only-hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(def, "Zero", "z.txt"), nil)
	inc := t.TempDir()
	d := s.settings.Downloads()
	d.IncompleteFolder = inc
	if _, err := s.settings.SaveDownloads(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inc, "Half", "a.part"), []byte("a"))

	for what, path := range map[string]string{
		"a relative path":              "Inside",
		"a path that climbs out":       def + "/Inside/../../" + filepath.Base(outside) + "/elsewhere",
		"a folder elsewhere":           filepath.Join(outside, "elsewhere"),
		"a link to a folder elsewhere": filepath.Join(def, "LinkOut"),
		"a link to a folder inside":    filepath.Join(def, "LinkIn"),
		"the download folder itself":   def,
		"a hidden folder":              filepath.Join(def, ".hidden"),
		"nothing there":                filepath.Join(def, "Gone"),
		"only hidden files":            filepath.Join(def, "Empty"),
		"only empty files":             filepath.Join(def, "Zero"),
		"the incomplete folder":        filepath.Join(inc, "Half"),
		"the data folder":              s.dataDir,
	} {
		_, err := s.Create(CreateRequest{Path: path})
		t.Logf("%s: %v", what, err)
		fieldProblem(t, err, "path")
		if _, err := s.Preview(path, 0); err == nil {
			t.Errorf("%s: previewed", what)
		}
	}
	// A category's folder can be shared from.
	movies := s.CategoryFolder("movies")
	write(t, filepath.Join(movies, "Film", "f.mkv"), []byte("film"))
	if p, err := s.Preview(filepath.Join(movies, "Film"), 0); err != nil || p.Files != 1 || p.Pieces != 1 || p.PieceLength != 16<<10 {
		t.Errorf("a category's folder: %+v %v", p, err)
	}
}

func TestCreateChecksItsDetails(t *testing.T) {
	s, _ := watchService(t)
	root := shareFolder(t, s, "Details")
	_, err := s.Create(CreateRequest{Path: root, Trackers: [][]string{{"magnet:?xt=nope"}}})
	fieldProblem(t, err, "trackers")
	_, err = s.Create(CreateRequest{Path: root, PieceLength: 100_000})
	fieldProblem(t, err, "pieceLength")
	_, err = s.Create(CreateRequest{Path: root, PieceLength: 128 << 20})
	fieldProblem(t, err, "pieceLength")
	_, err = s.Create(CreateRequest{Path: root, Category: "nope"})
	fieldProblem(t, err, "category")

	if pl, _ := choosePieceLength(0, 41<<30); pl != 16<<20 {
		t.Errorf("Automatic for 41 GB: %d", pl)
	}
	if pl, _ := choosePieceLength(0, 4<<40); pl != 16<<20 {
		t.Errorf("Automatic is at most 16 MB: %d", pl)
	}
}

// A file that changes between being listed and being read (a download
// still being written, say) must end in an error, never a torrent of what
// is no longer there.
func TestAFileThatChangesWhileItIsReadFails(t *testing.T) {
	s, _ := watchService(t)
	root := shareFolder(t, s, "Changing")
	plan, err := s.planShare(root)
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(root, "film.mkv"), later, later); err != nil {
		t.Fatal(err)
	}
	var read atomic.Int64
	_, _, err = build(context.Background(), plan, CreateRequest{}, 32<<10, &read)
	if err == nil || !strings.Contains(err.Error(), "Changing/film.mkv changed") {
		t.Fatalf("got %v", err)
	}
}

// Cancelling stops the reading within a moment, and the next one runs.
func TestCancellingACreationStopsTheReading(t *testing.T) {
	s, _ := watchService(t)
	big := filepath.Join(s.DefaultFolder(s.settings.Downloads()), "Big", "big.bin")
	write(t, big, nil)
	if err := os.Truncate(big, 64<<30); err != nil { // sparse: nothing is stored
		t.Fatal(err)
	}
	c, err := s.Create(CreateRequest{Path: filepath.Dir(big)})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		if l := s.Creations(); len(l) == 1 && l[0].State == CreationReading && l[0].Read > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never started reading: %+v", s.Creations())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.RemoveCreation(c.ID); err != nil {
		t.Fatal(err)
	}
	if len(s.Creations()) != 0 {
		t.Error("still listed after cancelling")
	}
	small := filepath.Join(s.DefaultFolder(s.settings.Downloads()), "small.txt")
	write(t, small, []byte("small"))
	start := time.Now()
	next, err := s.Create(CreateRequest{Path: small})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitCreation(t, s, next.ID); done.State != CreationDone {
		t.Fatalf("%+v", done)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the next one waited %s for the cancelled one to stop", took)
	}
	if err := s.RemoveCreation(c.ID); !errors.Is(err, ErrNoSuchCreation) {
		t.Errorf("removing it again: %v", err)
	}
}

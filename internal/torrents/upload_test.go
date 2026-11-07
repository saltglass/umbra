package torrents

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// someBytes is made-up content of n bytes, different for each seed.
func someBytes(seed string, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = seed[i%len(seed)] + byte(i/7)
	}
	return b
}

// send uploads a file's data in chunks of size step.
func send(t *testing.T, s *Service, id string, index int, data []byte, step int) {
	t.Helper()
	for off := 0; off < len(data); off += step {
		end := min(off+step, len(data))
		got, err := s.UploadChunk(id, index, int64(off), int64(end-off), bytes.NewReader(data[off:end]))
		if err != nil || got != int64(end) {
			t.Fatalf("file %d at %d: %d, %v", index, off, got, err)
		}
	}
}

func TestAnUploadedFolderBecomesASeedingTorrent(t *testing.T) {
	s, _ := watchService(t)
	files := map[string][]byte{
		"Holiday/day1.jpg":    someBytes("day1", 70_000),
		"Holiday/Clips/a.mp4": someBytes("clip", 123_457),
		"Holiday/empty.txt":   nil,
		"Holiday/Clips/b.mp4": someBytes("bbbb", 5),
	}
	var list []UploadFile
	for _, p := range []string{"Holiday/day1.jpg", "Holiday/Clips/a.mp4", "Holiday/empty.txt", "Holiday/Clips/b.mp4"} {
		list = append(list, UploadFile{Path: p, Size: int64(len(files[p]))})
	}
	u, err := s.StartUpload(UploadRequest{Category: "movies", Files: list})
	if err != nil {
		t.Fatal(err)
	}
	movies := s.CategoryFolder("movies")
	if u.Name != "Holiday" || u.Folder != movies || u.Complete || u.Received != 0 {
		t.Fatalf("started: %+v", u)
	}
	// Not makeable until every file is there.
	if _, err := s.Create(CreateRequest{Upload: u.ID}); !errors.Is(err, ErrUploadIncomplete) {
		t.Fatalf("made from an unfinished upload: %v", err)
	}
	for i, f := range list {
		send(t, s, u.ID, i, files[f.Path], 16_384)
	}
	if l := s.Uploads(); len(l) != 1 || !l[0].Complete || l[0].Received != l[0].Size {
		t.Fatalf("uploads: %+v", l)
	}
	// Nothing is in place until it's made: the staging folder is hidden.
	if exists(filepath.Join(movies, "Holiday")) {
		t.Error("the folder was in place before the upload was finished")
	}

	c, err := s.Create(CreateRequest{Upload: u.ID, Seed: true, Category: "movies", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitCreation(t, s, c.ID); done.State != CreationDone || !done.Seeding {
		t.Fatalf("%+v", done)
	}
	for p, data := range files {
		got, err := os.ReadFile(filepath.Join(movies, filepath.FromSlash(p)))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%s didn't arrive byte for byte: %v", p, err)
		}
	}
	entries, _ := os.ReadDir(movies)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) {
			t.Errorf("the staging folder %s was left behind", e.Name())
		}
	}
	if len(s.Uploads()) != 0 {
		t.Error("the finished upload is still listed")
	}
	if st, ok := listed(t, s, "Holiday"); !ok || st.Progress < 1 || st.SavePath != movies {
		t.Errorf("listed: %+v", st)
	}
}

func TestOneFileCanBeUploaded(t *testing.T) {
	s, _ := watchService(t)
	data := someBytes("note", 3000)
	u, err := s.StartUpload(UploadRequest{Files: []UploadFile{{Path: "notes.txt", Size: 3000}}})
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, u.ID, 0, data, ChunkSize)
	c, err := s.Create(CreateRequest{Upload: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitCreation(t, s, c.ID)
	got, _ := os.ReadFile(filepath.Join(s.CategoryFolder(""), "notes.txt"))
	if !bytes.Equal(got, data) {
		t.Error("the file didn't arrive")
	}
	_, name, _ := s.CreationTorrent(c.ID)
	if name != "notes.txt" {
		t.Errorf("named %q", name)
	}
}

// Every chunk starts where the file's data ends; anything else is refused
// and says where to start. A chunk that doesn't arrive whole leaves nothing
// of itself.
func TestChunksAreTakenOnlyWhereTheFileEnds(t *testing.T) {
	s, _ := watchService(t)
	data := someBytes("abc", 100)
	u, err := s.StartUpload(UploadRequest{Files: []UploadFile{{Path: "F/x.bin", Size: 100}}})
	if err != nil {
		t.Fatal(err)
	}
	chunk := func(off, n int64, body []byte) (int64, error) {
		return s.UploadChunk(u.ID, 0, off, n, bytes.NewReader(body))
	}
	if _, err := chunk(0, 40, data[:40]); err != nil {
		t.Fatal(err)
	}
	var wrong *WrongOffsetError
	for _, off := range []int64{0, 10, 41, 99} { // a retry of the last one, a gap, ...
		if _, err := chunk(off, 10, data[off:off+1]); !errors.As(err, &wrong) || wrong.Want != 40 {
			t.Errorf("a chunk at %d: %v", off, err)
		}
	}
	if _, err := chunk(40, 61, bytes.Repeat([]byte("x"), 61)); !errors.Is(err, ErrChunkPastEnd) {
		t.Errorf("past the end: %v", err)
	}
	if _, err := chunk(40, ChunkSize+1, nil); !errors.Is(err, ErrChunkTooBig) {
		t.Errorf("too big: %v", err)
	}
	if _, err := chunk(40, 30, data[40:55]); err == nil || !strings.Contains(err.Error(), "cut short") {
		t.Errorf("cut short: %v", err)
	}
	if _, err := chunk(40, 10, data[40:70]); err == nil {
		t.Error("a chunk longer than it says was taken")
	}
	if got := s.Uploads()[0].Received; got != 40 {
		t.Errorf("after the bad chunks %d bytes are there, want 40", got)
	}
	if _, err := s.UploadChunk(u.ID, 1, 0, 1, bytes.NewReader([]byte("x"))); !errors.Is(err, ErrNoSuchUploadFile) {
		t.Errorf("file 1: %v", err)
	}
	if _, err := s.UploadChunk("nope", 0, 0, 1, bytes.NewReader([]byte("x"))); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("no such upload: %v", err)
	}
	if got, err := chunk(40, 60, data[40:]); err != nil || got != 100 {
		t.Fatalf("the rest: %d %v", got, err)
	}
	if !s.Uploads()[0].Complete {
		t.Error("not complete")
	}
}

// An upload is carried on after a restart: what had arrived is kept.
func TestAnUploadCarriesOnAfterARestart(t *testing.T) {
	s, _ := watchService(t)
	data := someBytes("restart", 50_000)
	u, err := s.StartUpload(UploadRequest{Files: []UploadFile{{Path: "R/a.bin", Size: 50_000}, {Path: "R/b.bin", Size: 10}}})
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, u.ID, 0, data[:20_000], 10_000)

	again := NewService(t.TempDir(), s.settings, slog.New(slog.DiscardHandler))
	l := again.Uploads()
	if len(l) != 1 || l[0].ID != u.ID || l[0].Files[0].Received != 20_000 || l[0].Files[1].Received != 0 || l[0].Name != "R" {
		t.Fatalf("after a restart: %+v", l)
	}
	if got, err := again.UploadChunk(u.ID, 0, 20_000, 30_000, bytes.NewReader(data[20_000:])); err != nil || got != 50_000 {
		t.Fatalf("carrying on: %d %v", got, err)
	}
	send(t, again, u.ID, 1, someBytes("b", 10), 10)
	if !again.Uploads()[0].Complete {
		t.Error("not complete")
	}
}

func TestUploadsAreCheckedBeforeTheyStart(t *testing.T) {
	s, _ := watchService(t)
	write(t, filepath.Join(s.CategoryFolder(""), "Taken", "x"), []byte("x"))
	for what, files := range map[string][]UploadFile{
		"nothing":                nil,
		"climbing out":           {{Path: "A/../../x", Size: 1}},
		"an absolute path":       {{Path: "/etc/passwd", Size: 1}},
		"an empty part":          {{Path: "A//x", Size: 1}},
		"a hidden file":          {{Path: "A/.DS_Store", Size: 1}},
		"a hidden folder":        {{Path: ".A/x", Size: 1}},
		"two folders":            {{Path: "A/x", Size: 1}, {Path: "B/x", Size: 1}},
		"two files alone":        {{Path: "x", Size: 1}, {Path: "y", Size: 1}},
		"a file and a folder":    {{Path: "A", Size: 1}, {Path: "A/x", Size: 1}},
		"the same file twice":    {{Path: "A/x", Size: 1}, {Path: "A/X", Size: 1}},
		"a file that's a folder": {{Path: "A/x", Size: 1}, {Path: "A/x/y", Size: 1}},
		"a size below zero":      {{Path: "A/x", Size: -1}},
		"a backslash":            {{Path: "A/x\\y", Size: 1}},
		"a name already there":   {{Path: "Taken/y", Size: 1}},
	} {
		_, err := s.StartUpload(UploadRequest{Files: files})
		t.Logf("%s: %v", what, err)
		fieldProblem(t, err, "files")
	}
	_, err := s.StartUpload(UploadRequest{Category: "nope", Files: []UploadFile{{Path: "x", Size: 1}}})
	fieldProblem(t, err, "category")

	// More than the disk has room for, keeping the level free.
	d := s.settings.Downloads()
	d.LowSpaceWarningGB = 100_000 // more than any disk running the tests has
	if _, err := s.settings.SaveDownloads(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	_, err = s.StartUpload(UploadRequest{Files: []UploadFile{{Path: "x", Size: 1}}})
	if !strings.Contains(fieldProblem(t, err, "files"), "isn't room") {
		t.Errorf("no room: %v", err)
	}
	if len(s.Uploads()) != 0 {
		t.Error("a refused upload is listed")
	}
	entries, _ := os.ReadDir(s.CategoryFolder(""))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) {
			t.Error("a refused upload left a staging folder")
		}
	}
}

func TestCancelledAndAbandonedUploadsLeaveNothing(t *testing.T) {
	s, _ := watchService(t)
	start := func(name string) Upload {
		t.Helper()
		u, err := s.StartUpload(UploadRequest{Files: []UploadFile{{Path: name + "/a", Size: 10}, {Path: name + "/b", Size: 0}}})
		if err != nil {
			t.Fatal(err)
		}
		send(t, s, u.ID, 0, someBytes(name, 5), 5)
		return u
	}
	cancelled, abandoned, kept := start("Cancelled"), start("Abandoned"), start("Kept")
	if err := s.CancelUpload(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelUpload(cancelled.ID); !errors.Is(err, ErrNoSuchUpload) {
		t.Errorf("cancelling again: %v", err)
	}
	// A day later with nothing new, the abandoned one goes; one with news
	// stays.
	now := time.Now()
	s.now = func() time.Time { return now.Add(UploadExpiry - time.Minute) }
	if _, err := s.UploadChunk(kept.ID, 0, 5, 5, bytes.NewReader(someBytes("Kept", 10)[5:])); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now.Add(UploadExpiry + time.Minute) }
	s.expireUploads()
	l := s.Uploads()
	if len(l) != 1 || l[0].ID != kept.ID {
		t.Fatalf("left: %+v", l)
	}
	entries, _ := os.ReadDir(s.CategoryFolder(""))
	if len(entries) != 1 || entries[0].Name() != stagingPrefix+kept.ID {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("in the folder: %v", names)
	}
	_ = abandoned
}

// Something taking the upload's name while it's sent stops it from being
// moved there; the upload is kept, to be made once the name is free.
func TestAnUploadNeverOverwritesWhatAppearedMeanwhile(t *testing.T) {
	s, _ := watchService(t)
	u, err := s.StartUpload(UploadRequest{Files: []UploadFile{{Path: "Clash/a", Size: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, u.ID, 0, []byte("new"), 3)
	other := filepath.Join(s.CategoryFolder(""), "Clash", "a")
	write(t, other, []byte("old"))
	_, err = s.Create(CreateRequest{Upload: u.ID})
	fieldProblem(t, err, "upload")
	if b, _ := os.ReadFile(other); string(b) != "old" {
		t.Error("overwritten")
	}
	if len(s.Uploads()) != 1 {
		t.Fatal("the upload was dropped")
	}
	if err := os.RemoveAll(filepath.Dir(other)); err != nil {
		t.Fatal(err)
	}
	c, err := s.Create(CreateRequest{Upload: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitCreation(t, s, c.ID); done.State != CreationDone {
		t.Fatalf("%+v", done)
	}
}

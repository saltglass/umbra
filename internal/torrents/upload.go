package torrents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/saltglass/umbra/internal/engine"
)

// Uploads (M8, docs/m8-plan.md): files sent from the browser to make a
// torrent of, for an Umbra on another machine. They stay where they're put
// (the default download folder or a category's), since Umbra seeds from
// them.
//
// Each file goes up in chunks (ChunkSize at most, one request each), and a
// chunk is taken only at the offset where the file's data on disk ends, so
// a retry can neither leave a gap nor write a piece twice. What has arrived
// is read from the disk, so an upload carries on after a reload or a
// restart. Files arrive in a hidden staging folder beside where they'll
// live, `<folder>/.umbra-upload-<id>/`, with the upload's list of files in
// it; only once every file is whole is the content moved to
// `<folder>/<name>`. An upload with nothing new for UploadExpiry is
// deleted, staging and all.

const (
	// ChunkSize is the most one request may carry. It stays under the
	// native API's cap on request bodies.
	ChunkSize = 8 << 20
	// UploadExpiry is how long an upload with nothing new is kept.
	UploadExpiry = 24 * time.Hour
	// maxUploadFiles keeps one upload's list (kept in memory and on disk)
	// a sensible size.
	maxUploadFiles = 20_000

	stagingPrefix = ".umbra-upload-"
	manifestName  = "upload.json"
	stagingData   = "data"
)

// UploadRequest is an upload to start.
type UploadRequest struct {
	// Category says where the files will live: its folder, or the default
	// download folder for "".
	Category string
	// Files are the files to send, "/"-separated, each starting with the
	// torrent's name: one file alone ("notes.txt") or everything in one
	// folder ("Holiday/day1.jpg", "Holiday/Clips/a.mp4").
	Files []UploadFile
}

// UploadFile is one file of an upload.
type UploadFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// Upload is an upload under way, as the dialog shows it.
type Upload struct {
	ID       string
	Name     string
	Category string
	// Folder is where it will live; Path is <Folder>/<Name>.
	Folder, Path string
	Files        []UploadFileStatus
	Size         int64
	Received     int64
	// Complete says every file is whole: it can be made into a torrent.
	Complete bool
	Started  time.Time
	Updated  time.Time
}

// UploadFileStatus is one file of an upload and how much of it has arrived.
type UploadFileStatus struct {
	Path     string
	Size     int64
	Received int64
}

// Errors for the API to put in its own words.
var (
	ErrNoSuchUpload     = errors.New("there's no upload with that id")
	ErrNoSuchUploadFile = errors.New("the upload has no file with that number")
	ErrUploadIncomplete = errors.New("not every file of the upload has arrived yet")
	ErrChunkTooBig      = fmt.Errorf("a chunk is at most %d bytes", ChunkSize)
	ErrChunkPastEnd     = errors.New("the chunk goes past the end of the file")
	// ErrBadChunk is a chunk that didn't arrive as it said it would (cut
	// short, or longer than its length).
	ErrBadChunk = errors.New("the chunk didn't arrive whole")
)

// WrongOffsetError is a chunk sent for another place in the file than where
// its data ends; Want is where the next chunk must start.
type WrongOffsetError struct{ Want int64 }

func (e *WrongOffsetError) Error() string {
	return fmt.Sprintf("the next chunk of this file starts at byte %d", e.Want)
}

// uploads are the uploads under way. A chunk is written under its upload's
// own lock, so one upload's chunks go one at a time while others carry on.
type uploads struct {
	mu     sync.Mutex
	byID   map[string]*upload
	loaded bool
}

type upload struct {
	mu sync.Mutex
	manifest
	// staging is <folder>/.umbra-upload-<id>.
	staging string
	updated time.Time
	gone    bool // cancelled, expired or finished: nothing more is taken
}

// manifest is an upload's list of files, kept in its staging folder.
type manifest struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Category string       `json:"category"`
	Folder   string       `json:"folder"`
	Files    []UploadFile `json:"files"`
	Started  time.Time    `json:"started"`
}

// StartUpload checks an upload and makes its staging folder. Problems with
// the input come back as validation.Errors.
func (s *Service) StartUpload(req UploadRequest) (Upload, error) {
	req.Category = strings.TrimSpace(req.Category)
	if req.Category != "" && !s.HasCategory(req.Category) {
		return Upload{}, fieldErr("category", "There's no category called "+req.Category+". Add it in Settings → Downloads first.")
	}
	name, msg := checkUploadFiles(req.Files)
	if msg != "" {
		return Upload{}, fieldErr("files", msg)
	}
	folder := s.CategoryFolder(req.Category)
	if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // a download folder other apps may read
		return Upload{}, fmt.Errorf("can't create the folder %s: %w", folder, err)
	}
	if _, err := os.Lstat(filepath.Join(folder, name)); err == nil {
		return Upload{}, fieldErr("files", "There's already something called "+name+" in "+folder+". Rename it, or choose another category.")
	}
	var size int64
	for _, f := range req.Files {
		size += f.Size
	}
	if free, err := engine.FreeSpace(folder); err == nil {
		keep := int64(s.settings.Downloads().LowSpaceWarningGB) << 30
		if size > free-keep {
			return Upload{}, fieldErr("files", fmt.Sprintf("There isn't room: this is %s, and %s is free in %s (keeping %s free, Settings → Downloads).",
				gb(size), gb(max(free, 0)), folder, gb(keep)))
		}
	}

	s.loadUploads()
	u := &upload{manifest: manifest{
		ID: newID(), Name: name, Category: req.Category, Folder: folder, Files: slices.Clone(req.Files), Started: s.now().UTC(),
	}}
	u.staging = filepath.Join(folder, stagingPrefix+u.ID)
	u.updated = s.now()
	if err := os.MkdirAll(filepath.Join(u.staging, stagingData), 0o755); err != nil { //nolint:gosec // see above
		return Upload{}, fmt.Errorf("can't create the upload's folder in %s: %w", folder, err)
	}
	cleanup := func() { _ = os.RemoveAll(u.staging) }
	b, _ := json.MarshalIndent(u.manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(u.staging, manifestName), b, 0o644); err != nil { //nolint:gosec // see above
		cleanup()
		return Upload{}, err
	}
	// Empty files are whole from the start.
	for i, f := range u.Files {
		if f.Size == 0 {
			p := u.dataPath(i)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // see above
				cleanup()
				return Upload{}, err
			}
			if err := os.WriteFile(p, nil, 0o644); err != nil { //nolint:gosec // see above
				cleanup()
				return Upload{}, err
			}
		}
	}
	s.uploads.mu.Lock()
	s.uploads.byID[u.ID] = u
	s.uploads.mu.Unlock()
	s.logger.Info("upload started", "name", name, "files", len(u.Files), "size", size, "folder", folder)
	return u.status(), nil
}

// Uploads lists the uploads under way, oldest first.
func (s *Service) Uploads() []Upload {
	s.loadUploads()
	s.uploads.mu.Lock()
	list := make([]*upload, 0, len(s.uploads.byID))
	for _, u := range s.uploads.byID {
		list = append(list, u)
	}
	s.uploads.mu.Unlock()
	out := make([]Upload, 0, len(list))
	for _, u := range list {
		u.mu.Lock()
		if !u.gone {
			out = append(out, u.status())
		}
		u.mu.Unlock()
	}
	slices.SortFunc(out, func(a, b Upload) int { return a.Started.Compare(b.Started) })
	return out
}

// UploadChunk writes one chunk of file number index, which must start at
// offset, where the file's data ends (a *WrongOffsetError says where that
// is otherwise). n is the chunk's length; r gives exactly that many bytes.
// It returns how much of the file has arrived.
func (s *Service) UploadChunk(id string, index int, offset, n int64, r io.Reader) (int64, error) {
	u := s.findUpload(id)
	if u == nil {
		return 0, ErrNoSuchUpload
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.gone {
		return 0, ErrNoSuchUpload
	}
	if index < 0 || index >= len(u.Files) {
		return 0, ErrNoSuchUploadFile
	}
	if n < 0 || n > ChunkSize {
		return 0, ErrChunkTooBig
	}
	f := u.Files[index]
	have := u.received(index)
	if offset != have {
		return have, &WrongOffsetError{Want: have}
	}
	if offset+n > f.Size {
		return have, ErrChunkPastEnd
	}
	p := u.dataPath(index)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // a download folder other apps may read
		return have, err
	}
	out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o644) //nolint:gosec // inside the upload's staging folder
	if err != nil {
		return have, err
	}
	written, err := writeAt(out, r, offset, n)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		// Only whole chunks count: cut back what part of one arrived, so
		// the next try starts where this one did.
		_ = os.Truncate(p, offset)
		if written < n && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			err = fmt.Errorf("%w: it was cut short (%d of %d bytes)", ErrBadChunk, written, n)
		}
		return offset, err
	}
	u.updated = s.now()
	return offset + n, nil
}

// writeAt copies exactly n bytes from r to f at offset, synced to the disk
// (an upload that resumes after a power cut must find only what was
// really written).
func writeAt(f *os.File, r io.Reader, offset, n int64) (int64, error) {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	written, err := io.CopyN(f, r, n)
	if err != nil {
		return written, err
	}
	// More than said is an error too: the chunk wasn't what it claimed.
	var one [1]byte
	if m, _ := r.Read(one[:]); m > 0 {
		return written, fmt.Errorf("%w: it's longer than its length says", ErrBadChunk)
	}
	return written, f.Sync()
}

// CancelUpload stops an upload and deletes everything it had sent.
func (s *Service) CancelUpload(id string) error {
	u := s.findUpload(id)
	if u == nil {
		return ErrNoSuchUpload
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.gone {
		return ErrNoSuchUpload
	}
	s.dropUpload(u, "cancelled")
	return nil
}

// finishUpload moves a whole upload's files into place and returns where
// they now are. The name is checked again: something may have taken it
// since the upload started.
func (s *Service) finishUpload(id string) (string, error) {
	u := s.findUpload(id)
	if u == nil {
		return "", ErrNoSuchUpload
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.gone {
		return "", ErrNoSuchUpload
	}
	if !u.complete() {
		return "", ErrUploadIncomplete
	}
	final := filepath.Join(u.Folder, u.Name)
	if _, err := os.Lstat(final); err == nil {
		return "", fieldErr("upload", "Something called "+u.Name+" has appeared in "+u.Folder+" since the upload started. Move or rename it, then try again.")
	}
	if err := os.Rename(filepath.Join(u.staging, stagingData, u.Name), final); err != nil {
		return "", fmt.Errorf("couldn't move the upload into %s: %w", u.Folder, err)
	}
	s.dropUpload(u, "finished")
	return final, nil
}

// dropUpload deletes an upload's staging folder and forgets it; u.mu is
// held.
func (s *Service) dropUpload(u *upload, why string) {
	u.gone = true
	if err := os.RemoveAll(u.staging); err != nil {
		s.logger.Warn("can't delete an upload's folder", "folder", u.staging, "error", err)
	}
	s.uploads.mu.Lock()
	delete(s.uploads.byID, u.ID)
	s.uploads.mu.Unlock()
	s.logger.Info("upload "+why, "name", u.Name)
}

// expireUploads deletes uploads with nothing new for UploadExpiry.
func (s *Service) expireUploads() {
	s.loadUploads()
	s.uploads.mu.Lock()
	list := make([]*upload, 0, len(s.uploads.byID))
	for _, u := range s.uploads.byID {
		list = append(list, u)
	}
	s.uploads.mu.Unlock()
	for _, u := range list {
		u.mu.Lock()
		if !u.gone && s.now().Sub(u.updated) > UploadExpiry {
			s.dropUpload(u, "expired after a day with nothing new")
		}
		u.mu.Unlock()
	}
}

func (s *Service) findUpload(id string) *upload {
	s.loadUploads()
	s.uploads.mu.Lock()
	defer s.uploads.mu.Unlock()
	return s.uploads.byID[id]
}

// loadUploads finds the uploads left by an earlier run, once: a staging
// folder in the default download folder or a category's. One whose list of
// files can't be read is deleted (it can't be carried on).
func (s *Service) loadUploads() {
	s.uploads.mu.Lock()
	if s.uploads.loaded {
		s.uploads.mu.Unlock()
		return
	}
	s.uploads.loaded = true
	if s.uploads.byID == nil {
		s.uploads.byID = map[string]*upload{}
	}
	s.uploads.mu.Unlock()

	d := s.settings.Downloads()
	def := s.DefaultFolder(d)
	folders := []string{def}
	for _, c := range d.Categories {
		folders = append(folders, d.CategoryFolder(c.Name, def))
	}
	seen := map[string]bool{}
	for _, folder := range folders {
		folder = filepath.Clean(folder)
		if seen[folder] {
			continue
		}
		seen[folder] = true
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), stagingPrefix) {
				continue
			}
			staging := filepath.Join(folder, e.Name())
			u, err := readUpload(staging, folder)
			if err != nil {
				s.logger.Warn("deleting an upload that can't be carried on", "folder", staging, "error", err)
				_ = os.RemoveAll(staging)
				continue
			}
			s.uploads.mu.Lock()
			s.uploads.byID[u.ID] = u
			s.uploads.mu.Unlock()
		}
	}
}

// readUpload reads an upload's list of files back from its staging folder.
// Its last news is the latest modified time in it.
func readUpload(staging, folder string) (*upload, error) {
	b, err := os.ReadFile(filepath.Join(staging, manifestName)) //nolint:gosec // a staging folder Umbra made
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if stagingPrefix+m.ID != filepath.Base(staging) || filepath.Clean(m.Folder) != folder {
		return nil, errors.New("its list of files belongs elsewhere")
	}
	if name, msg := checkUploadFiles(m.Files); msg != "" || name != m.Name {
		return nil, errors.New("its list of files is damaged")
	}
	u := &upload{manifest: m, staging: staging}
	_ = filepath.WalkDir(staging, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a file that can't be read just doesn't count
		}
		if fi, err := d.Info(); err == nil && fi.ModTime().After(u.updated) {
			u.updated = fi.ModTime()
		}
		return nil
	})
	return u, nil
}

func (u *upload) dataPath(i int) string {
	return filepath.Join(append([]string{u.staging, stagingData}, strings.Split(u.Files[i].Path, "/")...)...)
}

// received is how much of file i is on disk (never more than its size).
func (u *upload) received(i int) int64 {
	st, err := os.Stat(u.dataPath(i))
	if err != nil || !st.Mode().IsRegular() {
		return 0
	}
	return min(st.Size(), u.Files[i].Size)
}

func (u *upload) complete() bool {
	for i, f := range u.Files {
		st, err := os.Stat(u.dataPath(i))
		if err != nil || !st.Mode().IsRegular() || st.Size() != f.Size {
			return false
		}
	}
	return true
}

// status is the upload as the dialog shows it; u.mu is held (or u is new).
func (u *upload) status() Upload {
	out := Upload{
		ID: u.ID, Name: u.Name, Category: u.Category, Folder: u.Folder, Path: filepath.Join(u.Folder, u.Name),
		Started: u.Started, Updated: u.updated, Complete: true,
	}
	for i, f := range u.Files {
		r := u.received(i)
		out.Files = append(out.Files, UploadFileStatus{Path: f.Path, Size: f.Size, Received: r})
		out.Size += f.Size
		out.Received += r
		if r != f.Size {
			out.Complete = false
		}
	}
	return out
}

// checkUploadFiles checks an upload's list of files and says the torrent's
// name (the first part every path shares), or what's wrong, in words.
func checkUploadFiles(files []UploadFile) (name, problem string) {
	if len(files) == 0 {
		return "", "Choose at least one file."
	}
	if len(files) > maxUploadFiles {
		return "", fmt.Sprintf("An upload is at most %d files.", maxUploadFiles)
	}
	seen := make(map[string]bool, len(files))
	folder := false
	for i, f := range files {
		parts := strings.Split(f.Path, "/")
		for _, p := range parts {
			if p == "" || p == "." || p == ".." || len(p) > 255 || !utf8.ValidString(p) || strings.ContainsAny(p, "\\\x00") {
				return "", fmt.Sprintf("%q isn't a file name Umbra can use.", f.Path)
			}
			if hidden(p) {
				return "", fmt.Sprintf("%s is hidden (its name starts with a dot): leave hidden files out.", f.Path)
			}
		}
		if f.Size < 0 {
			return "", fmt.Sprintf("%s has a size below zero.", f.Path)
		}
		if i == 0 {
			name, folder = parts[0], len(parts) > 1
		}
		switch {
		case parts[0] != name:
			return "", "Every file must be in the same folder (" + name + "), or send one file alone."
		case folder != (len(parts) > 1):
			return "", "Send one file alone, or everything inside one folder."
		}
		key := strings.ToLower(f.Path) // two names that differ only in case are one file on many disks
		if seen[key] {
			return "", f.Path + " is in the list twice."
		}
		seen[key] = true
	}
	if !folder && len(files) > 1 {
		return "", "Send one file alone, or everything inside one folder."
	}
	// A file can't also be a folder ("a/b" and "a/b/c").
	for _, f := range files {
		for dir := filepath.Dir(f.Path); dir != "." && dir != "/"; dir = filepath.Dir(dir) {
			if seen[strings.ToLower(filepath.ToSlash(dir))] {
				return "", dir + " is both a file and a folder."
			}
		}
	}
	return name, ""
}

// gb writes a size for a message, in GB to one place (1024s, as the UI).
func gb(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/(1<<30)) }

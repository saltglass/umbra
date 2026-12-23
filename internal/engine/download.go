package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Downloading a torrent's files to the person's own computer (M10,
// docs/m10-plan.md). The engine only says which file on disk, and whether
// it may be handed out; the API reads and sends it. Only a torrent's own
// files, found by their number in the torrent, never by a path from the
// request; only complete ones; never through a link leading out of the
// torrent's folder.

// DownloadFile is one file to hand out.
type DownloadFile struct {
	// Torrent is the torrent's name, as the list shows it (for the log).
	Torrent string
	// Index is its place in the torrent's file order.
	Index int
	// Name is its name in the torrent, "/"-separated, the torrent's own
	// folder first for a torrent of several files ("Album/01.flac").
	Name string
	// Path is where it is on disk.
	Path    string
	Size    int64
	ModTime time.Time
}

// Download is a whole torrent to hand out: its wanted files.
type Download struct {
	// Name is the torrent's name (its folder, or its one file).
	Name string
	// Single: the torrent is one file, handed out as itself (not a zip).
	Single bool
	Files  []DownloadFile
}

// ErrNotComplete is a file, or a torrent, not all downloaded and checked.
var ErrNotComplete = errors.New("not finished yet: only complete files can be downloaded")

// FileForDownload is one complete file of a torrent.
func (e *Engine) FileForDownload(hash string, index int) (DownloadFile, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.downloadableLocked(hash)
	if err != nil {
		return DownloadFile{}, err
	}
	names := fileList(en.info)
	if index < 0 || index >= len(names) {
		return DownloadFile{}, fmt.Errorf("%w: file %d", ErrNoSuchFile, index)
	}
	if !e.fileCompleteLocked(en, index) {
		return DownloadFile{}, fmt.Errorf("%s is %w", names[index].Name, ErrNotComplete)
	}
	f, err := downloadFile(en.rec.SavePath, index, names[index])
	f.Torrent = en.rec.Name
	return f, err
}

// TorrentForDownload is every wanted file of a torrent, once each is
// complete. Skipped files are left out.
func (e *Engine) TorrentForDownload(hash string) (Download, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.downloadableLocked(hash)
	if err != nil {
		return Download{}, err
	}
	names := fileList(en.info)
	d := Download{Name: en.info.BestName(), Single: len(en.info.Files) == 0}
	for i, f := range names {
		if en.rec.priority(i) == PrioritySkip {
			continue
		}
		if !e.fileCompleteLocked(en, i) {
			return Download{}, fmt.Errorf("the torrent is %w", ErrNotComplete)
		}
		df, err := downloadFile(en.rec.SavePath, i, f)
		if err != nil {
			return Download{}, err
		}
		df.Torrent = en.rec.Name
		d.Files = append(d.Files, df)
	}
	if len(d.Files) == 0 {
		return Download{}, errors.New("every file of this torrent is skipped: there's nothing to download")
	}
	return d, nil
}

// Location is where a torrent is on disk, for showing it in the computer's
// file manager (the desktop apps): its folder or its one file, or with
// index, that file of it. It needn't be complete, only there. The path is
// the torrent's own, never one from the request.
func (e *Engine) Location(hash string, index *int) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.downloadableLocked(hash)
	if err != nil {
		return "", err
	}
	name := en.info.BestName()
	if index != nil {
		names := fileList(en.info)
		if *index < 0 || *index >= len(names) {
			return "", fmt.Errorf("%w: file %d", ErrNoSuchFile, *index)
		}
		name = names[*index].Name
	}
	p, ok := inside(en.rec.SavePath, name)
	if !ok {
		return "", fmt.Errorf("%s isn't inside the torrent's folder", name)
	}
	if _, err := os.Lstat(p); err != nil {
		return "", missingFile(name, err)
	}
	return p, nil
}

// ErrNoSuchFile is a file number the torrent doesn't have.
var ErrNoSuchFile = errors.New("the torrent has no such file")

// downloadableLocked finds a torrent whose files can be handed out now.
func (e *Engine) downloadableLocked(hash string) (*entry, error) {
	ens, err := e.find([]string{hash})
	if err != nil {
		return nil, err
	}
	en := ens[0]
	switch {
	case en.rec.Pending:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, hash)
	case en.info == nil:
		return nil, ErrNoDetails
	case en.busy != "":
		return nil, fmt.Errorf("its files are %s; try again when that's done", en.busy)
	case en.verifying:
		return nil, errors.New("its files are being checked; try again when that's done")
	case en.missing:
		return nil, errors.New("its files are missing from the disk")
	}
	return en, nil
}

// fileCompleteLocked: every piece the file lies in is checked good.
func (e *Engine) fileCompleteLocked(en *entry, index int) bool {
	s := fileSpans(en.info)[index]
	if s.length == 0 {
		return true
	}
	return s.completed(en.info, e.pieceCompleteFunc(en)) == s.length
}

// downloadFile finds a torrent's file on disk, and refuses one outside the
// torrent's folder (a name with "..", or a link, at any level, leading out of
// it) or that isn't a plain file of the size the torrent says.
func downloadFile(folder string, index int, f fileInfo) (DownloadFile, error) {
	refuse := fmt.Errorf("%s can't be downloaded: it isn't a plain file inside the torrent's folder", f.Name)
	p, ok := inside(folder, f.Name)
	if !ok {
		return DownloadFile{}, refuse
	}
	realFolder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return DownloadFile{}, missingFile(f.Name, err)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return DownloadFile{}, missingFile(f.Name, err)
	}
	if rel, err := filepath.Rel(realFolder, real); err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return DownloadFile{}, refuse
	}
	st, err := os.Lstat(real)
	if err != nil {
		return DownloadFile{}, missingFile(f.Name, err)
	}
	if !st.Mode().IsRegular() {
		return DownloadFile{}, refuse
	}
	if st.Size() != f.Size {
		return DownloadFile{}, fmt.Errorf("%s isn't the size the torrent says (%d bytes, not %d); recheck the torrent", f.Name, st.Size(), f.Size)
	}
	return DownloadFile{Index: index, Name: f.Name, Path: real, Size: f.Size, ModTime: st.ModTime()}, nil
}

func missingFile(name string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s is missing from the disk", name)
	}
	return fmt.Errorf("%s can't be read: %w", name, err)
}

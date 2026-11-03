package torrents

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The watch folder (Settings → Downloads): any .torrent file put there is
// added and started, as the Add dialog would with its category's folder.
// So is a .magnet file, a text file holding a magnet link (Sonarr's and
// Radarr's "Torrent Blackhole" write these). A file in a subfolder named
// after a category gets that category; other subfolders are left alone.
//
// Once added, a file is renamed "….added"; one that can't be added (not a
// torrent, already added) "….failed", and the reason goes to the log.
// Nothing is deleted, and nothing is added twice.
//
// The folder is looked at every few seconds rather than watched for
// changes: file-change events don't work on network folders (NFS, SMB),
// where a watch folder often is. A file is only read once its size and
// time have stayed the same from one look to the next, so a file still
// being written (or copied over the network) is left until it's whole.

// watchEvery is how often the watch folder is looked at.
const watchEvery = 5 * time.Second

// Biggest files read from the watch folder: a .torrent's is a few MB at
// most (as the API's limit), a magnet link's a few KB.
const (
	maxTorrentFile = 16 << 20
	maxMagnetFile  = 64 << 10
)

// watchState is what the watch folder looked like last time.
type watchState struct {
	root string
	// seen is each candidate file's size and time at the last look.
	seen map[string]fileStamp
	// done are files dealt with whose renaming failed (a read-only
	// folder): not added again while they stay as they were.
	done map[string]fileStamp
}

type fileStamp struct {
	size int64
	mod  time.Time
}

// watch looks at the watch folder until ctx ends.
func (s *Service) watch(ctx context.Context) {
	st := &watchState{}
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.watchOnce(st)
		}
	}
}

// watchOnce looks at the watch folder once and adds what's ready.
func (s *Service) watchOnce(st *watchState) {
	d := s.settings.Downloads()
	if d.WatchFolder != st.root {
		*st = watchState{root: d.WatchFolder, seen: map[string]fileStamp{}, done: map[string]fileStamp{}}
	}
	if st.root == "" {
		return
	}
	if _, err := s.Engine(); err != nil {
		return // added once the engine runs again; the files wait
	}
	folders := map[string]string{st.root: ""} // folder → category
	for _, c := range d.Categories {
		folders[filepath.Join(st.root, c.Name)] = c.Name
	}
	present := map[string]bool{}
	for folder, category := range folders {
		entries, err := os.ReadDir(folder)
		if err != nil {
			if folder == st.root && !errors.Is(err, os.ErrNotExist) {
				s.logger.Warn("can't look in the watch folder", "folder", folder, "error", err)
			}
			continue
		}
		for _, en := range entries {
			name := en.Name()
			kind := strings.ToLower(filepath.Ext(name))
			if !en.Type().IsRegular() || strings.HasPrefix(name, ".") || (kind != ".torrent" && kind != ".magnet") {
				continue
			}
			p := filepath.Join(folder, name)
			info, err := en.Info()
			if err != nil {
				continue
			}
			now := fileStamp{size: info.Size(), mod: info.ModTime()}
			present[p] = true
			if st.done[p] == now {
				continue
			}
			was, ok := st.seen[p]
			st.seen[p] = now
			if !ok || was != now || now.size == 0 {
				continue // new, or still being written: next time
			}
			s.addWatched(st, p, kind, category, now)
		}
	}
	for p := range st.seen {
		if !present[p] {
			delete(st.seen, p)
		}
	}
	for p := range st.done {
		if !present[p] {
			delete(st.done, p)
		}
	}
}

// addWatched adds one file from the watch folder and renames it to say
// how that went.
func (s *Service) addWatched(st *watchState, path, kind, category string, stamp fileStamp) {
	req := AddRequest{Category: category}
	err := readWatched(path, kind, &req)
	hash, already := "", false
	if err == nil {
		hash, already, err = s.Add(req)
	}
	if err == nil && already {
		err = errors.New("this torrent is already added")
	}
	mark := ".added"
	if err != nil {
		mark = ".failed"
		s.logger.Warn("a file in the watch folder couldn't be added", "file", path, "error", err)
	} else {
		s.logger.Info("added from the watch folder", "file", path, "hash", hash, "category", category)
	}
	delete(st.seen, path)
	if rerr := os.Rename(path, path+mark); rerr != nil {
		s.logger.Warn("couldn't rename a file in the watch folder; it won't be added again while Umbra runs", "file", path, "error", rerr)
		st.done[path] = stamp
	}
}

// readWatched reads a .torrent or .magnet file into req.
func readWatched(path, kind string, req *AddRequest) error {
	limit := int64(maxTorrentFile)
	if kind == ".magnet" {
		limit = maxMagnetFile
	}
	f, err := os.Open(path) //nolint:gosec // a file in the folder the person chose to have read
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > limit {
		return errors.New("the file is too big to be a " + kind + " file")
	}
	if kind == ".torrent" {
		req.Torrent = b
		return nil
	}
	link := strings.TrimSpace(string(b))
	if !strings.HasPrefix(strings.ToLower(link), "magnet:") {
		return errors.New("a .magnet file holds a magnet link (magnet:?xt=…), and this one doesn't")
	}
	req.Magnet = link
	return nil
}

package torrents

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// FolderListing is what's in a folder, for choosing what to share.
type FolderListing struct {
	// Path is the folder listed; empty for the list of folders that can be
	// shared from.
	Path string
	// Parent is the folder above, while it can still be listed; empty at
	// the top (the list of folders).
	Parent  string
	Entries []FolderEntry
}

// FolderEntry is one folder or file in a listing.
type FolderEntry struct {
	// Name is its name, or at the top the folder's label ("Downloads", or a
	// category's name).
	Name   string
	Path   string
	Folder bool
	Size   int64
}

// ListFolder lists a folder that can be shared from (see shareRoots) or one
// inside it; "" lists those folders. Hidden entries and links are left out:
// they can't be shared.
func (s *Service) ListFolder(path string) (FolderListing, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return FolderListing{Entries: s.topFolders()}, nil
	}
	if !filepath.IsAbs(path) {
		return FolderListing{}, fieldErr("path", "Choose a folder (a full path).")
	}
	path = filepath.Clean(path)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return FolderListing{}, fieldErr("path", "There's no folder at "+path+".")
	}
	roots := s.shareRoots()
	isRoot := slices.Contains(roots, real)
	if !isRoot && !insideRoots(real, roots) {
		return FolderListing{}, fieldErr("path", "Only the download folder, the categories' folders and what's in them can be looked in.")
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return FolderListing{}, fieldErr("path", "Umbra can't look in "+path+": "+err.Error())
	}
	out := FolderListing{Path: path, Entries: []FolderEntry{}}
	if !isRoot {
		out.Parent = filepath.Dir(path)
	}
	for _, e := range entries {
		if hidden(e.Name()) || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		fe := FolderEntry{Name: e.Name(), Path: filepath.Join(path, e.Name()), Folder: e.IsDir()}
		if !e.IsDir() {
			if !e.Type().IsRegular() {
				continue
			}
			if fi, err := e.Info(); err == nil {
				fe.Size = fi.Size()
			}
		}
		out.Entries = append(out.Entries, fe)
	}
	slices.SortFunc(out.Entries, func(a, b FolderEntry) int {
		if a.Folder != b.Folder {
			if a.Folder {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// topFolders are the folders that can be shared from, named: the download
// folder, then each category with a folder of its own (categories sharing
// a folder share its line).
func (s *Service) topFolders() []FolderEntry {
	d := s.settings.Downloads()
	def := s.DefaultFolder(d)
	out := []FolderEntry{}
	add := func(label, folder string) {
		real, err := filepath.EvalSymlinks(folder)
		if err != nil {
			return // not there yet: nothing to share in it
		}
		for i, e := range out {
			if r, _ := filepath.EvalSymlinks(e.Path); r == real {
				if label != "Downloads" && !strings.Contains(e.Name, label) {
					out[i].Name += ", " + label
				}
				return
			}
		}
		out = append(out, FolderEntry{Name: label, Path: filepath.Clean(folder), Folder: true})
	}
	// The download folder is always there to look in, even before the first
	// torrent makes it.
	_ = os.MkdirAll(def, 0o755) //nolint:gosec // a download folder other apps may read
	add("Downloads", def)
	for _, c := range d.Categories {
		add(c.Name, d.CategoryFolder(c.Name, def))
	}
	return out
}

// PreviewSize says how a torrent of this many bytes would be cut into
// pieces, for an upload's summary before anything is sent.
func (s *Service) PreviewSize(size, pieceLength int64) (CreationPreview, error) {
	if size <= 0 {
		return CreationPreview{}, fieldErr("size", "There's nothing to share: every file is empty.")
	}
	pl, ok := choosePieceLength(pieceLength, size)
	if !ok {
		return CreationPreview{}, fieldErr("pieceLength", badPieceLength)
	}
	return CreationPreview{Size: size, PieceLength: pl, Pieces: pieces(size, pl)}, nil
}

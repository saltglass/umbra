package torrents

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/validation"
)

// Creating torrents (M8, docs/m8-plan.md): a .torrent made from a file or
// folder in the download folder or a category's folder (or, for the app
// that started Umbra under UMBRA_SHARE_ANYWHERE, anywhere on the computer
// but Umbra's own data folder), then (by default) seeded from where it is. Umbra reads every file once to work out the
// piece hashes, in the background, one torrent at a time (the disk is the
// limit: two at once on a network share would each go at half speed).
// A finished torrent's .torrent is kept in memory until it's dismissed or
// Umbra restarts; one that seeds is in the engine like any other.

// Piece sizes a person may choose (Show advanced); 0 is Automatic.
const (
	minPieceLength  = 16 << 10
	maxPieceLength  = 64 << 20
	autoPieceLength = 16 << 20 // the most Automatic chooses
)

// CreateRequest is a torrent to make.
type CreateRequest struct {
	// Path is the file or folder to share: a full path inside the download
	// folder or a category's folder (not one of those folders itself).
	Path string
	// Anywhere says the caller is the app that started Umbra (the launch
	// token), so Path may be anywhere on the computer if ShareAnywhere is
	// on. It does nothing while ShareAnywhere is off.
	Anywhere bool
	// Upload, instead of Path, is a finished upload (upload.go): its files
	// are moved into place, and that's what's shared.
	Upload string
	// Trackers, in tiers (qBittorrent's blank line between tiers).
	Trackers [][]string
	// Private keeps the torrent off the DHT and peer exchange (BEP 27).
	Private bool
	Comment string
	// Source is a private tracker's tag (some ask for it); it changes the
	// info hash, which is what they want it for.
	Source string
	// PieceLength is in bytes, a power of two from 16 KiB to 64 MiB; 0 is
	// Automatic.
	PieceLength int64
	// Seed adds the finished torrent to the list, seeding from Path.
	Seed     bool
	Category string
	Tags     []string
}

// CreationState is how far a torrent being made has got.
type CreationState string

// The states a torrent being made goes through.
const (
	CreationQueued  CreationState = "queued"  // waiting for the one before it
	CreationReading CreationState = "reading" // working out the piece hashes
	CreationDone    CreationState = "done"
	CreationFailed  CreationState = "failed"
)

// Creation is one torrent being made, or made.
type Creation struct {
	ID    string
	Name  string
	Path  string
	State CreationState
	// Files, Size and Pieces describe what's being shared; Read is how
	// many bytes have been read so far.
	Files       int
	Size        int64
	Read        int64
	PieceLength int64
	Pieces      int
	Private     bool
	// Error says why it failed, or (once done) why it couldn't start
	// seeding.
	Error string
	// Hash is the torrent's info hash, once made.
	Hash string
	// Seeding says it was added to the list.
	Seeding bool
	Started time.Time
}

// CreationPreview is what a torrent would hold, for the dialog's summary
// ("12 files, 41.3 GB, 2,644 pieces of 16 MB").
type CreationPreview struct {
	Name        string
	Files       int
	Size        int64
	PieceLength int64
	Pieces      int
}

// Errors for the API to put in its own words.
var (
	ErrNoSuchCreation  = errors.New("there's no torrent being made with that id")
	ErrCreationNotDone = errors.New("the torrent isn't made yet")
)

// creator runs the torrents being made, one at a time.
type creator struct {
	mu      sync.Mutex
	jobs    []*creation
	running bool
	closed  bool
	idle    sync.WaitGroup // the worker, while it runs
}

type creation struct {
	Creation
	req    CreateRequest
	plan   *sharePlan
	read   atomic.Int64
	cancel context.CancelFunc
	ctx    context.Context
	// torrent is the .torrent file, once made.
	torrent []byte
}

func (c *creation) snapshot() Creation {
	out := c.Creation
	out.Read = c.read.Load()
	return out
}

// sharePlan is the files a torrent will hold, found under the lock-free
// part of Create, and how they were when found.
type sharePlan struct {
	// root is the file or folder shared, with links resolved (where it's
	// read from); folder is the folder it's in, as the person named it (the
	// torrent's save path).
	root, folder, name string
	single             bool
	files              []planFile
	size               int64
}

type planFile struct {
	rel   []string // inside root; empty for a single file
	stamp engine.FileStamp
}

// Preview says what a torrent made from path would hold, without reading
// the files. The path must be in the download folders.
func (s *Service) Preview(path string, pieceLength int64) (CreationPreview, error) {
	return s.PreviewFrom(path, pieceLength, false)
}

// PreviewFrom is Preview with anywhere as in CreateRequest.Anywhere: the
// caller is the app that started Umbra.
func (s *Service) PreviewFrom(path string, pieceLength int64, anywhere bool) (CreationPreview, error) {
	plan, err := s.planShareFrom(path, anywhere)
	if err != nil {
		return CreationPreview{}, err
	}
	pl, ok := choosePieceLength(pieceLength, plan.size)
	if !ok {
		return CreationPreview{}, fieldErr("pieceLength", badPieceLength)
	}
	return CreationPreview{Name: plan.name, Files: len(plan.files), Size: plan.size, PieceLength: pl, Pieces: pieces(plan.size, pl)}, nil
}

// Create checks a torrent to make and queues it. Problems with the input
// come back as validation.Errors at once; problems reading the files show
// as a failed Creation.
func (s *Service) Create(req CreateRequest) (Creation, error) {
	req.Comment, req.Source, req.Category = strings.TrimSpace(req.Comment), strings.TrimSpace(req.Source), strings.TrimSpace(req.Category)
	var errs validation.Errors
	tiers, terr := cleanTrackers(req.Trackers)
	if terr != "" {
		errs.Add("trackers", terr)
	}
	if len(req.Comment) > 2000 {
		errs.Add("comment", "Keep the comment under 2,000 characters.")
	}
	if len(req.Source) > 200 {
		errs.Add("source", "Keep the source under 200 characters.")
	}
	if req.Category != "" && !s.HasCategory(req.Category) {
		errs.Add("category", "There's no category called "+req.Category+". Add it in Settings → Downloads first.")
	}
	if req.Upload != "" && strings.TrimSpace(req.Path) != "" {
		errs.Add("path", "Share a path or an upload, not both.")
	}
	if err := errs.Err(); err != nil {
		return Creation{}, err
	}
	if req.Upload != "" {
		// Everything else is checked first: the move can't be undone.
		if pl, ok := choosePieceLength(req.PieceLength, 1); !ok || pl == 0 {
			return Creation{}, fieldErr("pieceLength", badPieceLength)
		}
		final, err := s.finishUpload(req.Upload)
		if err != nil {
			return Creation{}, err
		}
		req.Path = final
	}
	// An upload's files are always moved into the download folders, so
	// they never need the wider rule.
	plan, err := s.planShareFrom(req.Path, req.Anywhere && req.Upload == "")
	if err != nil {
		ve, ok := validation.As(err)
		if !ok {
			return Creation{}, err
		}
		for f, m := range ve {
			errs.Add(f, m)
		}
	}
	var pl int64
	if plan != nil {
		var ok bool
		if pl, ok = choosePieceLength(req.PieceLength, plan.size); !ok {
			errs.Add("pieceLength", badPieceLength)
		}
	}
	if err := errs.Err(); err != nil {
		return Creation{}, err
	}
	req.Trackers, req.Tags = tiers, CleanTags(req.Tags)

	ctx, cancel := context.WithCancel(context.Background())
	c := &creation{req: req, plan: plan, ctx: ctx, cancel: cancel, Creation: Creation{
		ID: newID(), Name: plan.name, Path: filepath.Join(plan.folder, plan.name), State: CreationQueued,
		Files: len(plan.files), Size: plan.size, PieceLength: pl, Pieces: pieces(plan.size, pl),
		Private: req.Private, Started: s.now(),
	}}
	cr := &s.creator
	cr.mu.Lock()
	defer cr.mu.Unlock()
	if cr.closed {
		cancel()
		return Creation{}, errors.New("the server is shutting down")
	}
	cr.jobs = append(cr.jobs, c)
	if !cr.running {
		cr.running = true
		cr.idle.Add(1)
		go s.runCreations()
	}
	return c.snapshot(), nil
}

// Creations lists the torrents being made and made, oldest first.
func (s *Service) Creations() []Creation {
	cr := &s.creator
	cr.mu.Lock()
	defer cr.mu.Unlock()
	out := make([]Creation, 0, len(cr.jobs))
	for _, c := range cr.jobs {
		out = append(out, c.snapshot())
	}
	return out
}

// CreationTorrent is a made torrent's .torrent file and its name.
func (s *Service) CreationTorrent(id string) (data []byte, name string, err error) {
	cr := &s.creator
	cr.mu.Lock()
	defer cr.mu.Unlock()
	c := cr.find(id)
	if c == nil {
		return nil, "", ErrNoSuchCreation
	}
	if c.torrent == nil {
		return nil, "", ErrCreationNotDone
	}
	return c.torrent, c.Name, nil
}

// RemoveCreation cancels a torrent being made (the reading stops within a
// moment, and nothing is left behind) or dismisses a made one. A torrent
// already seeding stays in the list.
func (s *Service) RemoveCreation(id string) error {
	cr := &s.creator
	cr.mu.Lock()
	defer cr.mu.Unlock()
	i := slices.IndexFunc(cr.jobs, func(c *creation) bool { return c.ID == id })
	if i < 0 {
		return ErrNoSuchCreation
	}
	cr.jobs[i].cancel()
	cr.jobs = slices.Delete(cr.jobs, i, i+1)
	return nil
}

// closeCreations cancels every torrent being made and waits for the
// reading to stop.
func (s *Service) closeCreations() {
	cr := &s.creator
	cr.mu.Lock()
	cr.closed = true
	for _, c := range cr.jobs {
		c.cancel()
	}
	cr.mu.Unlock()
	cr.idle.Wait()
}

func (cr *creator) find(id string) *creation {
	for _, c := range cr.jobs {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// runCreations makes the queued torrents one at a time, until none is left.
func (s *Service) runCreations() {
	cr := &s.creator
	defer cr.idle.Done()
	for {
		cr.mu.Lock()
		var c *creation
		for _, j := range cr.jobs {
			if j.State == CreationQueued && j.ctx.Err() == nil {
				c = j
				break
			}
		}
		if c == nil || cr.closed {
			cr.running = false
			cr.mu.Unlock()
			return
		}
		c.State = CreationReading
		cr.mu.Unlock()

		torrent, hash, err := build(c.ctx, c.plan, c.req, c.PieceLength, &c.read)
		var seedErr error
		seeding := false
		if err == nil && c.req.Seed && c.ctx.Err() == nil {
			stamps := make([]engine.FileStamp, len(c.plan.files))
			for i, f := range c.plan.files {
				stamps[i] = f.stamp
			}
			_, _, seedErr = s.Add(AddRequest{
				Torrent: torrent, Category: c.req.Category, Tags: c.req.Tags, SavePath: c.plan.folder, built: stamps,
			})
			seeding = seedErr == nil
		}

		cr.mu.Lock()
		switch {
		case c.ctx.Err() != nil:
			// Cancelled: already out of the list.
		case err != nil:
			c.State, c.Error = CreationFailed, err.Error()
			s.logger.Warn("couldn't make a torrent", "name", c.Name, "error", err)
		default:
			c.State, c.torrent, c.Hash, c.Seeding = CreationDone, torrent, hash, seeding
			if seedErr != nil {
				c.Error = "It's made, but couldn't start seeding: " + seedErr.Error()
			}
			s.logger.Info("torrent made", "name", c.Name, "hash", hash, "seeding", seeding)
		}
		cr.mu.Unlock()
	}
}

// build reads the files and makes the .torrent file, counting bytes read in
// read. It fails if a file changed while it was read (the hashes would be
// of something that's no longer there).
func build(ctx context.Context, plan *sharePlan, req CreateRequest, pieceLength int64, read *atomic.Int64) ([]byte, string, error) {
	info := metainfo.Info{Name: plan.name, PieceLength: pieceLength, Source: req.Source}
	if req.Private {
		priv := true
		info.Private = &priv
	}
	if plan.single {
		info.Length = plan.size
	} else {
		for _, f := range plan.files {
			info.Files = append(info.Files, metainfo.FileInfo{Path: f.rel, Length: f.stamp.Size})
		}
	}
	paths := make(map[string]string, len(plan.files))
	for _, f := range plan.files {
		paths[strings.Join(f.rel, "/")] = filepath.Join(append([]string{plan.root}, f.rel...)...)
	}
	err := info.GeneratePieces(func(fi metainfo.FileInfo) (io.ReadCloser, error) {
		p, ok := paths[strings.Join(fi.BestPath(), "/")]
		if !ok {
			return nil, errors.New("a file not in the plan") // can't happen: info is built from it
		}
		f, err := os.Open(p) //nolint:gosec // checked by planShare (the download folders, or anywhere but the data folder)
		if err != nil {
			return nil, err
		}
		return &countingReader{ctx: ctx, f: f, n: read}, nil
	})
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	if err != nil {
		return nil, "", fmt.Errorf("couldn't read the files: %w", err)
	}
	for _, f := range plan.files {
		p := plan.root
		if !plan.single {
			p = filepath.Join(append([]string{plan.root}, f.rel...)...)
		}
		st, err := os.Stat(p)
		if err != nil || st.Size() != f.stamp.Size || !st.ModTime().Equal(f.stamp.ModTime) {
			return nil, "", fmt.Errorf("%s changed while Umbra read it; try again once nothing is writing to it", f.stamp.Name)
		}
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		return nil, "", err
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes, Comment: req.Comment, CreatedBy: "Umbra", CreationDate: time.Now().Unix()}
	if len(req.Trackers) > 0 {
		mi.Announce = req.Trackers[0][0]
		if len(req.Trackers) > 1 || len(req.Trackers[0]) > 1 {
			mi.AnnounceList = req.Trackers
		}
	}
	var buf bytes.Buffer
	if err := mi.Write(&buf); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mi.HashInfoBytes().HexString(), nil
}

// countingReader counts what's read, and stops when the creation is
// cancelled.
type countingReader struct {
	ctx context.Context
	f   *os.File
	n   *atomic.Int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.f.Read(p)
	r.n.Add(int64(n))
	return n, err
}

func (r *countingReader) Close() error { return r.f.Close() }

// shareRoots are the folders whose contents may be shared: the download
// folder and each category's, with links resolved. The incomplete folder
// (half-downloaded files) and the watch folder aren't among them. The web
// UI can be public behind single sign-on, so a signed-in browser mustn't
// be able to read or share anything else Umbra can see.
func (s *Service) shareRoots() []string {
	d := s.settings.Downloads()
	def := s.DefaultFolder(d)
	var roots []string
	folders := []string{def}
	for _, c := range d.Categories {
		folders = append(folders, d.CategoryFolder(c.Name, def))
	}
	for _, f := range folders {
		real, err := filepath.EvalSymlinks(f)
		if err != nil {
			continue // not there (yet): nothing in it to share
		}
		if !slices.Contains(roots, real) {
			roots = append(roots, real)
		}
	}
	return roots
}

// insideRoots says p (with links resolved) is strictly inside one of the
// roots.
func insideRoots(p string, roots []string) bool {
	for _, r := range roots {
		rel, err := filepath.Rel(r, p)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// planShare checks a path may be shared and lists the files a torrent of it
// would hold: regular files only, not hidden ones (names starting with a
// dot, like .DS_Store and Mac's ._ files) and not links (never followed,
// so nothing outside the folders is reached through one).
//
// It holds every caller to the download folders; planShareFrom is the
// same with the wider rule for the app that started Umbra.
func (s *Service) planShare(path string) (*sharePlan, error) { return s.planShareFrom(path, false) }

// planShareFrom is planShare, where anywhere is the caller being the app
// that started Umbra. With that and ShareAnywhere on, a path outside the
// folders may be shared too, except Umbra's own data folder, anything in
// it, and any folder holding it. Every other rule applies to it the same.
func (s *Service) planShareFrom(path string, anywhere bool) (*sharePlan, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return nil, fieldErr("path", "Choose a file or folder (a full path).")
	}
	path = filepath.Clean(path)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, fieldErr("path", "There's nothing at "+path+".")
	}
	if filepath.Base(real) != filepath.Base(path) {
		return nil, fieldErr("path", path+" is a link: choose what it points to instead.")
	}
	if !insideRoots(real, s.shareRoots()) {
		if !anywhere || !s.shareAnywhere.Load() {
			return nil, fieldErr("path", "Only files and folders inside the download folder or a category's folder can be shared.")
		}
		if msg := s.outsideDataFolder(real); msg != "" {
			return nil, fieldErr("path", msg)
		}
	}
	if hidden(filepath.Base(real)) {
		return nil, fieldErr("path", "Hidden files and folders (names starting with a dot) can't be shared.")
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, fieldErr("path", "Umbra can't read "+path+": "+err.Error())
	}
	// Read from where it really is; seed from the folder as the person
	// named it (the same files), so the list shows the path they know.
	plan := &sharePlan{root: real, folder: filepath.Dir(path), name: filepath.Base(path)}
	switch {
	case st.Mode().IsRegular():
		plan.single = true
		plan.files = []planFile{{stamp: engine.FileStamp{Name: plan.name, Size: st.Size(), ModTime: st.ModTime()}}}
		plan.size = st.Size()
	case st.IsDir():
		err := filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == real {
				return nil
			}
			if hidden(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil // folders are walked; links and the like are left out
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(real, p)
			if err != nil {
				return err
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			plan.files = append(plan.files, planFile{rel: parts, stamp: engine.FileStamp{
				Name: plan.name + "/" + strings.Join(parts, "/"), Size: fi.Size(), ModTime: fi.ModTime(),
			}})
			plan.size += fi.Size()
			return nil
		})
		if err != nil {
			return nil, fieldErr("path", "Umbra can't read everything in "+path+": "+err.Error())
		}
		// The order a torrent's files are in (and anacrolix's builder's).
		slices.SortFunc(plan.files, func(a, b planFile) int {
			return strings.Compare(strings.Join(a.rel, "/"), strings.Join(b.rel, "/"))
		})
	default:
		return nil, fieldErr("path", path+" isn't a file or a folder.")
	}
	if len(plan.files) == 0 {
		return nil, fieldErr("path", "There are no files in this folder to share (hidden files are left out).")
	}
	if plan.size == 0 {
		return nil, fieldErr("path", "Every file here is empty: there's nothing to share.")
	}
	return plan, nil
}

// ShareAnywhere lets the app that started Umbra share a file or folder
// from anywhere on the computer, not only the download folders
// (UMBRA_SHARE_ANYWHERE, for the Mac app, where the person picks it with
// the system's file chooser). Only requests that say they come from that
// app (CreateRequest.Anywhere, set by the API for the launch token) get
// it; everyone else is still held to the folders. Umbra's own data folder
// stays out of reach either way.
func (s *Service) ShareAnywhere() { s.shareAnywhere.Store(true) }

// outsideDataFolder says why real (a path with links resolved) can't be
// shared because of Umbra's own data folder, or "" if it can. The data
// folder holds the database, the secret key and the engine's records, so
// neither it, nor anything in it, nor a folder holding it (the home folder
// on a Mac, or the disk's top) may be shared. Folders are compared as the
// same folder on disk, not by their spelling: a Mac's disk ignores capital
// letters, so two spellings can be the same place.
func (s *Service) outsideDataFolder(real string) string {
	data, err := os.Stat(s.dataDir)
	if err != nil {
		// Can't tell where it is: refuse rather than guess.
		return "Umbra can't check this isn't its own data folder, so it can't share it."
	}
	if within(real, data) {
		return "Umbra's own data folder (its database and keys) and what's in it can't be shared."
	}
	dataReal, err := filepath.EvalSymlinks(s.dataDir)
	if err != nil {
		return "Umbra can't check this isn't its own data folder, so it can't share it."
	}
	if dataAbs, err := filepath.Abs(dataReal); err != nil {
		return "Umbra can't check this isn't its own data folder, so it can't share it."
	} else if st, err := os.Stat(real); err == nil && st.IsDir() && within(dataAbs, st) {
		return "This folder holds Umbra's own data folder (its database and keys), so it can't be shared. Choose a folder inside it instead."
	}
	return ""
}

// within says p is the folder dir or somewhere inside it, by going up
// from p one folder at a time and asking the system whether each is dir.
func within(p string, dir os.FileInfo) bool {
	for {
		if st, err := os.Stat(p); err == nil && os.SameFile(st, dir) {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

// fieldErr is a problem with one field of the input.
func fieldErr(field, message string) error { return validation.Errors{field: message} }

func hidden(name string) bool { return strings.HasPrefix(name, ".") }

// badPieceLength is what's wrong with a piece size choosePieceLength refuses.
const badPieceLength = "The piece size is a power of two from 16 KB to 64 MB, or Automatic."

// choosePieceLength checks a chosen piece size, or works one out (0); false
// means the chosen one isn't allowed.
func choosePieceLength(chosen, size int64) (int64, bool) {
	if chosen == 0 {
		return min(metainfo.ChoosePieceLength(size), autoPieceLength), true
	}
	if chosen < minPieceLength || chosen > maxPieceLength || chosen&(chosen-1) != 0 {
		return 0, false
	}
	return chosen, true
}

func pieces(size, pieceLength int64) int {
	if pieceLength <= 0 {
		return 0
	}
	return int((size + pieceLength - 1) / pieceLength)
}

// cleanTrackers drops blank lines and tiers, and checks every address is a
// tracker's (http, https or udp). The second result is a problem, in words.
func cleanTrackers(tiers [][]string) ([][]string, string) {
	var out [][]string
	for _, tier := range tiers {
		var t []string
		for _, a := range tier {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			u, err := url.Parse(a)
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "udp") {
				return nil, a + " isn't a tracker's address (they start with http://, https:// or udp://)."
			}
			if !slices.Contains(t, a) {
				t = append(t, a)
			}
		}
		if len(t) > 0 {
			out = append(out, t)
		}
	}
	return out, ""
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

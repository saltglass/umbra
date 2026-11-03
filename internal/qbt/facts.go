package qbt

import (
	"bytes"
	"sync"

	"github.com/anacrolix/torrent/metainfo"

	"github.com/saltglass/umbra/internal/engine"
)

// facts are what a torrent's .torrent file says, which never changes:
// read once per torrent, since the torrent list asks for them every few
// seconds.
type facts struct {
	pieceSize    int64
	pieces       int
	comment      string
	createdBy    string
	creationDate int64 // unix seconds, -1 when the file doesn't say
	private      bool
	multiFile    bool
	// fileStart is each file's first byte within the torrent.
	fileStart []int64
}

// factCache keeps facts by hash. A torrent still fetching its details
// has none yet and is asked again later.
type factCache struct {
	mu sync.Mutex
	m  map[string]*facts
}

func newFactCache() *factCache { return &factCache{m: map[string]*facts{}} }

// get returns hash's facts, or nil while the engine doesn't have its
// details.
func (c *factCache) get(e *engine.Engine, hash string) *facts {
	c.mu.Lock()
	f, ok := c.m[hash]
	c.mu.Unlock()
	if ok {
		return f
	}
	src, err := e.Source(hash)
	if err != nil || len(src.Torrent) == 0 {
		return nil
	}
	mi, err := metainfo.Load(bytes.NewReader(src.Torrent))
	if err != nil {
		return nil
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return nil
	}
	f = &facts{
		pieceSize: info.PieceLength, pieces: info.NumPieces(),
		comment: mi.Comment, createdBy: mi.CreatedBy, creationDate: -1,
		private: info.Private != nil && *info.Private, multiFile: len(info.Files) > 0,
	}
	if mi.CreationDate > 0 {
		f.creationDate = mi.CreationDate
	}
	var at int64
	for _, file := range info.UpvertedFiles() {
		f.fileStart = append(f.fileStart, at)
		at += file.Length
	}
	c.mu.Lock()
	if len(c.m) > 100000 { // torrents come and go; never let it grow without end
		c.m = map[string]*facts{}
	}
	c.m[hash] = f
	c.mu.Unlock()
	return f
}

// pieceRange is the first and last piece a file of size bytes at index
// touches, as torrents/files gives it.
func (f *facts) pieceRange(index int, size int64) [2]int {
	if f == nil || f.pieceSize == 0 || index >= len(f.fileStart) {
		return [2]int{0, 0}
	}
	start := f.fileStart[index]
	end := start + max(size-1, 0)
	return [2]int{int(start / f.pieceSize), int(end / f.pieceSize)}
}

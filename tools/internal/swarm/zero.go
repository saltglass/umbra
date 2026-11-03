package swarm

import (
	"crypto/sha1" //nolint:gosec // BitTorrent v1 pieces are hashed with SHA-1 by definition
	"strings"
	"sync"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Sizes.
const (
	KB = int64(1) << 10
	MB = KB << 10
	GB = MB << 10
)

// File is one file in a made-up torrent. A torrent of one File with an
// empty Path is a single-file torrent named after the torrent.
type File struct {
	Path string // "/"-separated, inside the torrent's folder
	Size int64
}

// Zero describes a made-up torrent whose contents are all zeros, so the
// same description always gives the same torrent (and info hash) and
// nothing has to be stored to seed it.
type Zero struct {
	Name    string
	Files   []File
	Private bool
	// Source goes in the info's "source" field, as private trackers do:
	// the same files with another Source are another torrent (another info
	// hash), which is how one release appears on two trackers.
	Source string
}

// MetaInfo builds the torrent's .torrent, announcing to announce.
func (z Zero) MetaInfo(announce string) *metainfo.MetaInfo {
	var total int64
	for _, f := range z.Files {
		total += f.Size
	}
	pl := PieceLength(total)
	info := metainfo.Info{Name: z.Name, PieceLength: pl, Source: z.Source}
	if z.Private {
		info.Private = new(bool)
		*info.Private = true
	}
	if len(z.Files) == 1 && z.Files[0].Path == "" {
		info.Length = total
	} else {
		for _, f := range z.Files {
			info.Files = append(info.Files, metainfo.FileInfo{Length: f.Size, Path: strings.Split(f.Path, "/")})
		}
	}
	n := (total + pl - 1) / pl
	info.Pieces = make([]byte, 0, n*sha1.Size)
	for p := range n {
		info.Pieces = append(info.Pieces, zeroHash(min(pl, total-p*pl))...)
	}
	return &metainfo.MetaInfo{InfoBytes: bencode.MustMarshal(info), Announce: announce, CreatedBy: "umbra dev"}
}

// PieceLength is what a torrent maker would pick for a torrent of total
// bytes.
func PieceLength(total int64) int64 {
	switch {
	case total < 512*MB:
		return 256 * KB
	case total < 2*GB:
		return MB
	case total < 8*GB:
		return 4 * MB
	default:
		return 8 * MB
	}
}

// zeroHashes keeps the SHA-1 of a piece of zeros by its length.
var (
	zeroHashesMu sync.Mutex
	zeroHashes   = map[int64][]byte{}
)

func zeroHash(n int64) []byte {
	zeroHashesMu.Lock()
	defer zeroHashesMu.Unlock()
	if h, ok := zeroHashes[n]; ok {
		return h
	}
	sum := sha1.Sum(make([]byte, n)) //nolint:gosec // see import
	zeroHashes[n] = sum[:]
	return sum[:]
}

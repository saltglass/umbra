package engine

// State is what a torrent is doing right now, in the engine's terms. The
// API turns these into the list's Status words (api/openapi.yaml
// TorrentState).
type State string

// The states.
const (
	// StateDownloading: fetching data from peers.
	StateDownloading State = "downloading"
	// StateStalled: wants data, but no peer is sending any.
	StateStalled State = "stalled"
	// StateMetadata: getting the torrent's details (a magnet link has none yet).
	StateMetadata State = "metadata"
	// StateQueued: waiting in the queue for its turn to download.
	StateQueued State = "queued"
	// StatePaused: stopped by someone before it finished.
	StatePaused State = "paused"
	// StateChecking: checking or preparing its files.
	StateChecking State = "checking"
	// StateMoving: its files are being moved to another folder.
	StateMoving State = "moving"
	// StateSeeding: finished and sharing (or waiting its turn to share).
	StateSeeding State = "seeding"
	// StateSeedingStalled: finished, but nobody wants it right now.
	StateSeedingStalled State = "seeding-stalled"
	// StateSeedingPaused: finished and stopped.
	StateSeedingPaused State = "seeding-paused"
	// StateError: something is wrong with it; the status says what.
	StateError State = "error"
	// StateMissingFiles: its files aren't on disk any more.
	StateMissingFiles State = "missing-files"
)

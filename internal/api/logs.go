package api

import (
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/api/gen"
	"github.com/saltglass/umbra/internal/events"
	"github.com/saltglass/umbra/internal/logs"
	"github.com/saltglass/umbra/internal/validation"
)

// System → Logs: the buffer of recent lines (internal/logs).

const (
	defaultLogLimit = 500
	logEvent        = "log"
)

// GetLogs gives a page of recent lines.
func (h *Handlers) GetLogs(w http.ResponseWriter, r *http.Request, params gen.GetLogsParams) {
	q, ok := h.logQuery(w, r, params.Levels, params.Torrent, params.Q)
	if !ok {
		return
	}
	q.Before = uint64(max(deref(params.Before), 0))
	q.Limit = defaultLogLimit
	if n := deref(params.Limit); n > 0 {
		q.Limit = min(n, logs.Size)
	}
	p := h.Logs.Find(q)
	out := gen.LogPage{Entries: make([]gen.LogEntry, 0, len(p.Entries)), More: p.More, Torrents: p.Torrents}
	if out.Torrents == nil {
		out.Torrents = []string{}
	}
	for _, e := range p.Entries {
		out.Entries = append(out.Entries, toLogEntry(e))
	}
	out.Counts.Info, out.Counts.Warning, out.Counts.Error = p.Counts[slog.LevelInfo], p.Counts[slog.LevelWarn], p.Counts[slog.LevelError]
	writeJSON(w, http.StatusOK, out)
}

// GetLogStream sends lines as they are written, after the kept ones newer
// than `after`.
func (h *Handlers) GetLogStream(w http.ResponseWriter, r *http.Request, params gen.GetLogStreamParams) {
	ch, stop := h.Logs.Subscribe()
	defer stop()
	var first []events.Event
	last := uint64(0)
	if after := deref(params.After); after > 0 {
		for _, e := range h.Logs.Find(logs.Query{After: uint64(after)}).Entries {
			first = append(first, events.Event{Type: logEvent, Data: toLogEntry(e)})
			last = e.Seq
		}
	}
	events.Stream(w, r, first, ch, func(e logs.Entry) (events.Event, bool) {
		// A line written after subscribing may have been found by Find
		// too: it was sent already.
		return events.Event{Type: logEvent, Data: toLogEntry(e)}, e.Seq > last
	})
}

// DownloadLogs gives the kept lines that match as a text file.
func (h *Handlers) DownloadLogs(w http.ResponseWriter, r *http.Request, params gen.DownloadLogsParams) {
	q, ok := h.logQuery(w, r, params.Levels, params.Torrent, params.Q)
	if !ok {
		return
	}
	var b strings.Builder
	for _, e := range h.Logs.Find(q).Entries {
		le := toLogEntry(e)
		fmt.Fprintf(&b, "%s %-7s [%s] %s", le.Time.UTC().Format(time.RFC3339), strings.ToUpper(string(le.Level)), le.Source, le.Message)
		for _, a := range le.Attrs {
			fmt.Fprintf(&b, " %s=%s", a.Key, a.Value)
		}
		b.WriteString("\n")
	}
	name := "umbra-log-" + time.Now().Format("2006-01-02") + ".txt"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write([]byte(b.String()))
}

// logQuery reads the filters the list and the download share.
func (h *Handlers) logQuery(w http.ResponseWriter, r *http.Request, levels, torrent, text *string) (logs.Query, bool) {
	q := logs.Query{Torrent: strings.TrimSpace(deref(torrent)), Text: strings.TrimSpace(deref(text))}
	for l := range strings.SplitSeq(deref(levels), ",") {
		switch strings.TrimSpace(strings.ToLower(l)) {
		case "":
		case "info":
			q.Levels = append(q.Levels, slog.LevelInfo)
		case "warning", "warn":
			q.Levels = append(q.Levels, slog.LevelWarn)
		case "error":
			q.Levels = append(q.Levels, slog.LevelError)
		default:
			h.writeServiceError(w, r, validation.Errors{"levels": "Levels are info, warning and error."})
			return q, false
		}
	}
	return q, true
}

func toLogEntry(e logs.Entry) gen.LogEntry {
	out := gen.LogEntry{Seq: int64(e.Seq), Time: e.Time, Message: e.Message, Source: "Umbra"} //nolint:gosec // a line count, far below 2^63
	switch {
	case e.Level >= slog.LevelError:
		out.Level = gen.LogEntryLevelError
	case e.Level >= slog.LevelWarn:
		out.Level = gen.LogEntryLevelWarning
	default:
		out.Level = gen.LogEntryLevelInfo
	}
	if e.Torrent != "" {
		out.Source = e.Torrent
		out.Torrent = &e.Torrent
	}
	out.Attrs = make([]struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}, 0, len(e.Attrs))
	for _, a := range e.Attrs {
		out.Attrs = append(out.Attrs, struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}{a.Key, a.Value})
	}
	return out
}

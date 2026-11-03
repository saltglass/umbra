package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/metainfo"
)

// The fake indexer answers the way Radarr and Sonarr search: by words of
// the title, by category, and for TV by season and episode.
func TestIndexerFindsReleasesByTitleCategoryAndEpisode(t *testing.T) {
	var list []torrentOf
	for i, r := range releases {
		h := metainfo.Hash{byte(i + 1)}
		list = append(list, torrentOf{release: r, source: "UMBRA-A", mi: &metainfo.MetaInfo{InfoBytes: h[:]}, size: 1})
	}
	ix := &indexer{torrents: list, base: "http://swarm:7982"}
	titles := func(query string) []string {
		w := httptest.NewRecorder()
		ix.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api?"+query, nil))
		var out []string
		for _, part := range strings.Split(w.Body.String(), "<title>")[2:] { // [1] is the channel's
			out = append(out, part[:strings.Index(part, "<")])
		}
		return out
	}
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"t=movie&q=Night+of+the+Living+Dead+1968&cat=2000", []string{"Night.of.the.Living.Dead.1968.720p.BluRay.x264-UMBRA"}},
		{"t=tvsearch&q=The+Lucy+Show&season=1&ep=2&cat=5000", []string{"The.Lucy.Show.S01E02.720p.WEB.x264-UMBRA"}},
		// A season search finds the pack, and the season's single episodes.
		{"t=tvsearch&q=Bonanza&season=1&cat=5000", []string{"Bonanza.S01.720p.WEB.x264-UMBRA"}},
		{"t=search&q=Night&cat=5000", nil}, // a film isn't TV
		{"t=search&q=Show&cat=2000,5000", []string{"The.Lucy.Show.S01E01.720p.WEB.x264-UMBRA", "The.Lucy.Show.S01E02.720p.WEB.x264-UMBRA"}},
	} {
		got := titles(c.query)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: got %v, want %v", c.query, got, c.want)
		}
	}
	if n := len(titles("t=search")); n != len(releases) {
		t.Errorf("an empty search (RSS) lists %d releases, want all %d", n, len(releases))
	}
}

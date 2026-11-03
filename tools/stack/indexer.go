package main

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/anacrolix/torrent/bencode"
)

// indexer is a fake Torznab indexer (what Prowlarr, Jackett and private
// trackers speak) listing the swarm's releases: GET /api?t=caps says what it
// can do, t=search|tvsearch|movie lists the releases that match, and
// /download/<info hash>.torrent serves each one. It ignores the API key.
type indexer struct {
	torrents []torrentOf
	base     string // how the apps reach it, e.g. http://swarm:7982
}

func (ix *indexer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api" && r.URL.Query().Get("t") == "caps":
		ix.caps(w)
	case r.URL.Path == "/api":
		ix.search(w, r)
	case strings.HasPrefix(r.URL.Path, "/download/"):
		ix.download(w, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/download/"), ".torrent"))
	default:
		http.NotFound(w, r)
	}
}

const capsXML = `<?xml version="1.0" encoding="UTF-8"?>
<caps>
  <server title="Umbra dev stack"/>
  <limits max="100" default="100"/>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="q,season,ep"/>
    <movie-search available="yes" supportedParams="q"/>
  </searching>
  <categories>
    <category id="2000" name="Movies"/>
    <category id="5000" name="TV"/>
  </categories>
</caps>
`

func (ix *indexer) caps(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(capsXML))
}

type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Torznab string   `xml:"xmlns:torznab,attr"`
	Title   string   `xml:"channel>title"`
	Items   []item   `xml:"channel>item"`
}

type item struct {
	Title     string    `xml:"title"`
	GUID      string    `xml:"guid"`
	Link      string    `xml:"link"`
	PubDate   string    `xml:"pubDate"`
	Size      int64     `xml:"size"`
	Enclosure enclosure `xml:"enclosure"`
	Attrs     []attr    `xml:"torznab:attr"`
}

type enclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type attr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// search lists the releases in the asked categories whose title has every
// word of q (and, for TV, the asked season and episode). With no q it lists
// them all, as an indexer's RSS feed does.
func (ix *indexer) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	words := strings.Fields(strings.ToLower(normalize(q.Get("q"))))
	if s := q.Get("season"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			tag := fmt.Sprintf("s%02d", n)
			if e, err := strconv.Atoi(q.Get("ep")); err == nil {
				tag += fmt.Sprintf("e%02d", e)
			}
			words = append(words, tag)
		}
	}
	cats := q.Get("cat")
	out := rss{Version: "2.0", Torznab: "http://torznab.com/schemas/2015/feed", Title: "Umbra dev stack"}
	for _, t := range ix.torrents {
		if cats != "" && !inCategories(t.release.category, cats) {
			continue
		}
		title := strings.ToLower(normalize(t.release.name))
		if !hasAll(title, words) {
			continue
		}
		hash := t.mi.HashInfoBytes().HexString()
		link := ix.base + "/download/" + hash + ".torrent"
		out.Items = append(out.Items, item{
			Title:     t.release.name,
			GUID:      link,
			Link:      link,
			PubDate:   t.added.Format(time.RFC1123Z),
			Size:      t.size,
			Enclosure: enclosure{URL: link, Length: t.size, Type: "application/x-bittorrent"},
			Attrs: []attr{
				{"category", strconv.Itoa(t.release.category)},
				{"seeders", "1"},
				{"peers", "1"},
				{"infohash", hash},
				{"tag", t.source},
				{"downloadvolumefactor", "1"},
				{"uploadvolumefactor", "1"},
			},
		})
	}
	w.Header().Set("Content-Type", "application/rss+xml")
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(out)
}

func (ix *indexer) download(w http.ResponseWriter, hash string) {
	for _, t := range ix.torrents {
		if t.mi.HashInfoBytes().HexString() == hash {
			b, err := bencode.Marshal(t.mi)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/x-bittorrent")
			w.Header().Set("Content-Disposition", `attachment; filename="`+t.release.name+`.torrent"`)
			_, _ = w.Write(b)
			return
		}
	}
	http.Error(w, "no such torrent", http.StatusNotFound)
}

// normalize turns a release title's dots and dashes into spaces.
func normalize(s string) string {
	return strings.NewReplacer(".", " ", "-", " ", "_", " ", ":", " ", "'", "").Replace(s)
}

// seasonTag is a season ("s01"), which also matches its episodes ("s01e02").
var seasonTag = regexp.MustCompile(`^s\d\d$`)

func hasAll(title string, words []string) bool {
	fields := strings.Fields(title)
	for _, w := range words {
		found := false
		for _, f := range fields {
			if f == w || (seasonTag.MatchString(w) && strings.HasPrefix(f, w)) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// inCategories says whether cat is in a Torznab cat list ("2000,2040"),
// counting a subcategory (2040) as its parent (2000).
func inCategories(cat int, list string) bool {
	for _, c := range strings.Split(list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(c))
		if err == nil && (n == cat || n/1000*1000 == cat) {
			return true
		}
	}
	return false
}

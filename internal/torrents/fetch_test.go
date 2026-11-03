package torrents

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// smallTorrent is a made-up .torrent file's bytes.
func smallTorrent(t *testing.T) []byte {
	t.Helper()
	return torrentNamed(t, "fetched.bin")
}

// The address in these tests carries an API key, as indexers' links do;
// no error may repeat it.
const secret = "apikey=s3cret-key"

func TestFetchTorrent(t *testing.T) {
	file := smallTorrent(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(file) })
	mux.HandleFunc("/to-magnet", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "magnet:?xt=urn:btih:"+strings.Repeat("ab", 20), http.StatusFound)
	})
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/file", http.StatusFound) })
	mux.HandleFunc("/missing", http.NotFound)
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>log in first</html>"))
	})
	mux.HandleFunc("/huge", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, maxTorrentLen+10)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	nw := &testNet{}
	fetch := func(path string) (Fetched, error) {
		u, _ := url.Parse(srv.URL + path + "?" + secret)
		return fetchTorrent(context.Background(), u, nw.Dial)
	}

	if f, err := fetch("/file"); err != nil || !bytes.Equal(f.Torrent, file) {
		t.Errorf("a .torrent: %v", err)
	}
	if f, err := fetch("/hop"); err != nil || !bytes.Equal(f.Torrent, file) {
		t.Errorf("through a redirect: %v", err)
	}
	if f, err := fetch("/to-magnet"); err != nil || !strings.HasPrefix(f.Magnet, "magnet:?xt=urn:btih:abab") {
		t.Errorf("a redirect to a magnet: %+v, %v", f, err)
	}
	for path, want := range map[string]string{
		"/missing": "404 Not Found",
		"/page":    "didn't give a .torrent file (it gave text/html)",
		"/huge":    "far too big",
	} {
		_, err := fetch(path)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: the error repeats the address: %v", path, err)
		}
	}
	if nw.dials.Load() == 0 {
		t.Error("the requests didn't go through the network they were given")
	}
}

// With the network refusing (the VPN down, say), nothing is fetched, and
// the error doesn't give the address away either.
func TestFetchTorrentOnlyUsesItsNetwork(t *testing.T) {
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	refuse := func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("the VPN is down")
	}
	u, _ := url.Parse(srv.URL + "/file?" + secret)
	_, err := fetchTorrent(context.Background(), u, refuse)
	if err == nil || !strings.Contains(err.Error(), "the VPN is down") || strings.Contains(err.Error(), secret) {
		t.Errorf("err = %v", err)
	}
	if asked {
		t.Error("the server was reached around the network")
	}
}

func TestFetchTorrentWantsAWebAddress(t *testing.T) {
	s := &Service{Host: NewHost(t.TempDir(), nil)}
	for _, a := range []string{"ftp://example.org/x.torrent", "not an address", "magnet:?xt=urn:btih:00", "http://"} {
		if _, err := s.FetchTorrent(context.Background(), a); err == nil || !strings.Contains(err.Error(), "isn't a web address") {
			t.Errorf("%q: %v", a, err)
		}
	}
}

// Home-network addresses are dialled directly (the VPN can't reach them);
// everything else, and every name lookup, goes through the engine.
func TestHomeAddressesAreFetchedDirectly(t *testing.T) {
	var via []string
	dialer := func(name string) dialer {
		return func(_ context.Context, _, addr string) (net.Conn, error) {
			via = append(via, name+" "+addr)
			return nil, errors.New("not really dialling")
		}
	}
	var looked []string
	lookup := func(_ context.Context, host string) ([]string, error) {
		looked = append(looked, host)
		switch host {
		case "prowlarr.lan":
			return []string{"10.0.2.60"}, nil
		case "indexer.example":
			return []string{"203.0.113.5"}, nil
		}
		return nil, errors.New("no such host")
	}
	dial := homeOrEngine(lookup, dialer("engine"), dialer("direct"))
	for _, addr := range []string{"10.0.2.60:9696", "192.168.1.4:80", "127.0.0.1:9696", "[fe80::1]:80", "203.0.113.5:443", "prowlarr.lan:9696", "indexer.example:443"} {
		_, _ = dial(context.Background(), "tcp", addr)
	}
	want := []string{
		"direct 10.0.2.60:9696", "direct 192.168.1.4:80", "direct 127.0.0.1:9696", "direct [fe80::1]:80",
		"engine 203.0.113.5:443", "direct 10.0.2.60:9696", "engine 203.0.113.5:443",
	}
	if strings.Join(via, ", ") != strings.Join(want, ", ") {
		t.Errorf("dialled\n %q\nwant\n %q", via, want)
	}
	if strings.Join(looked, ",") != "prowlarr.lan,indexer.example" {
		t.Errorf("looked up %q", looked)
	}
	if _, err := dial(context.Background(), "tcp", "only-at-home:80"); err == nil || !strings.Contains(err.Error(), "use its IP address") {
		t.Errorf("a name the engine can't look up: %v", err)
	}
}

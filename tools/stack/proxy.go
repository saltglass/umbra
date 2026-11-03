package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"time"
)

// callerPorts are the proxy's ports for the apps that talk to qBittorrent,
// one each, so what arrives on a port says who sent it.
var callerPorts = map[string]int{
	"radarr":     8101,
	"sonarr":     8102,
	"prowlarr":   8103,
	"autobrr":    8104,
	"cross-seed": 8105,
	"homepage":   8106,
}

// frontPorts are the proxy's ports for this computer's browser (published
// on 127.0.0.1 only). They always lead to the app named.
var frontPorts = map[int]string{
	7990: "qbittorrent:8080",
	7991: "umbra:7979",
	7996: "homepage:3000",
	7997: "autobrr:7474",
}

// controlPort is the proxy's control port, reachable only inside the
// stack (see recorder.serveControl).
const controlPort = 8100

// runProxy forwards each port to its app. The callers' ports lead to the
// download client saved in the stack's state when the proxy starts: the
// stack's qBittorrent, or Umbra in its place (downloadClient). Their
// traffic is recorded into -record while a flow is set for them
// (recorder), only while they lead to qBittorrent: the recordings are
// qBittorrent's answers, the contract Umbra is held to.
func runProxy(ctx context.Context, logger *slog.Logger, args []string) error {
	fl := flag.NewFlagSet("proxy", flag.ContinueOnError)
	state := fl.String("state", stateFile, "the saved choice of download client")
	dir := fl.String("record", "/record", "where recordings go (testdata/qbt)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	dc, err := readClient(*state)
	if err != nil {
		return err
	}
	rec := newRecorder(*dir)
	rec.recordsQBittorrent = dc.Name == "qbittorrent"
	clientURL, err := url.Parse("http://" + dc.addr())
	if err != nil {
		return err
	}
	handlers := map[int]http.Handler{controlPort: rec.serveControl()}
	for port, target := range frontPorts {
		u, err := url.Parse("http://" + target)
		if err != nil {
			return err
		}
		handlers[port] = forward(u)
	}
	for caller, port := range callerPorts {
		handlers[port] = recordingForward(clientURL, rec, caller, logger)
	}
	errc := make(chan error, len(handlers))
	for port, h := range handlers {
		srv := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { errc <- srv.ListenAndServe() }()
		defer srv.Close()
	}
	names := make([]string, 0, len(callerPorts))
	for n := range callerPorts {
		names = append(names, n)
	}
	sort.Strings(names)
	logger.Info("the proxy is up", "callers lead to", dc.addr(), "callers", names)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-errc:
		return err
	}
}

// forward passes requests to target unchanged, Host header included, so
// the app sees what the caller sent (qBittorrent compares Origin and Host
// for its cross-site check).
func forward(target *url.URL) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
		},
	}
}

// maxRecorded is the largest request or answer body recorded. Larger
// ones pass through unrecorded (nothing a caller sends is near it).
const maxRecorded = 32 << 20

// recordingForward forwards like forward and hands each exchange to rec.
// The request's Accept-Encoding is dropped so answers come back plain,
// readable in a recording; callers don't depend on compression.
func recordingForward(target *url.URL, rec *recorder, caller string, logger *slog.Logger) http.Handler {
	type sent struct {
		req  *http.Request
		body []byte
	}
	type key struct{}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del("Accept-Encoding")
		},
		ModifyResponse: func(resp *http.Response) error {
			s, ok := resp.Request.Context().Value(key{}).(sent)
			if !ok {
				return nil
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxRecorded+1))
			if err != nil {
				return err
			}
			resp.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}
			if len(body) > maxRecorded {
				return nil
			}
			if err := rec.save(caller, s.req, s.body, resp, body); err != nil {
				logger.Warn("couldn't record", "caller", caller, "error", err)
			}
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRecorded+1))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		if len(body) <= maxRecorded {
			r = r.WithContext(context.WithValue(r.Context(), key{}, sent{r.Clone(r.Context()), body}))
		}
		rp.ServeHTTP(w, r)
	})
}

package torrents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/anacrolix/torrent/metainfo"
)

// Fetching a .torrent file from a web address (pasted into the Add dialog,
// or sent by an app such as Radarr). The request goes through the engine's
// network, like the torrent's own traffic: behind the VPN when there is
// one, and not at all while the kill switch has stopped everything.
//
// Nor while the engine is held, for any reason (the last VPN removed, the
// saved one unusable, none set up yet under UMBRA_HOLD_UNTIL_VPN): a held
// engine with no working VPN is given the computer's own network, so a
// fetch then would go out on the person's real address. It is refused with
// what to do instead (heldFetchError).
//
// Except on the home network (Dan, 2026-10-29): an indexer such as
// Prowlarr hands out links on a private address, which the VPN can't
// reach. A private address (10.x, 172.16-31.x, 192.168.x, loopback,
// link-local) is dialled directly. A name is still looked up through the
// engine's network first, so the name doesn't leak; only if it turns out
// to be private is it dialled directly.

const (
	fetchTimeout  = 30 * time.Second
	maxTorrentLen = 10 << 20 // far more than any real .torrent file
	maxRedirects  = 5
)

// Fetched is what a torrent's address gave: the .torrent file, or a magnet
// link (indexers often answer a download with a redirect to one).
type Fetched struct {
	Torrent []byte
	Magnet  string
}

// The refusals while held, one per reason (errors.Is finds them). Their
// words start in lower case: the API capitalizes them.
var (
	ErrHeldUntilVPN  = errors.New("no VPN is set up yet, so nothing is downloaded: add a VPN in Settings → VPN, or choose to start without one, then add the address again")
	ErrHeldVPNGone   = errors.New("the VPN was removed, so nothing is downloaded: add a VPN in Settings → VPN, or choose to start without one, then add the address again")
	ErrHeldVPNBroken = errors.New("the saved VPN can't be used, so nothing is downloaded: fix or replace it in Settings → VPN, then add the address again")
)

// heldFetchError is the refusal for a hold with this reason.
func heldFetchError(reason string) error {
	switch reason {
	case HeldNoVPNYet:
		return ErrHeldUntilVPN
	case HeldVPNRemoved:
		return ErrHeldVPNGone
	}
	// Unusable, or any hold not named yet: when in doubt, refuse.
	return ErrHeldVPNBroken
}

// FetchTorrent downloads a .torrent file from an http:// or https://
// address through the engine's network. Its errors never repeat the
// address, which often holds an indexer's API key.
func (s *Service) FetchTorrent(ctx context.Context, address string) (Fetched, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Fetched{}, errors.New("that isn't a web address (http:// or https://)")
	}
	if reason := s.heldReason(); reason != "" {
		return Fetched{}, heldFetchError(reason)
	}
	e, err := s.Engine()
	if err != nil {
		return Fetched{}, err
	}
	return fetchTorrent(ctx, u, homeOrEngine(e.LookupHost, e.DialContext, s.network.Dial))
}

// homeOrEngine dials private addresses directly and everything else
// through the engine; names are looked up through the engine.
func homeOrEngine(lookup func(context.Context, string) ([]string, error), viaEngine, direct dialer) dialer {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips := []string{host}
		if _, err := netip.ParseAddr(host); err != nil {
			if ips, err = lookup(ctx, host); err != nil {
				// Through the VPN, names only the home network knows don't
				// resolve.
				return nil, fmt.Errorf("couldn't look up %s (%w); for an address on your own network, use its IP address", host, err)
			}
		}
		var last error
		for _, ip := range ips {
			dial := viaEngine
			if a, err := netip.ParseAddr(ip); err == nil && onHomeNetwork(a) {
				dial = direct
			}
			c, err := dial(ctx, network, net.JoinHostPort(ip, port))
			if err == nil {
				return c, nil
			}
			last = err
		}
		if last == nil {
			last = fmt.Errorf("no address for %s", host)
		}
		return nil, last
	}
}

// onHomeNetwork: an address that never leaves the local network.
func onHomeNetwork(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()
}

func fetchTorrent(ctx context.Context, u *url.URL, dial dialer) (Fetched, error) {
	client := &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			Proxy:               nil, // never one from the environment: it would take another road
			DialContext:         dial,
			TLSHandshakeTimeout: 10 * time.Second,
			DisableKeepAlives:   true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme == "magnet" {
				return http.ErrUseLastResponse // read from the Location header below
			}
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Fetched{}, errors.New("that address can't be asked")
	}
	req.Header.Set("Accept", "application/x-bittorrent, */*")
	resp, err := client.Do(req)
	if err != nil {
		return Fetched{}, fmt.Errorf("couldn't download the torrent: %s", withoutAddress(err))
	}
	defer resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode/100 == 3 && strings.HasPrefix(loc, "magnet:") {
		return Fetched{Magnet: loc}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Fetched{}, fmt.Errorf("the address answered %d %s instead of a torrent", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTorrentLen+1))
	if err != nil {
		return Fetched{}, fmt.Errorf("couldn't download the torrent: %s", withoutAddress(err))
	}
	if len(body) > maxTorrentLen {
		return Fetched{}, errors.New("the address gave something far too big to be a .torrent file")
	}
	if _, err := metainfo.Load(bytes.NewReader(body)); err != nil {
		kind := resp.Header.Get("Content-Type")
		if kind == "" {
			kind = "something else"
		}
		return Fetched{}, fmt.Errorf("the address didn't give a .torrent file (it gave %s)", kind)
	}
	return Fetched{Torrent: body}, nil
}

// withoutAddress is a request error without the address the HTTP client
// puts in front of it.
func withoutAddress(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "it took too long"
	}
	return simplifyErr(err)
}

//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/saltglass/umbra/internal/auth"
	"github.com/saltglass/umbra/internal/config"
)

// The address file is replaced in one step, readable by this user only,
// with nothing left behind.
func TestWriteAddrFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "addr")
	if err := os.WriteFile(file, []byte("127.0.0.1:65000 and an older, longer address"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(file)
	if err := writeAddrFile(file, "127.0.0.1:54321"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "127.0.0.1:54321" {
		t.Fatalf("file has %q, %v", b, err)
	}
	after, _ := os.Stat(file)
	if after.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", after.Mode().Perm())
	}
	if os.SameFile(before, after) {
		t.Error("the file was rewritten in place, not replaced by a rename")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	if err := writeAddrFile(filepath.Join(dir, "missing", "addr"), "127.0.0.1:1"); err == nil {
		t.Error("writing into a missing folder should fail")
	}
}

func TestHealthcheckAddr(t *testing.T) {
	addrFile := filepath.Join(t.TempDir(), "addr")
	_ = os.WriteFile(addrFile, []byte("127.0.0.1:41234\n"), 0o600)
	for _, c := range []struct {
		cfg  config.Config
		want string
	}{
		{config.Config{Port: 7979}, "127.0.0.1:7979"},
		{config.Config{Port: 7979, Listen: "127.0.0.1:8123"}, "127.0.0.1:8123"},
		{config.Config{Port: 7979, Listen: "[::1]:8123"}, "[::1]:8123"},
		{config.Config{Port: 7979, Listen: ":8123"}, "127.0.0.1:8123"},
		{config.Config{Port: 7979, Listen: "0.0.0.0:8123"}, "127.0.0.1:8123"},
		{config.Config{Port: 7979, Listen: "[::]:8123"}, "[::1]:8123"},
		{config.Config{Port: 7979, Listen: "127.0.0.1:0", AddrFile: addrFile}, "127.0.0.1:41234"},
	} {
		got, err := healthcheckAddr(c.cfg)
		if err != nil || got != c.want {
			t.Errorf("%+v: %q, %v; want %q", c.cfg, got, err, c.want)
		}
	}
	if _, err := healthcheckAddr(config.Config{Listen: "127.0.0.1:0"}); err == nil || !strings.Contains(err.Error(), "UMBRA_ADDR_FILE") {
		t.Errorf("port 0 without an address file: %v", err)
	}
	if _, err := healthcheckAddr(config.Config{Listen: "127.0.0.1:0", AddrFile: addrFile + ".missing"}); err == nil {
		t.Error("a missing address file should fail")
	}
}

// umbra healthcheck finds a server on UMBRA_LISTEN.
func TestHealthcheckWithListen(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"status":"OK"}`)) }),
		ReadHeaderTimeout: time.Second,
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })

	t.Setenv("UMBRA_PORT", "1") // not where it is
	t.Setenv("UMBRA_LISTEN", l.Addr().String())
	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck"}, &out, &errOut); code != 0 {
		t.Errorf("exit %d %s", code, errOut.String())
	}
}

// Umbra won't start with a launch token it can't keep to loopback, and
// doesn't repeat the token in saying so.
func TestServeRefusesAnUnsafeLaunchToken(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	t.Setenv("UMBRA_DATA_DIR", t.TempDir())
	t.Setenv("UMBRA_LAUNCH_TOKEN", token)
	for _, listen := range []string{"", "0.0.0.0:0", ":0"} {
		t.Setenv("UMBRA_LISTEN", listen)
		var out, errOut bytes.Buffer
		if code := run([]string{"serve"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "UMBRA_LAUNCH_TOKEN needs UMBRA_LISTEN") {
			t.Errorf("UMBRA_LISTEN=%q: exit %d %s", listen, code, errOut.String())
		}
		if strings.Contains(out.String()+errOut.String(), token) {
			t.Error("the token was shown")
		}
	}
	t.Setenv("UMBRA_LISTEN", "127.0.0.1:0")
	t.Setenv("UMBRA_LAUNCH_TOKEN", "too-short")
	var out, errOut bytes.Buffer
	if code := run([]string{"serve"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "at least 32") {
		t.Errorf("short token: exit %d %s", code, errOut.String())
	}
}

// syncBuffer collects the server's log as it runs.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// helper is a real Umbra started as an app's helper process: on 127.0.0.1
// at a port of the system's choosing, kept to loopback.
type helper struct {
	addrFile string
	log      *syncBuffer
	done     chan int
}

func startHelper(t *testing.T, stdin *os.File, env map[string]string) *helper {
	t.Helper()
	h := &helper{addrFile: filepath.Join(t.TempDir(), "addr"), log: &syncBuffer{}, done: make(chan int, 1)}
	t.Setenv("UMBRA_DATA_DIR", t.TempDir())
	t.Setenv("UMBRA_LOOPBACK_ONLY", "true")
	t.Setenv("UMBRA_LISTEN", "127.0.0.1:0")
	t.Setenv("UMBRA_ADDR_FILE", h.addrFile)
	for k, v := range env {
		t.Setenv(k, v)
	}
	var errOut syncBuffer
	go func() { h.done <- serve(stdin, h.log, &errOut) }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(h.addrFile); err == nil {
			return h
		}
		select {
		case code := <-h.done:
			t.Fatalf("serve stopped (%d): %s\n%s", code, errOut.String(), h.log.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no address file after 30s:\n%s", h.log.String())
		}
		// Looked for often, as an app would, so a test can ask the
		// moment the file appears.
		time.Sleep(time.Millisecond)
	}
}

func (h *helper) addr(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(h.addrFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// get asks the helper for path, with headers in pairs (Host among them),
// decoding JSON.
func (h *helper) get(t *testing.T, path string, out any, headers ...string) int {
	t.Helper()
	req, err := http.NewRequest("GET", "http://"+h.addr(t)+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func (h *helper) wait(t *testing.T) int {
	t.Helper()
	select {
	case code := <-h.done:
		return code
	case <-time.After(60 * time.Second):
		t.Fatalf("serve didn't stop:\n%s", h.log.String())
		return -1
	}
}

// Started by an app: it listens where it says, lets the app in by its
// launch token with no account yet, never logs the token, and shuts down
// cleanly when the app goes (its end of stdin closes).
func TestServeAsAHelper(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdinR.Close()
	h := startHelper(t, stdinR, map[string]string{"UMBRA_LAUNCH_TOKEN": token, "UMBRA_EXIT_WITH_PARENT": "true"})

	addr := h.addr(t)
	if host, port, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" || port == "0" {
		t.Fatalf("address file has %q", addr)
	}
	if fi, _ := os.Stat(h.addrFile); fi.Mode().Perm() != 0o600 {
		t.Errorf("address file mode %v", fi.Mode().Perm())
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"healthcheck"}, &out, &errOut); code != 0 {
		t.Errorf("healthcheck: exit %d %s", code, errOut.String())
	}

	var st map[string]any
	if c := h.get(t, "/api/v1/auth/state", &st, auth.LaunchTokenHeader, token); c != 200 || st["via"] != "launch" || st["setupRequired"] != false {
		t.Errorf("with the token: %d %v", c, st)
	}
	// startHelper keeps it on this computer, and it says so (the demo
	// starts it without a VPN only then).
	st = nil
	if c := h.get(t, "/api/v1/system/status", &st, auth.LaunchTokenHeader, token); c != 200 || st["loopbackOnly"] != true {
		t.Errorf("system status: %d %v, want loopbackOnly", c, st)
	}
	st = nil
	if c := h.get(t, "/api/v1/auth/state", &st); c != 200 || st["authenticated"] != false || st["setupRequired"] != true {
		t.Errorf("without it: %d %v", c, st)
	}
	if c := h.get(t, "/api/v1/system/status", nil, auth.LaunchTokenHeader, token); c != 200 {
		t.Errorf("status with the token: %d", c)
	}
	if c := h.get(t, "/api/v2/app/version", nil, auth.LaunchTokenHeader, token); c != 403 {
		t.Errorf("qBittorrent API with the token: %d, want 403", c)
	}
	// An address with the token in it is logged, token hidden.
	if c := h.get(t, "/api/v1/"+token, nil, auth.LaunchTokenHeader, token); c != 404 {
		t.Errorf("unknown address: %d", c)
	}
	// Another name for this computer (DNS rebinding) is refused.
	_, port, _ := net.SplitHostPort(addr)
	if c := h.get(t, "/ping", nil, "Host", "evil.example:"+port); c != http.StatusMisdirectedRequest {
		t.Errorf("another Host: %d, want 421", c)
	}
	// The window signs in with a ticket; the ticket isn't logged.
	ticket := h.desktopTicket(t, token)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get("http://" + addr + "/desktop/start?ticket=" + ticket)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) != 1 {
		t.Errorf("desktop start: %d %v", resp.StatusCode, resp.Cookies())
	}

	_ = stdinW.Close()
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
	log := h.log.String()
	for _, want := range []string{"standard input closed", "shutting down", "path=/api/v1/[hidden]"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, token) {
		t.Errorf("the log has the token:\n%s", log)
	}
	if !strings.Contains(log, "path=/desktop/start") || strings.Contains(log, ticket) {
		t.Errorf("the log has the ticket, or no line for it:\n%s", log)
	}
}

// desktopTicket asks for a ticket for the app's window, with the token.
func (h *helper) desktopTicket(t *testing.T, token string) string {
	t.Helper()
	req, err := http.NewRequest("POST", "http://"+h.addr(t)+"/api/v1/auth/desktop-ticket", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(auth.LaunchTokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Ticket string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 || out.Ticket == "" {
		t.Fatalf("ticket: %d %v", resp.StatusCode, err)
	}
	return out.Ticket
}

// Without UMBRA_EXIT_WITH_PARENT, stdin is never read: closing it changes
// nothing, and SIGTERM still shuts Umbra down.
func TestServeIgnoresStdinByDefault(t *testing.T) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdinR.Close()
	if _, err := stdinW.WriteString("anything"); err != nil {
		t.Fatal(err)
	}
	_ = stdinW.Close()
	h := startHelper(t, stdinR, nil)
	time.Sleep(200 * time.Millisecond)
	select {
	case code := <-h.done:
		t.Fatalf("stopped on its own (%d):\n%s", code, h.log.String())
	default:
	}
	if c := h.get(t, "/ping", nil); c != 200 {
		t.Errorf("ping: %d", c)
	}
	// Nothing was read: what was written is still there.
	buf := make([]byte, 16)
	if n, _ := stdinR.Read(buf); string(buf[:n]) != "anything" {
		t.Errorf("stdin was read: %q left", buf[:n])
	}

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
	if !strings.Contains(h.log.String(), "shutting down") {
		t.Errorf("log:\n%s", h.log.String())
	}
}

// helperDataDir makes a data folder whose settings give the engine
// peerPort for its peer port (the default, 6881, may be taken on the
// computer running the tests).
func helperDataDir(t *testing.T, peerPort int) string {
	t.Helper()
	dir := t.TempDir()
	app, err := openApp(context.Background(), config.Config{DataDir: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.db.Close() }()
	c := app.settings.Connection()
	c.ListenPort = peerPort
	if _, err := app.settings.SaveConnection(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return dir
}

// freePort is a TCP port on 127.0.0.1 nobody was using a moment ago.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// The address file means "ready": asked for the torrent list the moment it
// appears, Umbra answers with the list, never "the torrent engine isn't
// running" (seen when the Mac app started several helpers at once and the
// engine was still starting behind an open web port).
func TestTheEngineIsRunningOnceTheAddressFileAppears(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	// An engine whose start begins half a second late, as on a busy
	// computer: without the wait, the file would appear long before the
	// engine (checked: the old order fails here with engine_down).
	slowEngineStartForTests = 500 * time.Millisecond
	t.Cleanup(func() { slowEngineStartForTests = 0 })
	h := startHelper(t, nil, map[string]string{
		"UMBRA_LAUNCH_TOKEN": token,
		"UMBRA_DATA_DIR":     helperDataDir(t, freePort(t)),
	})
	var body map[string]any
	if c := h.get(t, "/api/v1/torrents", &body, auth.LaunchTokenHeader, token); c != 200 {
		t.Errorf("the torrent list at once: %d %v\n%s", c, body, h.log.String())
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// When the engine can't start (here another program has the peer port),
// Umbra still comes up, promptly rather than after the whole wait for the
// engine, and says why: the top bar's totals carry the problem, and the
// torrent list says the engine isn't running and why.
func TestTheServerComesUpAndSaysWhyWhenTheEngineCantStart(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	// Hold the peer port, TCP and UDP, so the engine can't have it.
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	port := tcp.Addr().(*net.TCPAddr).Port
	if udp, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
		defer udp.Close()
	}
	dir := helperDataDir(t, port)

	start := time.Now()
	h := startHelper(t, nil, map[string]string{"UMBRA_LAUNCH_TOKEN": token, "UMBRA_DATA_DIR": dir})
	if took := time.Since(start); took >= engineStartWait {
		t.Errorf("took %v to come up: it waited out the whole engine wait instead of seeing the failure", took)
	}

	var tr struct {
		EngineProblem *struct {
			Message  string `json:"message"`
			PortBusy bool   `json:"portBusy"`
		} `json:"engineProblem"`
	}
	if c := h.get(t, "/api/v1/transfer", &tr, auth.LaunchTokenHeader, token); c != 200 || tr.EngineProblem == nil ||
		!tr.EngineProblem.PortBusy || !strings.Contains(tr.EngineProblem.Message, strconv.Itoa(port)) {
		t.Errorf("transfer: %d %+v", c, tr.EngineProblem)
	}
	var e struct{ Code, Message string }
	if c := h.get(t, "/api/v1/torrents", &e, auth.LaunchTokenHeader, token); c != 503 || e.Code != "engine_down" ||
		!strings.Contains(e.Message, strconv.Itoa(port)) {
		t.Errorf("torrent list: %d %+v", c, e)
	}
	if !strings.Contains(h.log.String(), "the engine can't start") {
		t.Errorf("the log doesn't say why:\n%s", h.log.String())
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// An engine whose start hangs doesn't keep the web page away for ever:
// after engineStartWait Umbra answers anyway, says so in the log, and the
// engine comes up later as it always did.
func TestAHungEngineStartDoesntHoldUpTheServer(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	// An engine start 3 seconds late stands in for one that hangs.
	slowEngineStartForTests, engineStartWait = 3*time.Second, 200*time.Millisecond
	t.Cleanup(func() { slowEngineStartForTests, engineStartWait = 0, 10*time.Second })
	start := time.Now()
	h := startHelper(t, nil, map[string]string{
		"UMBRA_LAUNCH_TOKEN": token,
		"UMBRA_DATA_DIR":     helperDataDir(t, freePort(t)),
	})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v to come up with the engine still starting; it should stop waiting after %v", took, engineStartWait)
	}
	if c := h.get(t, "/ping", nil); c != 200 {
		t.Errorf("ping while the engine starts: %d", c)
	}
	if !strings.Contains(h.log.String(), "the engine is taking a long time to start") {
		t.Errorf("the log doesn't say it stopped waiting:\n%s", h.log.String())
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// post sends an empty POST to the helper as the app (by its launch token).
func (h *helper) post(t *testing.T, path, token string) int {
	t.Helper()
	req, err := http.NewRequest("POST", "http://"+h.addr(t)+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(auth.LaunchTokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// peerPortOpen says whether something answers on 127.0.0.1:port.
func peerPortOpen(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// stopHelper shuts the helper down as the app would (SIGTERM).
func stopHelper(t *testing.T, h *helper) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if code := h.wait(t); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// UMBRA_HOLD_UNTIL_VPN, through the real startup: a new install comes up
// (the engine's first start, held, still lets the server answer) with
// nothing on its peer port and says why; "Start without VPN" opens the
// port; and the next launch remembers that choice. Without the setting a
// new install opens its peer port at once, as always.
func TestServeHoldsANewInstallUntilAVPNOrAChoice(t *testing.T) {
	const token = "launch-token-0123456789abcdef0123456789"
	type transfer struct {
		VPN    string `json:"vpn"`
		Reason string `json:"vpnHeldReason"`
	}

	port := freePort(t)
	dir := helperDataDir(t, port)
	env := map[string]string{"UMBRA_LAUNCH_TOKEN": token, "UMBRA_DATA_DIR": dir, "UMBRA_HOLD_UNTIL_VPN": "true"}
	start := time.Now()
	h := startHelper(t, nil, env)
	// The held engine's first start counts as started: no waiting it out.
	if took := time.Since(start); took >= engineStartWait || strings.Contains(h.log.String(), "taking a long time to start") {
		t.Errorf("a held engine kept the server waiting (%v)", took)
	}
	var tr transfer
	if c := h.get(t, "/api/v1/transfer", &tr, auth.LaunchTokenHeader, token); c != 200 || tr.VPN != "held" || tr.Reason != "noVpnYet" {
		t.Errorf("a new install: %d %+v\n%s", c, tr, h.log.String())
	}
	time.Sleep(300 * time.Millisecond)
	if peerPortOpen(port) {
		t.Errorf("the peer port %d is open while held", port)
	}
	if c := h.post(t, "/api/v1/vpn/start-without", token); c != 204 {
		t.Fatalf("start without: %d", c)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !peerPortOpen(port) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !peerPortOpen(port) {
		t.Errorf("the peer port %d never opened after starting without a VPN", port)
	}
	tr = transfer{}
	if h.get(t, "/api/v1/transfer", &tr, auth.LaunchTokenHeader, token); tr.VPN != "none" || tr.Reason != "" {
		t.Errorf("after start without: %+v", tr)
	}
	stopHelper(t, h)

	// The next launch: the choice is remembered, nothing is held.
	h = startHelper(t, nil, env)
	tr = transfer{}
	if h.get(t, "/api/v1/transfer", &tr, auth.LaunchTokenHeader, token); tr.VPN != "none" || tr.Reason != "" {
		t.Errorf("the next launch: %+v", tr)
	}
	if !peerPortOpen(port) {
		t.Errorf("the peer port %d isn't open on the next launch", port)
	}
	stopHelper(t, h)

	// Without the setting, a new install runs as it always has.
	port = freePort(t)
	h = startHelper(t, nil, map[string]string{"UMBRA_LAUNCH_TOKEN": token, "UMBRA_DATA_DIR": helperDataDir(t, port), "UMBRA_HOLD_UNTIL_VPN": ""})
	tr = transfer{}
	if h.get(t, "/api/v1/transfer", &tr, auth.LaunchTokenHeader, token); tr.VPN != "none" || tr.Reason != "" {
		t.Errorf("a new install without the setting: %+v", tr)
	}
	if !peerPortOpen(port) {
		t.Errorf("without the setting, the peer port %d isn't open", port)
	}
	stopHelper(t, h)
}

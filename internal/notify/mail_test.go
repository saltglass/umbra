package notify

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"strings"
	"testing"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

func mailSettings(s *fakeSMTP, change func(*settings.Notifications)) settings.Notifications {
	n := settings.DefaultNotifications()
	n.Enabled, n.Host, n.Port = true, "localhost", s.port
	n.From, n.To = "Umbra <umbra@example.com>", "dan@example.com, other@example.com"
	n.Username, n.Password = s.user, s.pass
	if change != nil {
		change(&n)
	}
	return n
}

func mailerFor(s *fakeSMTP) *Mailer {
	return &Mailer{Network: engine.LoopbackNetwork{}, TLS: s.trust}
}

// unknownNames answers every name lookup as a DNS server would for a name
// that doesn't exist.
type unknownNames struct{ engine.LoopbackNetwork }

func (unknownNames) LookupHost(_ context.Context, host string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func decoded(t *testing.T, body string) string {
	t.Helper()
	b, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The usual setup: port 587, STARTTLS, a username and password.
func TestSendsThroughSTARTTLSWithAPassword(t *testing.T) {
	s := startSMTP(t, func(s *fakeSMTP) { s.user, s.pass = "umbra@example.com", "the-mail-password" })
	err := mailerFor(s).Send(context.Background(), mailSettings(s, nil), "Umbra: Café.Film.2020 finished", "Café.Film.2020 finished downloading.\n\nSize: 4.2 GB")
	if err != nil {
		t.Fatal(err)
	}
	got := s.received()
	if len(got) != 1 {
		t.Fatalf("%d emails arrived", len(got))
	}
	m := got[0]
	if !m.tls || m.from != "umbra@example.com" || strings.Join(m.to, ",") != "dan@example.com,other@example.com" {
		t.Errorf("sent as %+v", m)
	}
	h, body := readMail(t, m.data)
	subject, _ := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if subject != "Umbra: Café.Film.2020 finished" || h.Get("Auto-Submitted") != "auto-generated" || h.Get("Message-Id") == "" || h.Get("Date") == "" {
		t.Errorf("headers: %v", h)
	}
	if text := decoded(t, body); !strings.Contains(text, "Café.Film.2020 finished downloading.\n\nSize: 4.2 GB") {
		t.Errorf("body: %q", text)
	}
	if strings.Contains(m.data, "the-mail-password") {
		t.Error("the password is in the email")
	}
}

// Port 465: TLS from the start.
func TestSendsThroughTLS(t *testing.T) {
	s := startSMTP(t, func(s *fakeSMTP) { s.implicitTLS, s.user, s.pass = true, "me", "pw" })
	n := mailSettings(s, func(n *settings.Notifications) { n.Security = settings.MailTLS })
	if err := mailerFor(s).Send(context.Background(), n, "Umbra: test", "A test."); err != nil {
		t.Fatal(err)
	}
	if got := s.received(); len(got) != 1 || !got[0].tls {
		t.Errorf("received %+v", got)
	}
}

// A relay that takes no password, unencrypted (on this computer).
func TestSendsToARelayWithNoPassword(t *testing.T) {
	s := startSMTP(t, func(s *fakeSMTP) { s.starttls = false })
	n := mailSettings(s, func(n *settings.Notifications) { n.Security = settings.MailPlain })
	if err := mailerFor(s).Send(context.Background(), n, "Umbra: test", "A test."); err != nil {
		t.Fatal(err)
	}
	if got := s.received(); len(got) != 1 || got[0].tls {
		t.Errorf("received %+v", got)
	}
}

// What goes wrong is said plainly, and never with the password in it.
func TestSendingSaysWhatWentWrong(t *testing.T) {
	ctx := context.Background()
	s := startSMTP(t, func(s *fakeSMTP) { s.user, s.pass = "me", "right" })
	wrong := mailSettings(s, func(n *settings.Notifications) { n.Password = "wrong-password" })
	err := mailerFor(s).Send(ctx, wrong, "Umbra: test", "A test.")
	if err == nil || !strings.Contains(err.Error(), "refused the username or password") || strings.Contains(err.Error(), "wrong-password") {
		t.Errorf("a wrong password: %v", err)
	}

	noTLS := startSMTP(t, func(s *fakeSMTP) { s.starttls = false })
	err = mailerFor(noTLS).Send(ctx, mailSettings(noTLS, nil), "Umbra: test", "A test.")
	if err == nil || !strings.Contains(err.Error(), "doesn't offer STARTTLS") {
		t.Errorf("no STARTTLS: %v", err)
	}
	if len(noTLS.received()) != 0 {
		t.Error("sent unencrypted when STARTTLS was asked for")
	}

	// Not trusting the server's certificate: refused, nothing sent.
	err = (&Mailer{Network: engine.LoopbackNetwork{}}).Send(ctx, mailSettings(s, nil), "Umbra: test", "A test.")
	if err == nil || !strings.Contains(err.Error(), "no secure connection") {
		t.Errorf("an untrusted certificate: %v", err)
	}

	// A name that isn't found says so (the network's lookup refuses it here).
	noName := mailSettings(s, func(n *settings.Notifications) { n.Host = "smtp.example.invalid" })
	err = (&Mailer{Network: unknownNames{engine.LoopbackNetwork{}}}).Send(ctx, noName, "Umbra: test", "A test.")
	if err == nil || !strings.Contains(err.Error(), "can't find the mail server smtp.example.invalid: check its name") {
		t.Errorf("an unknown name: %v", err)
	}

	closed := mailSettings(s, func(n *settings.Notifications) { n.Port = 1 })
	if err := mailerFor(s).Send(ctx, closed, "Umbra: test", "A test."); err == nil || !strings.Contains(err.Error(), "can't reach the mail server localhost:1") {
		t.Errorf("nothing listening: %v", err)
	}
}

// Development (UMBRA_LOOPBACK_ONLY) can't email anyone: a real mail server is
// refused before any name is looked up.
func TestLoopbackOnlyReachesNoRealMailServer(t *testing.T) {
	n := settings.DefaultNotifications()
	n.Enabled, n.Host, n.From, n.To = true, "smtp.example.com", "umbra@example.com", "dan@example.com"
	err := (&Mailer{Network: engine.LoopbackNetwork{}}).Send(context.Background(), n, "Umbra: test", "A test.")
	if !errors.Is(err, engine.ErrNotLoopback) {
		t.Errorf("got %v", err)
	}
}

// A torrent's name goes into the subject; it can't add a header (a Bcc, say)
// with a line break.
func TestATorrentNameCannotAddAHeader(t *testing.T) {
	s := startSMTP(t, func(s *fakeSMTP) { s.starttls = false })
	n := mailSettings(s, func(n *settings.Notifications) { n.Security = settings.MailPlain })
	if err := mailerFor(s).Send(context.Background(), n, "Umbra: Evil\r\nBcc: someone@example.net\r\n finished", "Body"); err != nil {
		t.Fatal(err)
	}
	got := s.received()
	if len(got) != 1 {
		t.Fatalf("%d emails", len(got))
	}
	h, _ := readMail(t, got[0].data)
	if h.Get("Bcc") != "" || len(got[0].to) != 2 {
		t.Errorf("a header was added: %v, sent to %v", h, got[0].to)
	}
}

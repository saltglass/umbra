// Package notify sends the emails of Settings → Notifications: a download
// finished, a torrent hit an error, the VPN is down, the disk is low.
//
// Umbra sends through a mail service the person already has (SMTP); it
// runs no mail server. Mail goes out over the computer's own network, like
// the web UI, never through the torrent engine's VPN. Development
// (UMBRA_LOOPBACK_ONLY) hands it a network that reaches only 127.0.0.1.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/saltglass/umbra/internal/engine"
	"github.com/saltglass/umbra/internal/settings"
)

// sendTimeout is how long one attempt at sending may take, start to end.
const sendTimeout = 30 * time.Second

// Mailer sends one email at a time through the settings' mail server.
type Mailer struct {
	// Network is where the connection to the mail server comes from: the
	// computer's own (engine.OSNetwork), or for development one that reaches
	// only 127.0.0.1 (engine.LoopbackNetwork).
	Network engine.Network
	// TLS returns the TLS settings for a server name; nil is the system's
	// trusted certificates (tests trust their own).
	TLS func(serverName string) *tls.Config
	// now is the clock for the Date header.
	now func() time.Time
}

// Send sends one email with n's server and addresses. The error says, in
// plain English, what went wrong; it never holds the password.
func (m *Mailer) Send(ctx context.Context, n settings.Notifications, subject, body string) error {
	from, err := mail.ParseAddress(n.From)
	if err != nil {
		return errors.New("the From address isn't an email address")
	}
	to, err := mail.ParseAddressList(n.To)
	if err != nil || len(to) == 0 {
		return errors.New("the To address isn't an email address")
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	conn, err := m.dial(ctx, n.Host, n.Port)
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Errorf("can't find the mail server %s: check its name (%w)", n.Host, err)
	}
	if err != nil {
		return fmt.Errorf("can't reach the mail server %s: %w", net.JoinHostPort(n.Host, strconv.Itoa(n.Port)), err)
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if n.Security == settings.MailTLS {
		tc := tls.Client(conn, m.tlsConfig(n.Host))
		if err := tc.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("no secure connection to the mail server (is it TLS on this port? 465 usually is): %w", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, n.Host)
	if err != nil {
		return fmt.Errorf("the mail server didn't answer as one: %w", err)
	}
	defer func() { _ = c.Close() }()
	if n.Security == settings.MailSTARTTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the mail server doesn't offer STARTTLS on this port: choose TLS (port 465), or check the port")
		}
		if err := c.StartTLS(m.tlsConfig(n.Host)); err != nil {
			return fmt.Errorf("no secure connection to the mail server: %w", err)
		}
	}
	if n.Username != "" {
		// PlainAuth itself refuses to send the password unencrypted, except
		// to this computer.
		if err := c.Auth(smtp.PlainAuth("", n.Username, n.Password, n.Host)); err != nil {
			return fmt.Errorf("the mail server refused the username or password: %w", err)
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("the mail server refused the From address: %w", err)
	}
	for _, a := range to {
		if err := c.Rcpt(a.Address); err != nil {
			return fmt.Errorf("the mail server refused to send to %s: %w", a.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("the mail server refused the email: %w", err)
	}
	if _, err := w.Write(m.message(from, to, subject, body)); err != nil {
		return fmt.Errorf("sending the email failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("the mail server refused the email: %w", err)
	}
	_ = c.Quit()
	return nil
}

// dial looks the server's name up and connects to the first of its
// addresses that answers, all through the Mailer's network.
func (m *Mailer) dial(ctx context.Context, host string, port int) (net.Conn, error) {
	addrs := []string{host}
	if net.ParseIP(host) == nil {
		var err error
		if addrs, err = m.Network.LookupHost(ctx, host); err != nil {
			return nil, err
		}
	}
	var last error
	for _, a := range addrs {
		conn, err := m.Network.Dial(ctx, "tcp", net.JoinHostPort(a, strconv.Itoa(port)))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	if last == nil {
		last = errors.New("its name has no address")
	}
	return nil, last
}

func (m *Mailer) tlsConfig(host string) *tls.Config {
	if m.TLS != nil {
		return m.TLS(host)
	}
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// message is the email as sent: plain text, in UTF-8. Nothing from a
// torrent (its name) can add a header: header values are encoded, and line
// breaks in them are removed first.
func (m *Mailer) message(from *mail.Address, to []*mail.Address, subject, body string) []byte {
	now := time.Now
	if m.now != nil {
		now = m.now
	}
	addrs := make([]string, len(to))
	for i, a := range to {
		addrs[i] = a.String()
	}
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	domain := from.Address[strings.LastIndexByte(from.Address, '@')+1:]

	var b bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	header("From", from.String())
	header("To", strings.Join(addrs, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", oneLine(subject)))
	header("Date", now().Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	header("Auto-Submitted", "auto-generated") // so vacation replies aren't sent back
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = qp.Close()
	return b.Bytes()
}

// oneLine joins a value's lines with spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

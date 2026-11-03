package notify

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a mail server on 127.0.0.1 for tests: just enough SMTP for
// Go's client (EHLO, STARTTLS, AUTH PLAIN, MAIL, RCPT, DATA, QUIT), with a
// certificate of its own that the tests' Mailer trusts.
type fakeSMTP struct {
	ln   net.Listener
	port int
	cert tls.Certificate
	pool *x509.CertPool

	// How it behaves.
	implicitTLS bool   // TLS from the first byte (port 465 style)
	starttls    bool   // offers STARTTLS
	user, pass  string // AUTH PLAIN wants these; empty takes no AUTH
	failData    int    // refuses this many emails at DATA first (a busy server)

	mu    sync.Mutex
	mails []received
	auths []string // what AUTH PLAIN was given, "user:pass"
}

type received struct {
	from string
	to   []string
	data string
	tls  bool
}

func startSMTP(t *testing.T, setup func(*fakeSMTP)) *fakeSMTP {
	t.Helper()
	s := &fakeSMTP{starttls: true}
	if setup != nil {
		setup(s)
	}
	s.cert, s.pool = selfSigned(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.ln, s.port = ln, ln.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

// trust is the Mailer's TLS settings for this server.
func (s *fakeSMTP) trust(host string) *tls.Config {
	return &tls.Config{ServerName: host, RootCAs: s.pool, MinVersion: tls.VersionTLS12}
}

func (s *fakeSMTP) received() []received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]received(nil), s.mails...)
}

func (s *fakeSMTP) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	secure := false
	if s.implicitTLS {
		c = tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}})
		secure = true
	}
	tp := textproto.NewConn(c)
	_ = tp.PrintfLine("220 fake.test ESMTP")
	var m received
	authed := s.user == ""
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			lines := []string{"250-fake.test"}
			if s.starttls && !secure {
				lines = append(lines, "250-STARTTLS")
			}
			if s.user != "" {
				lines = append(lines, "250-AUTH PLAIN")
			}
			lines = append(lines, "250 8BITMIME")
			for _, l := range lines {
				_ = tp.PrintfLine("%s", l)
			}
		case "STARTTLS":
			_ = tp.PrintfLine("220 go ahead")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}})
			if tc.Handshake() != nil {
				return
			}
			c, secure = tc, true
			tp = textproto.NewConn(c)
		case "AUTH":
			_, cred, _ := strings.Cut(arg, " ")
			b, _ := base64.StdEncoding.DecodeString(cred)
			parts := strings.Split(string(b), "\x00")
			if len(parts) == 3 {
				s.mu.Lock()
				s.auths = append(s.auths, parts[1]+":"+parts[2])
				s.mu.Unlock()
			}
			if len(parts) == 3 && parts[1] == s.user && parts[2] == s.pass {
				authed = true
				_ = tp.PrintfLine("235 ok")
			} else {
				_ = tp.PrintfLine("535 5.7.8 Authentication credentials invalid")
			}
		case "MAIL":
			if !authed {
				_ = tp.PrintfLine("530 5.7.0 Authentication required")
				continue
			}
			addr, _, _ := strings.Cut(strings.TrimPrefix(arg, "FROM:"), " ") // after it: BODY=8BITMIME
			m = received{from: strings.Trim(addr, "<>"), tls: secure}
			_ = tp.PrintfLine("250 ok")
		case "RCPT":
			m.to = append(m.to, strings.Trim(strings.TrimPrefix(arg, "TO:"), "<>"))
			_ = tp.PrintfLine("250 ok")
		case "DATA":
			s.mu.Lock()
			busy := s.failData > 0
			if busy {
				s.failData--
			}
			s.mu.Unlock()
			if busy {
				_ = tp.PrintfLine("421 4.3.2 try again later")
				return
			}
			_ = tp.PrintfLine("354 go ahead")
			b, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			m.data = string(b)
			s.mu.Lock()
			s.mails = append(s.mails, m)
			s.mu.Unlock()
			_ = tp.PrintfLine("250 queued")
		case "QUIT":
			_ = tp.PrintfLine("221 bye")
			return
		default:
			_ = tp.PrintfLine("502 not here")
		}
	}
}

// selfSigned makes a certificate for localhost and 127.0.0.1, and a pool
// that trusts it.
func selfSigned(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// readMail parses a received email's headers, and returns its body as sent
// (quoted-printable). Lines end in "\n": the server read them that way.
func readMail(t *testing.T, data string) (textproto.MIMEHeader, string) {
	t.Helper()
	r := textproto.NewReader(bufio.NewReader(strings.NewReader(data)))
	h, err := r.ReadMIMEHeader()
	if err != nil {
		t.Fatalf("not an email: %v\n%s", err, data)
	}
	_, body, _ := strings.Cut(data, "\n\n")
	return h, body
}

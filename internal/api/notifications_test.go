package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/saltglass/umbra/internal/settings"
)

// fakeMailer records the emails it's asked to send, or fails with err.
type fakeMailer struct {
	mu   sync.Mutex
	sent []settings.Notifications
	err  error
}

func (m *fakeMailer) Send(_ context.Context, n settings.Notifications, _, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, n)
	return nil
}

// Settings → Notifications is saved and read back without its password, and
// the test email uses what's on the page (with the stored password).
func TestNotificationsSettings(t *testing.T) {
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)

	var got map[string]any
	if c := e.do(t, "GET", "/settings/notifications", "", &got); c != 200 || got["enabled"] != false || got["port"] != float64(587) || got["onFinished"] != true {
		t.Fatalf("defaults: %d %v", c, got)
	}
	body := `{"enabled":true,"host":"smtp.example.com","port":587,"security":"starttls","username":"me","password":"the-mail-password",
		"from":"umbra@example.com","to":"dan@example.com","onFinished":true,"onError":true,"onVpn":false,"onLowDisk":true}`
	if c := e.do(t, "PUT", "/settings/notifications", body, &got); c != 200 || got["passwordSet"] != true || got["onVpn"] != false {
		t.Fatalf("save: %d %v", c, got)
	}
	got = nil
	if e.do(t, "GET", "/settings/notifications", "", &got); got["passwordSet"] != true || got["password"] != nil {
		t.Errorf("read back: %v", got)
	}

	// The test email: the page's port, the stored password; nothing saved.
	test := strings.Replace(strings.Replace(body, `"port":587`, `"port":465`, 1), `"password":"the-mail-password",`, "", 1)
	if c := e.do(t, "POST", "/settings/notifications/test", test, nil); c != 204 {
		t.Fatalf("test: %d", c)
	}
	if len(e.mailer.sent) != 1 || e.mailer.sent[0].Port != 465 || e.mailer.sent[0].Password != "the-mail-password" {
		t.Errorf("tested with %+v", e.mailer.sent)
	}
	if e.settings.Notifications().Port != 587 {
		t.Error("the test saved")
	}

	// The mail server's refusal is shown as it said it.
	e.mailer.err = errors.New("the mail server refused the username or password: 535 5.7.8 bad credentials")
	var er struct {
		Code, Message string
	}
	if c := e.do(t, "POST", "/settings/notifications/test", test, &er); c != 502 || er.Code != "mail_failed" || !strings.Contains(er.Message, "refused the username or password") {
		t.Errorf("a refusal: %d %+v", c, er)
	}
	// Half-filled: said so, nothing sent.
	var fields struct {
		Fields map[string]string `json:"fields"`
	}
	if c := e.do(t, "POST", "/settings/notifications/test", strings.Replace(test, `"to":"dan@example.com"`, `"to":"nobody"`, 1), &fields); c != 422 || fields.Fields["to"] == "" {
		t.Errorf("a bad address: %d %+v", c, fields)
	}
}

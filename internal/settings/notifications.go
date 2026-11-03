package settings

import (
	"context"
	"net"
	"net/mail"
	"strings"

	"github.com/saltglass/umbra/internal/validation"
)

// GroupNotifications is Settings → Notifications: email when something
// happens that someone should hear about.
const GroupNotifications = "notifications"

// notificationsPasswordField names the sealed mail password for sealedKeep.
const notificationsPasswordField = "notifications.password"

// How the connection to the mail server is protected.
const (
	// MailSTARTTLS starts plain and switches to TLS (port 587, the usual).
	MailSTARTTLS = "starttls"
	// MailTLS is TLS from the start (port 465).
	MailTLS = "tls"
	// MailPlain is no encryption at all: only for a relay on the same
	// computer or network that needs no password.
	MailPlain = "none"
)

// Notifications is Settings → Notifications. Umbra sends mail through a mail
// service the person already has; it runs no mail server of its own.
type Notifications struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"`
	Username string `json:"username"`
	// Password is stored encrypted and never sent to the browser or logged.
	Password string `json:"-"`
	From     string `json:"from"`
	// To is one address or several, separated by commas.
	To string `json:"to"`

	// What sends an email.
	OnFinished bool `json:"onFinished"`
	OnError    bool `json:"onError"`
	OnVPN      bool `json:"onVpn"`
	OnLowDisk  bool `json:"onLowDisk"`
}

// DefaultNotifications is off, with every kind of email chosen for when it's
// turned on.
func DefaultNotifications() Notifications {
	return Notifications{
		Port: 587, Security: MailSTARTTLS,
		OnFinished: true, OnError: true, OnVPN: true, OnLowDisk: true,
	}
}

// Ready says email is on and has what it needs to send.
func (n Notifications) Ready() bool {
	return n.Enabled && n.Host != "" && n.From != "" && n.To != ""
}

type storedNotifications struct {
	Notifications
	PasswordSealed string `json:"passwordSealed,omitempty"`
}

// NotificationsUpdate is a change to Notifications. Password nil keeps the
// stored one; pointing at "" removes it.
type NotificationsUpdate struct {
	Notifications
	Password *string
}

// Notifications returns Settings → Notifications.
func (s *Service) Notifications() Notifications {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.notifications
}

// CheckNotifications checks u without saving it, and returns the settings it
// would make (with the stored password when u keeps it). The test email uses
// it, so what's on the page can be tried before it's saved.
func (s *Service) CheckNotifications(u NotificationsUpdate) (Notifications, error) {
	s.mu.RLock()
	next := s.nextNotifications(u)
	s.mu.RUnlock()
	var errs validation.Errors
	checkNotifications(next, &errs)
	return next, errs.Err()
}

// SaveNotifications checks and stores u.
func (s *Service) SaveNotifications(ctx context.Context, u NotificationsUpdate) (Notifications, error) {
	s.mu.Lock()
	next := s.nextNotifications(u)
	var errs validation.Errors
	checkNotifications(next, &errs)
	if err := errs.Err(); err != nil {
		s.mu.Unlock()
		return Notifications{}, err
	}
	sealed, err := s.sealOrKeep(notificationsPasswordField, next.Password)
	if err == nil && u.Password != nil && next.Password == "" {
		delete(s.sealedKeep, notificationsPasswordField) // removed on purpose
		sealed = ""
	}
	if err == nil {
		err = s.put(ctx, GroupNotifications, storedNotifications{Notifications: next, PasswordSealed: sealed})
	}
	if err == nil {
		s.notifications = next
	}
	s.mu.Unlock()
	if err != nil {
		return Notifications{}, err
	}
	s.notify(GroupNotifications)
	return next, nil
}

// nextNotifications is u tidied, with the stored password unless u changes
// it. The caller holds s.mu.
func (s *Service) nextNotifications(u NotificationsUpdate) Notifications {
	next := u.Notifications
	next.Host = strings.TrimSpace(next.Host)
	next.Username = strings.TrimSpace(next.Username)
	next.From = strings.TrimSpace(next.From)
	next.To = strings.TrimSpace(next.To)
	next.Password = s.notifications.Password
	if u.Password != nil {
		next.Password = *u.Password
	}
	return next
}

func checkNotifications(n Notifications, errs *validation.Errors) {
	if n.Port < 1 || n.Port > 65535 {
		errs.Add("port", "Enter the mail server's port: usually 587, or 465 for TLS.")
	}
	switch n.Security {
	case MailSTARTTLS, MailTLS:
	case MailPlain:
		if (n.Username != "" || n.Password != "") && !loopbackHost(n.Host) {
			errs.Add("security", "Choose STARTTLS or TLS: Umbra sends a password only over an encrypted connection.")
		}
	default:
		errs.Add("security", "Choose STARTTLS, TLS or none.")
	}
	if n.Host != "" && (strings.ContainsAny(n.Host, " /:@") && net.ParseIP(n.Host) == nil) {
		errs.Add("host", "Enter the mail server's name alone, like smtp.example.com (the port goes below).")
	}
	if n.From != "" {
		if _, err := mail.ParseAddress(n.From); err != nil {
			errs.Add("from", "Enter one email address, like umbra@example.com.")
		}
	}
	if n.To != "" {
		if _, err := mail.ParseAddressList(n.To); err != nil {
			errs.Add("to", "Enter an email address, or several separated by commas.")
		}
	}
	if n.Enabled {
		if n.Host == "" {
			errs.Add("host", "Enter your mail service's server, like smtp.example.com.")
		}
		if n.From == "" {
			errs.Add("from", "Enter the address the emails come from.")
		}
		if n.To == "" {
			errs.Add("to", "Enter the address to send them to.")
		}
	}
}

// loopbackHost says host is this computer, where an unencrypted connection
// never crosses a network.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Service) loadNotifications(ctx context.Context) error {
	st := storedNotifications{Notifications: DefaultNotifications()}
	if _, err := s.load(ctx, GroupNotifications, &st); err != nil {
		return err
	}
	v := st.Notifications
	v.Password = s.openSecret(notificationsPasswordField, st.PasswordSealed)
	s.notifications = v
	return nil
}

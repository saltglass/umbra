package logs

import (
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// Hiding secrets from log lines, before they are written anywhere. Code
// shouldn't log secrets in the first place; this is the second line of
// defence, for what slips through in an error message or an address.

// Hidden replaces a secret.
const Hidden = "[hidden]"

// knownSecrets are exact values to hide wherever they appear, registered
// with HideValue (the launch token, for one).
var knownSecrets struct {
	sync.RWMutex
	values []string
}

// minHiddenLen keeps HideValue from hiding short, common text.
const minHiddenLen = 8

// HideValue makes every later log line hide value wherever it appears.
// It is for secrets known at startup; values shorter than 8 characters
// are ignored, so a typo can't blank out ordinary words.
func HideValue(value string) {
	if len(value) < minHiddenLen {
		return
	}
	knownSecrets.Lock()
	defer knownSecrets.Unlock()
	knownSecrets.values = append(knownSecrets.values, value)
}

func hideKnown(s string) string {
	knownSecrets.RLock()
	defer knownSecrets.RUnlock()
	for _, v := range knownSecrets.values {
		s = strings.ReplaceAll(s, v, Hidden)
	}
	return s
}

// sensitiveKeys are attribute names (or parts of them) whose values are
// always secret.
var sensitiveKeys = []string{
	"password", "passwd", "secret", "token", "apikey", "api_key", "passkey",
	"privatekey", "private_key", "presharedkey", "preshared_key", "cookie",
	"authorization", "credential", "ticket",
}

func sensitiveKey(key string) bool {
	k := strings.ToLower(key)
	if i := strings.LastIndexByte(k, '.'); i >= 0 {
		k = k[i+1:]
	}
	if k == "key" {
		return true
	}
	for _, s := range sensitiveKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// sensitiveParams are query parameters that carry credentials (indexers'
// and trackers' links put them there).
var sensitiveParams = map[string]bool{
	"apikey": true, "api_key": true, "passkey": true, "token": true, "key": true,
	"secret": true, "password": true, "pass": true, "auth": true, "authkey": true,
	"sig": true, "signature": true, "torrent_pass": true, "uid": true,
	// A desktop app window's sign-in ticket (/desktop/start?ticket=…).
	"ticket": true,
}

func redactAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		members := v.Group()
		clean := make([]any, len(members))
		for i, m := range members {
			clean[i] = redactAttr(m)
		}
		return slog.Group(a.Key, clean...)
	}
	if sensitiveKey(a.Key) {
		return slog.String(a.Key, Hidden)
	}
	switch v.Kind() {
	case slog.KindString, slog.KindAny:
		// Errors and other values as text, so what they say can be
		// checked too.
		return slog.String(a.Key, redactText(v.String()))
	}
	return slog.Attr{Key: a.Key, Value: v}
}

var (
	urlPattern    = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)
	magnetPattern = regexp.MustCompile(`magnet:\?[^\s"'<>]+`)
	wgKeyPattern  = regexp.MustCompile(`(?i)\b(private\s*key|preshared\s*key)(\s*[=:]\s*)\S+`)
	bearerPattern = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	// A ticket in an address without a scheme, such as the path
	// /desktop/start?ticket=… (addresses with one go through redactURL).
	ticketPattern = regexp.MustCompile(`(?i)([?&]ticket=)[^&\s"'<>#]+`)
	// A path part that looks like a passkey: long, letters and digits.
	passkeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,}$`)
)

// redactText hides the secrets in a piece of text.
func redactText(s string) string {
	if s == "" {
		return s
	}
	s = hideKnown(s)
	s = magnetPattern.ReplaceAllStringFunc(s, redactMagnet)
	s = urlPattern.ReplaceAllStringFunc(s, redactURL)
	s = wgKeyPattern.ReplaceAllString(s, "${1}${2}"+Hidden)
	s = bearerPattern.ReplaceAllString(s, "${1} "+Hidden)
	s = ticketPattern.ReplaceAllString(s, "${1}"+Hidden)
	return s
}

// redactURL hides an address's password, its credential parameters and
// any path part that looks like a passkey. It works on the text as it is,
// so the rest reads as it was written.
func redactURL(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw
	}
	rest, fragment, hasFragment := strings.Cut(rest, "#")
	rest, query, hasQuery := strings.Cut(rest, "?")
	host, path, hasPath := strings.Cut(rest, "/")
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		if user, _, hasPass := strings.Cut(host[:at], ":"); hasPass {
			host = user + ":" + Hidden + host[at:]
		}
	}
	out := scheme + "://" + host
	if hasPath {
		parts := strings.Split(path, "/")
		for i, p := range parts {
			if passkeyPattern.MatchString(p) && strings.ContainsAny(p, "0123456789") && strings.IndexFunc(p, isLetter) >= 0 {
				parts[i] = Hidden
			}
		}
		out += "/" + strings.Join(parts, "/")
	}
	if hasQuery {
		out += "?" + redactQuery(query)
	}
	if hasFragment {
		out += "#" + fragment
	}
	return out
}

// redactQuery hides the values of credential parameters.
func redactQuery(query string) string {
	pairs := strings.Split(query, "&")
	for i, pair := range pairs {
		k, _, hasValue := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(k)
		if err != nil {
			name = k
		}
		if hasValue && sensitiveParams[strings.ToLower(name)] {
			pairs[i] = k + "=" + Hidden
		}
	}
	return strings.Join(pairs, "&")
}

// redactMagnet hides the secrets in a magnet link's trackers (written out
// unescaped, to be readable; it's a log line, not a link to use).
func redactMagnet(raw string) string {
	pairs := strings.Split(strings.TrimPrefix(raw, "magnet:?"), "&")
	for i, pair := range pairs {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		switch k {
		case "tr", "ws", "as", "xs":
			if d, err := url.QueryUnescape(v); err == nil {
				if clean := redactURL(d); clean != d {
					pairs[i] = k + "=" + clean
				}
			} else {
				pairs[i] = k + "=" + Hidden
			}
		}
	}
	return "magnet:?" + strings.Join(pairs, "&")
}

func isLetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

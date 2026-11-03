package api

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProvider is an OpenID Connect provider laid out like Authentik: its
// issuer is /application/o/<slug>/ (with the trailing slash), its other
// endpoints sit under /application/o/, it signs with RS256 and puts the
// groups claim in the ID token. It checks PKCE, the client and the
// redirect address as a real provider does. Who "signs in" there is
// whatever the test sets in user.
type fakeProvider struct {
	srv      *httptest.Server
	key      *rsa.PrivateKey
	clientID string
	secret   string

	mu sync.Mutex
	// user is who approves at the provider; groupsInUserinfo moves the
	// groups claim out of the ID token; hs256 signs with the client
	// secret; issuerSays overrides the issuer discovery reports.
	user             fakeUser
	groupsInUserinfo bool
	hs256            bool
	issuerSays       string
	codes            map[string]fakeGrant
}

type fakeUser struct {
	sub    string
	groups []string
}

type fakeGrant struct {
	user                         fakeUser
	nonce, challenge, redirectTo string
}

func startFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key, clientID: "umbra-client", secret: "client-secret-123", codes: map[string]fakeGrant{},
		user: fakeUser{sub: "dan-at-authentik", groups: []string{"umbra-users"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /application/o/umbra/.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /application/o/umbra/jwks/", p.jwks)
	mux.HandleFunc("GET /application/o/authorize/", p.authorize)
	mux.HandleFunc("POST /application/o/token/", p.token)
	mux.HandleFunc("GET /application/o/userinfo/", p.userinfo)
	// Every answer is JSON, as a real provider's (oauth2 reads a token
	// answer by its type).
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeProvider) issuer() string { return p.srv.URL + "/application/o/umbra/" }

func (p *fakeProvider) set(f func(*fakeProvider)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

func (p *fakeProvider) discovery(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	iss := p.issuer()
	if p.issuerSays != "" {
		iss = p.issuerSays
	}
	p.mu.Unlock()
	base := p.srv.URL + "/application/o/"
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer": iss, "authorization_endpoint": base + "authorize/", "token_endpoint": base + "token/",
		"userinfo_endpoint": base + "userinfo/", "jwks_uri": p.issuer() + "jwks/",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"response_types_supported":              []string{"code"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (p *fakeProvider) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := p.key.PublicKey
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
		"n": b64(pub.N.Bytes()), "e": b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

// authorize is the person approving at the provider: straight back to
// Umbra with a code.
func (p *fakeProvider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != p.clientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || !strings.Contains(q.Get("scope"), "openid") {
		http.Error(w, "bad authorize request: "+r.URL.RawQuery, http.StatusBadRequest)
		return
	}
	code := b64([]byte(time.Now().String() + q.Get("state")))
	p.mu.Lock()
	p.codes[code] = fakeGrant{user: p.user, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectTo: q.Get("redirect_uri")}
	p.mu.Unlock()
	back, _ := url.Parse(q.Get("redirect_uri"))
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (p *fakeProvider) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	p.mu.Lock()
	g, known := p.codes[r.PostForm.Get("code")]
	inUserinfo, hs := p.groupsInUserinfo, p.hs256
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case id != p.clientID || secret != p.secret:
		writeOAuthError(w, "invalid_client", "Client ID or secret is wrong")
		return
	case !known || g.redirectTo != r.PostForm.Get("redirect_uri"):
		writeOAuthError(w, "invalid_grant", "The code isn't valid")
		return
	case b64(sum[:]) != g.challenge:
		writeOAuthError(w, "invalid_grant", "PKCE verification failed")
		return
	}
	p.mu.Lock()
	delete(p.codes, r.PostForm.Get("code")) // a code is good once
	p.mu.Unlock()
	claims := map[string]any{
		"iss": p.issuer(), "sub": g.user.sub, "aud": p.clientID, "nonce": g.nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "preferred_username": g.user.sub,
	}
	if !inUserinfo {
		claims["groups"] = g.user.groups
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "access-" + g.user.sub, "token_type": "Bearer", "expires_in": 300,
		"id_token": p.sign(claims, hs),
	})
}

func (p *fakeProvider) userinfo(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer access-")
	p.mu.Lock()
	u := p.user
	p.mu.Unlock()
	if sub != u.sub {
		http.Error(w, "bad token", http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"sub": u.sub, "groups": u.groups})
}

// sign makes a JWT: RS256 with the provider's key, or HS256 with the
// client secret (Authentik's provider without a signing key).
func (p *fakeProvider) sign(claims map[string]any, hs256 bool) string {
	alg := "RS256"
	if hs256 {
		alg = "HS256"
	}
	head, _ := json.Marshal(map[string]string{"alg": alg, "kid": "k1", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	signing := b64(head) + "." + b64(body)
	var sig []byte
	if hs256 {
		m := hmac.New(sha256.New, []byte(p.secret))
		m.Write([]byte(signing))
		sig = m.Sum(nil)
	} else {
		h := sha256.Sum256([]byte(signing))
		sig, _ = rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, h[:])
	}
	return signing + "." + b64(sig)
}

func writeOAuthError(w http.ResponseWriter, code, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// newBrowser is a browser with its own cookies that follows redirects
// (to the provider and back) and says where it ended up.
func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// visit follows a navigation to its end and gives the final page's path
// and query (Umbra serves no pages in these tests, so it's a 404 there).
func visit(t *testing.T, b *http.Client, to string) (path string, q url.Values) {
	t.Helper()
	resp, err := b.Get(to)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Request.URL.Path, resp.Request.URL.Query()
}

// ssoEnv is Umbra with an account (signed in in e.browser) and single
// sign-on set up against a fake provider.
func ssoEnv(t *testing.T) (*env, *fakeProvider) {
	t.Helper()
	e := newEnv(t)
	e.do(t, "POST", "/auth/setup", `{"username":"dan","password":"a-good-password"}`, nil)
	p := startFakeProvider(t)
	var s map[string]any
	body := `{"enabled":true,"issuer":"` + p.issuer() + `","clientId":"` + p.clientID + `","clientSecret":"` + p.secret + `","requiredGroup":""}`
	if c := e.do(t, "PUT", "/settings/sso", body, &s); c != 200 {
		t.Fatalf("set up sso: %d %v", c, s)
	}
	if s["redirectUri"] != e.srv.URL+"/api/v1/auth/sso/callback" || s["clientSecretSet"] != true || s["clientSecret"] != nil || s["linked"] != false {
		t.Errorf("sso settings = %v", s)
	}
	return e, p
}

func TestSSOSignsInOnlyTheLinkedAccount(t *testing.T) {
	e, p := ssoEnv(t)
	start := e.srv.URL + "/api/v1/auth/sso/start"

	var st map[string]any
	e.do(t, "GET", "/auth/state", "", &st)
	if st["ssoEnabled"] != true {
		t.Errorf("auth state = %v", st)
	}
	// Not linked yet: the provider's account gets nowhere.
	if path, q := visit(t, newBrowser(), start); path != "/login" || q.Get("sso") != "not_linked" {
		t.Errorf("before linking: %s %v", path, q)
	}

	// Link, from the signed-in browser.
	if path, q := visit(t, e.browser, start+"?link=true"); path != "/settings/security" || q.Get("sso") != "linked" {
		t.Fatalf("link: %s %v", path, q)
	}
	var s map[string]any
	e.do(t, "GET", "/settings/sso", "", &s)
	if s["linked"] != true {
		t.Errorf("not linked after linking: %v", s)
	}
	e.do(t, "GET", "/auth/state", "", &st)
	if st["user"].(map[string]any)["ssoLinked"] != true {
		t.Errorf("user = %v", st["user"])
	}
	// Linking needs a signed-in account.
	if path, q := visit(t, newBrowser(), start+"?link=true"); path != "/login" || q.Get("sso") != "expired" {
		t.Errorf("linking signed out: %s %v", path, q)
	}

	// Now a new browser signs in through the provider.
	b := newBrowser()
	if path, q := visit(t, b, start); path != "/" || len(q) != 0 {
		t.Fatalf("sign in: %s %v", path, q)
	}
	resp, err := b.Get(e.srv.URL + "/api/v1/auth/state")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if got["authenticated"] != true || got["via"] != "session" || got["user"].(map[string]any)["username"] != "dan" {
		t.Errorf("signed in as %v", got)
	}

	// Someone else the provider knows is refused.
	p.set(func(p *fakeProvider) { p.user = fakeUser{sub: "someone-else", groups: []string{"umbra-users"}} })
	if path, q := visit(t, newBrowser(), start); path != "/login" || q.Get("sso") != "not_linked" {
		t.Errorf("another provider account: %s %v", path, q)
	}
}

func TestSSORequiredGroup(t *testing.T) {
	e, p := ssoEnv(t)
	start := e.srv.URL + "/api/v1/auth/sso/start"
	visit(t, e.browser, start+"?link=true")
	body := `{"enabled":true,"issuer":"` + p.issuer() + `","clientId":"` + p.clientID + `","requiredGroup":"umbra-users"}`
	if c := e.do(t, "PUT", "/settings/sso", body, nil); c != 200 {
		t.Fatalf("set the group: %d", c)
	}
	if path, _ := visit(t, newBrowser(), start); path != "/" {
		t.Errorf("in the group: %s", path)
	}
	// The groups only in the userinfo answer (providers differ).
	p.set(func(p *fakeProvider) { p.groupsInUserinfo = true })
	if path, _ := visit(t, newBrowser(), start); path != "/" {
		t.Errorf("in the group, by userinfo: %s", path)
	}
	p.set(func(p *fakeProvider) { p.user.groups = []string{"family"} })
	if path, q := visit(t, newBrowser(), start); path != "/login" || q.Get("sso") != "not_in_group" {
		t.Errorf("not in the group: %s %v", path, q)
	}
}

// The flow is tied to the browser that started it and works once; the
// provider's refusals and Authentik's misconfigurations come back in
// words.
func TestSSOFlowProblems(t *testing.T) {
	e, p := ssoEnv(t)
	start := e.srv.URL + "/api/v1/auth/sso/start"
	visit(t, e.browser, start+"?link=true")

	// Started in one browser, finished in another (no state cookie there).
	a := newBrowser()
	a.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := a.Get(start)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	toProvider := resp.Header.Get("Location")
	if !strings.HasPrefix(toProvider, p.srv.URL+"/application/o/authorize/") {
		t.Fatalf("start went to %q", toProvider)
	}
	if path, q := visit(t, newBrowser(), toProvider); path != "/login" || q.Get("sso") != "expired" {
		t.Errorf("finished in another browser: %s %v", path, q)
	}

	// A callback used twice: the second is refused.
	b := newBrowser()
	var callback string
	b.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if strings.HasSuffix(req.URL.Path, "/auth/sso/callback") {
			callback = req.URL.String()
		}
		return nil
	}
	if path, _ := visit(t, b, start); path != "/" {
		t.Fatalf("sign in: %s", path)
	}
	// (Signed in by then, so the problem shows in Settings.)
	if path, q := visit(t, b, callback); path != "/settings/security" || q.Get("sso") != "expired" {
		t.Errorf("the same callback again: %s %v", path, q)
	}

	// Refused at the provider.
	if path, q := visit(t, newBrowser(), e.srv.URL+"/api/v1/auth/sso/callback?error=access_denied&error_description=Permission+denied"); path != "/login" || q.Get("sso") != "denied" || q.Get("detail") != "Permission denied" {
		t.Errorf("refused at the provider: %s %v", path, q)
	}

	// Authentik's provider without a signing key signs with the secret.
	p.set(func(p *fakeProvider) { p.hs256 = true })
	if path, q := visit(t, newBrowser(), start); path != "/login" || q.Get("sso") != "failed" || !strings.Contains(q.Get("detail"), "signing key") {
		t.Errorf("HS256: %s %v", path, q)
	}
	p.set(func(p *fakeProvider) { p.hs256 = false })

	// A wrong client secret.
	body := `{"enabled":true,"issuer":"` + p.issuer() + `","clientId":"` + p.clientID + `","clientSecret":"wrong","requiredGroup":""}`
	e.do(t, "PUT", "/settings/sso", body, nil)
	if path, q := visit(t, newBrowser(), start); q.Get("sso") != "failed" || !strings.Contains(q.Get("detail"), "Client ID or secret is wrong") || strings.Contains(q.Get("detail"), "wrong\"") {
		t.Errorf("a wrong secret: %s %v", path, q)
	}
}

// The issuer must match exactly; Authentik's ends in a slash, and leaving
// it off is the usual mistake.
func TestSSOIssuerMismatchIsExplained(t *testing.T) {
	e, p := ssoEnv(t)
	body := `{"enabled":true,"issuer":"` + strings.TrimSuffix(p.issuer(), "/") + `","clientId":"` + p.clientID + `","requiredGroup":""}`
	e.do(t, "PUT", "/settings/sso", body, nil)
	// Discovery is at the issuer plus /.well-known either way, and the
	// provider answers with its own issuer, slash and all, as Authentik
	// does.
	path, q := visit(t, newBrowser(), e.srv.URL+"/api/v1/auth/sso/start")
	if path != "/login" || q.Get("sso") != "failed" || !strings.Contains(q.Get("detail"), "trailing slash") {
		t.Errorf("mismatched issuer: %s %v", path, q)
	}
}

// Password sign-in can only be turned off once single sign-on is linked,
// and then single sign-on can't be turned off or unlinked.
func TestTurningPasswordSignInOff(t *testing.T) {
	e, p := ssoEnv(t)
	off := `{"localLoginEnabled":false,"bypassNetworks":[],"trustedProxies":[],"sessionDays":30}`
	on := `{"localLoginEnabled":true,"bypassNetworks":[],"trustedProxies":[],"sessionDays":30}`
	var er map[string]any
	if c := e.do(t, "PUT", "/settings/security", off, &er); c != 422 {
		t.Errorf("off before linking: %d %v", c, er)
	}
	visit(t, e.browser, e.srv.URL+"/api/v1/auth/sso/start?link=true")
	if c := e.do(t, "PUT", "/settings/security", off, nil); c != 200 {
		t.Fatalf("off once linked: %d", c)
	}
	if c := e.do(t, "POST", "/auth/login", `{"username":"dan","password":"a-good-password"}`, nil); c != 403 {
		t.Errorf("password sign-in while off: %d", c)
	}
	if c := e.do(t, "PUT", "/settings/sso", `{"enabled":false,"issuer":"`+p.issuer()+`","clientId":"`+p.clientID+`","requiredGroup":""}`, &er); c != 422 {
		t.Errorf("sso off while password sign-in is off: %d %v", c, er)
	}
	if c := e.do(t, "DELETE", "/auth/sso/link", "", nil); c != 409 {
		t.Errorf("unlink while password sign-in is off: %d", c)
	}
	if c := e.do(t, "PUT", "/settings/security", on, nil); c != 200 {
		t.Fatalf("back on: %d", c)
	}
	if c := e.do(t, "DELETE", "/auth/sso/link", "", nil); c != 204 {
		t.Errorf("unlink: %d", c)
	}
	if path, q := visit(t, newBrowser(), e.srv.URL+"/api/v1/auth/sso/start"); q.Get("sso") != "not_linked" {
		t.Errorf("after unlinking: %s %v", path, q)
	}
}

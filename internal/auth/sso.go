package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/saltglass/umbra/internal/settings"
)

// Single sign-on: OpenID Connect's authorization code flow with PKCE,
// tested against Authentik's behaviour.
//
// It never makes accounts. The account is linked once (Dan, 2026-10-29):
// signed in with the password, the person goes through the provider from
// Settings → Security, and their identity there (issuer and subject) is
// stored on the account. Afterwards that identity signs in to it; any
// other is refused, even one the provider lets into the app. With a
// required group, the person must also be in it, each time.
//
// A flow's state, nonce and PKCE verifier stay in memory for ssoFlowLife;
// the state is also tied to the browser by a cookie (the API layer's job),
// so a sign-in started elsewhere can't be finished in someone's browser.

// The errors SSOFinish gives, which the sign-in page explains.
var (
	ErrSSOOff        = errors.New("single sign-on is off")
	ErrSSOFlowGone   = errors.New("this sign-in took too long or was started elsewhere; try again")
	ErrSSONotLinked  = errors.New("that single sign-on account isn't linked to an Umbra account")
	ErrSSONotInGroup = errors.New("that single sign-on account isn't in the group Umbra requires")
	ErrSSOHS256      = errors.New("the provider signs its tokens with the client secret (HS256); choose a signing key (RS256) for Umbra's provider")
	ErrSSOStillOnly  = errors.New("password sign-in is off, so single sign-on is the only way in; turn password sign-in on first")
)

const (
	ssoFlowLife = 10 * time.Minute
	// ssoMaxFlows bounds the flows kept (each start adds one).
	ssoMaxFlows = 100
	// ssoProviderLife is how long the provider's discovered details are
	// kept before they're fetched again.
	ssoProviderLife = time.Hour
)

// ssoState is Service's single sign-on memory.
type ssoState struct {
	mu    sync.Mutex
	flows map[string]ssoFlow
	// The discovered provider, for issuer, until provAt + ssoProviderLife.
	prov       *oidc.Provider
	provIssuer string
	provAt     time.Time
	// http is the client for the provider (its discovery, keys and token
	// endpoint): the computer's own network; tests swap it.
	http *http.Client
}

type ssoFlow struct {
	verifier, nonce string
	redirectURI     string
	// linkUser is the account to link, or 0 for signing in.
	linkUser int64
	expires  time.Time
}

// SSOStart begins a sign-in (linkUser 0) or a link to linkUser's account,
// and gives the provider address to send the browser to, and the state to
// tie to the browser. redirectURI is Umbra's callback address, as the
// browser reaches it; it must be the one registered with the provider.
func (s *Service) SSOStart(ctx context.Context, redirectURI string, linkUser int64) (authURL, state string, err error) {
	cfg := s.settings.SSO()
	if !cfg.Ready() {
		return "", "", ErrSSOOff
	}
	prov, err := s.ssoProvider(ctx, cfg.Issuer)
	if err != nil {
		return "", "", err
	}
	state, nonce := randomToken(), randomToken()
	verifier := oauth2.GenerateVerifier()
	authURL = ssoConfig(cfg, prov, redirectURI).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))

	s.sso.mu.Lock()
	defer s.sso.mu.Unlock()
	now := s.now()
	for k, f := range s.sso.flows {
		if now.After(f.expires) {
			delete(s.sso.flows, k)
		}
	}
	if len(s.sso.flows) >= ssoMaxFlows {
		// Someone keeps starting and never finishing: drop the oldest.
		oldest := ""
		for k, f := range s.sso.flows {
			if oldest == "" || f.expires.Before(s.sso.flows[oldest].expires) {
				oldest = k
			}
		}
		delete(s.sso.flows, oldest)
	}
	s.sso.flows[state] = ssoFlow{verifier: verifier, nonce: nonce, redirectURI: redirectURI, linkUser: linkUser, expires: now.Add(ssoFlowLife)}
	return authURL, state, nil
}

// SSOResult is a finished flow: a sign-in's session token and account, or
// a link (Linked, with the account).
type SSOResult struct {
	Token  string
	User   *User
	Linked bool
}

// SSOFinish completes a flow with the provider's answer. signedIn is the
// browser's account, if it's signed in (a link must come from the account
// that started it).
func (s *Service) SSOFinish(ctx context.Context, state, code, redirectURI string, c Client, signedIn *User) (SSOResult, error) {
	s.sso.mu.Lock()
	flow, ok := s.sso.flows[state]
	delete(s.sso.flows, state) // a state is good once
	s.sso.mu.Unlock()
	if !ok || s.now().After(flow.expires) || flow.redirectURI != redirectURI {
		return SSOResult{}, ErrSSOFlowGone
	}
	if flow.linkUser != 0 && (signedIn == nil || signedIn.ID != flow.linkUser) {
		return SSOResult{}, ErrSSOFlowGone
	}
	cfg := s.settings.SSO()
	if !cfg.Ready() {
		return SSOResult{}, ErrSSOOff
	}
	prov, err := s.ssoProvider(ctx, cfg.Issuer)
	if err != nil {
		return SSOResult{}, err
	}
	pctx := oidc.ClientContext(ctx, s.sso.http)
	tok, err := ssoConfig(cfg, prov, redirectURI).Exchange(pctx, code, oauth2.VerifierOption(flow.verifier))
	if err != nil {
		return SSOResult{}, fmt.Errorf("the provider didn't accept the sign-in: %w", plainOAuthError(err))
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return SSOResult{}, errors.New("the provider gave no ID token (is the openid scope allowed?)")
	}
	if strings.HasPrefix(tokenAlg(raw), "HS") {
		return SSOResult{}, ErrSSOHS256
	}
	idt, err := prov.Verifier(&oidc.Config{
		ClientID:             cfg.ClientID,
		SupportedSigningAlgs: []string{oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.PS384, oidc.PS512},
		Now:                  s.now,
	}).Verify(pctx, raw)
	if err != nil {
		return SSOResult{}, fmt.Errorf("the provider's ID token can't be trusted: %w", err)
	}
	if idt.Nonce != flow.nonce {
		return SSOResult{}, errors.New("the provider's ID token is for another sign-in (nonce)")
	}
	if cfg.RequiredGroup != "" && !s.inGroup(pctx, prov, tok, idt, cfg.RequiredGroup) {
		return SSOResult{}, ErrSSONotInGroup
	}

	if flow.linkUser != 0 {
		if err := s.linkSSO(ctx, flow.linkUser, idt.Issuer, idt.Subject); err != nil {
			return SSOResult{}, err
		}
		s.logger.Info("single sign-on linked to the account", "username", signedIn.Username)
		u, err := s.userByID(ctx, flow.linkUser)
		return SSOResult{User: u, Linked: true}, err
	}
	u, err := s.userBySSO(ctx, idt.Issuer, idt.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		return SSOResult{}, ErrSSONotLinked
	}
	if err != nil {
		return SSOResult{}, err
	}
	token, err := s.createSession(ctx, u.ID, c)
	if err != nil {
		return SSOResult{}, err
	}
	s.touchLogin(ctx, u)
	s.logger.Info("signed in with single sign-on", "username", u.Username, "client", c.IP)
	return SSOResult{Token: token, User: u}, nil
}

// SSOUnlink forgets the account's single sign-on identity. Refused while
// password sign-in is off, since it would lock everyone out.
func (s *Service) SSOUnlink(ctx context.Context, userID int64) error {
	if !s.settings.Security().LocalLoginEnabled {
		return ErrSSOStillOnly
	}
	_, err := s.db.DB.NewUpdate().Model((*User)(nil)).
		Set("oidc_issuer = NULL").Set("oidc_subject = NULL").
		Where("id = ?", userID).Exec(ctx)
	if err == nil {
		s.logger.Info("single sign-on unlinked from the account", "user", userID)
	}
	return err
}

// SSOLinked says an account is linked to the current provider, so single
// sign-on can stand in for password sign-in.
func (s *Service) SSOLinked(ctx context.Context) (bool, error) {
	cfg := s.settings.SSO()
	if !cfg.Ready() {
		return false, nil
	}
	n, err := s.db.DB.NewSelect().Model((*User)(nil)).
		Where("oidc_issuer = ? AND oidc_subject IS NOT NULL", cfg.Issuer).Count(ctx)
	return n > 0, err
}

func (s *Service) linkSSO(ctx context.Context, userID int64, issuer, subject string) error {
	_, err := s.db.DB.NewUpdate().Model((*User)(nil)).
		Set("oidc_issuer = ?", issuer).Set("oidc_subject = ?", subject).
		Where("id = ?", userID).Exec(ctx)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return errors.New("that single sign-on account is linked to another Umbra account already")
	}
	return err
}

func (s *Service) userBySSO(ctx context.Context, issuer, subject string) (*User, error) {
	u := new(User)
	err := s.db.DB.NewSelect().Model(u).Where("oidc_issuer = ? AND oidc_subject = ?", issuer, subject).Limit(1).Scan(ctx)
	if err != nil {
		return nil, err
	}
	return u, nil
}

// inGroup checks the groups claim of the ID token, and of the userinfo
// answer when the ID token has none (providers differ in which carries it).
func (s *Service) inGroup(ctx context.Context, prov *oidc.Provider, tok *oauth2.Token, idt *oidc.IDToken, group string) bool {
	var claims struct {
		Groups []string `json:"groups"`
	}
	if err := idt.Claims(&claims); err == nil && claims.Groups != nil {
		return slices.Contains(claims.Groups, group)
	}
	info, err := prov.UserInfo(ctx, oauth2.StaticTokenSource(tok))
	if err != nil {
		s.logger.Warn("couldn't ask the provider for the person's groups", "error", err)
		return false
	}
	if err := info.Claims(&claims); err != nil {
		return false
	}
	return slices.Contains(claims.Groups, group)
}

// ssoProvider is the provider's discovered details, fetched again after
// ssoProviderLife or when the issuer changes.
func (s *Service) ssoProvider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	s.sso.mu.Lock()
	if s.sso.prov != nil && s.sso.provIssuer == issuer && s.now().Sub(s.sso.provAt) < ssoProviderLife {
		p := s.sso.prov
		s.sso.mu.Unlock()
		return p, nil
	}
	client := s.sso.http
	s.sso.mu.Unlock()
	// go-oidc keeps this context for fetching the signing keys later, so
	// it mustn't be the request's (gone when the request ends); the
	// client's timeout bounds each fetch instead.
	prov, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), client), issuer)
	if err != nil {
		// go-oidc: `issuer URL provided to client (...) did not match the
		// issuer URL returned by provider (...)`.
		if strings.Contains(err.Error(), "did not match the issuer") {
			return nil, fmt.Errorf("the provider calls itself by another issuer address than %s (check the trailing slash): %w", issuer, err)
		}
		return nil, fmt.Errorf("couldn't reach the single sign-on provider at %s: %w", issuer, err)
	}
	s.sso.mu.Lock()
	s.sso.prov, s.sso.provIssuer, s.sso.provAt = prov, issuer, s.now()
	s.sso.mu.Unlock()
	return prov, nil
}

func ssoConfig(cfg settings.SSO, prov *oidc.Provider, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret,
		Endpoint: prov.Endpoint(), RedirectURL: redirectURI,
		Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
	}
}

// tokenAlg reads a JWT's signing algorithm from its header.
func tokenAlg(jwt string) string {
	head, _, _ := strings.Cut(jwt, ".")
	b, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return ""
	}
	var h struct {
		Alg string `json:"alg"`
	}
	_ = json.Unmarshal(b, &h)
	return h.Alg
}

// plainOAuthError is the provider's reason without the token endpoint's
// raw answer.
func plainOAuthError(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && re.ErrorCode != "" {
		if re.ErrorDescription != "" {
			return fmt.Errorf("%s (%s)", re.ErrorDescription, re.ErrorCode)
		}
		return errors.New(re.ErrorCode)
	}
	return err
}

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

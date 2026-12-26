// Package oauth handles OAuth2/OIDC authentication with Authentik
package oauth

import (
	"context"
	"errors"
	"fmt"
	"savvy/internal/config"
	"slices"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Provider holds OAuth2 provider configuration
type Provider struct {
	Config   *oauth2.Config
	Verifier *oidc.IDTokenVerifier
}

// NewProvider creates a new OAuth provider instance
func NewProvider(cfg *config.Config) (*Provider, error) {
	return newProvider(context.Background(), cfg)
}

func newProvider(ctx context.Context, cfg *config.Config) (*Provider, error) {
	if !cfg.IsOAuthEnabled() {
		return nil, fmt.Errorf("OAuth is not configured")
	}

	// Initialize OIDC provider
	provider, err := oidc.NewProvider(ctx, cfg.OAuthIssuer)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize OIDC provider: %w", err)
	}

	scopes := []string{oidc.ScopeOpenID, "profile", "email", "groups"}
	if cfg.EnableMCP {
		// offline_access asks for a refresh token, with which the MCP token
		// endpoint checks later that the user is still active (RefreshUpstream).
		scopes = append(scopes, oidc.ScopeOfflineAccess)
	}

	// Configure OAuth2
	oauth2Config := &oauth2.Config{
		ClientID:     cfg.OAuthClientID,
		ClientSecret: cfg.OAuthClientSecret,
		RedirectURL:  cfg.OAuthRedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       scopes,
	}

	// Create ID token verifier
	verifier := provider.Verifier(&oidc.Config{
		ClientID: cfg.OAuthClientID,
	})

	return &Provider{
		Config:   oauth2Config,
		Verifier: verifier,
	}, nil
}

// ErrUpstreamInvalidGrant means the provider rejected the refresh token: the
// user is disabled or deleted, or the token was revoked or already rotated.
var ErrUpstreamInvalidGrant = errors.New("upstream refresh token rejected")

// RefreshUpstream redeems refreshToken at the provider and returns the refresh
// token to keep: the rotated one, or refreshToken if the provider did not
// rotate. A rejection by the provider is ErrUpstreamInvalidGrant; any other
// error (network, 5xx, misconfiguration) says nothing about the user.
func (p *Provider) RefreshUpstream(ctx context.Context, refreshToken string) (string, error) {
	tok, err := p.Config.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	if err != nil {
		var rerr *oauth2.RetrieveError
		if errors.As(err, &rerr) && rerr.ErrorCode == "invalid_grant" {
			return "", ErrUpstreamInvalidGrant
		}
		return "", fmt.Errorf("refresh upstream token: %w", err)
	}
	if tok.RefreshToken == "" {
		return refreshToken, nil
	}
	return tok.RefreshToken, nil
}

// OfflineRefreshToken returns the refresh token of a login token response, or
// "" when the provider did not grant offline_access: such a token ends with
// the provider's SSO session and would get an active user's agents revoked.
// A response without scope granted the requested scopes (RFC 6749 §5.1).
func OfflineRefreshToken(tok *oauth2.Token) string {
	if scope, _ := tok.Extra("scope").(string); scope != "" && !slices.Contains(strings.Fields(scope), oidc.ScopeOfflineAccess) {
		return ""
	}
	return tok.RefreshToken
}

// LazyRefresher redeems refresh tokens at the provider and discovers the
// provider on first use when it was unreachable at startup, so the user check
// starts working once the provider is back instead of after a restart.
type LazyRefresher struct {
	cfg *config.Config
	mu  sync.Mutex
	p   *Provider
}

// NewLazyRefresher returns a refresher that uses p, or discovers the provider
// from cfg when p is nil.
func NewLazyRefresher(cfg *config.Config, p *Provider) *LazyRefresher {
	return &LazyRefresher{cfg: cfg, p: p}
}

// RefreshUpstream works like Provider.RefreshUpstream; while the provider
// cannot be discovered it returns an error that says nothing about the user.
func (l *LazyRefresher) RefreshUpstream(ctx context.Context, refreshToken string) (string, error) {
	l.mu.Lock()
	if l.p == nil {
		// ponytail: discovery runs under the lock, bounded by the caller's timeout; refreshes are rare.
		p, err := newProvider(ctx, l.cfg)
		if err != nil {
			l.mu.Unlock()
			return "", fmt.Errorf("discover oidc provider: %w", err)
		}
		l.p = p
	}
	p := l.p
	l.mu.Unlock()
	return p.RefreshUpstream(ctx, refreshToken)
}

// UserInfo represents user information from OIDC
type UserInfo struct {
	Subject           string   `json:"sub"`
	Issuer            string   `json:"iss"`
	Email             string   `json:"email"`
	EmailVerified     bool     `json:"email_verified"`
	FirstName         string   `json:"given_name"`
	LastName          string   `json:"family_name"`
	PreferredUsername string   `json:"preferred_username"`
	Groups            []string `json:"groups"` // Authentik groups
}

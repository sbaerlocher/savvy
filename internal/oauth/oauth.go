// Package oauth handles OAuth2/OIDC authentication with Authentik
package oauth

import (
	"context"
	"errors"
	"fmt"
	"savvy/internal/config"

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
	if !cfg.IsOAuthEnabled() {
		return nil, fmt.Errorf("OAuth is not configured")
	}

	ctx := context.Background()

	// Initialize OIDC provider
	provider, err := oidc.NewProvider(ctx, cfg.OAuthIssuer)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize OIDC provider: %w", err)
	}

	// Configure OAuth2
	oauth2Config := &oauth2.Config{
		ClientID:     cfg.OAuthClientID,
		ClientSecret: cfg.OAuthClientSecret,
		RedirectURL:  cfg.OAuthRedirectURL,
		Endpoint:     provider.Endpoint(),
		// offline_access asks for a refresh token, with which the MCP token
		// endpoint checks later that the user is still active (RefreshUpstream).
		Scopes: []string{oidc.ScopeOpenID, "profile", "email", "groups", oidc.ScopeOfflineAccess},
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

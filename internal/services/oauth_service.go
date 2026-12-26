// Package services contains business logic.
package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"savvy/internal/models"
	"savvy/internal/repository"
)

// Lifetimes of the OAuth artifacts.
const (
	OAuthCodeTTL    = 10 * time.Minute
	OAuthAccessTTL  = time.Hour
	OAuthRefreshTTL = 30 * 24 * time.Hour
)

// OAuthConsentMaxLoginAge is how recent the OAuth login of an account bound to
// the OIDC provider must be to grant an MCP client access. Otherwise a still
// valid savvy session would let a user the provider has disabled connect again.
const OAuthConsentMaxLoginAge = 10 * time.Minute

// Scopes. The write scope of a resource includes its read scope.
const (
	ScopeCardsRead      = "cards:read"
	ScopeCardsWrite     = "cards:write"
	ScopeVouchersRead   = "vouchers:read"
	ScopeVouchersWrite  = "vouchers:write"
	ScopeGiftCardsRead  = "gift_cards:read"
	ScopeGiftCardsWrite = "gift_cards:write"
	// ScopeSharesWrite allows sharing entries, which shows the recipient their
	// number and PIN. It adds to the write scope of the entry's resource, so a
	// client that was only allowed to edit cannot share.
	ScopeSharesWrite = "shares:write"
	// ScopeOfflineAccess is accepted and changes nothing: a refresh token is always issued.
	ScopeOfflineAccess = "offline_access"
)

// SupportedScopes returns all scopes a client can be granted, in canonical order.
func SupportedScopes() []string {
	return []string{
		ScopeCardsRead, ScopeCardsWrite,
		ScopeVouchersRead, ScopeVouchersWrite,
		ScopeGiftCardsRead, ScopeGiftCardsWrite,
		ScopeSharesWrite,
	}
}

// ReadScopes returns the read scopes among canonical scopes.
func ReadScopes(scopes []string) []string {
	var out []string
	for _, s := range scopes {
		if !isWriteScope(s) {
			out = append(out, s)
		}
	}
	return out
}

// HasWriteScope reports whether one of the scopes allows changes.
func HasWriteScope(scopes []string) bool { return slices.ContainsFunc(scopes, isWriteScope) }

func isWriteScope(scope string) bool { return strings.HasSuffix(scope, ":write") }

// OAuth error codes (RFC 6749 §4.1.2.1 and §5.2, RFC 7591 §3.2.2).
const (
	OAuthErrInvalidRequest          = "invalid_request"
	OAuthErrInvalidClient           = "invalid_client"
	OAuthErrInvalidGrant            = "invalid_grant"
	OAuthErrUnauthorizedClient      = "unauthorized_client"
	OAuthErrUnsupportedGrantType    = "unsupported_grant_type"
	OAuthErrUnsupportedResponseType = "unsupported_response_type"
	OAuthErrInvalidScope            = "invalid_scope"
	OAuthErrAccessDenied            = "access_denied"
	OAuthErrInvalidClientMetadata   = "invalid_client_metadata"
	OAuthErrInvalidRedirectURI      = "invalid_redirect_uri"
)

const (
	oauthTokenBytes        = 32
	oauthMaxClientName     = 100
	oauthMaxRedirectURIs   = 10
	oauthMaxRedirectURILen = 2000
	oauthTokenType         = "Bearer"
)

// ErrOAuthInvalidToken means the access token is unknown, revoked, expired or no
// longer valid for its user. The resource server answers 401.
var ErrOAuthInvalidToken = errors.New("invalid access token")

// ErrOAuthGrantNotFound means the user has no active grant with that ID.
var ErrOAuthGrantNotFound = errors.New("oauth grant not found")

// OAuthError is an error the token and registration endpoints return to the
// client as {"error": Code, "error_description": Description}.
type OAuthError struct {
	Code        string
	Description string
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Description }

func oauthErr(code, description string) *OAuthError {
	return &OAuthError{Code: code, Description: description}
}

// AuthorizeError is an error of the authorization request. RedirectSafe is
// false when client_id or redirect_uri could not be verified: the error must
// then be shown to the user and never sent to the redirect_uri. Otherwise the
// consent decision, after the user acted, may send it to the client's
// redirect_uri with error, error_description and state. GET /oauth/authorize
// never redirects an error (RFC 9700 §4.11.2).
type AuthorizeError struct {
	Code         string
	Description  string
	RedirectSafe bool
}

func (e *AuthorizeError) Error() string { return e.Code + ": " + e.Description }

// ClientRegistration is the subset of RFC 7591 client metadata savvy accepts.
type ClientRegistration struct {
	RedirectURIs            []string
	ClientName              string
	TokenEndpointAuthMethod string
	GrantTypes              []string
	ResponseTypes           []string
}

// AuthorizeParams are the query parameters of GET /oauth/authorize.
type AuthorizeParams struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

// AuthorizeRequest is a validated authorization request for the consent page.
type AuthorizeRequest struct {
	ClientID    string
	ClientName  string
	RedirectURI string
	State       string
	// Scope is the canonical scope the client asked for, the most the user can
	// grant, for example "cards:read cards:write vouchers:read".
	Scope string
	// Scopes is Scope split into its parts.
	Scopes []string
}

// TokenResponse is the body of a successful token response (RFC 6749 §5.1).
type TokenResponse struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresIn    int
	Scope        string
}

// TokenInfo describes a verified access token.
type TokenInfo struct {
	UserID     uuid.UUID
	GrantID    uuid.UUID
	Scopes     []string
	Expiration time.Time
}

// GrantInfo is a connected client as shown to its user.
type GrantInfo struct {
	ID         uuid.UUID
	ClientName string
	Scope      string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

// OAuthServiceInterface is savvy's OAuth 2.1 authorization server for MCP clients:
// public clients only, authorization code with PKCE S256, opaque tokens stored as
// hex(sha256).
type OAuthServiceInterface interface {
	// Issuer is the authorization server's issuer URL, without trailing slash.
	Issuer() string
	// RegisterClient registers a public client (RFC 7591). Errors are *OAuthError.
	RegisterClient(ctx context.Context, reg ClientRegistration) (*models.OAuthClient, error)
	// ValidateAuthorize checks an authorization request. Errors are *AuthorizeError.
	ValidateAuthorize(ctx context.Context, params AuthorizeParams) (*AuthorizeRequest, error)
	// IssueCode validates params again and issues a code for the user's consent.
	// grantedScope may not exceed the requested scope. Errors are *AuthorizeError.
	IssueCode(ctx context.Context, userID uuid.UUID, params AuthorizeParams, grantedScope string) (string, error)
	// ExchangeCode redeems a code (grant_type=authorization_code). Errors are
	// *OAuthError, other errors are internal.
	ExchangeCode(ctx context.Context, clientID, code, redirectURI, codeVerifier string) (*TokenResponse, error)
	// Refresh rotates the token pair (grant_type=refresh_token). scope may narrow
	// or repeat the grant's scope but never widen it. Errors are *OAuthError,
	// other errors are internal.
	Refresh(ctx context.Context, clientID, refreshToken, scope string) (*TokenResponse, error)
	// VerifyAccessToken returns ErrOAuthInvalidToken (wrapped) for every token
	// that must be answered with 401; other errors are internal.
	VerifyAccessToken(ctx context.Context, token string) (*TokenInfo, error)
	ListGrants(ctx context.Context, userID uuid.UUID) ([]GrantInfo, error)
	// RevokeGrant returns ErrOAuthGrantNotFound if the user has no such active grant.
	RevokeGrant(ctx context.Context, userID, grantID uuid.UUID) error
	RevokeAllForUser(ctx context.Context, userID uuid.UUID) error
	CleanupExpired(ctx context.Context, now time.Time) (int64, error)
}

// OAuthService implements OAuthServiceInterface.
type OAuthService struct {
	repo     repository.OAuthRepository
	userRepo repository.UserRepository
	upstream UpstreamVerifier
	issuer   string
	now      func() time.Time
}

// UpstreamVerifier reports whether a user bound to the OIDC provider is still
// active there; implemented by *UpstreamCheck.
type UpstreamVerifier interface {
	Verify(ctx context.Context, userID uuid.UUID) (bool, error)
}

// OAuthOption configures NewOAuthService.
type OAuthOption func(*OAuthService)

// WithUpstreamCheck makes Refresh ask the OIDC provider whether a user bound
// to it is still active. A rejected user loses all grants.
func WithUpstreamCheck(v UpstreamVerifier) OAuthOption {
	return func(s *OAuthService) { s.upstream = v }
}

// NewOAuthService creates the OAuth service. issuer is savvy's public URL
// (FrontendURL); a trailing slash is removed.
func NewOAuthService(repo repository.OAuthRepository, userRepo repository.UserRepository, issuer string, opts ...OAuthOption) OAuthServiceInterface {
	s := &OAuthService{
		repo:     repo,
		userRepo: userRepo,
		issuer:   strings.TrimRight(issuer, "/"),
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Issuer returns the issuer URL.
func (s *OAuthService) Issuer() string { return s.issuer }

// RegisterClient validates the metadata and stores a new public client.
func (s *OAuthService) RegisterClient(ctx context.Context, reg ClientRegistration) (*models.OAuthClient, error) {
	if m := reg.TokenEndpointAuthMethod; m != "" && m != "none" {
		return nil, oauthErr(OAuthErrInvalidClientMetadata, "only public clients are supported (token_endpoint_auth_method none)")
	}
	for _, gt := range reg.GrantTypes {
		if gt != "authorization_code" && gt != "refresh_token" {
			return nil, oauthErr(OAuthErrInvalidClientMetadata, "unsupported grant_type")
		}
	}
	for _, rt := range reg.ResponseTypes {
		if rt != "code" {
			return nil, oauthErr(OAuthErrInvalidClientMetadata, "unsupported response_type")
		}
	}

	name := strings.TrimSpace(reg.ClientName)
	if utf8.RuneCountInString(name) > oauthMaxClientName {
		return nil, oauthErr(OAuthErrInvalidClientMetadata, "client_name is too long")
	}
	// Not only control characters: bidi overrides and zero-width characters
	// would let the name read as another one on the consent page.
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return nil, oauthErr(OAuthErrInvalidClientMetadata, "client_name contains non-printable characters")
	}

	if len(reg.RedirectURIs) == 0 {
		return nil, oauthErr(OAuthErrInvalidRedirectURI, "redirect_uris is required")
	}
	if len(reg.RedirectURIs) > oauthMaxRedirectURIs {
		return nil, oauthErr(OAuthErrInvalidRedirectURI, "too many redirect_uris")
	}
	for _, uri := range reg.RedirectURIs {
		if !allowedRedirectURI(uri) {
			return nil, oauthErr(OAuthErrInvalidRedirectURI,
				"redirect_uris must use https or http on 127.0.0.1, localhost or [::1], without fragment; "+
					"write international host names in punycode")
		}
	}

	clientID, err := newOAuthToken()
	if err != nil {
		return nil, err
	}
	client := &models.OAuthClient{
		ClientID:     clientID,
		ClientName:   name,
		RedirectURIs: slices.Clone(reg.RedirectURIs),
	}
	if err := s.repo.CreateClient(ctx, client); err != nil {
		return nil, fmt.Errorf("create oauth client: %w", err)
	}
	return client, nil
}

// allowedRedirectURI accepts absolute https URIs and http loopback URIs, both
// without fragment and user info. The host must be ASCII: it is the trust signal
// on the consent page, and look-alike letters (Cyrillic U+0441 for "c") would pass
// for another domain. url.Parse has already decoded a percent-encoded host.
func allowedRedirectURI(raw string) bool {
	if raw == "" || len(raw) > oauthMaxRedirectURILen || strings.Contains(raw, "#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Host == "" {
		return false
	}
	if strings.ContainsFunc(u.Host, func(r rune) bool { return r > unicode.MaxASCII }) {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		switch u.Hostname() {
		case "127.0.0.1", "localhost", "::1":
			return true
		}
	}
	return false
}

// ValidateAuthorize checks client, redirect_uri, response_type, PKCE and scope.
func (s *OAuthService) ValidateAuthorize(ctx context.Context, p AuthorizeParams) (*AuthorizeRequest, error) {
	_, req, err := s.validateAuthorize(ctx, p)
	return req, err
}

func (s *OAuthService) validateAuthorize(ctx context.Context, p AuthorizeParams) (*models.OAuthClient, *AuthorizeRequest, error) {
	client, err := s.authorizeClient(ctx, p)
	if err != nil {
		return nil, nil, err
	}

	if p.ResponseType != "code" {
		return nil, nil, redirectableErr(OAuthErrUnsupportedResponseType, "response_type must be code")
	}
	if p.CodeChallenge == "" {
		return nil, nil, redirectableErr(OAuthErrInvalidRequest, "code_challenge is required")
	}
	if p.CodeChallengeMethod != "S256" {
		return nil, nil, redirectableErr(OAuthErrInvalidRequest, "code_challenge_method must be S256")
	}
	if !validS256Challenge(p.CodeChallenge) {
		return nil, nil, redirectableErr(OAuthErrInvalidRequest, "code_challenge is malformed")
	}

	scopes := parseScopes(p.Scope)
	if len(scopes) == 0 {
		// No known scope requested: offer everything.
		scopes = SupportedScopes()
	}
	if slices.Contains(scopes, ScopeSharesWrite) &&
		!slices.ContainsFunc(scopes, func(s string) bool { return isWriteScope(s) && s != ScopeSharesWrite }) {
		// The share tools need the write scope of the entry's resource as well.
		return nil, nil, redirectableErr(OAuthErrInvalidScope, "shares:write needs the write scope of a resource")
	}
	return client, &AuthorizeRequest{
		ClientID:    client.ClientID,
		ClientName:  client.ClientName,
		RedirectURI: p.RedirectURI,
		State:       p.State,
		Scope:       strings.Join(scopes, " "),
		Scopes:      scopes,
	}, nil
}

// authorizeClient resolves the client and verifies the redirect_uri. Its errors
// are never redirect-safe.
func (s *OAuthService) authorizeClient(ctx context.Context, p AuthorizeParams) (*models.OAuthClient, error) {
	if p.ClientID == "" {
		return nil, &AuthorizeError{Code: OAuthErrInvalidRequest, Description: "client_id is required"}
	}
	client, err := s.repo.GetClientByClientID(ctx, p.ClientID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, &AuthorizeError{Code: OAuthErrInvalidClient, Description: "unknown client_id"}
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth client: %w", err)
	}
	if p.RedirectURI == "" {
		return nil, &AuthorizeError{Code: OAuthErrInvalidRequest, Description: "redirect_uri is required"}
	}
	if !redirectURIRegistered(client.RedirectURIs, p.RedirectURI) {
		return nil, &AuthorizeError{Code: OAuthErrInvalidRequest, Description: "redirect_uri is not registered for this client"}
	}
	return client, nil
}

// redirectURIRegistered reports whether requested is one of the registered
// redirect URIs. The match is exact, except that an http URI on 127.0.0.1 or
// [::1] matches with any port (RFC 8252 §7.3): native clients bind an
// ephemeral port per request. localhost keeps the exact match.
func redirectURIRegistered(registered []string, requested string) bool {
	if slices.Contains(registered, requested) {
		return true
	}
	req, ok := loopbackRedirectURI(requested)
	if !ok {
		return false
	}
	for _, raw := range registered {
		reg, ok := loopbackRedirectURI(raw)
		if ok && reg.Hostname() == req.Hostname() && reg.EscapedPath() == req.EscapedPath() &&
			reg.RawQuery == req.RawQuery && reg.ForceQuery == req.ForceQuery {
			return true
		}
	}
	return false
}

// loopbackRedirectURI parses raw if it is an http URI on a loopback IP literal
// without user info or fragment.
func loopbackRedirectURI(raw string) (*url.URL, bool) {
	if strings.Contains(raw, "#") {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Opaque != "" || u.User != nil {
		return nil, false
	}
	switch u.Hostname() {
	case "127.0.0.1", "::1":
		return u, true
	}
	return nil, false
}

func redirectableErr(code, description string) *AuthorizeError {
	return &AuthorizeError{Code: code, Description: description, RedirectSafe: true}
}

// IssueCode stores a single-use code bound to client, redirect_uri, PKCE
// challenge and the granted scope, and returns it in plain text.
func (s *OAuthService) IssueCode(ctx context.Context, userID uuid.UUID, p AuthorizeParams, grantedScope string) (string, error) {
	client, req, err := s.validateAuthorize(ctx, p)
	if err != nil {
		return "", err
	}

	granted := parseScopes(grantedScope)
	if len(granted) == 0 {
		return "", redirectableErr(OAuthErrInvalidScope, "no scope granted")
	}
	if !containsAll(req.Scopes, granted) {
		return "", redirectableErr(OAuthErrInvalidScope, "granted scope exceeds the requested scope")
	}

	code, err := newOAuthToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	err = s.repo.CreateCode(ctx, &models.OAuthAuthorizationCode{
		CodeHash:      hashToken(code),
		OAuthClientID: client.ID,
		UserID:        userID,
		RedirectURI:   req.RedirectURI,
		CodeChallenge: p.CodeChallenge,
		Scope:         strings.Join(granted, " "),
		ExpiresAt:     now.Add(OAuthCodeTTL),
		CreatedAt:     now,
	})
	if err != nil {
		return "", fmt.Errorf("create oauth code: %w", err)
	}
	return code, nil
}

// ExchangeCode redeems an authorization code for a token pair. Consuming the
// code and creating the grant happen in one transaction, so a concurrent
// replay finds the grant and revokes it.
func (s *OAuthService) ExchangeCode(ctx context.Context, clientID, code, redirectURI, codeVerifier string) (*TokenResponse, error) {
	if clientID == "" || code == "" || redirectURI == "" || codeVerifier == "" {
		return nil, oauthErr(OAuthErrInvalidRequest, "client_id, code, redirect_uri and code_verifier are required")
	}
	client, err := s.tokenClient(ctx, clientID)
	if err != nil {
		return nil, err
	}

	now := s.now()
	codeHash := hashToken(code)
	var tokens *TokenResponse
	grant, err := s.repo.ExchangeCodeForGrant(ctx, codeHash, now, func(c *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		// redirect_uri must equal the one of the authorization request exactly,
		// also on loopback where the registered list matches any port.
		if c.OAuthClientID != client.ID || c.RedirectURI != redirectURI || !verifyPKCE(codeVerifier, c.CodeChallenge) {
			return nil, oauthErr(OAuthErrInvalidGrant, "invalid authorization code")
		}
		var grant *models.OAuthGrant
		var buildErr error
		grant, tokens, buildErr = newGrantTokens(now, c.Scope)
		if buildErr != nil {
			return nil, buildErr
		}
		grant.OAuthClientID = client.ID
		grant.UserID = c.UserID
		grant.AuthorizedAt = c.CreatedAt
		grant.AuthorizationCodeHash = &c.CodeHash
		return grant, nil
	})

	var oe *OAuthError
	switch {
	case err == nil:
		slog.InfoContext(ctx, "OAuth grant issued", "grant_id", grant.ID, "client_id", client.ClientID, "user_id", grant.UserID)
		return tokens, nil
	case errors.As(err, &oe):
		return nil, err
	case errors.Is(err, repository.ErrOAuthCodeUsed), errors.Is(err, gorm.ErrRecordNotFound):
		// OAuth 2.1 §4.1.3: a replayed code revokes what was issued from it. An
		// unknown code may be a replay after cleanup, so it is revoked too.
		if revokeErr := s.repo.RevokeGrantByCodeHash(ctx, codeHash, now); revokeErr != nil {
			return nil, fmt.Errorf("revoke grant of replayed code: %w", revokeErr)
		}
		if errors.Is(err, repository.ErrOAuthCodeUsed) {
			slog.WarnContext(ctx, "OAuth authorization code replayed, grant revoked", "client_id", client.ClientID)
		}
		return nil, oauthErr(OAuthErrInvalidGrant, "invalid authorization code")
	default:
		return nil, fmt.Errorf("exchange oauth code: %w", err)
	}
}

// Refresh rotates the grant's token pair and slides the refresh expiry.
func (s *OAuthService) Refresh(ctx context.Context, clientID, refreshToken, scope string) (*TokenResponse, error) {
	if clientID == "" || refreshToken == "" {
		return nil, oauthErr(OAuthErrInvalidRequest, "client_id and refresh_token are required")
	}
	client, err := s.tokenClient(ctx, clientID)
	if err != nil {
		return nil, err
	}

	now := s.now()
	refreshHash := hashToken(refreshToken)
	grant, err := s.repo.GetGrantByRefreshHash(ctx, refreshHash)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, s.refreshNotFound(ctx, refreshHash, now)
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth grant: %w", err)
	}

	if grant.OAuthClientID != client.ID || !now.Before(grant.RefreshExpiresAt) {
		return nil, oauthErr(OAuthErrInvalidGrant, "invalid refresh token")
	}
	if !containsAll(strings.Fields(grant.Scope), parseScopes(scope)) {
		return nil, oauthErr(OAuthErrInvalidScope, "requested scope exceeds the granted scope")
	}
	user, err := s.userStillAuthorized(ctx, grant)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, oauthErr(OAuthErrInvalidGrant, "invalid refresh token")
	}
	if err := s.checkUpstream(ctx, user); err != nil {
		return nil, err
	}

	// A narrower scope is not stored: the grant keeps its scope and the response
	// states it (RFC 6749 §3.3, §5.1).
	next, tokens, err := newGrantTokens(now, grant.Scope)
	if err != nil {
		return nil, err
	}
	rotated, err := s.repo.RotateGrant(ctx, grant.ID, refreshHash,
		next.AccessTokenHash, next.AccessExpiresAt, next.RefreshTokenHash, next.RefreshExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("rotate oauth grant: %w", err)
	}
	if !rotated {
		// Someone else rotated this refresh token first: treat it as reuse.
		return nil, s.revokeReusedGrant(ctx, grant, now)
	}
	return tokens, nil
}

// refreshNotFound handles an unknown refresh token: if it is an already rotated
// one, the whole grant is revoked (OAuth 2.1 §4.3.1).
func (s *OAuthService) refreshNotFound(ctx context.Context, refreshHash string, now time.Time) error {
	grant, err := s.repo.GetGrantByPreviousRefreshHash(ctx, refreshHash)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return oauthErr(OAuthErrInvalidGrant, "invalid refresh token")
	}
	if err != nil {
		return fmt.Errorf("get oauth grant by previous refresh token: %w", err)
	}
	return s.revokeReusedGrant(ctx, grant, now)
}

func (s *OAuthService) revokeReusedGrant(ctx context.Context, grant *models.OAuthGrant, now time.Time) error {
	err := s.repo.RevokeGrant(ctx, grant.ID, grant.UserID, now)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("revoke reused oauth grant: %w", err)
	}
	slog.WarnContext(ctx, "OAuth refresh token reused, grant revoked", "grant_id", grant.ID, "user_id", grant.UserID)
	return oauthErr(OAuthErrInvalidGrant, "invalid refresh token")
}

// tokenClient resolves the client at the token endpoint.
func (s *OAuthService) tokenClient(ctx context.Context, clientID string) (*models.OAuthClient, error) {
	client, err := s.repo.GetClientByClientID(ctx, clientID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, oauthErr(OAuthErrInvalidClient, "unknown client_id")
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth client: %w", err)
	}
	return client, nil
}

// checkUpstream asks the OIDC provider, for a user bound to it, whether the
// user is still active. A rejected user loses all grants, not only this one:
// savvy checks the provider only at login otherwise.
func (s *OAuthService) checkUpstream(ctx context.Context, user *models.User) error {
	if s.upstream == nil || !user.ManagedByProvider() {
		return nil
	}
	active, err := s.upstream.Verify(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("verify user at oidc provider: %w", err)
	}
	if active {
		return nil
	}
	// The provider has said no; a client that hangs up must not stop the revocation.
	if err := s.RevokeAllForUser(context.WithoutCancel(ctx), user.ID); err != nil {
		return err
	}
	slog.InfoContext(ctx, "oauth grants revoked, user rejected by oidc provider", "user_id", user.ID)
	return oauthErr(OAuthErrInvalidGrant, "invalid refresh token")
}

// userStillAuthorized returns the grant's user if it exists and has not
// changed the password since authorizing the client, else nil.
func (s *OAuthService) userStillAuthorized(ctx context.Context, grant *models.OAuthGrant) (*models.User, error) {
	user, err := s.userRepo.GetByID(ctx, grant.UserID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	if user.PasswordChangedAt != nil && user.PasswordChangedAt.After(grant.AuthorizedAt) {
		return nil, nil
	}
	return user, nil
}

// VerifyAccessToken resolves a bearer token to its user and scopes.
func (s *OAuthService) VerifyAccessToken(ctx context.Context, token string) (*TokenInfo, error) {
	if token == "" {
		return nil, ErrOAuthInvalidToken
	}
	grant, err := s.repo.GetGrantByAccessHash(ctx, hashToken(token))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrOAuthInvalidToken
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth grant: %w", err)
	}

	now := s.now()
	if !now.Before(grant.AccessExpiresAt) {
		return nil, fmt.Errorf("%w: expired", ErrOAuthInvalidToken)
	}
	user, err := s.userStillAuthorized(ctx, grant)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, fmt.Errorf("%w: authorization no longer valid", ErrOAuthInvalidToken)
	}

	if err := s.repo.TouchGrant(ctx, grant.ID, now); err != nil {
		slog.WarnContext(ctx, "Failed to record OAuth grant use", "grant_id", grant.ID, "error", err)
	}
	return &TokenInfo{
		UserID:     grant.UserID,
		GrantID:    grant.ID,
		Scopes:     strings.Fields(grant.Scope),
		Expiration: grant.AccessExpiresAt,
	}, nil
}

// ListGrants returns the user's live grants, newest first.
func (s *OAuthService) ListGrants(ctx context.Context, userID uuid.UUID) ([]GrantInfo, error) {
	grants, err := s.repo.ListGrantsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list oauth grants: %w", err)
	}
	now := s.now()
	infos := make([]GrantInfo, 0, len(grants))
	for _, g := range grants {
		if !now.Before(g.RefreshExpiresAt) {
			continue
		}
		info := GrantInfo{ID: g.ID, Scope: g.Scope, CreatedAt: g.CreatedAt, LastUsedAt: g.LastUsedAt}
		if g.Client != nil {
			info.ClientName = g.Client.ClientName
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// RevokeGrant revokes one of the user's grants.
func (s *OAuthService) RevokeGrant(ctx context.Context, userID, grantID uuid.UUID) error {
	err := s.repo.RevokeGrant(ctx, grantID, userID, s.now())
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrOAuthGrantNotFound
	}
	if err != nil {
		return fmt.Errorf("revoke oauth grant: %w", err)
	}
	return nil
}

// RevokeAllForUser revokes all grants and pending codes of the user.
func (s *OAuthService) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.RevokeAllForUser(ctx, userID, s.now()); err != nil {
		return fmt.Errorf("revoke all oauth grants: %w", err)
	}
	return nil
}

// CleanupExpired deletes expired codes, dead grants and unused clients.
func (s *OAuthService) CleanupExpired(ctx context.Context, now time.Time) (int64, error) {
	n, err := s.repo.DeleteExpired(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("cleanup oauth: %w", err)
	}
	return n, nil
}

// newGrantTokens creates a fresh token pair for scope. The returned grant holds
// only the hashes and expiries; the response holds the plain tokens.
func newGrantTokens(now time.Time, scope string) (*models.OAuthGrant, *TokenResponse, error) {
	access, err := newOAuthToken()
	if err != nil {
		return nil, nil, err
	}
	refresh, err := newOAuthToken()
	if err != nil {
		return nil, nil, err
	}
	grant := &models.OAuthGrant{
		Scope:            scope,
		AccessTokenHash:  hashToken(access),
		AccessExpiresAt:  now.Add(OAuthAccessTTL),
		RefreshTokenHash: hashToken(refresh),
		RefreshExpiresAt: now.Add(OAuthRefreshTTL),
	}
	return grant, &TokenResponse{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    oauthTokenType,
		ExpiresIn:    int(OAuthAccessTTL / time.Second),
		Scope:        scope,
	}, nil
}

// newOAuthToken returns 32 random bytes, base64url without padding.
func newOAuthToken() (string, error) {
	b := make([]byte, oauthTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate oauth token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// parseScopes returns the known scopes of a space-separated list in canonical
// order; unknown ones and offline_access are ignored. write implies read.
func parseScopes(raw string) []string {
	requested := strings.Fields(raw)
	var out []string
	for _, s := range SupportedScopes() {
		if slices.Contains(requested, s) ||
			slices.Contains(requested, strings.TrimSuffix(s, ":read")+":write") {
			out = append(out, s)
		}
	}
	return out
}

func containsAll(have, want []string) bool {
	return !slices.ContainsFunc(want, func(s string) bool { return !slices.Contains(have, s) })
}

// validS256Challenge checks that the challenge is a base64url SHA-256 digest.
func validS256Challenge(challenge string) bool {
	b, err := base64.RawURLEncoding.DecodeString(challenge)
	return err == nil && len(b) == sha256.Size
}

// verifyPKCE checks an RFC 7636 code_verifier against an S256 challenge.
func verifyPKCE(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, r := range verifier {
		if !isPKCEUnreserved(r) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}

func isPKCEUnreserved(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
		r == '-' || r == '.' || r == '_' || r == '~'
}

// authorizeParamNames are the query parameters of an authorization request.
var authorizeParamNames = []string{
	"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method",
}

// RepeatedAuthorizeParam returns the first authorization parameter that occurs
// more than once in query (RFC 6749 §3.1), or "".
func RepeatedAuthorizeParam(query url.Values) string {
	return repeatedParam(query, authorizeParamNames)
}

// tokenParamNames are the token request parameters savvy reads. Others are
// ignored; "resource" may legally occur more than once (RFC 8707 §2).
var tokenParamNames = []string{
	"grant_type", "client_id", "code", "redirect_uri", "code_verifier", "refresh_token", "scope",
}

// RepeatedTokenParam returns the first token request parameter that occurs
// more than once in form (RFC 6749 §3.2), or "".
func RepeatedTokenParam(form url.Values) string {
	return repeatedParam(form, tokenParamNames)
}

func repeatedParam(values url.Values, names []string) string {
	for _, name := range names {
		if len(values[name]) > 1 {
			return name
		}
	}
	return ""
}

// AuthorizeResponseURL adds authorization response parameters (code or error,
// error_description, state) to redirectURI and keeps its existing query
// (RFC 6749 §3.1.2). Empty values are left out.
func AuthorizeResponseURL(redirectURI string, params map[string]string) (string, error) {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return "", fmt.Errorf("parse redirect_uri: %w", err)
	}
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

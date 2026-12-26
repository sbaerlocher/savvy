package services

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"savvy/internal/logsafe"
	"savvy/internal/oauth"
	"savvy/internal/repository"
)

// OAuthUpstreamCheckInterval is how long a confirmation of the user by the
// OIDC provider holds before the MCP token endpoint asks again. Together with
// the access token lifetime it bounds how long a disabled user's agents keep
// access.
const OAuthUpstreamCheckInterval = 24 * time.Hour

// oauthUpstreamTimeout bounds the provider request inside a token request.
const oauthUpstreamTimeout = 5 * time.Second

// upstreamTokenKeyInfo separates this key from anything else derived from SESSION_SECRET.
const upstreamTokenKeyInfo = "savvy/oauth-upstream-refresh-token" // #nosec G101 -- HKDF info label, not a credential

// UpstreamRefresher redeems a refresh token at the OIDC provider; implemented
// by *oauth.Provider.
type UpstreamRefresher interface {
	RefreshUpstream(ctx context.Context, refreshToken string) (string, error)
}

// upstreamTokenCipher seals the provider refresh tokens with AES-256-GCM. The
// key is derived from SESSION_SECRET: rotating it makes the stored tokens
// unreadable, which revokes the MCP grants of OAuth users at their next check.
type upstreamTokenCipher struct {
	aead cipher.AEAD
}

func newUpstreamTokenCipher(sessionSecret string) (*upstreamTokenCipher, error) {
	key, err := hkdf.Key(sha256.New, []byte(sessionSecret), nil, upstreamTokenKeyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("derive upstream token key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("upstream token cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("upstream token cipher: %w", err)
	}
	return &upstreamTokenCipher{aead: aead}, nil
}

// Seal encrypts token for userID; the user ID is authenticated data, so a
// sealed token only opens for its own user.
func (c *upstreamTokenCipher) Seal(userID uuid.UUID, token string) []byte {
	// #nosec G407 -- NewGCMWithRandomNonce draws a random nonce and prepends it; nil is required here
	return c.aead.Seal(nil, nil, []byte(token), userID[:])
}

// Open decrypts what Seal returned for the same user.
func (c *upstreamTokenCipher) Open(userID uuid.UUID, sealed []byte) (string, error) {
	plain, err := c.aead.Open(nil, nil, sealed, userID[:])
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// UpstreamCheck asks the OIDC provider whether a user bound to it is still
// active, by redeeming the refresh token stored at the user's last login.
// The provider rejects it with invalid_grant once the user is disabled or
// deleted.
type UpstreamCheck struct {
	repo      repository.OAuthUpstreamRepository
	refresher UpstreamRefresher
	cipher    *upstreamTokenCipher
	now       func() time.Time
}

// NewUpstreamCheck creates the check. sessionSecret is SESSION_SECRET, from
// which the key for the stored tokens is derived.
func NewUpstreamCheck(repo repository.OAuthUpstreamRepository, refresher UpstreamRefresher, sessionSecret string) (*UpstreamCheck, error) {
	c, err := newUpstreamTokenCipher(sessionSecret)
	if err != nil {
		return nil, err
	}
	return &UpstreamCheck{repo: repo, refresher: refresher, cipher: c, now: time.Now}, nil
}

// StoreLoginToken keeps the refresh token of an OAuth login; the login itself
// confirms the user. Without a token (provider grants no offline_access) the
// stored one stays, and the user's MCP grants are revoked at their next check.
func (u *UpstreamCheck) StoreLoginToken(ctx context.Context, userID uuid.UUID, refreshToken string) error {
	if refreshToken == "" {
		slog.WarnContext(ctx, "OAuth login returned no refresh token; MCP grants of this user will be revoked "+
			"(does the provider grant offline_access?)", "user_id", userID)
		return nil
	}
	return u.repo.Save(ctx, userID, u.cipher.Seal(userID, refreshToken), u.now())
}

// Verify reports whether the user is still active at the provider. It asks at
// most once per OAuthUpstreamCheckInterval, and only one request at a time:
// the others trust the confirmation in progress. false means the user is
// rejected, or savvy has no usable token for them (never stored, or sealed
// with another SESSION_SECRET). It fails open: if the provider cannot be
// reached or answers with anything but invalid_grant, the user counts as
// active and the next call asks again. Errors are database errors.
func (u *UpstreamCheck) Verify(ctx context.Context, userID uuid.UUID) (bool, error) {
	// Microseconds, as stored by PostgreSQL, so the claim can be released by value.
	now := u.now().Truncate(time.Microsecond)
	tok, err := u.repo.Get(ctx, userID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if len(tok.RefreshTokenEnc) == 0 {
		slog.InfoContext(ctx, "no upstream refresh token stored, user has to sign in again", "user_id", userID)
		return false, nil
	}
	if tok.CheckedAt != nil && now.Sub(*tok.CheckedAt) < OAuthUpstreamCheckInterval {
		return true, nil
	}
	refreshToken, err := u.cipher.Open(userID, tok.RefreshTokenEnc)
	if err != nil {
		slog.WarnContext(ctx, "stored upstream refresh token cannot be decrypted (SESSION_SECRET changed?)", "user_id", userID)
		return false, nil
	}

	won, err := u.repo.ClaimCheck(ctx, userID, tok.CheckedAt, &now)
	if err != nil {
		return false, err
	}
	if !won {
		return true, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, oauthUpstreamTimeout)
	next, err := u.refresher.RefreshUpstream(reqCtx, refreshToken)
	cancel()
	// Writes below must not be lost to a client that hangs up: the provider
	// has rotated the token already.
	writeCtx := context.WithoutCancel(ctx)
	switch {
	case errors.Is(err, oauth.ErrUpstreamInvalidGrant):
		slog.InfoContext(ctx, "OIDC provider rejected the user", "user_id", userID)
		// Drop the dead token, so the next refresh is rejected as well even if
		// revoking the grants fails now. A token from a login meanwhile stays.
		if _, serr := u.repo.ReplaceClaimedToken(writeCtx, userID, now, nil); serr != nil {
			slog.WarnContext(ctx, "dropping the rejected upstream token failed", "user_id", userID, "error", logsafe.Error(serr))
		}
		return false, nil
	case err != nil:
		slog.WarnContext(ctx, "OIDC provider check failed, allowing the refresh", "user_id", userID, "error", logsafe.Error(err))
		if _, rerr := u.repo.ClaimCheck(writeCtx, userID, &now, tok.CheckedAt); rerr != nil {
			slog.WarnContext(ctx, "releasing the upstream check failed", "user_id", userID, "error", logsafe.Error(rerr))
		}
		return true, nil
	}
	// A login during the request has stored a newer token, which wins.
	if _, err := u.repo.ReplaceClaimedToken(writeCtx, userID, now, u.cipher.Seal(userID, next)); err != nil {
		// The provider has invalidated the old token; the next check revokes.
		slog.ErrorContext(ctx, "storing the rotated upstream refresh token failed", "user_id", userID, "error", logsafe.Error(err))
	}
	return true, nil
}

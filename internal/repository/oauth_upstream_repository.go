package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// OAuthUpstreamToken is what savvy keeps per user to ask the OIDC provider
// whether the user is still active.
type OAuthUpstreamToken struct {
	// RefreshTokenEnc is the provider's refresh token, sealed; empty if none is stored.
	RefreshTokenEnc []byte `gorm:"column:oauth_refresh_token_enc"`
	// CheckedAt is the last time the provider confirmed the user; nil if never.
	CheckedAt *time.Time `gorm:"column:oauth_checked_at"`
}

// OAuthUpstreamRepository reads and writes users.oauth_refresh_token_enc and
// users.oauth_checked_at. The columns are not part of models.User, so a
// UserRepository.Update never overwrites a rotated token.
type OAuthUpstreamRepository interface {
	// Get returns the user's stored token; gorm.ErrRecordNotFound if there is no such user.
	Get(ctx context.Context, userID uuid.UUID) (*OAuthUpstreamToken, error)
	// Save stores a sealed refresh token and the time the provider confirmed the user.
	Save(ctx context.Context, userID uuid.UUID, refreshTokenEnc []byte, checkedAt time.Time) error
	// ClaimCheck sets oauth_checked_at to next if it still is expected (nil
	// meaning NULL, for both). It reports false when another request changed
	// it first, so only one replica asks the provider at a time.
	ClaimCheck(ctx context.Context, userID uuid.UUID, expected, next *time.Time) (bool, error)
	// ReplaceClaimedToken stores refreshTokenEnc if oauth_checked_at still
	// holds claimedAt. It reports false when a login stored a newer token
	// meanwhile, which then stays.
	ReplaceClaimedToken(ctx context.Context, userID uuid.UUID, claimedAt time.Time, refreshTokenEnc []byte) (bool, error)
}

type oauthUpstreamRepository struct {
	db *gorm.DB
}

// NewOAuthUpstreamRepository creates the repository for the provider refresh tokens.
func NewOAuthUpstreamRepository(db *gorm.DB) OAuthUpstreamRepository {
	return &oauthUpstreamRepository{db: db}
}

func (r *oauthUpstreamRepository) Get(ctx context.Context, userID uuid.UUID) (*OAuthUpstreamToken, error) {
	var tok OAuthUpstreamToken
	result := r.db.WithContext(ctx).Raw(
		`SELECT oauth_refresh_token_enc, oauth_checked_at FROM users WHERE id = ?`, userID).Scan(&tok)
	if result.Error != nil {
		return nil, fmt.Errorf("get oauth upstream token: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &tok, nil
}

func (r *oauthUpstreamRepository) Save(ctx context.Context, userID uuid.UUID, refreshTokenEnc []byte, checkedAt time.Time) error {
	err := r.db.WithContext(ctx).Exec(
		`UPDATE users SET oauth_refresh_token_enc = ?, oauth_checked_at = ? WHERE id = ?`,
		refreshTokenEnc, checkedAt, userID).Error
	if err != nil {
		return fmt.Errorf("save oauth upstream token: %w", err)
	}
	return nil
}

func (r *oauthUpstreamRepository) ClaimCheck(ctx context.Context, userID uuid.UUID, expected, next *time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Exec(
		`UPDATE users SET oauth_checked_at = ? WHERE id = ? AND oauth_checked_at IS NOT DISTINCT FROM ?`,
		next, userID, expected)
	if result.Error != nil {
		return false, fmt.Errorf("claim oauth upstream check: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

func (r *oauthUpstreamRepository) ReplaceClaimedToken(ctx context.Context, userID uuid.UUID, claimedAt time.Time, refreshTokenEnc []byte) (bool, error) {
	result := r.db.WithContext(ctx).Exec(
		`UPDATE users SET oauth_refresh_token_enc = ? WHERE id = ? AND oauth_checked_at = ?`,
		refreshTokenEnc, userID, claimedAt)
	if result.Error != nil {
		return false, fmt.Errorf("replace oauth upstream token: %w", result.Error)
	}
	return result.RowsAffected == 1, nil
}

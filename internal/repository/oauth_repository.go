package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"savvy/internal/models"
)

// oauthTouchInterval throttles last_used_at writes.
const oauthTouchInterval = 60 * time.Second

// oauthUnusedClientTTL is how long a registered client may exist without a
// grant or a pending code before DeleteExpired removes it.
const oauthUnusedClientTTL = 24 * time.Hour

// oauthFormerClientTTL is how long a client stays registered after its last
// grant is gone, so a disconnected agent can reconnect with its cached client_id.
const oauthFormerClientTTL = 90 * 24 * time.Hour

// ErrOAuthCodeUsed reports a replayed authorization code. The caller must then
// revoke what was issued from it with RevokeGrantByCodeHash (OAuth 2.1).
var ErrOAuthCodeUsed = errors.New("oauth authorization code already used")

// OAuthRepository defines data access for the OAuth authorization server.
//
// Lookups that find nothing return gorm.ErrRecordNotFound. Grant lookups skip
// revoked grants but not expired tokens; the caller checks the expiry.
type OAuthRepository interface {
	// CreateClient stores a client. RedirectURIs must be non-empty; the caller validates.
	CreateClient(ctx context.Context, client *models.OAuthClient) error
	// GetClientByClientID looks a client up by its public client_id.
	GetClientByClientID(ctx context.Context, clientID string) (*models.OAuthClient, error)

	CreateCode(ctx context.Context, code *models.OAuthAuthorizationCode) error
	// ExchangeCodeForGrant marks an unused, unexpired code as used, at most once
	// across all replicas, and stores the grant that build returns, in one
	// transaction. A code that was already used returns ErrOAuthCodeUsed, also
	// after its expiry until DeleteExpired removes it; unknown and unused expired
	// codes return gorm.ErrRecordNotFound. A concurrent exchange of the same
	// code waits for the row lock and then gets ErrOAuthCodeUsed, so the grant is
	// committed before any replay can try to revoke it. If build returns an
	// error, the code stays consumed, no grant is stored and that error is
	// returned unchanged. The caller sets the grant's AuthorizedAt to the code's
	// CreatedAt and AuthorizationCodeHash to the code's hash.
	ExchangeCodeForGrant(ctx context.Context, codeHash string, now time.Time,
		build func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error)) (*models.OAuthGrant, error)

	GetGrantByAccessHash(ctx context.Context, hash string) (*models.OAuthGrant, error)
	GetGrantByRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error)
	GetGrantByPreviousRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error)
	// RotateGrant replaces the token pair if the grant is not revoked and still
	// holds expectedRefreshHash. It reports false when the rotation was lost.
	RotateGrant(ctx context.Context, grantID uuid.UUID, expectedRefreshHash, newAccessHash string, newAccessExp time.Time,
		newRefreshHash string, newRefreshExp time.Time) (bool, error)
	// TouchGrant sets last_used_at to now unless it was set within the last 60 s.
	TouchGrant(ctx context.Context, grantID uuid.UUID, now time.Time) error
	// ListGrantsForUser returns the user's non-revoked grants, newest first, with Client loaded.
	ListGrantsForUser(ctx context.Context, userID uuid.UUID) ([]models.OAuthGrant, error)
	// RevokeGrant revokes one of the user's grants; gorm.ErrRecordNotFound if there is none to revoke.
	RevokeGrant(ctx context.Context, grantID, userID uuid.UUID, now time.Time) error
	// RevokeGrantByCodeHash revokes the grant issued from an authorization code.
	// It is not an error if there is none.
	RevokeGrantByCodeHash(ctx context.Context, codeHash string, now time.Time) error
	// RevokeAllForUser revokes all grants of the user and deletes their pending codes.
	RevokeAllForUser(ctx context.Context, userID uuid.UUID, now time.Time) error

	// DeleteExpired removes expired codes, grants that are revoked or past
	// their refresh expiry, and clients that have neither a grant nor a code
	// left: 24 hours after registration if they never had a grant, otherwise 90
	// days after their last grant was removed. It returns the number of rows deleted.
	DeleteExpired(ctx context.Context, now time.Time) (int64, error)
}

// oauthRepository implements OAuthRepository.
type oauthRepository struct {
	db *gorm.DB
}

// NewOAuthRepository creates a new OAuth repository.
func NewOAuthRepository(db *gorm.DB) OAuthRepository {
	return &oauthRepository{db: db}
}

// CreateClient stores a new client.
func (r *oauthRepository) CreateClient(ctx context.Context, client *models.OAuthClient) error {
	return r.db.WithContext(ctx).Create(client).Error
}

// GetClientByClientID retrieves a client by its public client_id.
func (r *oauthRepository) GetClientByClientID(ctx context.Context, clientID string) (*models.OAuthClient, error) {
	var client models.OAuthClient
	if err := r.db.WithContext(ctx).Where("client_id = ?", clientID).First(&client).Error; err != nil {
		return nil, err
	}
	return &client, nil
}

// CreateCode stores a new authorization code.
func (r *oauthRepository) CreateCode(ctx context.Context, code *models.OAuthAuthorizationCode) error {
	return r.db.WithContext(ctx).Create(code).Error
}

// ExchangeCodeForGrant claims the code and stores the grant in one transaction.
func (r *oauthRepository) ExchangeCodeForGrant(ctx context.Context, codeHash string, now time.Time,
	build func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error),
) (*models.OAuthGrant, error) {
	var grant *models.OAuthGrant
	var buildErr error
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		code, err := consumeCode(tx, codeHash, now)
		if err != nil {
			return err
		}
		grant, buildErr = build(code)
		if buildErr != nil {
			// Commit the consumption: a rejected exchange burns the code.
			return nil
		}
		return tx.Create(grant).Error
	})
	if err != nil {
		return nil, err
	}
	if buildErr != nil {
		return nil, buildErr
	}
	return grant, nil
}

// consumeCode marks the code used with a conditional UPDATE ... RETURNING. In a
// transaction the row lock is held until commit.
func consumeCode(db *gorm.DB, codeHash string, now time.Time) (*models.OAuthAuthorizationCode, error) {
	var code models.OAuthAuthorizationCode
	res := db.
		Model(&code).
		Clauses(clause.Returning{}).
		Where("code_hash = ? AND used_at IS NULL AND expires_at > ?", codeHash, now).
		Update("used_at", now)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, codeRejection(db, codeHash)
	}
	return &code, nil
}

// codeRejection tells a replayed code apart from an unknown or expired one.
func codeRejection(db *gorm.DB, codeHash string) error {
	var used int64
	err := db.
		Model(&models.OAuthAuthorizationCode{}).
		Where("code_hash = ? AND used_at IS NOT NULL", codeHash).
		Count(&used).Error
	switch {
	case err != nil:
		return err
	case used > 0:
		return ErrOAuthCodeUsed
	default:
		return gorm.ErrRecordNotFound
	}
}

// GetGrantByAccessHash retrieves a non-revoked grant by its access token hash.
func (r *oauthRepository) GetGrantByAccessHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	return r.findGrant(ctx, "access_token_hash = ?", hash)
}

// GetGrantByRefreshHash retrieves a non-revoked grant by its refresh token hash.
func (r *oauthRepository) GetGrantByRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	return r.findGrant(ctx, "refresh_token_hash = ?", hash)
}

// GetGrantByPreviousRefreshHash retrieves a non-revoked grant by its rotated-out refresh token hash.
func (r *oauthRepository) GetGrantByPreviousRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	return r.findGrant(ctx, "previous_refresh_token_hash = ?", hash)
}

func (r *oauthRepository) findGrant(ctx context.Context, condition, hash string) (*models.OAuthGrant, error) {
	var grant models.OAuthGrant
	err := r.db.WithContext(ctx).
		Where(condition, hash).
		Where("revoked_at IS NULL").
		First(&grant).Error
	if err != nil {
		return nil, err
	}
	return &grant, nil
}

// RotateGrant swaps the token pair with a conditional update.
func (r *oauthRepository) RotateGrant(ctx context.Context, grantID uuid.UUID, expectedRefreshHash, newAccessHash string,
	newAccessExp time.Time, newRefreshHash string, newRefreshExp time.Time,
) (bool, error) {
	res := r.db.WithContext(ctx).
		Model(&models.OAuthGrant{}).
		Where("id = ? AND refresh_token_hash = ? AND revoked_at IS NULL", grantID, expectedRefreshHash).
		Updates(map[string]any{
			"access_token_hash":           newAccessHash,
			"access_expires_at":           newAccessExp,
			"refresh_token_hash":          newRefreshHash,
			"refresh_expires_at":          newRefreshExp,
			"previous_refresh_token_hash": expectedRefreshHash,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// TouchGrant records use of a grant, throttled in the WHERE clause.
func (r *oauthRepository) TouchGrant(ctx context.Context, grantID uuid.UUID, now time.Time) error {
	return r.db.WithContext(ctx).
		Model(&models.OAuthGrant{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", grantID, now.Add(-oauthTouchInterval)).
		UpdateColumn("last_used_at", now).Error
}

// ListGrantsForUser returns the user's non-revoked grants.
func (r *oauthRepository) ListGrantsForUser(ctx context.Context, userID uuid.UUID) ([]models.OAuthGrant, error) {
	var grants []models.OAuthGrant
	err := r.db.WithContext(ctx).
		Preload("Client").
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Order("created_at DESC").
		Find(&grants).Error
	return grants, err
}

// RevokeGrant revokes a grant, scoped to a user for security.
func (r *oauthRepository) RevokeGrant(ctx context.Context, grantID, userID uuid.UUID, now time.Time) error {
	res := r.db.WithContext(ctx).
		Model(&models.OAuthGrant{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", grantID, userID).
		Update("revoked_at", now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RevokeGrantByCodeHash revokes the grant issued from a replayed code.
func (r *oauthRepository) RevokeGrantByCodeHash(ctx context.Context, codeHash string, now time.Time) error {
	return r.db.WithContext(ctx).
		Model(&models.OAuthGrant{}).
		Where("authorization_code_hash = ? AND revoked_at IS NULL", codeHash).
		Update("revoked_at", now).Error
}

// RevokeAllForUser revokes every grant and drops pending codes, so none can be
// exchanged for a new grant afterwards.
func (r *oauthRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID, now time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&models.OAuthAuthorizationCode{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.OAuthGrant{}).
			Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", now).Error
	})
}

// DeleteExpired removes dead codes and grants, then the clients they leave
// unused, so open registration cannot grow oauth_clients without bound.
func (r *oauthRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		codes := tx.Where("expires_at <= ?", now).Delete(&models.OAuthAuthorizationCode{})
		if codes.Error != nil {
			return codes.Error
		}
		const deadGrant = "refresh_expires_at <= ? OR revoked_at IS NOT NULL"
		if err := tx.Model(&models.OAuthClient{}).
			Where("id IN (?)", tx.Model(&models.OAuthGrant{}).Select("client_id").Where(deadGrant, now)).
			UpdateColumn("last_grant_removed_at", now).Error; err != nil {
			return err
		}
		grants := tx.Where(deadGrant, now).Delete(&models.OAuthGrant{})
		if grants.Error != nil {
			return grants.Error
		}
		clients := tx.Where("created_at <= ? AND (last_grant_removed_at IS NULL OR last_grant_removed_at <= ?)"+
			" AND NOT EXISTS (SELECT 1 FROM oauth_grants WHERE oauth_grants.client_id = oauth_clients.id)"+
			" AND NOT EXISTS (SELECT 1 FROM oauth_authorization_codes WHERE oauth_authorization_codes.client_id = oauth_clients.id)",
			now.Add(-oauthUnusedClientTTL), now.Add(-oauthFormerClientTTL)).
			Delete(&models.OAuthClient{})
		deleted = codes.RowsAffected + grants.RowsAffected + clients.RowsAffected
		return clients.Error
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

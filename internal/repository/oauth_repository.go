package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"savvy/internal/models"
)

// oauthTouchInterval throttles last_used_at writes.
const oauthTouchInterval = 60 * time.Second

// OAuthRepository defines data access for the OAuth authorization server.
//
// Lookups that find nothing return gorm.ErrRecordNotFound. Grant lookups skip
// revoked grants but not expired tokens; the caller checks the expiry.
type OAuthRepository interface {
	CreateClient(ctx context.Context, client *models.OAuthClient) error
	// GetClientByClientID looks a client up by its public client_id.
	GetClientByClientID(ctx context.Context, clientID string) (*models.OAuthClient, error)

	CreateCode(ctx context.Context, code *models.OAuthAuthorizationCode) error
	// ConsumeCode marks an unused, unexpired code as used and returns it, at most
	// once across all replicas. Unknown, used and expired codes all return
	// gorm.ErrRecordNotFound.
	ConsumeCode(ctx context.Context, codeHash string, now time.Time) (*models.OAuthAuthorizationCode, error)

	CreateGrant(ctx context.Context, grant *models.OAuthGrant) error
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
	RevokeGrant(ctx context.Context, grantID, userID uuid.UUID) error
	// RevokeAllForUser revokes all grants of the user and deletes their pending codes.
	RevokeAllForUser(ctx context.Context, userID uuid.UUID) error

	// DeleteExpired removes expired codes and grants that are revoked or past
	// their refresh expiry, returning the number of rows deleted.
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

// ConsumeCode atomically claims a code; the database decides the winner.
func (r *oauthRepository) ConsumeCode(ctx context.Context, codeHash string, now time.Time) (*models.OAuthAuthorizationCode, error) {
	var code models.OAuthAuthorizationCode
	res := r.db.WithContext(ctx).
		Model(&code).
		Clauses(clause.Returning{}).
		Where("code_hash = ? AND used_at IS NULL AND expires_at > ?", codeHash, now).
		Update("used_at", now)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &code, nil
}

// CreateGrant stores a new grant.
func (r *oauthRepository) CreateGrant(ctx context.Context, grant *models.OAuthGrant) error {
	return r.db.WithContext(ctx).Create(grant).Error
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
func (r *oauthRepository) RevokeGrant(ctx context.Context, grantID, userID uuid.UUID) error {
	res := r.db.WithContext(ctx).
		Model(&models.OAuthGrant{}).
		Where("id = ? AND user_id = ? AND revoked_at IS NULL", grantID, userID).
		Update("revoked_at", time.Now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RevokeAllForUser revokes every grant and drops pending codes, so none can be
// exchanged for a new grant afterwards.
func (r *oauthRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&models.OAuthAuthorizationCode{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.OAuthGrant{}).
			Where("user_id = ? AND revoked_at IS NULL", userID).
			Update("revoked_at", time.Now()).Error
	})
}

// DeleteExpired removes dead codes and grants.
func (r *oauthRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	db := r.db.WithContext(ctx)

	codes := db.Where("expires_at <= ?", now).Delete(&models.OAuthAuthorizationCode{})
	if codes.Error != nil {
		return 0, codes.Error
	}
	grants := db.Where("refresh_expires_at <= ? OR revoked_at IS NOT NULL", now).Delete(&models.OAuthGrant{})
	return codes.RowsAffected + grants.RowsAffected, grants.Error
}

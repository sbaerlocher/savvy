package migrations

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

// addUserOAuthUpstreamToken adds the OIDC provider's refresh token (encrypted)
// and the time of the last check with it. The MCP token endpoint uses them to
// learn whether the user is still active at the provider. The columns are not
// part of models.User: UserRepository.Update saves the whole model and would
// overwrite a token rotated in the meantime.
func addUserOAuthUpstreamToken() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202612260001_add_user_oauth_upstream_token",
		Migrate: func(tx *gorm.DB) error {
			// One statement per Exec: the server connects with PrepareStmt.
			if err := tx.Exec(`ALTER TABLE users
				ADD COLUMN IF NOT EXISTS oauth_refresh_token_enc BYTEA,
				ADD COLUMN IF NOT EXISTS oauth_checked_at TIMESTAMP WITH TIME ZONE`).Error; err != nil {
				return err
			}
			if err := tx.Exec(`COMMENT ON COLUMN users.oauth_refresh_token_enc IS
				'OIDC provider refresh token, AES-256-GCM with a key derived from SESSION_SECRET'`).Error; err != nil {
				return err
			}
			return tx.Exec(`COMMENT ON COLUMN users.oauth_checked_at IS
				'Last time the provider confirmed the user (login or refresh)'`).Error
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Exec(`ALTER TABLE users
				DROP COLUMN IF EXISTS oauth_refresh_token_enc,
				DROP COLUMN IF EXISTS oauth_checked_at`).Error
		},
	}
}

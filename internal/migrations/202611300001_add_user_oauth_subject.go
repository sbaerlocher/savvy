package migrations

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

// addUserOAuthSubject adds the OIDC subject and issuer a user is bound to.
// The pair is the only stable identifier a relying party gets: the email claim
// can change or be reassigned at the provider. Existing rows stay NULL and are
// bound on their next OAuth login.
func addUserOAuthSubject() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202611300001_add_user_oauth_subject",
		Migrate: func(tx *gorm.DB) error {
			if err := tx.Exec(`
				ALTER TABLE users
				ADD COLUMN IF NOT EXISTS oauth_subject TEXT,
				ADD COLUMN IF NOT EXISTS oauth_issuer TEXT;
			`).Error; err != nil {
				return err
			}

			// A subject without its issuer would escape the unique index
			// (NULLs are distinct), so the two are only ever set together.
			if err := tx.Exec(`
				ALTER TABLE users
				DROP CONSTRAINT IF EXISTS chk_users_oauth_subject_issuer;
			`).Error; err != nil {
				return err
			}
			if err := tx.Exec(`
				ALTER TABLE users
				ADD CONSTRAINT chk_users_oauth_subject_issuer
				CHECK ((oauth_subject IS NULL) = (oauth_issuer IS NULL));
			`).Error; err != nil {
				return err
			}

			if err := createIndex(tx, `
				CREATE UNIQUE INDEX IF NOT EXISTS idx_users_oauth_issuer_subject
				ON users (oauth_issuer, oauth_subject)
				WHERE oauth_subject IS NOT NULL;
			`); err != nil {
				return err
			}

			return addComment(tx, `
				COMMENT ON COLUMN users.oauth_subject IS 'OIDC "sub" claim bound to this account, unique per oauth_issuer; NULL until the first OAuth login';
			`)
		},
		Rollback: func(tx *gorm.DB) error {
			if err := dropIndex(tx, "idx_users_oauth_issuer_subject"); err != nil {
				return err
			}
			if err := tx.Exec("ALTER TABLE users DROP CONSTRAINT IF EXISTS chk_users_oauth_subject_issuer").Error; err != nil {
				return err
			}
			return tx.Exec("ALTER TABLE users DROP COLUMN IF EXISTS oauth_subject, DROP COLUMN IF EXISTS oauth_issuer").Error
		},
	}
}

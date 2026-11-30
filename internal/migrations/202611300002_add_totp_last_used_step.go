package migrations

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

// addTOTPLastUsedStep adds the last accepted TOTP time step per user, so a
// login code cannot be replayed after a restart or on another replica
// (RFC 6238 section 5.2).
func addTOTPLastUsedStep() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202611300002_add_totp_last_used_step",
		Migrate: func(tx *gorm.DB) error {
			if err := tx.Exec(`
				ALTER TABLE user_totps
				ADD COLUMN IF NOT EXISTS last_used_step BIGINT;
			`).Error; err != nil {
				return err
			}

			return tx.Exec(`
				COMMENT ON COLUMN user_totps.last_used_step IS 'Last TOTP time step accepted at login; codes for this or an earlier step are rejected';
			`).Error
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Exec("ALTER TABLE user_totps DROP COLUMN IF EXISTS last_used_step").Error
		},
	}
}

package migrations

import (
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// addOAuthServer creates the tables of the OAuth authorization server:
// registered clients, authorization codes and grants. Only token hashes are stored.
func addOAuthServer() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202612120001_add_oauth_server",
		Migrate: func(tx *gorm.DB) error {
			type OAuthClient struct {
				ID                 uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
				ClientID           string     `gorm:"type:text;not null;uniqueIndex:idx_oauth_clients_client_id"`
				ClientName         string     `gorm:"type:text;not null;default:''"`
				RedirectURIs       string     `gorm:"column:redirect_uris;type:jsonb;not null"`
				LastGrantRemovedAt *time.Time `gorm:"type:timestamp with time zone"`
				CreatedAt          time.Time  `gorm:"type:timestamp with time zone;default:CURRENT_TIMESTAMP"`
				UpdatedAt          time.Time  `gorm:"type:timestamp with time zone;default:CURRENT_TIMESTAMP"`
			}
			type OAuthAuthorizationCode struct {
				CodeHash      string     `gorm:"type:text;primaryKey"`
				ClientID      uuid.UUID  `gorm:"type:uuid;not null;index:idx_oauth_authorization_codes_client_id"`
				UserID        uuid.UUID  `gorm:"type:uuid;not null;index:idx_oauth_authorization_codes_user_id"`
				RedirectURI   string     `gorm:"type:text;not null"`
				CodeChallenge string     `gorm:"type:text;not null"`
				Scope         string     `gorm:"type:text;not null"`
				ExpiresAt     time.Time  `gorm:"type:timestamp with time zone;not null;index:idx_oauth_authorization_codes_expires_at"`
				UsedAt        *time.Time `gorm:"type:timestamp with time zone"`
				CreatedAt     time.Time  `gorm:"type:timestamp with time zone;default:CURRENT_TIMESTAMP"`
			}
			type OAuthGrant struct {
				ID                       uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
				ClientID                 uuid.UUID  `gorm:"type:uuid;not null;index:idx_oauth_grants_client_id"`
				UserID                   uuid.UUID  `gorm:"type:uuid;not null;index:idx_oauth_grants_user_id"`
				Scope                    string     `gorm:"type:text;not null"`
				AuthorizedAt             time.Time  `gorm:"type:timestamp with time zone;not null"`
				AuthorizationCodeHash    *string    `gorm:"type:text;index:idx_oauth_grants_authorization_code_hash"`
				AccessTokenHash          string     `gorm:"type:text;not null;uniqueIndex:idx_oauth_grants_access_token_hash"`
				AccessExpiresAt          time.Time  `gorm:"type:timestamp with time zone;not null"`
				RefreshTokenHash         string     `gorm:"type:text;not null;uniqueIndex:idx_oauth_grants_refresh_token_hash"`
				PreviousRefreshTokenHash *string    `gorm:"type:text;index:idx_oauth_grants_previous_refresh_token_hash"`
				RefreshExpiresAt         time.Time  `gorm:"type:timestamp with time zone;not null"`
				LastUsedAt               *time.Time `gorm:"type:timestamp with time zone"`
				RevokedAt                *time.Time `gorm:"type:timestamp with time zone"`
				CreatedAt                time.Time  `gorm:"type:timestamp with time zone;default:CURRENT_TIMESTAMP"`
				UpdatedAt                time.Time  `gorm:"type:timestamp with time zone;default:CURRENT_TIMESTAMP"`
			}

			// Explicit table names: GORM would derive "o_auth_*".
			for _, t := range []struct {
				name  string
				model any
			}{
				{"oauth_clients", &OAuthClient{}},
				{"oauth_authorization_codes", &OAuthAuthorizationCode{}},
				{"oauth_grants", &OAuthGrant{}},
			} {
				if err := tx.Table(t.name).AutoMigrate(t.model); err != nil {
					return err
				}
			}

			// One statement per Exec: the server connects with PrepareStmt, and
			// PostgreSQL rejects multi-command prepared statements.
			for _, statement := range []string{
				`ALTER TABLE oauth_authorization_codes
					DROP CONSTRAINT IF EXISTS fk_oauth_authorization_codes_client,
					ADD CONSTRAINT fk_oauth_authorization_codes_client
						FOREIGN KEY (client_id) REFERENCES oauth_clients(id) ON DELETE CASCADE,
					DROP CONSTRAINT IF EXISTS fk_oauth_authorization_codes_user,
					ADD CONSTRAINT fk_oauth_authorization_codes_user
						FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`,
				`ALTER TABLE oauth_grants
					DROP CONSTRAINT IF EXISTS fk_oauth_grants_client,
					ADD CONSTRAINT fk_oauth_grants_client
						FOREIGN KEY (client_id) REFERENCES oauth_clients(id) ON DELETE CASCADE,
					DROP CONSTRAINT IF EXISTS fk_oauth_grants_user,
					ADD CONSTRAINT fk_oauth_grants_user
						FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`,
			} {
				if err := tx.Exec(statement).Error; err != nil {
					return err
				}
			}
			return nil
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Exec("DROP TABLE IF EXISTS oauth_grants, oauth_authorization_codes, oauth_clients CASCADE").Error
		},
	}
}

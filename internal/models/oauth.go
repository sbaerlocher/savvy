package models

import (
	"time"

	"github.com/google/uuid"
)

// OAuthClient is a dynamically registered public OAuth client (no secret).
type OAuthClient struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	// ClientID is the public, random identifier sent in OAuth requests.
	ClientID     string   `gorm:"type:text;not null;uniqueIndex:idx_oauth_clients_client_id" json:"client_id"`
	ClientName   string   `gorm:"type:text;not null;default:''" json:"client_name"`
	RedirectURIs []string `gorm:"column:redirect_uris;type:jsonb;not null;serializer:json" json:"redirect_uris"`
	// LastGrantRemovedAt is when the cleanup last deleted a grant of this client; nil if it never did.
	LastGrantRemovedAt *time.Time `gorm:"type:timestamp with time zone" json:"-"`
	CreatedAt          time.Time  `gorm:"type:timestamp with time zone" json:"created_at"`
	UpdatedAt          time.Time  `gorm:"type:timestamp with time zone" json:"updated_at"`
}

// TableName overrides GORM's default ("o_auth_clients").
func (OAuthClient) TableName() string { return "oauth_clients" }

// OAuthAuthorizationCode is a single-use authorization code with its PKCE challenge.
type OAuthAuthorizationCode struct {
	CodeHash string `gorm:"type:text;primaryKey" json:"-"`
	// OAuthClientID references OAuthClient.ID, not the public OAuthClient.ClientID.
	OAuthClientID uuid.UUID  `gorm:"column:client_id;type:uuid;not null;index:idx_oauth_authorization_codes_client_id" json:"-"`
	UserID        uuid.UUID  `gorm:"type:uuid;not null;index:idx_oauth_authorization_codes_user_id" json:"user_id"`
	RedirectURI   string     `gorm:"type:text;not null" json:"redirect_uri"`
	CodeChallenge string     `gorm:"type:text;not null" json:"-"`
	Scope         string     `gorm:"type:text;not null" json:"scope"`
	ExpiresAt     time.Time  `gorm:"type:timestamp with time zone;not null;index:idx_oauth_authorization_codes_expires_at" json:"expires_at"`
	UsedAt        *time.Time `gorm:"type:timestamp with time zone" json:"used_at"`
	CreatedAt     time.Time  `gorm:"type:timestamp with time zone" json:"created_at"`
}

// TableName overrides GORM's default.
func (OAuthAuthorizationCode) TableName() string { return "oauth_authorization_codes" }

// OAuthGrant is one user's authorization of a client, holding the hashes of the
// current token pair. Rotation replaces them in place.
type OAuthGrant struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	// OAuthClientID references OAuthClient.ID, not the public OAuthClient.ClientID.
	OAuthClientID uuid.UUID `gorm:"column:client_id;type:uuid;not null;index:idx_oauth_grants_client_id" json:"-"`
	UserID        uuid.UUID `gorm:"type:uuid;not null;index:idx_oauth_grants_user_id" json:"user_id"`
	Scope         string    `gorm:"type:text;not null" json:"scope"`
	// AuthorizedAt is when the user consented (the code's CreatedAt); it survives rotation.
	AuthorizedAt time.Time `gorm:"type:timestamp with time zone;not null" json:"authorized_at"`
	// AuthorizationCodeHash is the code the grant was issued from, to revoke it on replay.
	AuthorizationCodeHash *string   `gorm:"type:text;index:idx_oauth_grants_authorization_code_hash" json:"-"`
	AccessTokenHash       string    `gorm:"type:text;not null;uniqueIndex:idx_oauth_grants_access_token_hash" json:"-"`
	AccessExpiresAt       time.Time `gorm:"type:timestamp with time zone;not null" json:"access_expires_at"`
	RefreshTokenHash      string    `gorm:"type:text;not null;uniqueIndex:idx_oauth_grants_refresh_token_hash" json:"-"`
	// PreviousRefreshTokenHash is kept to detect reuse of a rotated refresh token.
	PreviousRefreshTokenHash *string    `gorm:"type:text;index:idx_oauth_grants_previous_refresh_token_hash" json:"-"`
	RefreshExpiresAt         time.Time  `gorm:"type:timestamp with time zone;not null" json:"refresh_expires_at"`
	LastUsedAt               *time.Time `gorm:"type:timestamp with time zone" json:"last_used_at"`
	RevokedAt                *time.Time `gorm:"type:timestamp with time zone" json:"revoked_at"`
	CreatedAt                time.Time  `gorm:"type:timestamp with time zone" json:"created_at"`
	UpdatedAt                time.Time  `gorm:"type:timestamp with time zone" json:"updated_at"`

	Client *OAuthClient `gorm:"foreignKey:OAuthClientID;constraint:OnDelete:CASCADE" json:"client,omitempty"`
}

// TableName overrides GORM's default.
func (OAuthGrant) TableName() string { return "oauth_grants" }

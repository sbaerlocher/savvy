// Package models defines the database models for the savvy system.
package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// User represents a user account in the system
type User struct {
	ID                        uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	Email                     string     `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash              string     `gorm:"not null" json:"-"`
	FirstName                 string     `gorm:"not null" json:"first_name"`
	LastName                  string     `gorm:"not null" json:"last_name"`
	Role                      string     `gorm:"default:user;not null" json:"role"`
	AuthProvider              string     `gorm:"default:local;not null" json:"auth_provider"`      // "local" or "oauth"
	OAuthSubject              *string    `gorm:"column:oauth_subject" json:"-"`                    // OIDC "sub" claim bound to this account (nil = not bound)
	OAuthIssuer               *string    `gorm:"column:oauth_issuer" json:"-"`                     // OIDC "iss" claim the subject belongs to
	Language                  string     `gorm:"default:de;not null" json:"language"`              // User's preferred language (de, en, fr)
	PushNotificationsEnabled  bool       `gorm:"default:false" json:"push_notifications_enabled"`  // Global push notifications channel (enabled on first push subscription)
	EmailNotificationsEnabled bool       `gorm:"default:false" json:"email_notifications_enabled"` // Global email notifications channel (enabled on email verification)
	PushRemindersEnabled      bool       `gorm:"default:false" json:"push_reminders_enabled"`      // Push for expiry & validity start
	PushSharingEnabled        bool       `gorm:"default:false" json:"push_sharing_enabled"`        // Push for share & transfer
	EmailRemindersEnabled     bool       `gorm:"default:false" json:"email_reminders_enabled"`     // Email for expiry & validity start
	EmailSharingEnabled       bool       `gorm:"default:false" json:"email_sharing_enabled"`       // Email for share & transfer
	EmailVerified             bool       `gorm:"default:false" json:"email_verified"`              // Whether email is verified
	EmailVerifiedAt           *time.Time `gorm:"" json:"-"`                                        // When email was verified
	PasswordChangedAt         *time.Time `gorm:"" json:"-"`                                        // When password was last changed (for session invalidation)
	FailedLoginAttempts       int        `gorm:"default:0" json:"-"`                               // Count of failed login attempts
	LockedUntil               *time.Time `gorm:"index" json:"-"`                                   // Account lock expiry time
	CreatedAt                 time.Time  `json:"created_at"`
	UpdatedAt                 time.Time  `json:"updated_at"`
}

// BeforeCreate ensures a UUID is generated before creating a user
func (u *User) BeforeCreate(_ *gorm.DB) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	return nil
}

// DisplayName returns the full name of the user
func (u *User) DisplayName() string {
	return u.FirstName + " " + u.LastName
}

// IsAdmin returns true if the user has admin role
func (u *User) IsAdmin() bool {
	return u.Role == "admin"
}

const (
	// MaxFailedLoginAttempts is the number of failed attempts that locks the account.
	MaxFailedLoginAttempts = 5
	// AccountLockDuration is how long the account stays locked.
	AccountLockDuration = 15 * time.Minute
)

// IsLocked reports whether the account is locked at the given time.
func (u *User) IsLocked(now time.Time) bool {
	return u.LockedUntil != nil && u.LockedUntil.After(now)
}

// RecordFailedLogin counts a failed authentication attempt (password or second
// factor) and locks the account once the limit is reached. An expired lock
// starts a fresh count, so a single failure cannot re-lock the account.
func (u *User) RecordFailedLogin(now time.Time) {
	if u.LockedUntil != nil && !u.LockedUntil.After(now) {
		u.FailedLoginAttempts = 0
		u.LockedUntil = nil
	}
	u.FailedLoginAttempts++
	if u.FailedLoginAttempts >= MaxFailedLoginAttempts {
		lockUntil := now.Add(AccountLockDuration)
		u.LockedUntil = &lockUntil
	}
}

// ResetFailedLogins clears the failed attempt counter and any lock.
// It reports whether anything changed and the user needs saving.
func (u *User) ResetFailedLogins() bool {
	if u.FailedLoginAttempts == 0 && u.LockedUntil == nil {
		return false
	}
	u.FailedLoginAttempts = 0
	u.LockedUntil = nil
	return true
}

// IsOAuthUser returns true if the user authenticated via OAuth
func (u *User) IsOAuthUser() bool {
	return u.AuthProvider == "oauth"
}

// ManagedByProvider reports whether the OIDC provider decides if the user may
// sign in: the account is bound to a provider subject, or was created by an
// OAuth login and has not been bound yet.
func (u *User) ManagedByProvider() bool {
	return u.OAuthSubject != nil || u.IsOAuthUser()
}

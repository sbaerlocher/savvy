// Package services contains business logic.
package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/repository"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// UserServiceInterface defines the interface for user business logic.
type UserServiceInterface interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error)
	GetUserByEmail(ctx context.Context, email string) (*models.User, error)
	GetUserByOAuthSubject(ctx context.Context, issuer, subject string) (*models.User, error)
	CreateUser(ctx context.Context, user *models.User) error
	UpdateUser(ctx context.Context, user *models.User) error
	// UpdateOAuthProfile stores what an OAuth login changed on the user (email,
	// names, role, auth provider, subject binding) without writing any other
	// column.
	UpdateOAuthProfile(ctx context.Context, user *models.User) error
	// RecordFailedLogin counts one failed authentication attempt for the user
	// without writing any other user column. It reports whether the attempt
	// was counted; false without an error means the account is locked. Callers
	// reserve the attempt with it before verifying a credential.
	RecordFailedLogin(ctx context.Context, userID uuid.UUID) (bool, error)
	// ReleaseFailedLogin gives a reserved attempt back when it turned out not
	// to be a failure but the counter must not be reset yet.
	ReleaseFailedLogin(ctx context.Context, userID uuid.UUID) error
	// ResetFailedLogins clears the failed attempt counter and any lock.
	ResetFailedLogins(ctx context.Context, userID uuid.UUID) error
}

// UserService implements UserServiceInterface.
type UserService struct {
	repo repository.UserRepository
}

// NewUserService creates a new user service.
func NewUserService(repo repository.UserRepository) UserServiceInterface {
	return &UserService{repo: repo}
}

// GetUserByID retrieves a user by ID.
// Returns an error matching ErrUserNotFound if the user doesn't exist.
func (s *UserService) GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	user, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Both errors stay matchable: handlers test for ErrUserNotFound.
			return nil, fmt.Errorf("get user %s: %w: %w", id, ErrUserNotFound, err)
		}
		return nil, fmt.Errorf("get user %s: %w", id, err)
	}
	return user, nil
}

// GetUserByEmail retrieves a user by email (case-insensitive).
// Returns ErrUserNotFound if user doesn't exist.
func (s *UserService) GetUserByEmail(ctx context.Context, email string) (*models.User, error) {
	user, err := s.repo.GetByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return user, nil
}

// GetUserByOAuthSubject retrieves the user bound to an OIDC issuer + subject pair.
// Returns ErrUserNotFound if no account is bound to it. An empty issuer or
// subject never matches, so unbound accounts cannot be found by accident.
func (s *UserService) GetUserByOAuthSubject(ctx context.Context, issuer, subject string) (*models.User, error) {
	if issuer == "" || subject == "" {
		return nil, ErrUserNotFound
	}
	user, err := s.repo.GetByOAuthSubject(ctx, issuer, subject)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("get user by oauth subject: %w", err)
	}
	return user, nil
}

// CreateUser creates a new user.
func (s *UserService) CreateUser(ctx context.Context, user *models.User) error {
	// Business logic: validate user
	if user.Email == "" {
		return errors.New("email is required")
	}

	if err := s.repo.Create(ctx, user); err != nil {
		return fmt.Errorf("create user: %w", err)
	}

	slog.Info("User created", "user_id", logsafe.UUID(user.ID), "email", logsafe.String(user.Email))
	return nil
}

// UpdateUser updates a user.
func (s *UserService) UpdateUser(ctx context.Context, user *models.User) error {
	if err := s.repo.Update(ctx, user); err != nil {
		return fmt.Errorf("update user %s: %w", user.ID, err)
	}
	return nil
}

// UpdateOAuthProfile stores the columns an OAuth login owns.
func (s *UserService) UpdateOAuthProfile(ctx context.Context, user *models.User) error {
	if err := s.repo.UpdateOAuthProfile(ctx, user); err != nil {
		return fmt.Errorf("update oauth profile of user %s: %w", user.ID, err)
	}
	return nil
}

// RecordFailedLogin counts one failed authentication attempt (password or
// second factor) atomically in the database. It reports whether the attempt
// was counted; a currently locked account refuses it.
func (s *UserService) RecordFailedLogin(ctx context.Context, userID uuid.UUID) (bool, error) {
	counted, err := s.repo.RecordFailedLogin(ctx, userID, time.Now())
	if err != nil {
		return false, fmt.Errorf("record failed login for user %s: %w", userID, err)
	}
	return counted, nil
}

// ReleaseFailedLogin gives one counted attempt back.
func (s *UserService) ReleaseFailedLogin(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.ReleaseFailedLogin(ctx, userID); err != nil {
		return fmt.Errorf("release failed login for user %s: %w", userID, err)
	}
	return nil
}

// ResetFailedLogins clears the failed attempt counter and any lock.
func (s *UserService) ResetFailedLogins(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.ResetFailedLogins(ctx, userID); err != nil {
		return fmt.Errorf("reset failed logins for user %s: %w", userID, err)
	}
	return nil
}

// ErrUserNotFound is returned when a user is not found.
var ErrUserNotFound = errors.New("user not found")

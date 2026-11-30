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
	// RecordFailedLogin counts one failed authentication attempt for the user
	// without writing any other user column.
	RecordFailedLogin(ctx context.Context, userID uuid.UUID) error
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
func (s *UserService) GetUserByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	user, err := s.repo.GetByID(ctx, id)
	if err != nil {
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

// RecordFailedLogin counts one failed authentication attempt (password or
// second factor) atomically in the database.
func (s *UserService) RecordFailedLogin(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.RecordFailedLogin(ctx, userID, time.Now()); err != nil {
		return fmt.Errorf("record failed login for user %s: %w", userID, err)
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

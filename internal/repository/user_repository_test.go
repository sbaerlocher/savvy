package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
	"savvy/internal/models"
)

func TestUserRepository_Create(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-create@example.com",
		PasswordHash: "hashed_password_123",
		FirstName:    "Test",
		LastName:     "Create",
	}

	err := repo.Create(ctx, user)
	assert.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, user.ID)

	// Verify it was created
	var found models.User
	err = db.First(&found, "id = ?", user.ID).Error
	assert.NoError(t, err)
	assert.Equal(t, "test-create@example.com", found.Email)
	assert.Equal(t, "Test", found.FirstName)
	assert.Equal(t, "Create", found.LastName)

}

func TestUserRepository_GetByID(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-getbyid@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "GetByID",
		LastName:     "User",
	}
	db.Create(user)

	found, err := repo.GetByID(ctx, user.ID)
	assert.NoError(t, err)
	assert.Equal(t, user.ID, found.ID)
	assert.Equal(t, "test-getbyid@example.com", found.Email)
	assert.Equal(t, "GetByID", found.FirstName)
	assert.Equal(t, "User", found.LastName)
}

func TestUserRepository_GetByID_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	_, err := repo.GetByID(ctx, uuid.New())
	assert.Error(t, err)
	assert.Equal(t, gorm.ErrRecordNotFound, err)
}

func TestUserRepository_GetByEmail(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-getbyemail@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "GetByEmail",
		LastName:     "User",
	}
	db.Create(user)

	found, err := repo.GetByEmail(ctx, "test-getbyemail@example.com")
	assert.NoError(t, err)
	assert.Equal(t, user.ID, found.ID)
	assert.Equal(t, "test-getbyemail@example.com", found.Email)
}

func TestUserRepository_GetByEmail_CaseInsensitive(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-case@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "Case",
		LastName:     "User",
	}
	db.Create(user)

	// Test uppercase
	found, err := repo.GetByEmail(ctx, "TEST-CASE@EXAMPLE.COM")
	assert.NoError(t, err)
	assert.Equal(t, user.ID, found.ID)

	// Test mixed case
	found, err = repo.GetByEmail(ctx, "Test-Case@Example.Com")
	assert.NoError(t, err)
	assert.Equal(t, user.ID, found.ID)
}

func TestUserRepository_GetByEmail_WithWhitespace(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-whitespace@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "Whitespace",
		LastName:     "User",
	}
	db.Create(user)

	// Test with leading/trailing whitespace
	found, err := repo.GetByEmail(ctx, "  test-whitespace@example.com  ")
	assert.NoError(t, err)
	assert.Equal(t, user.ID, found.ID)
}

func TestUserRepository_GetByEmail_NotFound(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	_, err := repo.GetByEmail(ctx, "nonexistent@example.com")
	assert.Error(t, err)
	assert.Equal(t, gorm.ErrRecordNotFound, err)
}

func TestUserRepository_Update(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-update@example.com",
		PasswordHash: "original_password",
		FirstName:    "Original",
		LastName:     "Name",
	}
	db.Create(user)

	// Update user
	user.FirstName = "Updated"
	user.LastName = "User"
	user.PasswordHash = "updated_password"
	err := repo.Update(ctx, user)
	assert.NoError(t, err)

	// Verify update
	var found models.User
	db.First(&found, "id = ?", user.ID)
	assert.Equal(t, "Updated", found.FirstName)
	assert.Equal(t, "User", found.LastName)
	assert.Equal(t, "updated_password", found.PasswordHash)
	assert.Equal(t, "test-update@example.com", found.Email)
}

func TestUserRepository_Update_EmailChange(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	user := &models.User{
		Email:        "test-original@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "Test",
		LastName:     "User",
	}
	db.Create(user)

	// Update email
	user.Email = "test-updated@example.com"
	err := repo.Update(ctx, user)
	assert.NoError(t, err)

	// Verify email was updated
	var found models.User
	db.First(&found, "id = ?", user.ID)
	assert.Equal(t, "test-updated@example.com", found.Email)
}

func TestUserRepository_GetByOAuthSubject(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	issuer, subject := "https://auth.example.com/", "subject-"+uuid.NewString()
	bound := &models.User{
		Email:        "test-oauthsub-" + uuid.NewString()[:8] + "@example.com",
		PasswordHash: "hashed_password",
		FirstName:    "Bound",
		LastName:     "User",
		AuthProvider: "oauth",
		OAuthSubject: &subject,
		OAuthIssuer:  &issuer,
	}
	assert.NoError(t, db.Create(bound).Error)
	// An unbound account must never match, whatever is asked for.
	createTestUser(t, db)

	found, err := repo.GetByOAuthSubject(ctx, issuer, subject)
	assert.NoError(t, err)
	assert.Equal(t, bound.ID, found.ID)

	// The subject is only unique within its issuer.
	_, err = repo.GetByOAuthSubject(ctx, "https://other.example.com/", subject)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	_, err = repo.GetByOAuthSubject(ctx, issuer, "unknown-subject")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// Failed logins are counted with a targeted UPDATE: two requests that both
// loaded the user before either wrote must both count, and no other column
// (a concurrently changed password) may be written back.
func TestUserRepository_RecordFailedLogin(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()
	now := time.Now()

	load := func(id uuid.UUID) models.User {
		var u models.User
		assert.NoError(t, db.First(&u, "id = ?", id).Error)
		return u
	}

	t.Run("each call counts and leaves other columns alone", func(t *testing.T) {
		id := createTestUser(t, db)
		// A password reset lands after the login handlers loaded the user.
		assert.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Update("password_hash", "new-hash").Error)

		assert.NoError(t, repo.RecordFailedLogin(ctx, id, now))
		assert.NoError(t, repo.RecordFailedLogin(ctx, id, now))

		got := load(id)
		assert.Equal(t, 2, got.FailedLoginAttempts)
		assert.Nil(t, got.LockedUntil)
		assert.Equal(t, "new-hash", got.PasswordHash)
	})

	t.Run("locks at the limit and does not count during the lock", func(t *testing.T) {
		id := createTestUser(t, db)
		for range models.MaxFailedLoginAttempts {
			assert.NoError(t, repo.RecordFailedLogin(ctx, id, now))
		}

		got := load(id)
		assert.Equal(t, models.MaxFailedLoginAttempts, got.FailedLoginAttempts)
		if assert.NotNil(t, got.LockedUntil) {
			assert.WithinDuration(t, now.Add(models.AccountLockDuration), *got.LockedUntil, time.Second)
		}
		assert.True(t, got.IsLocked(now))

		// Attempts during the lock neither count nor extend it.
		assert.NoError(t, repo.RecordFailedLogin(ctx, id, now.Add(time.Minute)))
		during := load(id)
		assert.Equal(t, models.MaxFailedLoginAttempts, during.FailedLoginAttempts)
		if assert.NotNil(t, during.LockedUntil) && got.LockedUntil != nil {
			assert.WithinDuration(t, *got.LockedUntil, *during.LockedUntil, time.Millisecond)
		}
	})

	t.Run("expired lock starts a fresh count", func(t *testing.T) {
		id := createTestUser(t, db)
		assert.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Updates(map[string]any{
			"failed_login_attempts": models.MaxFailedLoginAttempts,
			"locked_until":          now.Add(-time.Minute),
		}).Error)

		assert.NoError(t, repo.RecordFailedLogin(ctx, id, now))

		got := load(id)
		assert.Equal(t, 1, got.FailedLoginAttempts)
		assert.Nil(t, got.LockedUntil)
	})
}

func TestUserRepository_ResetFailedLogins(t *testing.T) {
	db := setupTestDB(t)
	repo := NewUserRepository(db)
	ctx := context.Background()

	id := createTestUser(t, db)
	assert.NoError(t, db.Model(&models.User{}).Where("id = ?", id).Updates(map[string]any{
		"failed_login_attempts": 5,
		"locked_until":          time.Now().Add(time.Hour),
		"password_hash":         "new-hash",
	}).Error)

	assert.NoError(t, repo.ResetFailedLogins(ctx, id))

	var got models.User
	assert.NoError(t, db.First(&got, "id = ?", id).Error)
	assert.Equal(t, 0, got.FailedLoginAttempts)
	assert.Nil(t, got.LockedUntil)
	assert.Equal(t, "new-hash", got.PasswordHash)
}

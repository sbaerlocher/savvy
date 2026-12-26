package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"savvy/internal/models"
	"savvy/internal/repository"
)

func TestMigrations_UserOAuthUpstreamToken(t *testing.T) {
	db := migratedDB(t)
	repo := repository.NewOAuthUpstreamRepository(db)
	ctx := context.Background()

	user := &models.User{Email: "upstream@example.com", PasswordHash: "hashed", FirstName: "Test", LastName: "User"}
	require.NoError(t, db.Create(user).Error)
	checked := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Save(ctx, user.ID, []byte{0x00, 0xff}, checked))

	got, err := repo.Get(ctx, user.ID)
	require.NoError(t, err)
	assert.Equal(t, []byte{0x00, 0xff}, got.RefreshTokenEnc)
	require.NotNil(t, got.CheckedAt)
	assert.True(t, checked.Equal(*got.CheckedAt))
}

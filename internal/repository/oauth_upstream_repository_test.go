package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOAuthUpstreamRepository_SaveAndGet(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthUpstreamRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)

	empty, err := repo.Get(ctx, userID)
	require.NoError(t, err)
	assert.Empty(t, empty.RefreshTokenEnc)
	assert.Nil(t, empty.CheckedAt)

	checked := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Save(ctx, userID, []byte("sealed"), checked))

	got, err := repo.Get(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, []byte("sealed"), got.RefreshTokenEnc)
	require.NotNil(t, got.CheckedAt)
	assert.True(t, checked.Equal(*got.CheckedAt))
}

func TestOAuthUpstreamRepository_GetUnknownUser(t *testing.T) {
	db := setupTestDB(t)
	_, err := NewOAuthUpstreamRepository(db).Get(context.Background(), uuid.New())
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestOAuthUpstreamRepository_ClaimCheckHasOneWinner(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthUpstreamRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	first := time.Now().UTC().Truncate(time.Microsecond)
	second := first.Add(time.Second)

	// From NULL: the first claim wins, a second one from the same state loses.
	won, err := repo.ClaimCheck(ctx, userID, nil, &first)
	require.NoError(t, err)
	assert.True(t, won)
	won, err = repo.ClaimCheck(ctx, userID, nil, &second)
	require.NoError(t, err)
	assert.False(t, won, "the claim from NULL is gone")

	// From a timestamp, and back to the previous value.
	won, err = repo.ClaimCheck(ctx, userID, &first, &second)
	require.NoError(t, err)
	assert.True(t, won)
	won, err = repo.ClaimCheck(ctx, userID, &second, nil)
	require.NoError(t, err)
	assert.True(t, won, "a claim can be released to NULL")

	got, err := repo.Get(ctx, userID)
	require.NoError(t, err)
	assert.Nil(t, got.CheckedAt)
}

func TestOAuthUpstreamRepository_ReplaceClaimedTokenKeepsNewerLogin(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthUpstreamRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	claimed := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Save(ctx, userID, []byte("old"), claimed))

	replaced, err := repo.ReplaceClaimedToken(ctx, userID, claimed, []byte("rotated"))
	require.NoError(t, err)
	assert.True(t, replaced)

	// A login stores its token while the provider request runs.
	require.NoError(t, repo.Save(ctx, userID, []byte("login"), claimed.Add(time.Second)))
	replaced, err = repo.ReplaceClaimedToken(ctx, userID, claimed, []byte("late"))
	require.NoError(t, err)
	assert.False(t, replaced)

	got, err := repo.Get(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, []byte("login"), got.RefreshTokenEnc, "the newer login token stays")
}

func TestOAuthUpstreamRepository_UserUpdateKeepsToken(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthUpstreamRepository(db)
	users := NewUserRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	checked := time.Now().UTC().Truncate(time.Microsecond)

	user, err := users.GetByID(ctx, userID)
	require.NoError(t, err)
	require.NoError(t, repo.Save(ctx, userID, []byte("rotated"), checked))

	// A profile update with the user loaded before the rotation.
	user.FirstName = "Renamed"
	require.NoError(t, users.Update(ctx, user))

	got, err := repo.Get(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, []byte("rotated"), got.RefreshTokenEnc)
	require.NotNil(t, got.CheckedAt)
	assert.True(t, checked.Equal(*got.CheckedAt))
}

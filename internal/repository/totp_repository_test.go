package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"savvy/internal/models"
)

// seedUserTOTP inserts an enabled TOTP config for a fresh test user.
func seedUserTOTP(t *testing.T, db *gorm.DB) uuid.UUID {
	t.Helper()
	userID := createTestUser(t, db)
	require.NoError(t, db.Create(&models.UserTOTP{
		UserID:      userID,
		Secret:      "encrypted",
		BackupCodes: `["a","b"]`,
		Enabled:     true,
		Verified:    true,
	}).Error)
	return userID
}

// The database is the arbiter of the replay guard: a time step can be claimed
// once, and only steps newer than the last claimed one are accepted.
func TestTOTPRepository_ClaimStep(t *testing.T) {
	db := setupTestDB(t)
	repo := NewTOTPRepository(db)
	ctx := context.Background()
	userID := seedUserTOTP(t, db)

	claimed, err := repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	assert.True(t, claimed, "first claim must succeed")

	claimed, err = repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	assert.False(t, claimed, "the same step must not be claimed twice")

	claimed, err = repo.ClaimStep(ctx, userID, 99)
	require.NoError(t, err)
	assert.False(t, claimed, "an older step must be rejected")

	claimed, err = repo.ClaimStep(ctx, userID, 101)
	require.NoError(t, err)
	assert.True(t, claimed, "a newer step must succeed")

	stored, err := repo.GetByUserID(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, stored.LastUsedStep)
	assert.Equal(t, int64(101), *stored.LastUsedStep)

	// A user without TOTP config has nothing to claim.
	claimed, err = repo.ClaimStep(ctx, uuid.New(), 100)
	require.NoError(t, err)
	assert.False(t, claimed)
}

// Saving a row that was read before a claim must not move the step backwards.
func TestTOTPRepository_Update_KeepsClaimedStep(t *testing.T) {
	db := setupTestDB(t)
	repo := NewTOTPRepository(db)
	ctx := context.Background()
	userID := seedUserTOTP(t, db)

	stale, err := repo.GetByUserID(ctx, userID)
	require.NoError(t, err)

	claimed, err := repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	require.True(t, claimed)

	require.NoError(t, repo.Update(ctx, stale))

	claimed, err = repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	assert.False(t, claimed, "a stale save must not reopen the claimed step")
}

// The code that enables 2FA is claimed on the pending setup row, and the save
// that enables the row must keep the claim so the code cannot log in afterwards.
func TestTOTPRepository_ClaimStep_PendingSetupRow(t *testing.T) {
	db := setupTestDB(t)
	repo := NewTOTPRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	require.NoError(t, repo.Create(ctx, &models.UserTOTP{UserID: userID, Secret: "encrypted", BackupCodes: `[]`}))

	pending, err := repo.GetByUserID(ctx, userID)
	require.NoError(t, err)
	require.False(t, pending.Enabled)

	claimed, err := repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	assert.True(t, claimed, "a setup that is not enabled yet must be claimable")

	pending.Enabled = true
	pending.Verified = true
	require.NoError(t, repo.Update(ctx, pending))

	claimed, err = repo.ClaimStep(ctx, userID, 100)
	require.NoError(t, err)
	assert.False(t, claimed, "the enabling code must stay spent")
}

func TestTOTPRepository_ReplaceBackupCodes(t *testing.T) {
	db := setupTestDB(t)
	repo := NewTOTPRepository(db)
	ctx := context.Background()
	userID := seedUserTOTP(t, db)

	replaced, err := repo.ReplaceBackupCodes(ctx, userID, `["a","b"]`, `["b"]`)
	require.NoError(t, err)
	assert.True(t, replaced)

	// A second request that read the same original codes loses.
	replaced, err = repo.ReplaceBackupCodes(ctx, userID, `["a","b"]`, `["b"]`)
	require.NoError(t, err)
	assert.False(t, replaced, "a spent backup code must not be spent again")

	stored, err := repo.GetByUserID(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, `["b"]`, stored.BackupCodes)
}

// Runs without a database: the generic save path must never write
// last_used_step, otherwise a stale row could reset the replay guard.
func TestTOTPRepository_Update_DoesNotWriteLastUsedStep(t *testing.T) {
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 dbname=unused"}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)

	step := int64(100)
	row := &models.UserTOTP{ID: uuid.New(), UserID: uuid.New(), LastUsedStep: &step}

	save := db.Save(row).Statement.SQL.String()
	assert.Contains(t, save, "UPDATE")
	assert.NotContains(t, save, "last_used_step")

	create := db.Create(row).Statement.SQL.String()
	assert.Contains(t, create, "INSERT")
	assert.NotContains(t, create, "last_used_step")
}

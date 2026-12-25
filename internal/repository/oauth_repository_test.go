package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"savvy/internal/models"
	"savvy/internal/testutil"
)

func seedOAuthClient(t *testing.T, repo OAuthRepository) *models.OAuthClient {
	t.Helper()
	client := &models.OAuthClient{
		ClientID:     uuid.NewString(),
		ClientName:   "Test Client",
		RedirectURIs: []string{"http://127.0.0.1/callback", "https://example.org/cb"},
	}
	require.NoError(t, repo.CreateClient(context.Background(), client))
	return client
}

func seedOAuthCode(t *testing.T, repo OAuthRepository, clientID, userID uuid.UUID, expiresAt time.Time) string {
	t.Helper()
	hash := uuid.NewString()
	require.NoError(t, repo.CreateCode(context.Background(), &models.OAuthAuthorizationCode{
		CodeHash:      hash,
		OAuthClientID: clientID,
		UserID:        userID,
		RedirectURI:   "http://127.0.0.1/callback",
		CodeChallenge: "challenge",
		Scope:         "cards:read",
		ExpiresAt:     expiresAt,
	}))
	return hash
}

func seedOAuthGrant(t *testing.T, repo OAuthRepository, clientID, userID uuid.UUID, refreshExpiresAt time.Time) *models.OAuthGrant {
	t.Helper()
	grant := &models.OAuthGrant{
		OAuthClientID:    clientID,
		UserID:           userID,
		Scope:            "cards:read",
		AuthorizedAt:     time.Now(),
		AccessTokenHash:  uuid.NewString(),
		AccessExpiresAt:  time.Now().Add(time.Hour),
		RefreshTokenHash: uuid.NewString(),
		RefreshExpiresAt: refreshExpiresAt,
	}
	require.NoError(t, repo.CreateGrant(context.Background(), grant))
	return grant
}

// OAuthClient has its own ClientID field, which makes GORM guess the relation
// backwards unless the foreign key name is unambiguous. Needs no database.
func TestOAuthGrant_ClientRelation(t *testing.T) {
	s, err := schema.Parse(&models.OAuthGrant{}, &sync.Map{}, schema.NamingStrategy{})
	require.NoError(t, err)

	rel := s.Relationships.Relations["Client"]
	require.NotNil(t, rel)
	assert.Equal(t, schema.BelongsTo, rel.Type)
	require.Len(t, rel.References, 1)
	assert.Equal(t, "client_id", rel.References[0].ForeignKey.DBName)
	assert.Equal(t, "oauth_grants", rel.References[0].ForeignKey.Schema.Table)
	assert.Equal(t, "id", rel.References[0].PrimaryKey.DBName)
}

func TestOAuthRepository_Client(t *testing.T) {
	repo := NewOAuthRepository(setupTestDB(t))
	client := seedOAuthClient(t, repo)

	stored, err := repo.GetClientByClientID(context.Background(), client.ClientID)
	require.NoError(t, err)
	assert.Equal(t, client.ID, stored.ID)
	assert.Equal(t, client.RedirectURIs, stored.RedirectURIs)

	_, err = repo.GetClientByClientID(context.Background(), "unknown")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestOAuthRepository_ConsumeCode(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()

	hash := seedOAuthCode(t, repo, client.ID, userID, now.Add(10*time.Minute))
	code, err := repo.ConsumeCode(ctx, hash, now)
	require.NoError(t, err)
	assert.Equal(t, userID, code.UserID)
	assert.Equal(t, client.ID, code.OAuthClientID)
	assert.Equal(t, "challenge", code.CodeChallenge)
	assert.NotNil(t, code.UsedAt)

	_, err = repo.ConsumeCode(ctx, hash, now)
	assert.ErrorIs(t, err, ErrOAuthCodeUsed, "a code is single use")

	_, err = repo.ConsumeCode(ctx, hash, now.Add(time.Hour))
	assert.ErrorIs(t, err, ErrOAuthCodeUsed, "a replay after expiry is still a replay")

	expired := seedOAuthCode(t, repo, client.ID, userID, now.Add(-time.Second))
	_, err = repo.ConsumeCode(ctx, expired, now)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "an expired code is rejected")

	_, err = repo.ConsumeCode(ctx, "unknown", now)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestOAuthRepository_RotateGrant(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	grant := seedOAuthGrant(t, repo, client.ID, userID, time.Now().Add(time.Hour))
	exp := time.Now().Add(time.Hour)

	rotated, err := repo.RotateGrant(ctx, grant.ID, grant.RefreshTokenHash, "access-2", exp, "refresh-2", exp)
	require.NoError(t, err)
	assert.True(t, rotated)

	rotated, err = repo.RotateGrant(ctx, grant.ID, grant.RefreshTokenHash, "access-3", exp, "refresh-3", exp)
	require.NoError(t, err)
	assert.False(t, rotated, "a lost race must not rotate again")

	stored, err := repo.GetGrantByRefreshHash(ctx, "refresh-2")
	require.NoError(t, err)
	assert.Equal(t, "access-2", stored.AccessTokenHash)

	reused, err := repo.GetGrantByPreviousRefreshHash(ctx, grant.RefreshTokenHash)
	require.NoError(t, err)
	assert.Equal(t, grant.ID, reused.ID)

	_, err = repo.GetGrantByAccessHash(ctx, grant.AccessTokenHash)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "the old access token is gone")

	require.NoError(t, repo.RevokeGrant(ctx, grant.ID, userID, time.Now()))
	rotated, err = repo.RotateGrant(ctx, grant.ID, "refresh-2", "access-4", exp, "refresh-4", exp)
	require.NoError(t, err)
	assert.False(t, rotated, "a revoked grant must not rotate")
}

func TestOAuthRepository_RevokeGrantByCodeHash(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	exp := time.Now().Add(time.Hour)
	other := seedOAuthGrant(t, repo, client.ID, userID, exp)

	codeHash := uuid.NewString()
	authorizedAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	grant := &models.OAuthGrant{
		OAuthClientID:         client.ID,
		UserID:                userID,
		Scope:                 "cards:read",
		AuthorizedAt:          authorizedAt,
		AuthorizationCodeHash: &codeHash,
		AccessTokenHash:       uuid.NewString(),
		AccessExpiresAt:       exp,
		RefreshTokenHash:      uuid.NewString(),
		RefreshExpiresAt:      exp,
	}
	require.NoError(t, repo.CreateGrant(ctx, grant))

	stored, err := repo.GetGrantByAccessHash(ctx, grant.AccessTokenHash)
	require.NoError(t, err)
	assert.True(t, stored.AuthorizedAt.Equal(authorizedAt))

	require.NoError(t, repo.RevokeGrantByCodeHash(ctx, codeHash, time.Now()))
	_, err = repo.GetGrantByAccessHash(ctx, grant.AccessTokenHash)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = repo.GetGrantByAccessHash(ctx, other.AccessTokenHash)
	assert.NoError(t, err, "grants from other codes survive")

	assert.NoError(t, repo.RevokeGrantByCodeHash(ctx, "unknown", time.Now()))
}

func TestOAuthRepository_TouchGrant(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	client := seedOAuthClient(t, repo)
	grant := seedOAuthGrant(t, repo, client.ID, createTestUser(t, db), time.Now().Add(time.Hour))
	start := time.Now().Truncate(time.Second)

	lastUsed := func() time.Time {
		stored, err := repo.GetGrantByAccessHash(ctx, grant.AccessTokenHash)
		require.NoError(t, err)
		require.NotNil(t, stored.LastUsedAt)
		return *stored.LastUsedAt
	}

	require.NoError(t, repo.TouchGrant(ctx, grant.ID, start))
	assert.True(t, lastUsed().Equal(start))

	require.NoError(t, repo.TouchGrant(ctx, grant.ID, start.Add(59*time.Second)))
	assert.True(t, lastUsed().Equal(start), "throttled within 60s")

	require.NoError(t, repo.TouchGrant(ctx, grant.ID, start.Add(61*time.Second)))
	assert.True(t, lastUsed().Equal(start.Add(61*time.Second)))
}

func TestOAuthRepository_Revoke(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	otherID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	exp := time.Now().Add(time.Hour)
	first := seedOAuthGrant(t, repo, client.ID, userID, exp)
	second := seedOAuthGrant(t, repo, client.ID, userID, exp)
	other := seedOAuthGrant(t, repo, client.ID, otherID, exp)
	code := seedOAuthCode(t, repo, client.ID, userID, exp)

	assert.ErrorIs(t, repo.RevokeGrant(ctx, first.ID, otherID, time.Now()), gorm.ErrRecordNotFound,
		"a user cannot revoke someone else's grant")
	require.NoError(t, repo.RevokeGrant(ctx, first.ID, userID, time.Now()))

	grants, err := repo.ListGrantsForUser(ctx, userID)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	assert.Equal(t, second.ID, grants[0].ID)
	require.NotNil(t, grants[0].Client)
	assert.Equal(t, "Test Client", grants[0].Client.ClientName)

	for _, get := range []func() (*models.OAuthGrant, error){
		func() (*models.OAuthGrant, error) { return repo.GetGrantByAccessHash(ctx, first.AccessTokenHash) },
		func() (*models.OAuthGrant, error) { return repo.GetGrantByRefreshHash(ctx, first.RefreshTokenHash) },
	} {
		_, err = get()
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "revoked grants are invisible")
	}

	require.NoError(t, repo.RevokeAllForUser(ctx, userID, time.Now()))
	grants, err = repo.ListGrantsForUser(ctx, userID)
	require.NoError(t, err)
	assert.Empty(t, grants)

	_, err = repo.ConsumeCode(ctx, code, time.Now())
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "pending codes die with the grants")

	_, err = repo.GetGrantByAccessHash(ctx, other.AccessTokenHash)
	assert.NoError(t, err, "other users keep their grants")
}

func TestOAuthRepository_DeleteExpired(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()

	seedOAuthCode(t, repo, client.ID, userID, now.Add(-time.Minute))
	liveCode := seedOAuthCode(t, repo, client.ID, userID, now.Add(time.Minute))
	seedOAuthGrant(t, repo, client.ID, userID, now.Add(-time.Minute))
	revoked := seedOAuthGrant(t, repo, client.ID, userID, now.Add(time.Hour))
	require.NoError(t, repo.RevokeGrant(ctx, revoked.ID, userID, now))
	live := seedOAuthGrant(t, repo, client.ID, userID, now.Add(time.Hour))

	deleted, err := repo.DeleteExpired(ctx, now)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, deleted, int64(3))

	var grantIDs []uuid.UUID
	require.NoError(t, db.Model(&models.OAuthGrant{}).Where("user_id = ?", userID).Pluck("id", &grantIDs).Error)
	assert.Equal(t, []uuid.UUID{live.ID}, grantIDs)

	_, err = repo.ConsumeCode(ctx, liveCode, now)
	assert.NoError(t, err)
}

func exchangeGrant(code *models.OAuthAuthorizationCode) *models.OAuthGrant {
	hash := code.CodeHash
	return &models.OAuthGrant{
		OAuthClientID:         code.OAuthClientID,
		UserID:                code.UserID,
		Scope:                 code.Scope,
		AuthorizedAt:          code.CreatedAt,
		AuthorizationCodeHash: &hash,
		AccessTokenHash:       uuid.NewString(),
		AccessExpiresAt:       time.Now().Add(time.Hour),
		RefreshTokenHash:      uuid.NewString(),
		RefreshExpiresAt:      time.Now().Add(24 * time.Hour),
	}
}

func TestOAuthRepository_ExchangeCodeForGrant(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()

	hash := seedOAuthCode(t, repo, client.ID, userID, now.Add(10*time.Minute))
	grant, err := repo.ExchangeCodeForGrant(ctx, hash, now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		assert.Equal(t, userID, code.UserID)
		assert.NotNil(t, code.UsedAt)
		return exchangeGrant(code), nil
	})
	require.NoError(t, err)
	stored, err := repo.GetGrantByAccessHash(ctx, grant.AccessTokenHash)
	require.NoError(t, err)
	assert.Equal(t, hash, *stored.AuthorizationCodeHash)

	called := false
	_, err = repo.ExchangeCodeForGrant(ctx, hash, now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		called = true
		return exchangeGrant(code), nil
	})
	assert.ErrorIs(t, err, ErrOAuthCodeUsed, "a code is single use")
	assert.False(t, called, "a replay never reaches the builder")

	_, err = repo.ExchangeCodeForGrant(ctx, "unknown", now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		return exchangeGrant(code), nil
	})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// A rejected exchange (PKCE, client or redirect mismatch) still burns the code.
func TestOAuthRepository_ExchangeCodeForGrant_RejectionConsumesCode(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()

	hash := seedOAuthCode(t, repo, client.ID, userID, now.Add(10*time.Minute))
	rejected := errors.New("pkce mismatch")
	_, err := repo.ExchangeCodeForGrant(ctx, hash, now, func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		return nil, rejected
	})
	assert.ErrorIs(t, err, rejected)

	_, err = repo.ConsumeCode(ctx, hash, now)
	assert.ErrorIs(t, err, ErrOAuthCodeUsed, "the code stays consumed")

	grants, err := repo.ListGrantsForUser(ctx, userID)
	require.NoError(t, err)
	assert.Empty(t, grants)
}

// Concurrent exchanges of one code: exactly one grant, every other caller sees
// the replay after the winner committed, so revoking by code hash finds the grant.
func TestOAuthRepository_ExchangeCodeForGrant_Concurrent(t *testing.T) {
	db := testutil.NewTestDBDirect(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()
	hash := seedOAuthCode(t, repo, client.ID, userID, now.Add(10*time.Minute))

	const workers = 5
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = repo.ExchangeCodeForGrant(ctx, hash, now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
				return exchangeGrant(code), nil
			})
		}()
	}
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		assert.ErrorIs(t, err, ErrOAuthCodeUsed)
	}
	assert.Equal(t, 1, succeeded)

	require.NoError(t, repo.RevokeGrantByCodeHash(ctx, hash, now))
	grants, err := repo.ListGrantsForUser(ctx, userID)
	require.NoError(t, err)
	assert.Empty(t, grants, "the replay revokes the winner's grant")
}

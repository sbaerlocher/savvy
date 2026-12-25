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

// seedOAuthGrant inserts a grant directly: the repository stores grants only
// through ExchangeCodeForGrant.
func seedOAuthGrant(t *testing.T, db *gorm.DB, clientID, userID uuid.UUID, refreshExpiresAt time.Time) *models.OAuthGrant {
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
	require.NoError(t, db.Create(grant).Error)
	return grant
}

// exchange runs ExchangeCodeForGrant with a builder that always succeeds.
func exchange(ctx context.Context, repo OAuthRepository, codeHash string, now time.Time) error {
	_, err := repo.ExchangeCodeForGrant(ctx, codeHash, now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		return exchangeGrant(code), nil
	})
	return err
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

func TestOAuthRepository_ExchangeCodeForGrant_Expiry(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	now := time.Now()

	hash := seedOAuthCode(t, repo, client.ID, userID, now.Add(10*time.Minute))
	_, err := repo.ExchangeCodeForGrant(ctx, hash, now, func(code *models.OAuthAuthorizationCode) (*models.OAuthGrant, error) {
		assert.Equal(t, client.ID, code.OAuthClientID)
		assert.Equal(t, "challenge", code.CodeChallenge)
		return exchangeGrant(code), nil
	})
	require.NoError(t, err)

	assert.ErrorIs(t, exchange(ctx, repo, hash, now.Add(time.Hour)), ErrOAuthCodeUsed,
		"a replay after expiry is still a replay")

	expired := seedOAuthCode(t, repo, client.ID, userID, now.Add(-time.Second))
	assert.ErrorIs(t, exchange(ctx, repo, expired, now), gorm.ErrRecordNotFound, "an expired code is rejected")
}

func TestOAuthRepository_RotateGrant(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	client := seedOAuthClient(t, repo)
	grant := seedOAuthGrant(t, db, client.ID, userID, time.Now().Add(time.Hour))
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
	other := seedOAuthGrant(t, db, client.ID, userID, exp)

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
	require.NoError(t, db.Create(grant).Error)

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
	grant := seedOAuthGrant(t, db, client.ID, createTestUser(t, db), time.Now().Add(time.Hour))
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
	first := seedOAuthGrant(t, db, client.ID, userID, exp)
	second := seedOAuthGrant(t, db, client.ID, userID, exp)
	other := seedOAuthGrant(t, db, client.ID, otherID, exp)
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

	assert.ErrorIs(t, exchange(ctx, repo, code, time.Now()), gorm.ErrRecordNotFound,
		"pending codes die with the grants")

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
	seedOAuthGrant(t, db, client.ID, userID, now.Add(-time.Minute))
	revoked := seedOAuthGrant(t, db, client.ID, userID, now.Add(time.Hour))
	require.NoError(t, repo.RevokeGrant(ctx, revoked.ID, userID, now))
	live := seedOAuthGrant(t, db, client.ID, userID, now.Add(time.Hour))

	deleted, err := repo.DeleteExpired(ctx, now)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, deleted, int64(3))

	var grantIDs []uuid.UUID
	require.NoError(t, db.Model(&models.OAuthGrant{}).Where("user_id = ?", userID).Pluck("id", &grantIDs).Error)
	assert.Equal(t, []uuid.UUID{live.ID}, grantIDs)

	assert.NoError(t, exchange(ctx, repo, liveCode, now))
}

// Open registration lets anyone create clients; those never used are pruned
// after a day. A client with a grant or a pending code stays, and one whose last
// grant is gone stays for a grace period, so its agent can reconnect.
func TestOAuthRepository_DeleteExpired_PrunesUnusedClients(t *testing.T) {
	db := setupTestDB(t)
	repo := NewOAuthRepository(db)
	ctx := context.Background()
	userID := createTestUser(t, db)
	now := time.Now()

	oldClient := func() *models.OAuthClient {
		client := &models.OAuthClient{
			ClientID:     uuid.NewString(),
			RedirectURIs: []string{"http://127.0.0.1/callback"},
			CreatedAt:    now.Add(-25 * time.Hour),
		}
		require.NoError(t, repo.CreateClient(ctx, client))
		return client
	}
	unused := oldClient()
	withGrant := oldClient()
	seedOAuthGrant(t, db, withGrant.ID, userID, now.Add(time.Hour))
	withCode := oldClient()
	seedOAuthCode(t, repo, withCode.ID, userID, now.Add(time.Minute))
	withDeadGrant := oldClient()
	seedOAuthGrant(t, db, withDeadGrant.ID, userID, now.Add(-time.Minute))
	fresh := seedOAuthClient(t, repo)

	deleted, err := repo.DeleteExpired(ctx, now)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, deleted, int64(2), "the dead grant and the unused client")

	for _, kept := range []*models.OAuthClient{withGrant, withCode, withDeadGrant, fresh} {
		_, err = repo.GetClientByClientID(ctx, kept.ClientID)
		assert.NoError(t, err, "client %s must stay", kept.ClientID)
	}
	_, err = repo.GetClientByClientID(ctx, unused.ClientID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "a client never used must be pruned")

	_, err = repo.DeleteExpired(ctx, now.Add(89*24*time.Hour))
	require.NoError(t, err)
	_, err = repo.GetClientByClientID(ctx, withDeadGrant.ClientID)
	assert.NoError(t, err, "the grace period runs from the removal of the last grant")

	_, err = repo.DeleteExpired(ctx, now.Add(91*24*time.Hour))
	require.NoError(t, err)
	_, err = repo.GetClientByClientID(ctx, withDeadGrant.ClientID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "pruned after the grace period")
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

	assert.ErrorIs(t, exchange(ctx, repo, hash, now), ErrOAuthCodeUsed, "the code stays consumed")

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

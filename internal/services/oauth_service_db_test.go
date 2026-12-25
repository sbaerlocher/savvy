package services_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/models"
	"savvy/internal/repository"
	"savvy/internal/services"
	"savvy/internal/testutil"
)

type oauthDBFixture struct {
	db     *gorm.DB
	svc    services.OAuthServiceInterface
	user   *models.User
	client *models.OAuthClient
}

func newOAuthDBFixture(t *testing.T) *oauthDBFixture {
	t.Helper()
	db := testutil.NewTestDB(t)
	user := &models.User{
		ID:           uuid.New(),
		Email:        "oauth-" + uuid.NewString()[:8] + "@example.com",
		PasswordHash: "hashed",
		FirstName:    "OAuth",
		LastName:     "User",
	}
	require.NoError(t, db.Create(user).Error)

	svc := services.NewOAuthService(repository.NewOAuthRepository(db), repository.NewUserRepository(db), testIssuer)
	client, err := svc.RegisterClient(context.Background(), services.ClientRegistration{
		RedirectURIs: []string{testRedirectURI},
		ClientName:   "Hermes",
	})
	require.NoError(t, err)
	return &oauthDBFixture{db: db, svc: svc, user: user, client: client}
}

func (f *oauthDBFixture) issue(t *testing.T, scope string) string {
	t.Helper()
	code, err := f.svc.IssueCode(context.Background(), f.user.ID, services.AuthorizeParams{
		ResponseType:        "code",
		ClientID:            f.client.ClientID,
		RedirectURI:         testRedirectURI,
		CodeChallenge:       testChallenge(),
		CodeChallengeMethod: "S256",
	}, scope)
	require.NoError(t, err)
	return code
}

func (f *oauthDBFixture) exchange(t *testing.T, code string) (*services.TokenResponse, error) {
	t.Helper()
	return f.svc.ExchangeCode(context.Background(), f.client.ClientID, code, testRedirectURI, testVerifier)
}

func TestOAuthServiceDB_CodeReplayRevokesGrant(t *testing.T) {
	f := newOAuthDBFixture(t)
	ctx := context.Background()

	code := f.issue(t, "cards:write")
	tok, err := f.exchange(t, code)
	require.NoError(t, err)
	assert.Equal(t, "cards:read cards:write", tok.Scope)

	info, err := f.svc.VerifyAccessToken(ctx, tok.AccessToken)
	require.NoError(t, err)
	assert.Equal(t, f.user.ID, info.UserID)

	_, err = f.exchange(t, code)
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))

	_, err = f.svc.VerifyAccessToken(ctx, tok.AccessToken)
	assert.ErrorIs(t, err, services.ErrOAuthInvalidToken, "the replay revoked the grant")
}

func TestOAuthServiceDB_WrongVerifierBurnsCode(t *testing.T) {
	f := newOAuthDBFixture(t)
	code := f.issue(t, "cards:read")

	_, err := f.svc.ExchangeCode(context.Background(), f.client.ClientID, code, testRedirectURI,
		"wrong-verifier-wrong-verifier-wrong-verifier")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))

	_, err = f.exchange(t, code)
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err), "the code is consumed by the failed attempt")
}

func TestOAuthServiceDB_RefreshReuseRevokesGrant(t *testing.T) {
	f := newOAuthDBFixture(t)
	ctx := context.Background()

	first, err := f.exchange(t, f.issue(t, "cards:read"))
	require.NoError(t, err)

	second, err := f.svc.Refresh(ctx, f.client.ClientID, first.RefreshToken, "")
	require.NoError(t, err)
	assert.Equal(t, "cards:read", second.Scope)

	_, err = f.svc.VerifyAccessToken(ctx, first.AccessToken)
	assert.ErrorIs(t, err, services.ErrOAuthInvalidToken, "rotation replaces the access token")
	_, err = f.svc.VerifyAccessToken(ctx, second.AccessToken)
	require.NoError(t, err)

	_, err = f.svc.Refresh(ctx, f.client.ClientID, first.RefreshToken, "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))

	_, err = f.svc.VerifyAccessToken(ctx, second.AccessToken)
	assert.ErrorIs(t, err, services.ErrOAuthInvalidToken, "reuse revoked the whole grant")
	_, err = f.svc.Refresh(ctx, f.client.ClientID, second.RefreshToken, "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthServiceDB_PasswordChangeInvalidatesTokens(t *testing.T) {
	f := newOAuthDBFixture(t)
	ctx := context.Background()

	tok, err := f.exchange(t, f.issue(t, "cards:read"))
	require.NoError(t, err)

	changed := time.Now().Add(time.Second)
	require.NoError(t, f.db.Model(f.user).Update("password_changed_at", changed).Error)

	_, err = f.svc.VerifyAccessToken(ctx, tok.AccessToken)
	assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
	_, err = f.svc.Refresh(ctx, f.client.ClientID, tok.RefreshToken, "")
	assert.Equal(t, services.OAuthErrInvalidGrant, oauthCode(t, err))
}

func TestOAuthServiceDB_ListAndRevoke(t *testing.T) {
	f := newOAuthDBFixture(t)
	ctx := context.Background()

	tok, err := f.exchange(t, f.issue(t, "cards:read"))
	require.NoError(t, err)

	grants, err := f.svc.ListGrants(ctx, f.user.ID)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	assert.Equal(t, "Hermes", grants[0].ClientName)
	assert.Equal(t, "cards:read", grants[0].Scope)

	require.NoError(t, f.svc.RevokeGrant(ctx, f.user.ID, grants[0].ID))
	assert.ErrorIs(t, f.svc.RevokeGrant(ctx, f.user.ID, grants[0].ID), services.ErrOAuthGrantNotFound)
	_, err = f.svc.VerifyAccessToken(ctx, tok.AccessToken)
	assert.ErrorIs(t, err, services.ErrOAuthInvalidToken)
}

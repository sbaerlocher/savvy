package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"savvy/internal/oauth"
	"savvy/internal/repository"
)

const testSessionSecret = "test-session-secret-with-32-chars!!"

func TestUpstreamTokenCipher_RoundTrip(t *testing.T) {
	c, err := newUpstreamTokenCipher(testSessionSecret)
	require.NoError(t, err)
	userID := uuid.New()

	sealed := c.Seal(userID, "refresh-token")
	assert.NotContains(t, string(sealed), "refresh-token")
	assert.NotEqual(t, sealed, c.Seal(userID, "refresh-token"), "random nonce")

	plain, err := c.Open(userID, sealed)
	require.NoError(t, err)
	assert.Equal(t, "refresh-token", plain)
}

func TestUpstreamTokenCipher_RejectsOtherSecretUserOrGarbage(t *testing.T) {
	c, err := newUpstreamTokenCipher(testSessionSecret)
	require.NoError(t, err)
	other, err := newUpstreamTokenCipher(testSessionSecret + "-rotated")
	require.NoError(t, err)
	userID := uuid.New()
	sealed := c.Seal(userID, "refresh-token")

	_, err = other.Open(userID, sealed)
	assert.Error(t, err, "another SESSION_SECRET")
	_, err = c.Open(uuid.New(), sealed)
	assert.Error(t, err, "bound to its user")
	_, err = c.Open(userID, []byte("garbage"))
	assert.Error(t, err)
	_, err = c.Open(userID, nil)
	assert.Error(t, err)
}

// --- UpstreamCheck ---

type fakeUpstreamRepo struct {
	tok      *repository.OAuthUpstreamToken
	getErr   error
	claimWin bool
	claims   [][2]*time.Time
	saved    []byte
	savedAt  time.Time
	// replacements made by ReplaceClaimedToken, as claimed time and token
	replaced []struct {
		at  time.Time
		enc []byte
	}
}

func (r *fakeUpstreamRepo) Get(context.Context, uuid.UUID) (*repository.OAuthUpstreamToken, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.tok, nil
}

func (r *fakeUpstreamRepo) Save(_ context.Context, _ uuid.UUID, enc []byte, checkedAt time.Time) error {
	r.saved, r.savedAt = enc, checkedAt
	return nil
}

func (r *fakeUpstreamRepo) ReplaceClaimedToken(_ context.Context, _ uuid.UUID, claimedAt time.Time, enc []byte) (bool, error) {
	r.replaced = append(r.replaced, struct {
		at  time.Time
		enc []byte
	}{claimedAt, enc})
	return true, nil
}

func (r *fakeUpstreamRepo) ClaimCheck(_ context.Context, _ uuid.UUID, expected, next *time.Time) (bool, error) {
	r.claims = append(r.claims, [2]*time.Time{expected, next})
	return r.claimWin, nil
}

type fakeRefresher struct {
	calls []string
	next  string
	err   error
}

func (f *fakeRefresher) RefreshUpstream(ctx context.Context, rt string) (string, error) {
	f.calls = append(f.calls, rt)
	if _, ok := ctx.Deadline(); !ok {
		return "", errors.New("no timeout set")
	}
	return f.next, f.err
}

type upstreamFixture struct {
	check   *UpstreamCheck
	repo    *fakeUpstreamRepo
	refresh *fakeRefresher
	userID  uuid.UUID
	now     time.Time
}

func newUpstreamFixture(t *testing.T) *upstreamFixture {
	t.Helper()
	f := &upstreamFixture{
		repo:    &fakeUpstreamRepo{claimWin: true},
		refresh: &fakeRefresher{next: "rt-2"},
		userID:  uuid.New(),
		now:     time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
	}
	check, err := NewUpstreamCheck(f.repo, f.refresh, testSessionSecret)
	require.NoError(t, err)
	check.now = func() time.Time { return f.now }
	f.check = check
	return f
}

// stored puts a sealed "rt-1" checked at checkedAt into the repository.
func (f *upstreamFixture) stored(checkedAt time.Time) {
	f.repo.tok = &repository.OAuthUpstreamToken{
		RefreshTokenEnc: f.check.cipher.Seal(f.userID, "rt-1"),
		CheckedAt:       &checkedAt,
	}
}

func TestUpstreamCheck_FreshCheckSkipsProvider(t *testing.T) {
	f := newUpstreamFixture(t)
	f.stored(f.now.Add(-23 * time.Hour))

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, f.refresh.calls)
	assert.Empty(t, f.repo.claims)
}

func TestUpstreamCheck_StaleCheckRotatesToken(t *testing.T) {
	f := newUpstreamFixture(t)
	f.stored(f.now.Add(-25 * time.Hour))

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, []string{"rt-1"}, f.refresh.calls)
	require.Len(t, f.repo.claims, 1)
	assert.Equal(t, f.now, *f.repo.claims[0][1])
	require.Len(t, f.repo.replaced, 1)
	assert.Equal(t, f.now, f.repo.replaced[0].at, "only while the claim holds")
	plain, err := f.check.cipher.Open(f.userID, f.repo.replaced[0].enc)
	require.NoError(t, err)
	assert.Equal(t, "rt-2", plain, "the rotated token is kept")
}

func TestUpstreamCheck_InvalidGrantRejects(t *testing.T) {
	f := newUpstreamFixture(t)
	f.stored(f.now.Add(-25 * time.Hour))
	f.refresh.err = oauth.ErrUpstreamInvalidGrant

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.False(t, ok)
	require.Len(t, f.repo.replaced, 1, "the rejected token is dropped, so the next refresh is rejected too")
	assert.Nil(t, f.repo.replaced[0].enc)
	assert.Equal(t, f.now, f.repo.replaced[0].at, "a token from a login meanwhile stays")
}

func TestUpstreamCheck_NetworkErrorFailsOpenAndReleasesClaim(t *testing.T) {
	f := newUpstreamFixture(t)
	before := f.now.Add(-25 * time.Hour)
	f.stored(before)
	f.refresh.err = errors.New("connection refused")

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.True(t, ok, "an unreachable provider says nothing about the user")
	assert.Empty(t, f.repo.replaced)
	require.Len(t, f.repo.claims, 2)
	assert.Equal(t, f.now, *f.repo.claims[1][0])
	assert.Equal(t, before, *f.repo.claims[1][1], "the next refresh asks again")
}

func TestUpstreamCheck_MissingTokenRejects(t *testing.T) {
	f := newUpstreamFixture(t)
	f.repo.tok = &repository.OAuthUpstreamToken{}

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, f.refresh.calls)
}

func TestUpstreamCheck_UnknownUserRejects(t *testing.T) {
	f := newUpstreamFixture(t)
	f.repo.getErr = gorm.ErrRecordNotFound

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.False(t, ok)
}

func TestUpstreamCheck_UndecryptableTokenRejects(t *testing.T) {
	f := newUpstreamFixture(t)
	checked := f.now.Add(-25 * time.Hour)
	f.repo.tok = &repository.OAuthUpstreamToken{RefreshTokenEnc: []byte("sealed with an old SESSION_SECRET"), CheckedAt: &checked}

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, f.refresh.calls)
}

func TestUpstreamCheck_LostClaimTrustsTheWinner(t *testing.T) {
	f := newUpstreamFixture(t)
	f.stored(f.now.Add(-25 * time.Hour))
	f.repo.claimWin = false

	ok, err := f.check.Verify(context.Background(), f.userID)

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, f.refresh.calls, "only one request asks the provider")
}

func TestUpstreamCheck_RepositoryErrorIsReturned(t *testing.T) {
	f := newUpstreamFixture(t)
	f.repo.getErr = errors.New("connection reset")

	_, err := f.check.Verify(context.Background(), f.userID)

	assert.Error(t, err)
}

func TestUpstreamCheck_StoreLoginToken(t *testing.T) {
	f := newUpstreamFixture(t)

	require.NoError(t, f.check.StoreLoginToken(context.Background(), f.userID, "rt-login"))

	plain, err := f.check.cipher.Open(f.userID, f.repo.saved)
	require.NoError(t, err)
	assert.Equal(t, "rt-login", plain)
	assert.Equal(t, f.now, f.repo.savedAt, "a login confirms the user")
}

func TestUpstreamCheck_StoreLoginTokenIgnoresEmptyToken(t *testing.T) {
	f := newUpstreamFixture(t)

	require.NoError(t, f.check.StoreLoginToken(context.Background(), f.userID, ""))

	assert.Nil(t, f.repo.saved, "a stored token stays")
}

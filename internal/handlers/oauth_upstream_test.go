package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"savvy/internal/config"
	"savvy/internal/models"
)

type fakeUpstreamTokenStore struct {
	userID uuid.UUID
	token  string
	err    error
}

func (s *fakeUpstreamTokenStore) StoreLoginToken(_ context.Context, userID uuid.UUID, token string) error {
	s.userID, s.token = userID, token
	return s.err
}

func TestOAuthStoreUpstreamToken_StoresLoginToken(t *testing.T) {
	store := &fakeUpstreamTokenStore{}
	h := NewOAuthHandler(nil, nil, &config.Config{})
	h.SetUpstreamTokens(store)
	c, _ := newOAuthCallbackContext()
	user := &models.User{ID: uuid.New()}

	h.storeUpstreamToken(c, user, "rt-login")

	assert.Equal(t, user.ID, store.userID)
	assert.Equal(t, "rt-login", store.token)
}

func TestOAuthStoreUpstreamToken_FailureDoesNotStopLogin(t *testing.T) {
	store := &fakeUpstreamTokenStore{err: errors.New("connection reset")}
	h := NewOAuthHandler(nil, nil, &config.Config{})
	h.SetUpstreamTokens(store)
	c, rec := newOAuthCallbackContext()

	h.storeUpstreamToken(c, &models.User{ID: uuid.New()}, "rt-login")

	assert.Empty(t, rec.Body.String(), "the login goes on, no error page")
	assert.Empty(t, rec.Header().Get("Location"))
}

func TestOAuthStoreUpstreamToken_WithoutStoreDoesNothing(t *testing.T) {
	h := NewOAuthHandler(nil, nil, &config.Config{})
	c, _ := newOAuthCallbackContext()

	assert.NotPanics(t, func() { h.storeUpstreamToken(c, &models.User{ID: uuid.New()}, "rt-login") })
}

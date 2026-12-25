package mocks

import (
	context "context"
	models "savvy/internal/models"

	mock "github.com/stretchr/testify/mock"

	time "time"

	uuid "github.com/google/uuid"
)

// MockOAuthRepository is a mock type for the OAuthRepository type
type MockOAuthRepository struct {
	mock.Mock
}

// CreateClient provides a mock function with given fields: ctx, client
func (_m *MockOAuthRepository) CreateClient(ctx context.Context, client *models.OAuthClient) error {
	ret := _m.Called(ctx, client)

	if len(ret) == 0 {
		panic("no return value specified for CreateClient")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, *models.OAuthClient) error); ok {
		r0 = rf(ctx, client)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// GetClientByClientID provides a mock function with given fields: ctx, clientID
func (_m *MockOAuthRepository) GetClientByClientID(ctx context.Context, clientID string) (*models.OAuthClient, error) {
	ret := _m.Called(ctx, clientID)

	if len(ret) == 0 {
		panic("no return value specified for GetClientByClientID")
	}

	var r0 *models.OAuthClient
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string) (*models.OAuthClient, error)); ok {
		return rf(ctx, clientID)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string) *models.OAuthClient); ok {
		r0 = rf(ctx, clientID)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthClient)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string) error); ok {
		r1 = rf(ctx, clientID)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// CreateCode provides a mock function with given fields: ctx, code
func (_m *MockOAuthRepository) CreateCode(ctx context.Context, code *models.OAuthAuthorizationCode) error {
	ret := _m.Called(ctx, code)

	if len(ret) == 0 {
		panic("no return value specified for CreateCode")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, *models.OAuthAuthorizationCode) error); ok {
		r0 = rf(ctx, code)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// ConsumeCode provides a mock function with given fields: ctx, codeHash, now
func (_m *MockOAuthRepository) ConsumeCode(ctx context.Context, codeHash string, now time.Time) (*models.OAuthAuthorizationCode, error) {
	ret := _m.Called(ctx, codeHash, now)

	if len(ret) == 0 {
		panic("no return value specified for ConsumeCode")
	}

	var r0 *models.OAuthAuthorizationCode
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string, time.Time) (*models.OAuthAuthorizationCode, error)); ok {
		return rf(ctx, codeHash, now)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string, time.Time) *models.OAuthAuthorizationCode); ok {
		r0 = rf(ctx, codeHash, now)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthAuthorizationCode)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string, time.Time) error); ok {
		r1 = rf(ctx, codeHash, now)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// ExchangeCodeForGrant provides a mock function with given fields: ctx, codeHash, now, build
func (_m *MockOAuthRepository) ExchangeCodeForGrant(ctx context.Context, codeHash string, now time.Time, build func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error)) (*models.OAuthGrant, error) {
	ret := _m.Called(ctx, codeHash, now, build)

	if len(ret) == 0 {
		panic("no return value specified for ExchangeCodeForGrant")
	}

	var r0 *models.OAuthGrant
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string, time.Time, func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error)) (*models.OAuthGrant, error)); ok {
		return rf(ctx, codeHash, now, build)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string, time.Time, func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error)) *models.OAuthGrant); ok {
		r0 = rf(ctx, codeHash, now, build)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthGrant)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string, time.Time, func(*models.OAuthAuthorizationCode) (*models.OAuthGrant, error)) error); ok {
		r1 = rf(ctx, codeHash, now, build)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// CreateGrant provides a mock function with given fields: ctx, grant
func (_m *MockOAuthRepository) CreateGrant(ctx context.Context, grant *models.OAuthGrant) error {
	ret := _m.Called(ctx, grant)

	if len(ret) == 0 {
		panic("no return value specified for CreateGrant")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, *models.OAuthGrant) error); ok {
		r0 = rf(ctx, grant)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// GetGrantByAccessHash provides a mock function with given fields: ctx, hash
func (_m *MockOAuthRepository) GetGrantByAccessHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	ret := _m.Called(ctx, hash)

	if len(ret) == 0 {
		panic("no return value specified for GetGrantByAccessHash")
	}

	var r0 *models.OAuthGrant
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string) (*models.OAuthGrant, error)); ok {
		return rf(ctx, hash)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string) *models.OAuthGrant); ok {
		r0 = rf(ctx, hash)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthGrant)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string) error); ok {
		r1 = rf(ctx, hash)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// GetGrantByRefreshHash provides a mock function with given fields: ctx, hash
func (_m *MockOAuthRepository) GetGrantByRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	ret := _m.Called(ctx, hash)

	if len(ret) == 0 {
		panic("no return value specified for GetGrantByRefreshHash")
	}

	var r0 *models.OAuthGrant
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string) (*models.OAuthGrant, error)); ok {
		return rf(ctx, hash)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string) *models.OAuthGrant); ok {
		r0 = rf(ctx, hash)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthGrant)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string) error); ok {
		r1 = rf(ctx, hash)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// GetGrantByPreviousRefreshHash provides a mock function with given fields: ctx, hash
func (_m *MockOAuthRepository) GetGrantByPreviousRefreshHash(ctx context.Context, hash string) (*models.OAuthGrant, error) {
	ret := _m.Called(ctx, hash)

	if len(ret) == 0 {
		panic("no return value specified for GetGrantByPreviousRefreshHash")
	}

	var r0 *models.OAuthGrant
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string) (*models.OAuthGrant, error)); ok {
		return rf(ctx, hash)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string) *models.OAuthGrant); ok {
		r0 = rf(ctx, hash)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthGrant)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string) error); ok {
		r1 = rf(ctx, hash)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// RotateGrant provides a mock function with given fields: ctx, grantID, expectedRefreshHash, newAccessHash, newAccessExp, newRefreshHash, newRefreshExp
func (_m *MockOAuthRepository) RotateGrant(ctx context.Context, grantID uuid.UUID, expectedRefreshHash string, newAccessHash string, newAccessExp time.Time, newRefreshHash string, newRefreshExp time.Time) (bool, error) {
	ret := _m.Called(ctx, grantID, expectedRefreshHash, newAccessHash, newAccessExp, newRefreshHash, newRefreshExp)

	if len(ret) == 0 {
		panic("no return value specified for RotateGrant")
	}

	var r0 bool
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, string, string, time.Time, string, time.Time) (bool, error)); ok {
		return rf(ctx, grantID, expectedRefreshHash, newAccessHash, newAccessExp, newRefreshHash, newRefreshExp)
	}
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, string, string, time.Time, string, time.Time) bool); ok {
		r0 = rf(ctx, grantID, expectedRefreshHash, newAccessHash, newAccessExp, newRefreshHash, newRefreshExp)
	} else {
		r0 = ret.Get(0).(bool)
	}

	if rf, ok := ret.Get(1).(func(context.Context, uuid.UUID, string, string, time.Time, string, time.Time) error); ok {
		r1 = rf(ctx, grantID, expectedRefreshHash, newAccessHash, newAccessExp, newRefreshHash, newRefreshExp)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// TouchGrant provides a mock function with given fields: ctx, grantID, now
func (_m *MockOAuthRepository) TouchGrant(ctx context.Context, grantID uuid.UUID, now time.Time) error {
	ret := _m.Called(ctx, grantID, now)

	if len(ret) == 0 {
		panic("no return value specified for TouchGrant")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, time.Time) error); ok {
		r0 = rf(ctx, grantID, now)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// ListGrantsForUser provides a mock function with given fields: ctx, userID
func (_m *MockOAuthRepository) ListGrantsForUser(ctx context.Context, userID uuid.UUID) ([]models.OAuthGrant, error) {
	ret := _m.Called(ctx, userID)

	if len(ret) == 0 {
		panic("no return value specified for ListGrantsForUser")
	}

	var r0 []models.OAuthGrant
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID) ([]models.OAuthGrant, error)); ok {
		return rf(ctx, userID)
	}
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID) []models.OAuthGrant); ok {
		r0 = rf(ctx, userID)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).([]models.OAuthGrant)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, uuid.UUID) error); ok {
		r1 = rf(ctx, userID)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// RevokeGrant provides a mock function with given fields: ctx, grantID, userID, now
func (_m *MockOAuthRepository) RevokeGrant(ctx context.Context, grantID uuid.UUID, userID uuid.UUID, now time.Time) error {
	ret := _m.Called(ctx, grantID, userID, now)

	if len(ret) == 0 {
		panic("no return value specified for RevokeGrant")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, uuid.UUID, time.Time) error); ok {
		r0 = rf(ctx, grantID, userID, now)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// RevokeGrantByCodeHash provides a mock function with given fields: ctx, codeHash, now
func (_m *MockOAuthRepository) RevokeGrantByCodeHash(ctx context.Context, codeHash string, now time.Time) error {
	ret := _m.Called(ctx, codeHash, now)

	if len(ret) == 0 {
		panic("no return value specified for RevokeGrantByCodeHash")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, string, time.Time) error); ok {
		r0 = rf(ctx, codeHash, now)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// RevokeAllForUser provides a mock function with given fields: ctx, userID, now
func (_m *MockOAuthRepository) RevokeAllForUser(ctx context.Context, userID uuid.UUID, now time.Time) error {
	ret := _m.Called(ctx, userID, now)

	if len(ret) == 0 {
		panic("no return value specified for RevokeAllForUser")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, time.Time) error); ok {
		r0 = rf(ctx, userID, now)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// DeleteExpired provides a mock function with given fields: ctx, now
func (_m *MockOAuthRepository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	ret := _m.Called(ctx, now)

	if len(ret) == 0 {
		panic("no return value specified for DeleteExpired")
	}

	var r0 int64
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, time.Time) (int64, error)); ok {
		return rf(ctx, now)
	}
	if rf, ok := ret.Get(0).(func(context.Context, time.Time) int64); ok {
		r0 = rf(ctx, now)
	} else {
		r0 = ret.Get(0).(int64)
	}

	if rf, ok := ret.Get(1).(func(context.Context, time.Time) error); ok {
		r1 = rf(ctx, now)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// NewMockOAuthRepository creates a new instance of MockOAuthRepository. It also registers a testing interface on the mock and a cleanup function to assert the mocks expectations.
// The first argument is typically a *testing.T value.
func NewMockOAuthRepository(t interface {
	mock.TestingT
	Cleanup(func())
}) *MockOAuthRepository {
	m := &MockOAuthRepository{}
	m.Test(t)

	t.Cleanup(func() { m.AssertExpectations(t) })

	return m
}

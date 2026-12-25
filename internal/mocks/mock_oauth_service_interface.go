package mocks

import (
	context "context"
	models "savvy/internal/models"
	services "savvy/internal/services"

	time "time"

	uuid "github.com/google/uuid"
	mock "github.com/stretchr/testify/mock"
)

// MockOAuthServiceInterface is a hand-written mockery-style mock for services.OAuthServiceInterface
type MockOAuthServiceInterface struct {
	mock.Mock
}

type MockOAuthServiceInterface_Expecter struct {
	mock *mock.Mock
}

func (_m *MockOAuthServiceInterface) EXPECT() *MockOAuthServiceInterface_Expecter {
	return &MockOAuthServiceInterface_Expecter{mock: &_m.Mock}
}

// CleanupExpired provides a mock function with given fields: ctx, now
func (_m *MockOAuthServiceInterface) CleanupExpired(ctx context.Context, now time.Time) (int64, error) {
	ret := _m.Called(ctx, now)

	if len(ret) == 0 {
		panic("no return value specified for CleanupExpired")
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

// MockOAuthServiceInterface_CleanupExpired_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'CleanupExpired'
type MockOAuthServiceInterface_CleanupExpired_Call struct {
	*mock.Call
}

// CleanupExpired is a helper method to define mock.On call
//   - ctx context.Context
//   - now time.Time
func (_e *MockOAuthServiceInterface_Expecter) CleanupExpired(ctx interface{}, now interface{}) *MockOAuthServiceInterface_CleanupExpired_Call {
	return &MockOAuthServiceInterface_CleanupExpired_Call{Call: _e.mock.On("CleanupExpired", ctx, now)}
}

func (_c *MockOAuthServiceInterface_CleanupExpired_Call) Run(run func(ctx context.Context, now time.Time)) *MockOAuthServiceInterface_CleanupExpired_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(time.Time))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_CleanupExpired_Call) Return(_a0 int64, _a1 error) *MockOAuthServiceInterface_CleanupExpired_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_CleanupExpired_Call) RunAndReturn(run func(context.Context, time.Time) (int64, error)) *MockOAuthServiceInterface_CleanupExpired_Call {
	_c.Call.Return(run)
	return _c
}

// ExchangeCode provides a mock function with given fields: ctx, clientID, code, redirectURI, codeVerifier
func (_m *MockOAuthServiceInterface) ExchangeCode(ctx context.Context, clientID string, code string, redirectURI string, codeVerifier string) (*services.TokenResponse, error) {
	ret := _m.Called(ctx, clientID, code, redirectURI, codeVerifier)

	if len(ret) == 0 {
		panic("no return value specified for ExchangeCode")
	}

	var r0 *services.TokenResponse
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string, string, string, string) (*services.TokenResponse, error)); ok {
		return rf(ctx, clientID, code, redirectURI, codeVerifier)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string, string, string, string) *services.TokenResponse); ok {
		r0 = rf(ctx, clientID, code, redirectURI, codeVerifier)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*services.TokenResponse)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string, string, string, string) error); ok {
		r1 = rf(ctx, clientID, code, redirectURI, codeVerifier)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_ExchangeCode_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'ExchangeCode'
type MockOAuthServiceInterface_ExchangeCode_Call struct {
	*mock.Call
}

// ExchangeCode is a helper method to define mock.On call
//   - ctx context.Context
//   - clientID string
//   - code string
//   - redirectURI string
//   - codeVerifier string
func (_e *MockOAuthServiceInterface_Expecter) ExchangeCode(ctx interface{}, clientID interface{}, code interface{}, redirectURI interface{}, codeVerifier interface{}) *MockOAuthServiceInterface_ExchangeCode_Call {
	return &MockOAuthServiceInterface_ExchangeCode_Call{Call: _e.mock.On("ExchangeCode", ctx, clientID, code, redirectURI, codeVerifier)}
}

func (_c *MockOAuthServiceInterface_ExchangeCode_Call) Run(run func(ctx context.Context, clientID string, code string, redirectURI string, codeVerifier string)) *MockOAuthServiceInterface_ExchangeCode_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(string), args[2].(string), args[3].(string), args[4].(string))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_ExchangeCode_Call) Return(_a0 *services.TokenResponse, _a1 error) *MockOAuthServiceInterface_ExchangeCode_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_ExchangeCode_Call) RunAndReturn(run func(context.Context, string, string, string, string) (*services.TokenResponse, error)) *MockOAuthServiceInterface_ExchangeCode_Call {
	_c.Call.Return(run)
	return _c
}

// IssueCode provides a mock function with given fields: ctx, userID, params, grantedScope
func (_m *MockOAuthServiceInterface) IssueCode(ctx context.Context, userID uuid.UUID, params services.AuthorizeParams, grantedScope string) (string, error) {
	ret := _m.Called(ctx, userID, params, grantedScope)

	if len(ret) == 0 {
		panic("no return value specified for IssueCode")
	}

	var r0 string
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, services.AuthorizeParams, string) (string, error)); ok {
		return rf(ctx, userID, params, grantedScope)
	}
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, services.AuthorizeParams, string) string); ok {
		r0 = rf(ctx, userID, params, grantedScope)
	} else {
		r0 = ret.Get(0).(string)
	}

	if rf, ok := ret.Get(1).(func(context.Context, uuid.UUID, services.AuthorizeParams, string) error); ok {
		r1 = rf(ctx, userID, params, grantedScope)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_IssueCode_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'IssueCode'
type MockOAuthServiceInterface_IssueCode_Call struct {
	*mock.Call
}

// IssueCode is a helper method to define mock.On call
//   - ctx context.Context
//   - userID uuid.UUID
//   - params services.AuthorizeParams
//   - grantedScope string
func (_e *MockOAuthServiceInterface_Expecter) IssueCode(ctx interface{}, userID interface{}, params interface{}, grantedScope interface{}) *MockOAuthServiceInterface_IssueCode_Call {
	return &MockOAuthServiceInterface_IssueCode_Call{Call: _e.mock.On("IssueCode", ctx, userID, params, grantedScope)}
}

func (_c *MockOAuthServiceInterface_IssueCode_Call) Run(run func(ctx context.Context, userID uuid.UUID, params services.AuthorizeParams, grantedScope string)) *MockOAuthServiceInterface_IssueCode_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(uuid.UUID), args[2].(services.AuthorizeParams), args[3].(string))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_IssueCode_Call) Return(_a0 string, _a1 error) *MockOAuthServiceInterface_IssueCode_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_IssueCode_Call) RunAndReturn(run func(context.Context, uuid.UUID, services.AuthorizeParams, string) (string, error)) *MockOAuthServiceInterface_IssueCode_Call {
	_c.Call.Return(run)
	return _c
}

// Issuer provides a mock function with given fields:
func (_m *MockOAuthServiceInterface) Issuer() string {
	ret := _m.Called()

	if len(ret) == 0 {
		panic("no return value specified for Issuer")
	}

	var r0 string
	if rf, ok := ret.Get(0).(func() string); ok {
		r0 = rf()
	} else {
		r0 = ret.Get(0).(string)
	}

	return r0
}

// MockOAuthServiceInterface_Issuer_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'Issuer'
type MockOAuthServiceInterface_Issuer_Call struct {
	*mock.Call
}

// Issuer is a helper method to define mock.On call
func (_e *MockOAuthServiceInterface_Expecter) Issuer() *MockOAuthServiceInterface_Issuer_Call {
	return &MockOAuthServiceInterface_Issuer_Call{Call: _e.mock.On("Issuer")}
}

func (_c *MockOAuthServiceInterface_Issuer_Call) Run(run func()) *MockOAuthServiceInterface_Issuer_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run()
	})
	return _c
}

func (_c *MockOAuthServiceInterface_Issuer_Call) Return(_a0 string) *MockOAuthServiceInterface_Issuer_Call {
	_c.Call.Return(_a0)
	return _c
}

func (_c *MockOAuthServiceInterface_Issuer_Call) RunAndReturn(run func() string) *MockOAuthServiceInterface_Issuer_Call {
	_c.Call.Return(run)
	return _c
}

// ListGrants provides a mock function with given fields: ctx, userID
func (_m *MockOAuthServiceInterface) ListGrants(ctx context.Context, userID uuid.UUID) ([]services.GrantInfo, error) {
	ret := _m.Called(ctx, userID)

	if len(ret) == 0 {
		panic("no return value specified for ListGrants")
	}

	var r0 []services.GrantInfo
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID) ([]services.GrantInfo, error)); ok {
		return rf(ctx, userID)
	}
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID) []services.GrantInfo); ok {
		r0 = rf(ctx, userID)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).([]services.GrantInfo)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, uuid.UUID) error); ok {
		r1 = rf(ctx, userID)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_ListGrants_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'ListGrants'
type MockOAuthServiceInterface_ListGrants_Call struct {
	*mock.Call
}

// ListGrants is a helper method to define mock.On call
//   - ctx context.Context
//   - userID uuid.UUID
func (_e *MockOAuthServiceInterface_Expecter) ListGrants(ctx interface{}, userID interface{}) *MockOAuthServiceInterface_ListGrants_Call {
	return &MockOAuthServiceInterface_ListGrants_Call{Call: _e.mock.On("ListGrants", ctx, userID)}
}

func (_c *MockOAuthServiceInterface_ListGrants_Call) Run(run func(ctx context.Context, userID uuid.UUID)) *MockOAuthServiceInterface_ListGrants_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(uuid.UUID))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_ListGrants_Call) Return(_a0 []services.GrantInfo, _a1 error) *MockOAuthServiceInterface_ListGrants_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_ListGrants_Call) RunAndReturn(run func(context.Context, uuid.UUID) ([]services.GrantInfo, error)) *MockOAuthServiceInterface_ListGrants_Call {
	_c.Call.Return(run)
	return _c
}

// Refresh provides a mock function with given fields: ctx, clientID, refreshToken, scope
func (_m *MockOAuthServiceInterface) Refresh(ctx context.Context, clientID string, refreshToken string, scope string) (*services.TokenResponse, error) {
	ret := _m.Called(ctx, clientID, refreshToken, scope)

	if len(ret) == 0 {
		panic("no return value specified for Refresh")
	}

	var r0 *services.TokenResponse
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string, string, string) (*services.TokenResponse, error)); ok {
		return rf(ctx, clientID, refreshToken, scope)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string, string, string) *services.TokenResponse); ok {
		r0 = rf(ctx, clientID, refreshToken, scope)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*services.TokenResponse)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string, string, string) error); ok {
		r1 = rf(ctx, clientID, refreshToken, scope)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_Refresh_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'Refresh'
type MockOAuthServiceInterface_Refresh_Call struct {
	*mock.Call
}

// Refresh is a helper method to define mock.On call
//   - ctx context.Context
//   - clientID string
//   - refreshToken string
//   - scope string
func (_e *MockOAuthServiceInterface_Expecter) Refresh(ctx interface{}, clientID interface{}, refreshToken interface{}, scope interface{}) *MockOAuthServiceInterface_Refresh_Call {
	return &MockOAuthServiceInterface_Refresh_Call{Call: _e.mock.On("Refresh", ctx, clientID, refreshToken, scope)}
}

func (_c *MockOAuthServiceInterface_Refresh_Call) Run(run func(ctx context.Context, clientID string, refreshToken string, scope string)) *MockOAuthServiceInterface_Refresh_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(string), args[2].(string), args[3].(string))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_Refresh_Call) Return(_a0 *services.TokenResponse, _a1 error) *MockOAuthServiceInterface_Refresh_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_Refresh_Call) RunAndReturn(run func(context.Context, string, string, string) (*services.TokenResponse, error)) *MockOAuthServiceInterface_Refresh_Call {
	_c.Call.Return(run)
	return _c
}

// RegisterClient provides a mock function with given fields: ctx, reg
func (_m *MockOAuthServiceInterface) RegisterClient(ctx context.Context, reg services.ClientRegistration) (*models.OAuthClient, error) {
	ret := _m.Called(ctx, reg)

	if len(ret) == 0 {
		panic("no return value specified for RegisterClient")
	}

	var r0 *models.OAuthClient
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, services.ClientRegistration) (*models.OAuthClient, error)); ok {
		return rf(ctx, reg)
	}
	if rf, ok := ret.Get(0).(func(context.Context, services.ClientRegistration) *models.OAuthClient); ok {
		r0 = rf(ctx, reg)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*models.OAuthClient)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, services.ClientRegistration) error); ok {
		r1 = rf(ctx, reg)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_RegisterClient_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'RegisterClient'
type MockOAuthServiceInterface_RegisterClient_Call struct {
	*mock.Call
}

// RegisterClient is a helper method to define mock.On call
//   - ctx context.Context
//   - reg services.ClientRegistration
func (_e *MockOAuthServiceInterface_Expecter) RegisterClient(ctx interface{}, reg interface{}) *MockOAuthServiceInterface_RegisterClient_Call {
	return &MockOAuthServiceInterface_RegisterClient_Call{Call: _e.mock.On("RegisterClient", ctx, reg)}
}

func (_c *MockOAuthServiceInterface_RegisterClient_Call) Run(run func(ctx context.Context, reg services.ClientRegistration)) *MockOAuthServiceInterface_RegisterClient_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(services.ClientRegistration))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_RegisterClient_Call) Return(_a0 *models.OAuthClient, _a1 error) *MockOAuthServiceInterface_RegisterClient_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_RegisterClient_Call) RunAndReturn(run func(context.Context, services.ClientRegistration) (*models.OAuthClient, error)) *MockOAuthServiceInterface_RegisterClient_Call {
	_c.Call.Return(run)
	return _c
}

// RevokeAllForUser provides a mock function with given fields: ctx, userID
func (_m *MockOAuthServiceInterface) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	ret := _m.Called(ctx, userID)

	if len(ret) == 0 {
		panic("no return value specified for RevokeAllForUser")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID) error); ok {
		r0 = rf(ctx, userID)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// MockOAuthServiceInterface_RevokeAllForUser_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'RevokeAllForUser'
type MockOAuthServiceInterface_RevokeAllForUser_Call struct {
	*mock.Call
}

// RevokeAllForUser is a helper method to define mock.On call
//   - ctx context.Context
//   - userID uuid.UUID
func (_e *MockOAuthServiceInterface_Expecter) RevokeAllForUser(ctx interface{}, userID interface{}) *MockOAuthServiceInterface_RevokeAllForUser_Call {
	return &MockOAuthServiceInterface_RevokeAllForUser_Call{Call: _e.mock.On("RevokeAllForUser", ctx, userID)}
}

func (_c *MockOAuthServiceInterface_RevokeAllForUser_Call) Run(run func(ctx context.Context, userID uuid.UUID)) *MockOAuthServiceInterface_RevokeAllForUser_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(uuid.UUID))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_RevokeAllForUser_Call) Return(_a0 error) *MockOAuthServiceInterface_RevokeAllForUser_Call {
	_c.Call.Return(_a0)
	return _c
}

func (_c *MockOAuthServiceInterface_RevokeAllForUser_Call) RunAndReturn(run func(context.Context, uuid.UUID) error) *MockOAuthServiceInterface_RevokeAllForUser_Call {
	_c.Call.Return(run)
	return _c
}

// RevokeGrant provides a mock function with given fields: ctx, userID, grantID
func (_m *MockOAuthServiceInterface) RevokeGrant(ctx context.Context, userID uuid.UUID, grantID uuid.UUID) error {
	ret := _m.Called(ctx, userID, grantID)

	if len(ret) == 0 {
		panic("no return value specified for RevokeGrant")
	}

	var r0 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, uuid.UUID) error); ok {
		r0 = rf(ctx, userID, grantID)
	} else {
		r0 = ret.Error(0)
	}

	return r0
}

// MockOAuthServiceInterface_RevokeGrant_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'RevokeGrant'
type MockOAuthServiceInterface_RevokeGrant_Call struct {
	*mock.Call
}

// RevokeGrant is a helper method to define mock.On call
//   - ctx context.Context
//   - userID uuid.UUID
//   - grantID uuid.UUID
func (_e *MockOAuthServiceInterface_Expecter) RevokeGrant(ctx interface{}, userID interface{}, grantID interface{}) *MockOAuthServiceInterface_RevokeGrant_Call {
	return &MockOAuthServiceInterface_RevokeGrant_Call{Call: _e.mock.On("RevokeGrant", ctx, userID, grantID)}
}

func (_c *MockOAuthServiceInterface_RevokeGrant_Call) Run(run func(ctx context.Context, userID uuid.UUID, grantID uuid.UUID)) *MockOAuthServiceInterface_RevokeGrant_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(uuid.UUID), args[2].(uuid.UUID))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_RevokeGrant_Call) Return(_a0 error) *MockOAuthServiceInterface_RevokeGrant_Call {
	_c.Call.Return(_a0)
	return _c
}

func (_c *MockOAuthServiceInterface_RevokeGrant_Call) RunAndReturn(run func(context.Context, uuid.UUID, uuid.UUID) error) *MockOAuthServiceInterface_RevokeGrant_Call {
	_c.Call.Return(run)
	return _c
}

// ValidateAuthorize provides a mock function with given fields: ctx, params
func (_m *MockOAuthServiceInterface) ValidateAuthorize(ctx context.Context, params services.AuthorizeParams) (*services.AuthorizeRequest, error) {
	ret := _m.Called(ctx, params)

	if len(ret) == 0 {
		panic("no return value specified for ValidateAuthorize")
	}

	var r0 *services.AuthorizeRequest
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, services.AuthorizeParams) (*services.AuthorizeRequest, error)); ok {
		return rf(ctx, params)
	}
	if rf, ok := ret.Get(0).(func(context.Context, services.AuthorizeParams) *services.AuthorizeRequest); ok {
		r0 = rf(ctx, params)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*services.AuthorizeRequest)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, services.AuthorizeParams) error); ok {
		r1 = rf(ctx, params)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_ValidateAuthorize_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'ValidateAuthorize'
type MockOAuthServiceInterface_ValidateAuthorize_Call struct {
	*mock.Call
}

// ValidateAuthorize is a helper method to define mock.On call
//   - ctx context.Context
//   - params services.AuthorizeParams
func (_e *MockOAuthServiceInterface_Expecter) ValidateAuthorize(ctx interface{}, params interface{}) *MockOAuthServiceInterface_ValidateAuthorize_Call {
	return &MockOAuthServiceInterface_ValidateAuthorize_Call{Call: _e.mock.On("ValidateAuthorize", ctx, params)}
}

func (_c *MockOAuthServiceInterface_ValidateAuthorize_Call) Run(run func(ctx context.Context, params services.AuthorizeParams)) *MockOAuthServiceInterface_ValidateAuthorize_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(services.AuthorizeParams))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_ValidateAuthorize_Call) Return(_a0 *services.AuthorizeRequest, _a1 error) *MockOAuthServiceInterface_ValidateAuthorize_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_ValidateAuthorize_Call) RunAndReturn(run func(context.Context, services.AuthorizeParams) (*services.AuthorizeRequest, error)) *MockOAuthServiceInterface_ValidateAuthorize_Call {
	_c.Call.Return(run)
	return _c
}

// VerifyAccessToken provides a mock function with given fields: ctx, token
func (_m *MockOAuthServiceInterface) VerifyAccessToken(ctx context.Context, token string) (*services.TokenInfo, error) {
	ret := _m.Called(ctx, token)

	if len(ret) == 0 {
		panic("no return value specified for VerifyAccessToken")
	}

	var r0 *services.TokenInfo
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, string) (*services.TokenInfo, error)); ok {
		return rf(ctx, token)
	}
	if rf, ok := ret.Get(0).(func(context.Context, string) *services.TokenInfo); ok {
		r0 = rf(ctx, token)
	} else {
		if ret.Get(0) != nil {
			r0 = ret.Get(0).(*services.TokenInfo)
		}
	}

	if rf, ok := ret.Get(1).(func(context.Context, string) error); ok {
		r1 = rf(ctx, token)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockOAuthServiceInterface_VerifyAccessToken_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'VerifyAccessToken'
type MockOAuthServiceInterface_VerifyAccessToken_Call struct {
	*mock.Call
}

// VerifyAccessToken is a helper method to define mock.On call
//   - ctx context.Context
//   - token string
func (_e *MockOAuthServiceInterface_Expecter) VerifyAccessToken(ctx interface{}, token interface{}) *MockOAuthServiceInterface_VerifyAccessToken_Call {
	return &MockOAuthServiceInterface_VerifyAccessToken_Call{Call: _e.mock.On("VerifyAccessToken", ctx, token)}
}

func (_c *MockOAuthServiceInterface_VerifyAccessToken_Call) Run(run func(ctx context.Context, token string)) *MockOAuthServiceInterface_VerifyAccessToken_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(string))
	})
	return _c
}

func (_c *MockOAuthServiceInterface_VerifyAccessToken_Call) Return(_a0 *services.TokenInfo, _a1 error) *MockOAuthServiceInterface_VerifyAccessToken_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockOAuthServiceInterface_VerifyAccessToken_Call) RunAndReturn(run func(context.Context, string) (*services.TokenInfo, error)) *MockOAuthServiceInterface_VerifyAccessToken_Call {
	_c.Call.Return(run)
	return _c
}

// NewMockOAuthServiceInterface creates a new instance of MockOAuthServiceInterface. It also registers a testing interface on the mock and a cleanup function to assert the mocks expectations.
// The first argument is typically a *testing.T value.
func NewMockOAuthServiceInterface(t interface {
	mock.TestingT
	Cleanup(func())
}) *MockOAuthServiceInterface {
	mock := &MockOAuthServiceInterface{}
	mock.Test(t)

	t.Cleanup(func() { mock.AssertExpectations(t) })

	return mock
}

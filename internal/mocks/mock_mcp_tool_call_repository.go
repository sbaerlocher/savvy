package mocks

import (
	context "context"
	time "time"

	uuid "github.com/google/uuid"
	mock "github.com/stretchr/testify/mock"
)

// MockMCPToolCallRepository is a hand-written mockery-style mock for repository.MCPToolCallRepository
type MockMCPToolCallRepository struct {
	mock.Mock
}

type MockMCPToolCallRepository_Expecter struct {
	mock *mock.Mock
}

func (_m *MockMCPToolCallRepository) EXPECT() *MockMCPToolCallRepository_Expecter {
	return &MockMCPToolCallRepository_Expecter{mock: &_m.Mock}
}

// DeleteOlderThan provides a mock function with given fields: ctx, cutoff
func (_m *MockMCPToolCallRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	ret := _m.Called(ctx, cutoff)

	if len(ret) == 0 {
		panic("no return value specified for DeleteOlderThan")
	}

	var r0 int64
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, time.Time) (int64, error)); ok {
		return rf(ctx, cutoff)
	}
	if rf, ok := ret.Get(0).(func(context.Context, time.Time) int64); ok {
		r0 = rf(ctx, cutoff)
	} else {
		r0 = ret.Get(0).(int64)
	}

	if rf, ok := ret.Get(1).(func(context.Context, time.Time) error); ok {
		r1 = rf(ctx, cutoff)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockMCPToolCallRepository_DeleteOlderThan_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'DeleteOlderThan'
type MockMCPToolCallRepository_DeleteOlderThan_Call struct {
	*mock.Call
}

// DeleteOlderThan is a helper method to define mock.On call
//   - ctx context.Context
//   - cutoff time.Time
func (_e *MockMCPToolCallRepository_Expecter) DeleteOlderThan(ctx interface{}, cutoff interface{}) *MockMCPToolCallRepository_DeleteOlderThan_Call {
	return &MockMCPToolCallRepository_DeleteOlderThan_Call{Call: _e.mock.On("DeleteOlderThan", ctx, cutoff)}
}

func (_c *MockMCPToolCallRepository_DeleteOlderThan_Call) Run(run func(ctx context.Context, cutoff time.Time)) *MockMCPToolCallRepository_DeleteOlderThan_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(time.Time))
	})
	return _c
}

func (_c *MockMCPToolCallRepository_DeleteOlderThan_Call) Return(_a0 int64, _a1 error) *MockMCPToolCallRepository_DeleteOlderThan_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockMCPToolCallRepository_DeleteOlderThan_Call) RunAndReturn(run func(context.Context, time.Time) (int64, error)) *MockMCPToolCallRepository_DeleteOlderThan_Call {
	_c.Call.Return(run)
	return _c
}

// RecordAndCount provides a mock function with given fields: ctx, userID, tool, now, window
func (_m *MockMCPToolCallRepository) RecordAndCount(ctx context.Context, userID uuid.UUID, tool string, now time.Time, window time.Duration) (int64, error) {
	ret := _m.Called(ctx, userID, tool, now, window)

	if len(ret) == 0 {
		panic("no return value specified for RecordAndCount")
	}

	var r0 int64
	var r1 error
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, string, time.Time, time.Duration) (int64, error)); ok {
		return rf(ctx, userID, tool, now, window)
	}
	if rf, ok := ret.Get(0).(func(context.Context, uuid.UUID, string, time.Time, time.Duration) int64); ok {
		r0 = rf(ctx, userID, tool, now, window)
	} else {
		r0 = ret.Get(0).(int64)
	}

	if rf, ok := ret.Get(1).(func(context.Context, uuid.UUID, string, time.Time, time.Duration) error); ok {
		r1 = rf(ctx, userID, tool, now, window)
	} else {
		r1 = ret.Error(1)
	}

	return r0, r1
}

// MockMCPToolCallRepository_RecordAndCount_Call is a *mock.Call that shadows Run/Return methods with type explicit version for method 'RecordAndCount'
type MockMCPToolCallRepository_RecordAndCount_Call struct {
	*mock.Call
}

// RecordAndCount is a helper method to define mock.On call
//   - ctx context.Context
//   - userID uuid.UUID
//   - tool string
//   - now time.Time
//   - window time.Duration
func (_e *MockMCPToolCallRepository_Expecter) RecordAndCount(ctx interface{}, userID interface{}, tool interface{}, now interface{}, window interface{}) *MockMCPToolCallRepository_RecordAndCount_Call {
	return &MockMCPToolCallRepository_RecordAndCount_Call{Call: _e.mock.On("RecordAndCount", ctx, userID, tool, now, window)}
}

func (_c *MockMCPToolCallRepository_RecordAndCount_Call) Run(run func(ctx context.Context, userID uuid.UUID, tool string, now time.Time, window time.Duration)) *MockMCPToolCallRepository_RecordAndCount_Call {
	_c.Call.Run(func(args mock.Arguments) {
		run(args[0].(context.Context), args[1].(uuid.UUID), args[2].(string), args[3].(time.Time), args[4].(time.Duration))
	})
	return _c
}

func (_c *MockMCPToolCallRepository_RecordAndCount_Call) Return(_a0 int64, _a1 error) *MockMCPToolCallRepository_RecordAndCount_Call {
	_c.Call.Return(_a0, _a1)
	return _c
}

func (_c *MockMCPToolCallRepository_RecordAndCount_Call) RunAndReturn(run func(context.Context, uuid.UUID, string, time.Time, time.Duration) (int64, error)) *MockMCPToolCallRepository_RecordAndCount_Call {
	_c.Call.Return(run)
	return _c
}

// NewMockMCPToolCallRepository creates a new instance of MockMCPToolCallRepository. It also registers a testing interface on the mock and a cleanup function to assert the mocks expectations.
// The first argument is typically a *testing.T value.
func NewMockMCPToolCallRepository(t interface {
	mock.TestingT
	Cleanup(func())
}) *MockMCPToolCallRepository {
	mock := &MockMCPToolCallRepository{}
	mock.Test(t)

	t.Cleanup(func() { mock.AssertExpectations(t) })

	return mock
}

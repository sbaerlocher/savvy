package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"savvy/internal/models"
	"savvy/internal/repository"
)

// MockCardRepository is a manual mock for CardRepository
type MockCardRepository struct {
	mock.Mock
}

func (m *MockCardRepository) Create(ctx context.Context, card *models.Card) error {
	args := m.Called(ctx, card)
	return args.Error(0)
}

func (m *MockCardRepository) GetByID(ctx context.Context, id uuid.UUID, preloads ...string) (*models.Card, error) {
	args := m.Called(ctx, id, preloads)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Card), args.Error(1)
}

func (m *MockCardRepository) GetByUserID(ctx context.Context, userID uuid.UUID) ([]models.Card, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]models.Card), args.Error(1)
}

func (m *MockCardRepository) GetSharedWithUser(ctx context.Context, userID uuid.UUID) ([]models.Card, error) {
	args := m.Called(ctx, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]models.Card), args.Error(1)
}

func (m *MockCardRepository) Update(ctx context.Context, card *models.Card) error {
	args := m.Called(ctx, card)
	return args.Error(0)
}

func (m *MockCardRepository) UpdateFields(ctx context.Context, card *models.Card, columns ...string) error {
	args := m.Called(ctx, card, columns)
	return args.Error(0)
}

func (m *MockCardRepository) Delete(ctx context.Context, id uuid.UUID) error {
	args := m.Called(ctx, id)
	return args.Error(0)
}

func (m *MockCardRepository) Count(ctx context.Context, userID uuid.UUID) (int64, error) {
	args := m.Called(ctx, userID)
	return args.Get(0).(int64), args.Error(1)
}

func (m *MockCardRepository) GetAllForUserPaginated(ctx context.Context, userID uuid.UUID, params repository.PaginationParams) (*repository.PaginatedResult[models.Card], error) {
	args := m.Called(ctx, userID, params)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*repository.PaginatedResult[models.Card]), args.Error(1)
}

func (m *MockCardRepository) FindByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.Card, error) {
	args := m.Called(ctx, cardNumber, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Card), args.Error(1)
}

func (m *MockCardRepository) Search(ctx context.Context, userID uuid.UUID, query string) ([]models.Card, error) {
	args := m.Called(ctx, userID, query)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]models.Card), args.Error(1)
}

func (m *MockCardRepository) FindSharedByCardNumber(ctx context.Context, cardNumber string, merchantID *uuid.UUID, userID uuid.UUID) (*models.Card, error) {
	args := m.Called(ctx, cardNumber, merchantID, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Card), args.Error(1)
}

func (m *MockCardRepository) FindDeletedByCardNumber(ctx context.Context, cardNumber string, userID uuid.UUID) (*models.Card, error) {
	args := m.Called(ctx, cardNumber, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*models.Card), args.Error(1)
}

func (m *MockCardRepository) RestoreByID(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	args := m.Called(ctx, id, userID)
	return args.Error(0)
}

// Ensure MockCardRepository implements CardRepository
var _ repository.CardRepository = (*MockCardRepository)(nil)

// ============================================================================
// TESTS
// ============================================================================

func TestCardService_CreateCard_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	card := &models.Card{
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("Create", ctx, card).Return(nil)

	err := service.CreateCard(ctx, card)

	assert.NoError(t, err)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CreateCard_ValidationError_MissingMerchant(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	card := &models.Card{
		UserID:     &userID,
		CardNumber: "1234567890",
	}

	err := service.CreateCard(ctx, card)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "merchant name is required")
	mockRepo.AssertNotCalled(t, "Create")
}

func TestCardService_CreateCard_ValidationError_MissingCardNumber(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	card := &models.Card{
		UserID:       &userID,
		MerchantName: "Test Merchant",
	}

	err := service.CreateCard(ctx, card)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "card number is required")
	mockRepo.AssertNotCalled(t, "Create")
}

func TestCardService_GetCard_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()
	expectedCard := &models.Card{
		ID:           cardID,
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("GetByID", ctx, cardID, []string{"Merchant", "User"}).Return(expectedCard, nil)

	card, err := service.GetCard(ctx, cardID)

	assert.NoError(t, err)
	assert.Equal(t, expectedCard, card)
}

func TestCardService_GetCard_NotFound(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()

	mockRepo.On("GetByID", ctx, cardID, []string{"Merchant", "User"}).Return(nil, gorm.ErrRecordNotFound)

	card, err := service.GetCard(ctx, cardID)

	assert.Error(t, err)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Nil(t, card)
}

func TestCardService_GetUserCards_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()

	ownedCards := []models.Card{
		{ID: uuid.New(), CardNumber: "1111", MerchantName: "Merchant 1"},
		{ID: uuid.New(), CardNumber: "2222", MerchantName: "Merchant 2"},
	}

	sharedCards := []models.Card{
		{ID: uuid.New(), CardNumber: "3333", MerchantName: "Merchant 3"},
	}

	mockRepo.On("GetByUserID", ctx, userID).Return(ownedCards, nil)
	mockRepo.On("GetSharedWithUser", ctx, userID).Return(sharedCards, nil)

	cards, err := service.GetUserCards(ctx, userID)

	assert.NoError(t, err)
	assert.Len(t, cards, 3)
}

func TestCardService_UpdateCard_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()
	card := &models.Card{
		ID:           cardID,
		UserID:       &userID,
		CardNumber:   "9999",
		MerchantName: "Updated Merchant",
	}

	mockRepo.On("Update", ctx, card).Return(nil)

	err := service.UpdateCard(ctx, card)

	assert.NoError(t, err)
}

func TestCardService_DeleteCard_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()

	mockRepo.On("Delete", ctx, cardID).Return(nil)

	err := service.DeleteCard(ctx, cardID)

	assert.NoError(t, err)
}

func TestCardService_CountUserCards_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	expectedCount := int64(42)

	mockRepo.On("Count", ctx, userID).Return(expectedCount, nil)

	count, err := service.CountUserCards(ctx, userID)

	assert.NoError(t, err)
	assert.Equal(t, expectedCount, count)
}

func TestCardService_CanUserAccessCard_Owner(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()

	card := &models.Card{
		ID:           cardID,
		UserID:       &userID,
		CardNumber:   "123456",
		MerchantName: "Test",
	}

	mockRepo.On("GetByID", ctx, cardID, mock.Anything).Return(card, nil)

	canAccess, err := service.CanUserAccessCard(ctx, cardID, userID)

	assert.NoError(t, err)
	assert.True(t, canAccess)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CanUserAccessCard_NotFound(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()

	mockRepo.On("GetByID", ctx, cardID, mock.Anything).Return(nil, gorm.ErrRecordNotFound)

	canAccess, err := service.CanUserAccessCard(ctx, cardID, userID)

	assert.NoError(t, err)
	assert.False(t, canAccess)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CanUserAccessCard_NotOwner(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()
	otherUserID := uuid.New()

	card := &models.Card{
		ID:           cardID,
		UserID:       &otherUserID, // Different user
		CardNumber:   "123456",
		MerchantName: "Test",
	}

	mockRepo.On("GetByID", ctx, cardID, mock.Anything).Return(card, nil)

	canAccess, err := service.CanUserAccessCard(ctx, cardID, userID)

	assert.NoError(t, err)
	assert.False(t, canAccess) // Not owner, no share check implemented
	mockRepo.AssertExpectations(t)
}

// ============================================================================
// ADDITIONAL TESTS FOR ERROR PATH COVERAGE
// ============================================================================

func TestCardService_GetUserCards_OwnedError(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	repoError := errors.New("database error")

	mockRepo.On("GetByUserID", ctx, userID).Return(nil, repoError)

	cards, err := service.GetUserCards(ctx, userID)

	assert.Error(t, err)
	assert.Nil(t, cards)
	mockRepo.AssertExpectations(t)
}

func TestCardService_GetUserCards_SharedError(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	ownedCards := []models.Card{
		{ID: uuid.New(), CardNumber: "1111"},
	}
	repoError := errors.New("shared query failed")

	mockRepo.On("GetByUserID", ctx, userID).Return(ownedCards, nil)
	mockRepo.On("GetSharedWithUser", ctx, userID).Return(nil, repoError)

	cards, err := service.GetUserCards(ctx, userID)

	assert.Error(t, err)
	assert.Nil(t, cards)
	mockRepo.AssertExpectations(t)
}

func TestCardService_UpdateCard_ValidationMissingMerchant(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	merchantID := uuid.New()
	card := &models.Card{
		ID:           uuid.New(),
		CardNumber:   "1234",
		MerchantID:   &merchantID, // MerchantID is set
		MerchantName: "",          // But MerchantName is missing
	}

	err := service.UpdateCard(ctx, card)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "merchant name is required")
	mockRepo.AssertNotCalled(t, "Update")
}

func TestCardService_UpdateCard_ValidationMissingCardNumber(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	card := &models.Card{
		ID:           uuid.New(),
		CardNumber:   "", // Missing card number
		MerchantName: "Test Merchant",
	}

	err := service.UpdateCard(ctx, card)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "card number is required")
	mockRepo.AssertNotCalled(t, "Update")
}

// ============================================================================
// CHECK DUPLICATE TESTS
// ============================================================================

func TestCardService_CheckDuplicate_DuplicateFound(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	existingCard := &models.Card{
		ID:           uuid.New(),
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("FindByCardNumber", ctx, "1234567890", userID).Return(existingCard, nil)

	result, err := service.CheckDuplicate(ctx, "1234567890", userID, nil)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, existingCard.ID, result.ID)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckSharedDuplicate_Found(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	ownerID := uuid.New()
	merchantID := uuid.New()
	sharedCard := &models.Card{
		ID:         uuid.New(),
		UserID:     &ownerID,
		CardNumber: "1234567890",
		User:       &models.User{ID: ownerID, FirstName: "Owner"},
	}

	mockRepo.On("FindSharedByCardNumber", ctx, "1234567890", &merchantID, userID).Return(sharedCard, nil)

	result, err := service.CheckSharedDuplicate(ctx, "1234567890", &merchantID, userID)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, sharedCard.ID, result.ID)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckSharedDuplicate_NotFound(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	merchantID := uuid.New()
	mockRepo.On("FindSharedByCardNumber", ctx, "9999999999", &merchantID, userID).Return(nil, nil)

	result, err := service.CheckSharedDuplicate(ctx, "9999999999", &merchantID, userID)

	assert.NoError(t, err)
	assert.Nil(t, result)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckDuplicate_NoDuplicate(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()

	mockRepo.On("FindByCardNumber", ctx, "9999999999", userID).Return(nil, nil)

	result, err := service.CheckDuplicate(ctx, "9999999999", userID, nil)

	assert.NoError(t, err)
	assert.Nil(t, result)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckDuplicate_ExcludeSameCard(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	cardID := uuid.New()
	existingCard := &models.Card{
		ID:           cardID,
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("FindByCardNumber", ctx, "1234567890", userID).Return(existingCard, nil)

	// Exclude the same card (update case) - should not be considered a duplicate
	result, err := service.CheckDuplicate(ctx, "1234567890", userID, &cardID)

	assert.NoError(t, err)
	assert.Nil(t, result)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckDuplicate_ExcludeDifferentCard(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	existingCardID := uuid.New()
	differentCardID := uuid.New()
	existingCard := &models.Card{
		ID:           existingCardID,
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("FindByCardNumber", ctx, "1234567890", userID).Return(existingCard, nil)

	// Exclude a different card - should still be considered a duplicate
	result, err := service.CheckDuplicate(ctx, "1234567890", userID, &differentCardID)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, existingCardID, result.ID)
	mockRepo.AssertExpectations(t)
}

func TestCardService_CheckDuplicate_RepositoryError(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	repoError := errors.New("database error")

	mockRepo.On("FindByCardNumber", ctx, "1234567890", userID).Return(nil, repoError)

	result, err := service.CheckDuplicate(ctx, "1234567890", userID, nil)

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "check duplicate")
	mockRepo.AssertExpectations(t)
}

// ============================================================================
// GET USER CARDS PAGINATED TESTS
// ============================================================================

func TestCardService_GetUserCardsPaginated_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	expectedResult := &repository.PaginatedResult[models.Card]{
		Items: []models.Card{
			{ID: uuid.New(), CardNumber: "1111", MerchantName: "Merchant 1"},
			{ID: uuid.New(), CardNumber: "2222", MerchantName: "Merchant 2"},
		},
		Total:      10,
		Page:       1,
		PerPage:    2,
		TotalPages: 5,
	}

	params := repository.PaginationParams{Page: 1, PerPage: 2}
	mockRepo.On("GetAllForUserPaginated", ctx, userID, params).Return(expectedResult, nil)

	result, err := service.GetUserCardsPaginated(ctx, userID, 1, 2)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Len(t, result.Items, 2)
	assert.Equal(t, int64(10), result.Total)
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 2, result.PerPage)
	assert.Equal(t, 5, result.TotalPages)
	mockRepo.AssertExpectations(t)
}

func TestCardService_GetUserCardsPaginated_EmptyResult(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	expectedResult := &repository.PaginatedResult[models.Card]{
		Items:      []models.Card{},
		Total:      0,
		Page:       1,
		PerPage:    10,
		TotalPages: 0,
	}

	params := repository.PaginationParams{Page: 1, PerPage: 10}
	mockRepo.On("GetAllForUserPaginated", ctx, userID, params).Return(expectedResult, nil)

	result, err := service.GetUserCardsPaginated(ctx, userID, 1, 10)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Empty(t, result.Items)
	assert.Equal(t, int64(0), result.Total)
	mockRepo.AssertExpectations(t)
}

func TestCardService_GetUserCardsPaginated_RepositoryError(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	repoError := errors.New("database error")

	params := repository.PaginationParams{Page: 1, PerPage: 10}
	mockRepo.On("GetAllForUserPaginated", ctx, userID, params).Return(nil, repoError)

	result, err := service.GetUserCardsPaginated(ctx, userID, 1, 10)

	assert.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), "get paginated cards")
	mockRepo.AssertExpectations(t)
}

// ============================================================================
// RESTORE CARD TESTS
// ============================================================================

func TestCardService_RestoreCard_Success(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()
	restoredCard := &models.Card{
		ID:           cardID,
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("RestoreByID", ctx, cardID, userID).Return(nil)
	mockRepo.On("GetByID", ctx, cardID, []string{"Merchant", "User"}).Return(restoredCard, nil)

	card, err := service.RestoreCard(ctx, cardID, userID)

	assert.NoError(t, err)
	assert.NotNil(t, card)
	assert.Equal(t, cardID, card.ID)
	mockRepo.AssertExpectations(t)
}

// TestCardService_RestoreCard_ForeignCardNotLeaked guards against a cross-user
// IDOR: RestoreByID no-ops on a foreign id, but the follow-up GetByID fetches by
// id only and would return another user's active card. The service must return
// (nil, nil) — a 404 — rather than leaking the foreign card.
func TestCardService_RestoreCard_ForeignCardNotLeaked(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	attackerID := uuid.New()
	ownerID := uuid.New()
	// GetByID returns the owner's active card even though the attacker asked to restore it.
	foreignCard := &models.Card{
		ID:           cardID,
		UserID:       &ownerID,
		CardNumber:   "9999999999",
		MerchantName: "Victim Merchant",
	}

	mockRepo.On("RestoreByID", ctx, cardID, attackerID).Return(nil)
	mockRepo.On("GetByID", ctx, cardID, []string{"Merchant", "User"}).Return(foreignCard, nil)

	card, err := service.RestoreCard(ctx, cardID, attackerID)

	assert.NoError(t, err)
	assert.Nil(t, card, "must not leak a card owned by another user")
	mockRepo.AssertExpectations(t)
}

func TestCardService_RestoreCard_NoDeletedTwin(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	cardID := uuid.New()
	userID := uuid.New()

	// RestoreByID no-ops (zero rows), GetByID returns not-found (record still deleted)
	mockRepo.On("RestoreByID", ctx, cardID, userID).Return(nil)
	mockRepo.On("GetByID", ctx, cardID, []string{"Merchant", "User"}).Return(nil, gorm.ErrRecordNotFound)

	card, err := service.RestoreCard(ctx, cardID, userID)

	assert.NoError(t, err)
	assert.Nil(t, card)
	mockRepo.AssertExpectations(t)
}

func TestCardService_FindDeletedDuplicate_Found(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()
	deletedCard := &models.Card{
		ID:           uuid.New(),
		UserID:       &userID,
		CardNumber:   "1234567890",
		MerchantName: "Test Merchant",
	}

	mockRepo.On("FindDeletedByCardNumber", ctx, "1234567890", userID).Return(deletedCard, nil)

	result, err := service.FindDeletedDuplicate(ctx, "1234567890", userID)

	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, deletedCard.ID, result.ID)
	mockRepo.AssertExpectations(t)
}

func TestCardService_FindDeletedDuplicate_NotFound(t *testing.T) {
	mockRepo := new(MockCardRepository)
	service := NewCardService(mockRepo, nil, nil)
	ctx := context.Background()

	userID := uuid.New()

	mockRepo.On("FindDeletedByCardNumber", ctx, "9999999999", userID).Return(nil, nil)

	result, err := service.FindDeletedDuplicate(ctx, "9999999999", userID)

	assert.NoError(t, err)
	assert.Nil(t, result)
	mockRepo.AssertExpectations(t)
}

// ============================================================================
// USE CASES: ListForUser / GetForUser / CreateForUser / UpdateForUser
// ============================================================================

// fakeMerchants and fakeAuthz only implement what CardService calls; any other
// call panics on the nil embedded interface.
type fakeMerchants struct {
	MerchantServiceInterface
	mock.Mock
}

func (m *fakeMerchants) GetMerchantByID(ctx context.Context, id uuid.UUID) (*models.Merchant, error) {
	args := m.Called(ctx, id)
	merchant, _ := args.Get(0).(*models.Merchant)
	return merchant, args.Error(1)
}

func (m *fakeMerchants) GetMerchantByName(ctx context.Context, name string) (*models.Merchant, error) {
	args := m.Called(ctx, name)
	merchant, _ := args.Get(0).(*models.Merchant)
	return merchant, args.Error(1)
}

func (m *fakeMerchants) GetOrCreateByName(ctx context.Context, name string) (*models.Merchant, error) {
	args := m.Called(ctx, name)
	merchant, _ := args.Get(0).(*models.Merchant)
	return merchant, args.Error(1)
}

type fakeAuthz struct {
	AuthzServiceInterface
	perms *ResourcePermissions
	err   error
}

func (f *fakeAuthz) SharedCardPermissions(context.Context, uuid.UUID) (map[uuid.UUID]*ResourcePermissions, error) {
	return nil, nil
}

func (f *fakeAuthz) CheckCardAccess(context.Context, uuid.UUID, uuid.UUID) (*ResourcePermissions, error) {
	return f.perms, f.err
}

func (f *fakeAuthz) CheckVoucherAccess(context.Context, uuid.UUID, uuid.UUID) (*ResourcePermissions, error) {
	return f.perms, f.err
}

func (f *fakeAuthz) CheckGiftCardAccess(context.Context, uuid.UUID, uuid.UUID) (*ResourcePermissions, error) {
	return f.perms, f.err
}

type cardUseCase struct {
	repo      *MockCardRepository
	merchants *fakeMerchants
	authz     *fakeAuthz
	svc       CardServiceInterface
	userID    uuid.UUID
}

func newCardUseCase(t *testing.T) *cardUseCase {
	t.Helper()
	u := &cardUseCase{
		repo:      new(MockCardRepository),
		merchants: new(fakeMerchants),
		authz:     &fakeAuthz{perms: &ResourcePermissions{CanView: true, CanEdit: true, IsOwner: true}},
		userID:    uuid.New(),
	}
	u.svc = NewCardService(u.repo, u.merchants, u.authz)
	t.Cleanup(func() {
		u.repo.AssertExpectations(t)
		u.merchants.AssertExpectations(t)
	})
	return u
}

func (u *cardUseCase) noDuplicates(number string) {
	u.repo.On("FindByCardNumber", mock.Anything, number, u.userID).Return(nil, nil)
	u.repo.On("FindDeletedByCardNumber", mock.Anything, number, u.userID).Return(nil, nil)
}

func ptr(s string) *string { return &s }

func TestCardService_CreateForUser_Validation(t *testing.T) {
	long := strings.Repeat("x", 6000)
	valid := func() CardCreateInput {
		return CardCreateInput{CardNumber: "123", NewMerchantName: ptr("Shop")}
	}
	tests := []struct {
		name          string
		mutate        func(*CardCreateInput)
		code, message string
	}{
		{"blank number", func(in *CardCreateInput) { in.CardNumber = "  " }, "missing_fields", "Card number is required"},
		{"number too long", func(in *CardCreateInput) { in.CardNumber = long }, "field_too_long", "card_number exceeds maximum length of 500 characters"},
		{"notes too long", func(in *CardCreateInput) { in.Notes = &long }, "field_too_long", "notes exceeds maximum length of 5000 characters"},
		{"program too long", func(in *CardCreateInput) { in.Program = &long }, "field_too_long", "program exceeds maximum length of 255 characters"},
		{"name too long", func(in *CardCreateInput) { in.NewMerchantName = &long }, "field_too_long", "name exceeds maximum length of 255 characters"},
		{"no merchant", func(in *CardCreateInput) { in.NewMerchantName = ptr(" ") }, "missing_merchant", "Merchant is required: select an existing merchant or enter a new merchant name"},
		{"barcode type", func(in *CardCreateInput) { in.BarcodeType = ptr("") }, "invalid_barcode_type", `Invalid barcode_type value: ""`},
		{"status", func(in *CardCreateInput) { in.Status = ptr("nope") }, "invalid_status", `Invalid status value: "nope"`},
		{"merchant id", func(in *CardCreateInput) { in.MerchantID = ptr("abc") }, "invalid_merchant_id", "Invalid merchant ID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newCardUseCase(t) // no expectations: any lookup would panic
			in := valid()
			tt.mutate(&in)

			result, err := u.svc.CreateForUser(context.Background(), u.userID, in)

			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.code, verr.Code)
			assert.Equal(t, tt.message, verr.Message)
			assert.Nil(t, result)
		})
	}
}

func TestCardService_CreateForUser_UnknownMerchant(t *testing.T) {
	u := newCardUseCase(t)
	id := uuid.New()
	u.merchants.On("GetMerchantByID", mock.Anything, id).Return(nil, gorm.ErrRecordNotFound)

	_, err := u.svc.CreateForUser(context.Background(), u.userID,
		CardCreateInput{CardNumber: "123", MerchantID: ptr(id.String())})

	require.ErrorIs(t, err, ErrMerchantNotFound)
	var verr *ValidationError
	require.ErrorAs(t, err, &verr)
	assert.Equal(t, "invalid_merchant", verr.Code)
	assert.Equal(t, "Merchant not found", verr.Message)
}

func TestCardService_CreateForUser_DuplicateCreatesNoMerchant(t *testing.T) {
	twin := &models.Card{ID: uuid.New(), MerchantName: "Old", CardNumber: "123"}
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted=%v", deleted), func(t *testing.T) {
			u := newCardUseCase(t) // GetOrCreateByName is not expected
			if deleted {
				u.repo.On("FindByCardNumber", mock.Anything, "123", u.userID).Return(nil, nil)
				u.repo.On("FindDeletedByCardNumber", mock.Anything, "123", u.userID).Return(twin, nil)
			} else {
				u.repo.On("FindByCardNumber", mock.Anything, "123", u.userID).Return(twin, nil)
			}

			_, err := u.svc.CreateForUser(context.Background(), u.userID,
				CardCreateInput{CardNumber: "123", NewMerchantName: ptr("Shop")})

			var dup *DuplicateCardError
			require.ErrorAs(t, err, &dup)
			message := "A card with this number already exists"
			if deleted {
				message = "A soft-deleted card with this number exists and can be restored"
			}
			assert.Equal(t, &DuplicateCardError{
				Deleted: deleted, ExistingID: twin.ID, MerchantName: "Old", CardNumber: "123", Message: message,
			}, dup)
		})
	}
}

func TestCardService_CreateForUser_Success_LookupErrorsIgnored(t *testing.T) {
	u := newCardUseCase(t)
	merchant := &models.Merchant{ID: uuid.New(), Name: "Shop"}
	shared := &models.Card{ID: uuid.New(), CardNumber: "123"}
	reloaded := &models.Card{ID: uuid.New()}
	u.repo.On("FindByCardNumber", mock.Anything, "123", u.userID).Return(nil, errors.New("boom"))
	u.repo.On("FindDeletedByCardNumber", mock.Anything, "123", u.userID).Return(nil, errors.New("boom"))
	u.merchants.On("GetOrCreateByName", mock.Anything, "Shop").Return(merchant, nil)
	u.repo.On("FindSharedByCardNumber", mock.Anything, "123", &merchant.ID, u.userID).Return(shared, nil)
	u.repo.On("Create", mock.Anything, mock.MatchedBy(func(c *models.Card) bool {
		return *c.UserID == u.userID && *c.MerchantID == merchant.ID && c.MerchantName == "Shop" &&
			c.BarcodeType == "CODE128" && c.Status == "active" && c.CardNumber == "123"
	})).Return(nil)
	u.repo.On("GetByID", mock.Anything, mock.Anything, []string{"Merchant", "User"}).Return(reloaded, nil)

	result, err := u.svc.CreateForUser(context.Background(), u.userID,
		CardCreateInput{CardNumber: "123", NewMerchantName: ptr("Shop")})

	require.NoError(t, err)
	assert.Same(t, reloaded, result.Card)
	assert.Same(t, shared, result.SharedDuplicate)
}

func TestCardService_CreateForUser_RaceDuplicate(t *testing.T) {
	u := newCardUseCase(t)
	merchant := &models.Merchant{ID: uuid.New(), Name: "Shop"}
	twin := &models.Card{ID: uuid.New(), MerchantName: "Shop", CardNumber: "123"}
	u.repo.On("FindByCardNumber", mock.Anything, "123", u.userID).Return(nil, nil).Once()
	u.repo.On("FindByCardNumber", mock.Anything, "123", u.userID).Return(twin, nil).Once()
	u.repo.On("FindDeletedByCardNumber", mock.Anything, "123", u.userID).Return(nil, nil)
	u.merchants.On("GetMerchantByID", mock.Anything, merchant.ID).Return(merchant, nil)
	u.repo.On("FindSharedByCardNumber", mock.Anything, "123", &merchant.ID, u.userID).Return(nil, nil)
	u.repo.On("Create", mock.Anything, mock.Anything).Return(errors.New("duplicate key value"))

	_, err := u.svc.CreateForUser(context.Background(), u.userID,
		CardCreateInput{CardNumber: "123", MerchantID: ptr(merchant.ID.String())})

	var dup *DuplicateCardError
	require.ErrorAs(t, err, &dup)
	assert.False(t, dup.Deleted)
	assert.Equal(t, twin.ID, dup.ExistingID)
}

func TestCardService_CreateForUser_ServerErrors(t *testing.T) {
	merchant := &models.Merchant{ID: uuid.New(), Name: "Shop"}
	in := CardCreateInput{CardNumber: "123", NewMerchantName: ptr("Shop")}
	tests := []struct {
		name                            string
		merchantErr, insertErr, readErr error
		message                         string
	}{
		{"merchant", errors.New("boom"), nil, nil, "Failed to create merchant"},
		{"insert", nil, errors.New("boom"), nil, "Failed to create card"},
		{"race without twin", nil, errors.New("duplicate key"), nil, "Failed to create card"},
		{"reload", nil, nil, errors.New("boom"), "Card created but failed to reload"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newCardUseCase(t)
			u.noDuplicates("123")
			u.merchants.On("GetOrCreateByName", mock.Anything, "Shop").Return(merchant, tt.merchantErr)
			if tt.merchantErr == nil {
				u.repo.On("FindSharedByCardNumber", mock.Anything, "123", &merchant.ID, u.userID).Return(nil, nil)
				u.repo.On("Create", mock.Anything, mock.Anything).Return(tt.insertErr)
			}
			if tt.readErr != nil {
				u.repo.On("GetByID", mock.Anything, mock.Anything, mock.Anything).Return(nil, tt.readErr)
			}

			result, err := u.svc.CreateForUser(context.Background(), u.userID, in)

			var serr *ServerError
			require.ErrorAs(t, err, &serr)
			assert.Equal(t, tt.message, serr.Message)
			// A card that was inserted is still returned, so sharing can proceed.
			assert.Equal(t, tt.readErr != nil, result != nil)
		})
	}
}

func TestCardService_GetForUser(t *testing.T) {
	cardID := uuid.New()

	t.Run("success", func(t *testing.T) {
		u := newCardUseCase(t)
		card := &models.Card{ID: cardID}
		u.repo.On("GetByID", mock.Anything, cardID, []string{"Merchant", "User"}).Return(card, nil)

		got, perms, err := u.svc.GetForUser(context.Background(), u.userID, cardID)

		require.NoError(t, err)
		assert.Same(t, card, got)
		assert.Same(t, u.authz.perms, perms)
	})

	t.Run("authz failure", func(t *testing.T) {
		u := newCardUseCase(t)
		u.authz.err = errors.New("db down")

		_, _, err := u.svc.GetForUser(context.Background(), u.userID, cardID)

		assert.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("no access", func(t *testing.T) {
		u := newCardUseCase(t)
		u.authz.perms, u.authz.err = nil, ErrForbidden

		_, _, err := u.svc.GetForUser(context.Background(), u.userID, cardID)

		assert.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("not found", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(nil, gorm.ErrRecordNotFound)

		_, _, err := u.svc.GetForUser(context.Background(), u.userID, cardID)

		assert.ErrorIs(t, err, ErrCardNotFound)
	})

	t.Run("load failure", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(nil, errors.New("db down"))

		_, _, err := u.svc.GetForUser(context.Background(), u.userID, cardID)

		assert.ErrorIs(t, err, ErrCardNotFound)
	})
}

func TestCardService_UpdateForUser_Errors(t *testing.T) {
	cardID := uuid.New()
	long := strings.Repeat("x", 6000)

	t.Run("no edit permission", func(t *testing.T) {
		u := newCardUseCase(t)
		u.authz.perms = &ResourcePermissions{CanView: true}

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{})

		assert.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("authz error", func(t *testing.T) {
		u := newCardUseCase(t)
		u.authz.perms, u.authz.err = nil, ErrForbidden

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{})

		assert.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("length checked before load", func(t *testing.T) {
		u := newCardUseCase(t)

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{Notes: &long})

		var verr *ValidationError
		require.ErrorAs(t, err, &verr)
		assert.Equal(t, "field_too_long", verr.Code)
	})

	t.Run("not found", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(nil, gorm.ErrRecordNotFound)

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{})

		assert.ErrorIs(t, err, ErrCardNotFound)
	})

	for _, tt := range []struct {
		name, code, message string
		in                  CardUpdateInput
	}{
		{"merchant id", "invalid_merchant_id", "Invalid merchant ID format", CardUpdateInput{MerchantID: ptr("abc")}},
		{"barcode type", "invalid_barcode_type", `Invalid barcode_type value: "X"`, CardUpdateInput{BarcodeType: ptr("X")}},
		{"status", "invalid_status", `Invalid status value: "X"`, CardUpdateInput{Status: ptr("X")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u := newCardUseCase(t) // Update is not expected
			u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID}, nil)

			_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, tt.in)

			var verr *ValidationError
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tt.code, verr.Code)
			assert.Equal(t, tt.message, verr.Message)
		})
	}
}

func TestCardService_UpdateForUser_MerchantChange(t *testing.T) {
	cardID := uuid.New()
	newMerchant := &models.Merchant{ID: uuid.New(), Name: "New"}

	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprintf("remove=%v", remove), func(t *testing.T) {
			u := newCardUseCase(t)
			oldID := uuid.New()
			card := &models.Card{
				ID: cardID, CardNumber: "123", Program: "keep", MerchantID: &oldID, MerchantName: "Old",
				Merchant: &models.Merchant{ID: oldID},
			}
			in := CardUpdateInput{MerchantID: ptr("")}
			if !remove {
				in.MerchantID = ptr(newMerchant.ID.String())
				u.merchants.On("GetMerchantByID", mock.Anything, newMerchant.ID).Return(newMerchant, nil)
			}
			u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(card, nil)
			u.repo.On("UpdateFields", mock.Anything, mock.MatchedBy(func(c *models.Card) bool {
				if c.Merchant != nil || c.Program != "keep" || c.CardNumber != "123" {
					return false
				}
				if remove {
					return c.MerchantID == nil && c.MerchantName == ""
				}
				return *c.MerchantID == newMerchant.ID && c.MerchantName == "New"
			}), []string{"merchant_id", "merchant_name"}).Return(nil)

			result, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, in)

			require.NoError(t, err)
			assert.Same(t, u.authz.perms, result.Permissions)
			assert.Nil(t, result.Duplicate)
		})
	}
}

func TestCardService_UpdateForUser_NewMerchantName(t *testing.T) {
	cardID := uuid.New()

	t.Run("existing merchant resolved by name", func(t *testing.T) {
		u := newCardUseCase(t)
		oldID := uuid.New()
		existing := &models.Merchant{ID: uuid.New(), Name: "Shop"}
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{
			ID: cardID, CardNumber: "123", MerchantID: &oldID, MerchantName: "Old", Merchant: &models.Merchant{ID: oldID},
		}, nil)
		u.merchants.On("GetMerchantByName", mock.Anything, "Shop").Return(existing, nil)
		u.repo.On("UpdateFields", mock.Anything, mock.MatchedBy(func(c *models.Card) bool {
			return c.Merchant == nil && *c.MerchantID == existing.ID && c.MerchantName == "Shop" && c.CardNumber == "123"
		}), []string{"merchant_id", "merchant_name"}).Return(nil)

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{NewMerchantName: ptr(" Shop ")})

		require.NoError(t, err)
	})

	t.Run("merchant ID wins", func(t *testing.T) {
		u := newCardUseCase(t)
		existing := &models.Merchant{ID: uuid.New(), Name: "Existing"}
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1"}, nil)
		u.merchants.On("GetMerchantByID", mock.Anything, existing.ID).Return(existing, nil)
		u.repo.On("UpdateFields", mock.Anything, mock.MatchedBy(func(c *models.Card) bool {
			return *c.MerchantID == existing.ID
		}), []string{"merchant_id", "merchant_name"}).Return(nil)

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID,
			CardUpdateInput{MerchantID: ptr(existing.ID.String()), NewMerchantName: ptr("Shop")})

		require.NoError(t, err)
	})

	t.Run("blank name keeps merchant", func(t *testing.T) {
		u := newCardUseCase(t) // nothing to write: UpdateFields is not expected
		oldID := uuid.New()
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1", MerchantID: &oldID, MerchantName: "Old"}, nil)

		result, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{NewMerchantName: ptr("  ")})

		require.NoError(t, err)
		assert.Equal(t, oldID, *result.Card.MerchantID)
	})

	t.Run("name too long", func(t *testing.T) {
		u := newCardUseCase(t)

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID,
			CardUpdateInput{NewMerchantName: ptr(strings.Repeat("x", 6000))})

		var verr *ValidationError
		require.ErrorAs(t, err, &verr)
		assert.Equal(t, "field_too_long", verr.Code)
	})

	t.Run("unknown name is not created", func(t *testing.T) {
		u := newCardUseCase(t) // GetOrCreateByName and Update are not expected
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1"}, nil)
		u.merchants.On("GetMerchantByName", mock.Anything, "Nowhere").
			Return(nil, fmt.Errorf("get merchant by name: %w", gorm.ErrRecordNotFound))

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{NewMerchantName: ptr("Nowhere")})

		var verr *ValidationError
		require.ErrorAs(t, err, &verr)
		assert.Equal(t, "invalid_merchant", verr.Code)
		assert.ErrorIs(t, err, ErrMerchantNotFound)
	})

	t.Run("lookup fails", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1"}, nil)
		u.merchants.On("GetMerchantByName", mock.Anything, "Shop").Return(nil, errors.New("boom"))

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{NewMerchantName: ptr("Shop")})

		var serr *ServerError
		require.ErrorAs(t, err, &serr)
		assert.Equal(t, "Failed to load merchant", serr.Message)
	})
}

// Only the requested columns are written, so a concurrent edit of another
// field (notes in the browser while an agent sets the status) survives.
func TestCardService_UpdateForUser_WritesOnlyRequestedColumns(t *testing.T) {
	u := newCardUseCase(t)
	cardID := uuid.New()
	u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1", Notes: "n"}, nil)
	u.repo.On("UpdateFields", mock.Anything, mock.MatchedBy(func(c *models.Card) bool {
		return c.Status == "inactive" && c.Program == "p"
	}), []string{"program", "status"}).Return(nil)

	_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID,
		CardUpdateInput{Program: ptr("p"), Status: ptr("inactive")})

	require.NoError(t, err)
}

func TestCardService_UpdateForUser_DuplicateIsAdvisory(t *testing.T) {
	u := newCardUseCase(t)
	cardID := uuid.New()
	twin := &models.Card{ID: uuid.New(), CardNumber: "999"}
	u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "123"}, nil)
	u.repo.On("FindByCardNumber", mock.Anything, "999", u.userID).Return(twin, nil)
	u.repo.On("UpdateFields", mock.Anything, mock.Anything, []string{"card_number"}).Return(nil)

	result, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{CardNumber: ptr("999")})

	require.NoError(t, err)
	assert.Same(t, twin, result.Duplicate)
	assert.Equal(t, "999", result.Card.CardNumber)
}

func TestCardService_UpdateForUser_ServerErrors(t *testing.T) {
	cardID := uuid.New()

	t.Run("update", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1"}, nil)
		u.repo.On("UpdateFields", mock.Anything, mock.Anything, []string{"program"}).Return(errors.New("boom"))

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{Program: ptr("p")})

		var serr *ServerError
		require.ErrorAs(t, err, &serr)
		assert.Equal(t, "Failed to update card", serr.Message)
	})

	t.Run("reload", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(&models.Card{ID: cardID, CardNumber: "1"}, nil).Once()
		u.repo.On("GetByID", mock.Anything, cardID, mock.Anything).Return(nil, errors.New("boom")).Once()

		_, err := u.svc.UpdateForUser(context.Background(), u.userID, cardID, CardUpdateInput{})

		var serr *ServerError
		require.ErrorAs(t, err, &serr)
		assert.Equal(t, "Card updated but failed to reload", serr.Message)
	})
}

func TestCardService_ListForUser(t *testing.T) {
	t.Run("all", func(t *testing.T) {
		u := newCardUseCase(t)
		u.repo.On("GetByUserID", mock.Anything, u.userID).Return([]models.Card{{}}, nil)
		u.repo.On("GetSharedWithUser", mock.Anything, u.userID).Return([]models.Card{{}}, nil)

		result, err := u.svc.ListForUser(context.Background(), u.userID, 0, 0)

		require.NoError(t, err)
		assert.Len(t, result.Items, 2)
		assert.Equal(t, int64(2), result.Total)
	})

	t.Run("paginated", func(t *testing.T) {
		u := newCardUseCase(t)
		page := &repository.PaginatedResult[models.Card]{Total: 7}
		u.repo.On("GetAllForUserPaginated", mock.Anything, u.userID, repository.PaginationParams{Page: 2, PerPage: 5}).Return(page, nil)

		result, err := u.svc.ListForUser(context.Background(), u.userID, 2, 5)

		require.NoError(t, err)
		assert.Same(t, page, result)
	})
}

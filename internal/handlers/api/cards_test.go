package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"savvy/internal/mocks"
	"savvy/internal/models"
	"savvy/internal/services"
)

// ==================== Helper Functions ====================

func setupCardsTest() (*CardsHandler, *mocks.MockCardServiceInterface, *mocks.MockAuthzServiceInterface, *mocks.MockMerchantServiceInterface, *mocks.MockUserServiceInterface, *mocks.MockFavoriteServiceInterface, *mocks.MockShareServiceInterface, *mocks.MockTransferServiceInterface, *mocks.MockAdminServiceInterface) {
	mockCardService := new(mocks.MockCardServiceInterface)
	mockAuthzService := new(mocks.MockAuthzServiceInterface)
	mockMerchantService := new(mocks.MockMerchantServiceInterface)
	mockUserService := new(mocks.MockUserServiceInterface)
	mockFavoriteService := new(mocks.MockFavoriteServiceInterface)
	mockShareService := new(mocks.MockShareServiceInterface)
	mockTransferService := new(mocks.MockTransferServiceInterface)
	mockAdminService := new(mocks.MockAdminServiceInterface)

	handler := NewCardsHandler(
		mockCardService,
		mockAuthzService,
		mockMerchantService,
		mockUserService,
		mockFavoriteService,
		mockShareService,
		mockTransferService,
		mockAdminService,
	)

	return handler, mockCardService, mockAuthzService, mockMerchantService, mockUserService, mockFavoriteService, mockShareService, mockTransferService, mockAdminService
}

func createTestContext(method, path string, body string) (*echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	return c, rec
}

func createTestUser() *models.User {
	userID := uuid.New()
	return &models.User{
		ID:        userID,
		Email:     "test@example.com",
		FirstName: "Test",
		LastName:  "User",
		Role:      "user",
	}
}

func createTestCard() *models.Card {
	cardID := uuid.New()
	userID := uuid.New()
	merchantID := uuid.New()
	return &models.Card{
		ID:           cardID,
		UserID:       &userID,
		MerchantID:   &merchantID,
		MerchantName: "Test Merchant",
		CardNumber:   "1234567890",
		BarcodeType:  "CODE128",
		Status:       "active",
	}
}

// ==================== List Tests ====================

func TestCardsHandler_List_Success(t *testing.T) {
	handler, mockCardService, _, _, _, mockFavoriteService, mockShareService, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards", "")
	user := createTestUser()
	c.Set("current_user", user)

	cards := []models.Card{*createTestCard()}
	mockCardService.On("GetUserCards", mock.Anything, user.ID).Return(cards, nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", cards[0].ID).Return(false, nil)
	mockShareService.On("GetCardShareCounts", mock.Anything, mock.Anything).Return(map[uuid.UUID]int64{}, nil)

	err := handler.List(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	var response CardListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.Len(t, response.Cards, 1)
	mockCardService.AssertExpectations(t)
	mockFavoriteService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_List_ServiceError(t *testing.T) {
	handler, mockCardService, _, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards", "")
	user := createTestUser()
	c.Set("current_user", user)

	mockCardService.On("GetUserCards", mock.Anything, user.ID).Return([]models.Card(nil), errors.New("database error"))

	err := handler.List(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	mockCardService.AssertExpectations(t)
}

// ==================== Show Tests ====================

func TestCardsHandler_Show_Success(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, mockFavoriteService, mockShareService, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards/:id", "")
	user := createTestUser()
	card := createTestCard()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: card.ID.String()}})

	perms := &services.ResourcePermissions{
		CanView:   true,
		CanEdit:   true,
		CanDelete: true,
		IsOwner:   true,
	}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, card.ID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, card.ID).Return(card, nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", card.ID).Return(false, nil)
	mockShareService.On("GetCardShares", mock.Anything, card.ID).Return([]models.CardShare{}, nil)

	err := handler.Show(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	var response CardDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.Equal(t, card.ID.String(), response.Card.ID)
	assert.True(t, response.Permissions.IsOwner)
	mockAuthzService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
	mockFavoriteService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_Show_InvalidID(t *testing.T) {
	handler, _, _, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards/:id", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: "invalid-uuid"}})

	err := handler.Show(c)

	// parseResourceID writes JSON response AND returns error
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardsHandler_Show_Forbidden(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards/:id", "")
	user := createTestUser()
	cardID := uuid.New()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return((*services.ResourcePermissions)(nil), errors.New("forbidden"))

	err := handler.Show(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

func TestCardsHandler_Show_NotFound(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodGet, "/api/v1/cards/:id", "")
	user := createTestUser()
	cardID := uuid.New()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanView: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, cardID).Return((*models.Card)(nil), errors.New("not found"))

	err := handler.Show(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

// ==================== Create Tests ====================

func TestCardsHandler_Create_Success(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	body := `{"merchant_id":"` + merchantID.String() + `","card_number":"1234567890","barcode_type":"CODE128"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	merchant := &models.Merchant{ID: merchantID, Name: "Test Merchant"}
	mockMerchantService.On("GetMerchantByID", mock.Anything, merchantID).Return(merchant, nil)
	mockCardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
	mockCardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("CreateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(nil)
	mockCardService.On("GetCard", mock.Anything, mock.AnythingOfType("uuid.UUID")).Return(createTestCard(), nil)

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Create_RaceDuplicateKey_Returns409(t *testing.T) {
	handler, cardService, _, merchantService, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	user := createTestUser()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", `{"merchant_id":"`+merchantID.String()+`","card_number":"1234567890"}`)
	c.Set("current_user", user)
	merchantService.On("GetMerchantByID", mock.Anything, merchantID).Return(&models.Merchant{ID: merchantID, Name: "Test Merchant"}, nil)
	existing := &models.Card{ID: uuid.New(), CardNumber: "1234567890", MerchantName: "Test Merchant"}
	cardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil).Once()
	cardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return(existing, nil).Once()
	cardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
	cardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return((*models.Card)(nil), nil)
	cardService.On("CreateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(errors.New("duplicate key value violates unique constraint (SQLSTATE 23505)"))

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assertErrorCode(t, rec, "duplicate_barcode")
	cardService.AssertExpectations(t)
}

func TestCardsHandler_Create_LostAndBlockedStatus(t *testing.T) {
	for _, status := range []string{"lost", "blocked"} {
		t.Run(status, func(t *testing.T) {
			handler, cardService, _, merchantService, _, _, _, _, _ := setupCardsTest()
			merchantID := uuid.New()
			body := `{"merchant_id":"` + merchantID.String() + `","card_number":"1234567890","status":"` + status + `"}`
			c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
			user := createTestUser()
			c.Set("current_user", user)

			merchantService.On("GetMerchantByID", mock.Anything, merchantID).Return(&models.Merchant{ID: merchantID, Name: "Test Merchant"}, nil)
			cardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
			cardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return((*models.Card)(nil), nil)
			cardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
			cardService.On("CreateCard", mock.Anything, mock.MatchedBy(func(card *models.Card) bool {
				return card.Status == status
			})).Return(nil)
			createdCard := createTestCard()
			createdCard.Status = status
			cardService.On("GetCard", mock.Anything, mock.AnythingOfType("uuid.UUID")).Return(createdCard, nil)

			err := handler.Create(c)

			assert.NoError(t, err)
			assert.Equal(t, http.StatusCreated, rec.Code)
			var response CardDetailResponse
			assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
			assert.Equal(t, status, response.Card.Status)
			merchantService.AssertExpectations(t)
			cardService.AssertExpectations(t)
		})
	}
}

func TestCardsHandler_Create_InvalidRequest(t *testing.T) {
	handler, _, _, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", "invalid-json")
	user := createTestUser()
	c.Set("current_user", user)

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardsHandler_Create_MissingCardNumber(t *testing.T) {
	handler, _, _, _, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	body := `{"merchant_id":"` + merchantID.String() + `"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardsHandler_Create_WithNewMerchant(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	body := `{"new_merchant_name":"New Merchant","card_number":"1234567890"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	mockMerchantService.On("GetOrCreateByName", mock.Anything, mock.AnythingOfType("string")).Return(&models.Merchant{ID: uuid.New(), Name: "New Merchant"}, nil)
	mockCardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
	mockCardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("CreateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(nil)
	mockCardService.On("GetCard", mock.Anything, mock.AnythingOfType("uuid.UUID")).Return(createTestCard(), nil)

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Create_MissingMerchant(t *testing.T) {
	handler, mockCardService, _, _, _, _, _, _, _ := setupCardsTest()
	body := `{"card_number":"1234567890"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assertErrorCode(t, rec, "missing_merchant")
	mockCardService.AssertNotCalled(t, "CheckDuplicate", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	mockCardService.AssertNotCalled(t, "CreateCard", mock.Anything, mock.Anything)
}

func TestCardsHandler_Create_EmptyMerchantIDWithNewName(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	body := `{"merchant_id":"","new_merchant_name":"New Merchant","card_number":"1234567890"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	mockMerchantService.On("GetOrCreateByName", mock.Anything, mock.AnythingOfType("string")).Return(&models.Merchant{ID: uuid.New(), Name: "New Merchant"}, nil)
	mockCardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
	mockCardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("CreateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(nil)
	mockCardService.On("GetCard", mock.Anything, mock.AnythingOfType("uuid.UUID")).Return(createTestCard(), nil)

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Create_InvalidMerchantID(t *testing.T) {
	handler, mockCardService, _, _, _, _, _, _, _ := setupCardsTest()
	body := `{"merchant_id":"invalid-uuid","card_number":"1234567890"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assertErrorCode(t, rec, "invalid_merchant_id")
	mockCardService.AssertNotCalled(t, "CheckDuplicate", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	mockCardService.AssertNotCalled(t, "CreateCard", mock.Anything, mock.Anything)
}

func TestCardsHandler_Create_DuplicateDoesNotCreateMerchant(t *testing.T) {
	for _, tc := range []struct {
		name            string
		deleted         bool
		emptyMerchantID bool
	}{
		{name: "active"},
		{name: "active with empty merchant id", emptyMerchantID: true},
		{name: "soft-deleted", deleted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, cardService, _, merchantService, _, _, _, _, _ := setupCardsTest()
			body := `{"new_merchant_name":"New Merchant","card_number":"1234567890"}`
			if tc.emptyMerchantID {
				body = `{"merchant_id":"","new_merchant_name":"New Merchant","card_number":"1234567890"}`
			}
			c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
			user := createTestUser()
			c.Set("current_user", user)

			duplicate := createTestCard()
			duplicate.UserID = &user.ID
			cardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return(func() *models.Card {
				if tc.deleted {
					return nil
				}
				return duplicate
			}(), nil)
			if tc.deleted {
				cardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return(duplicate, nil)
			}

			assert.NoError(t, handler.Create(c))
			assert.Equal(t, http.StatusConflict, rec.Code)
			var response DuplicateErrorResponse
			assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
			assert.Equal(t, "duplicate_barcode", response.Error)
			if assert.NotNil(t, response.Duplicate) {
				assert.Equal(t, tc.deleted, response.Duplicate.Deleted)
			}
			merchantService.AssertNotCalled(t, "GetOrCreateByName", mock.Anything, mock.Anything)
			cardService.AssertNotCalled(t, "CheckSharedDuplicate", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
			cardService.AssertNotCalled(t, "CreateCard", mock.Anything, mock.Anything)
			cardService.AssertExpectations(t)
		})
	}
}

func TestCardsHandler_Create_ValidationBeforeServiceCalls(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		code string
	}{
		{"missing card number", `{"new_merchant_name":"New Merchant"}`, "missing_fields"},
		{"whitespace card number", `{"new_merchant_name":"New Merchant","card_number":"  "}`, "missing_fields"},
		{"whitespace merchant name", `{"new_merchant_name":"   ","card_number":"1234567890"}`, "missing_merchant"},
		{"notes too long", `{"new_merchant_name":"New Merchant","card_number":"1234567890","notes":"` + strings.Repeat("x", 100000) + `"}`, "field_too_long"},
		{"merchant name too long", `{"new_merchant_name":"` + strings.Repeat("x", 100000) + `","card_number":"1234567890"}`, "field_too_long"},
		{"invalid status and no merchant", `{"card_number":"1234567890","status":"bogus"}`, "missing_merchant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, cardService, _, merchantService, _, _, _, _, _ := setupCardsTest()
			c, rec := createTestContext(http.MethodPost, "/api/v1/cards", tc.body)
			c.Set("current_user", createTestUser())

			assert.Error(t, handler.Create(c))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assertErrorCode(t, rec, tc.code)
			// Any service call would panic on the unconfigured mocks; assert explicitly too.
			cardService.AssertNotCalled(t, "CheckDuplicate", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
			merchantService.AssertNotCalled(t, "GetOrCreateByName", mock.Anything, mock.Anything)
		})
	}
}

func TestCardsHandler_Create_MerchantNotFound(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	body := `{"merchant_id":"` + merchantID.String() + `","card_number":"1234567890"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	mockMerchantService.On("GetMerchantByID", mock.Anything, merchantID).Return((*models.Merchant)(nil), errors.New("not found"))

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assertErrorCode(t, rec, "invalid_merchant")
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertNotCalled(t, "CreateCard", mock.Anything, mock.Anything)
}

func TestCardsHandler_Create_InvalidStatus_DoesNotCreateMerchant(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	body := `{"new_merchant_name":"New Merchant","card_number":"1234567890","status":"bogus"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	c.Set("current_user", createTestUser())

	err := handler.Create(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assertErrorCode(t, rec, "invalid_status")
	mockMerchantService.AssertNotCalled(t, "GetOrCreateByName", mock.Anything, mock.Anything)
	mockCardService.AssertNotCalled(t, "CreateCard", mock.Anything, mock.Anything)
}

// ==================== Update Tests ====================

func TestCardsHandler_Update_Success(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, mockFavoriteService, mockShareService, _, _ := setupCardsTest()
	card := createTestCard()
	body := `{"card_number":"0987654321"}`
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: card.ID.String()}})

	perms := &services.ResourcePermissions{
		CanView:   true,
		CanEdit:   true,
		CanDelete: true,
		IsOwner:   true,
	}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, card.ID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, card.ID).Return(card, nil).Twice()
	mockCardService.On("CheckDuplicate", mock.Anything, "0987654321", user.ID, &card.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("UpdateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", card.ID).Return(false, nil)
	mockShareService.On("GetCardShares", mock.Anything, card.ID).Return([]models.CardShare{}, nil)

	err := handler.Update(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
	mockFavoriteService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_Update_ClearsOptionalFields(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, mockFavoriteService, mockShareService, _, _ := setupCardsTest()
	card := createTestCard()
	card.Merchant = &models.Merchant{ID: *card.MerchantID, Name: card.MerchantName}
	card.Program = "Gold"
	card.Notes = "old notes"
	body := `{"merchant_id":"","program":"","notes":""}`
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: card.ID.String()}})

	perms := &services.ResourcePermissions{CanView: true, CanEdit: true, CanDelete: true, IsOwner: true}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, card.ID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, card.ID).Return(card, nil).Twice()
	// The preloaded relation must be dropped, otherwise GORM restores MerchantID on Save().
	mockCardService.On("UpdateCard", mock.Anything, mock.MatchedBy(func(updated *models.Card) bool {
		return updated.MerchantID == nil && updated.Merchant == nil && updated.MerchantName == "" &&
			updated.Program == "" && updated.Notes == ""
	})).Return(nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", card.ID).Return(false, nil)
	mockShareService.On("GetCardShares", mock.Anything, card.ID).Return([]models.CardShare{}, nil)

	err := handler.Update(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Update_LostAndBlockedStatus(t *testing.T) {
	for _, status := range []string{"lost", "blocked"} {
		t.Run(status, func(t *testing.T) {
			handler, cardService, authzService, _, _, favoriteService, shareService, _, _ := setupCardsTest()
			card := createTestCard()
			c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", `{"status":"`+status+`"}`)
			user := createTestUser()
			c.Set("current_user", user)
			c.SetPathValues(echo.PathValues{{Name: "id", Value: card.ID.String()}})

			authzService.On("CheckCardAccess", mock.Anything, user.ID, card.ID).Return(&services.ResourcePermissions{CanView: true, CanEdit: true, IsOwner: true}, nil)
			cardService.On("GetCard", mock.Anything, card.ID).Return(card, nil).Twice()
			cardService.On("UpdateCard", mock.Anything, mock.MatchedBy(func(updated *models.Card) bool {
				return updated.Status == status
			})).Return(nil)
			favoriteService.On("IsFavorite", mock.Anything, user.ID, "card", card.ID).Return(false, nil)
			shareService.On("GetCardShares", mock.Anything, card.ID).Return([]models.CardShare{}, nil)

			err := handler.Update(c)

			assert.NoError(t, err)
			assert.Equal(t, http.StatusOK, rec.Code)
			cardService.AssertExpectations(t)
		})
	}
}

func TestCardsHandler_Update_InvalidMerchantID_DoesNotUpdate(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	card := createTestCard()
	body := `{"merchant_id":"not-a-uuid"}`
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: card.ID.String()}})

	perms := &services.ResourcePermissions{CanView: true, CanEdit: true, IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, card.ID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, card.ID).Return(card, nil)

	err := handler.Update(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assertErrorCode(t, rec, "invalid_merchant_id")
	mockCardService.AssertNotCalled(t, "UpdateCard", mock.Anything, mock.Anything)
}

func TestCardsHandler_Update_InvalidID(t *testing.T) {
	handler, _, _, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", `{}`)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: "invalid-uuid"}})

	err := handler.Update(c)

	// parseResourceID writes JSON response AND returns error
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardsHandler_Update_Forbidden(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", `{}`)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanView: true, CanEdit: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.Update(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

func TestCardsHandler_Update_InvalidRequest(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", "invalid-json")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanEdit: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.Update(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

func TestCardsHandler_Update_NotFound(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPut, "/api/v1/cards/:id", `{}`)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanEdit: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockCardService.On("GetCard", mock.Anything, cardID).Return((*models.Card)(nil), errors.New("not found"))

	err := handler.Update(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

// ==================== Delete Tests ====================

func TestCardsHandler_Delete_Success(t *testing.T) {
	handler, mockCardService, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{
		CanView:   true,
		CanDelete: true,
	}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockCardService.On("DeleteCard", mock.Anything, cardID).Return(nil)

	err := handler.Delete(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Delete_Forbidden(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanView: true, CanDelete: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.Delete(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

// ==================== ToggleFavorite Tests ====================

func TestCardsHandler_ToggleFavorite_Success(t *testing.T) {
	handler, _, mockAuthzService, _, _, mockFavoriteService, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/favorite", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{CanView: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockFavoriteService.On("ToggleFavorite", mock.Anything, user.ID, "card", cardID).Return(nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", cardID).Return(true, nil)

	err := handler.ToggleFavorite(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	var response map[string]bool
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.True(t, response["is_favorite"])
	mockAuthzService.AssertExpectations(t)
	mockFavoriteService.AssertExpectations(t)
}

func TestCardsHandler_ToggleFavorite_Forbidden(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/favorite", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return((*services.ResourcePermissions)(nil), errors.New("forbidden"))

	err := handler.ToggleFavorite(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

// ==================== CreateShare Tests ====================

func TestCardsHandler_CreateShare_Success(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedUserID := uuid.New()
	body := `{"emails":["shared@example.com"],"can_edit":true,"can_delete":false}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/share", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	sharedUser := &models.User{ID: sharedUserID, Email: "shared@example.com"}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "shared@example.com").Return(sharedUser, nil)
	mockShareService.On("CreateCardShare", mock.Anything, mock.Anything, cardID, sharedUserID, true, false).Return(nil)
	mockShareService.On("GetCardShares", mock.Anything, cardID).Return([]models.CardShare{}, nil)

	err := handler.CreateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)
	var resp ShareCreateResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	assert.Equal(t, 1, resp.SuccessCount)
	assert.Empty(t, resp.Failed)
	mockAuthzService.AssertExpectations(t)
	mockUserService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_CreateShare_NotOwner(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	body := `{"email":"shared@example.com"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/share", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.CreateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

func TestCardsHandler_CreateShare_UserNotFound(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	body := `{"emails":["notfound@example.com"]}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/share", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "notfound@example.com").Return((*models.User)(nil), errors.New("not found"))
	mockShareService.On("GetCardShares", mock.Anything, cardID).Return([]models.CardShare{}, nil)

	err := handler.CreateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	var resp ShareCreateResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	assert.Equal(t, 0, resp.SuccessCount)
	assert.Len(t, resp.Failed, 1)
	assert.Equal(t, "notfound@example.com", resp.Failed[0].ID)
	mockAuthzService.AssertExpectations(t)
	mockUserService.AssertExpectations(t)
}

func TestCardsHandler_CreateShare_SelfShare(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	body := `{"emails":["test@example.com"]}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/share", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "test@example.com").Return(user, nil)
	mockShareService.On("GetCardShares", mock.Anything, cardID).Return([]models.CardShare{}, nil)

	err := handler.CreateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	var resp ShareCreateResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	assert.Equal(t, 0, resp.SuccessCount)
	assert.Len(t, resp.Failed, 1)
	mockAuthzService.AssertExpectations(t)
	mockUserService.AssertExpectations(t)
}

// ==================== UpdateShare Tests ====================

func TestCardsHandler_UpdateShare_Success(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, mockShareService, _, mockAdminService := setupCardsTest()
	cardID := uuid.New()
	sharedWithID := uuid.New()
	body := `{"can_edit":true,"can_delete":true}`
	c, rec := createTestContext(http.MethodPatch, "/api/v1/cards/:id/share/:sharedWithID", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}, {Name: "sharedWithID", Value: sharedWithID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockShareService.On("UpdateCardShare", mock.Anything, mock.Anything, cardID, sharedWithID, true, true).Return(nil)
	mockShareService.On("GetCardShares", mock.Anything, cardID).Return([]models.CardShare{}, nil)
	mockAdminService.On("CreateAuditLog", mock.Anything, mock.AnythingOfType("*models.AuditLog")).Return(nil)

	err := handler.UpdateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
	mockAdminService.AssertExpectations(t)
}

func TestCardsHandler_UpdateShare_NotOwner(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedWithID := uuid.New()
	c, rec := createTestContext(http.MethodPatch, "/api/v1/cards/:id/share/:sharedWithID", `{}`)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}, {Name: "sharedWithID", Value: sharedWithID.String()}})

	perms := &services.ResourcePermissions{IsOwner: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.UpdateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

// ==================== DeleteShare Tests ====================

func TestCardsHandler_DeleteShare_Success(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedWithID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id/share/:sharedWithID", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}, {Name: "sharedWithID", Value: sharedWithID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockShareService.On("DeleteCardShare", mock.Anything, mock.Anything, cardID, sharedWithID).Return(nil)

	err := handler.DeleteShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_DeleteShare_NotOwner(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedWithID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id/share/:sharedWithID", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}, {Name: "sharedWithID", Value: sharedWithID.String()}})

	perms := &services.ResourcePermissions{IsOwner: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.DeleteShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

// ==================== DeleteAllShares Tests ====================

func TestCardsHandler_DeleteAllShares_Success(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id/shares", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockShareService.On("DeleteAllCardShares", mock.Anything, mock.Anything, cardID).Return(nil)

	err := handler.DeleteAllShares(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockShareService.AssertExpectations(t)
}

func TestCardsHandler_DeleteAllShares_NotOwner(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodDelete, "/api/v1/cards/:id/shares", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.DeleteAllShares(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockShareService.AssertNotCalled(t, "DeleteAllCardShares", mock.Anything, mock.Anything, cardID)
}

// ==================== Transfer Tests ====================

func TestCardsHandler_Transfer_Success(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, _, mockTransferService, _ := setupCardsTest()
	cardID := uuid.New()
	newOwnerID := uuid.New()
	body := `{"new_owner_email":"newowner@example.com"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/transfer", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	newOwner := &models.User{ID: newOwnerID, Email: "newowner@example.com"}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "newowner@example.com").Return(newOwner, nil)
	mockTransferService.On("TransferCardOwnership", mock.Anything, cardID, newOwnerID, user.ID).Return(nil)

	err := handler.Transfer(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockUserService.AssertExpectations(t)
	mockTransferService.AssertExpectations(t)
}

func TestCardsHandler_Transfer_NotOwner(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/transfer", `{"new_owner_email":"test@example.com"}`)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: false}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)

	err := handler.Transfer(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	mockAuthzService.AssertExpectations(t)
}

func TestCardsHandler_Transfer_SelfTransfer(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	body := `{"new_owner_email":"test@example.com"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/transfer", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "test@example.com").Return(user, nil)

	err := handler.Transfer(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	mockAuthzService.AssertExpectations(t)
	mockUserService.AssertExpectations(t)
}

// ==================== Error Message Sanitization Tests ====================

func TestCardsHandler_CreateShare_ServiceError_NoLeakedDetails(t *testing.T) {
	handler, _, mockAuthzService, _, mockUserService, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedUserID := uuid.New()
	body := `{"emails":["shared@example.com"],"can_edit":true,"can_delete":false}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/share", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	sharedUser := &models.User{ID: sharedUserID, Email: "shared@example.com"}

	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	mockUserService.On("GetUserByEmail", mock.Anything, "shared@example.com").Return(sharedUser, nil)
	// Simulate a GORM error with internal DB details
	mockShareService.On("CreateCardShare", mock.Anything, mock.Anything, cardID, sharedUserID, true, false).
		Return(errors.New("ERROR: duplicate key value violates unique constraint \"card_shares_pkey\" (SQLSTATE 23505)"))
	mockShareService.On("GetCardShares", mock.Anything, cardID).Return([]models.CardShare{}, nil)

	err := handler.CreateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	// Failed entries carry a generic reason, never the raw DB error.
	body2 := rec.Body.String()
	assert.NotContains(t, body2, "duplicate key")
	assert.NotContains(t, body2, "card_shares_pkey")
	assert.NotContains(t, body2, "SQLSTATE")
	var resp ShareCreateResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	assert.Equal(t, 0, resp.SuccessCount)
	assert.Len(t, resp.Failed, 1)
	assert.Equal(t, "share failed", resp.Failed[0].Error)
	mockShareService.AssertExpectations(t)
}

// ==================== Restore Tests ====================

func TestCardsHandler_Create_DeletedDuplicate_Returns409WithDeletedFlag(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	body := `{"merchant_id":"` + merchantID.String() + `","card_number":"1234567890","barcode_type":"CODE128"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	deletedCard := &models.Card{
		ID:           uuid.New(),
		UserID:       &user.ID,
		MerchantName: "Test Merchant",
		CardNumber:   "1234567890",
		BarcodeType:  "CODE128",
		Status:       "active",
	}

	merchant := &models.Merchant{ID: merchantID, Name: "Test Merchant"}
	mockMerchantService.On("GetMerchantByID", mock.Anything, merchantID).Return(merchant, nil)
	// No active duplicate
	mockCardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
	// Soft-deleted duplicate found — this check runs before the shared-duplicate
	// advisory and short-circuits, so CheckSharedDuplicate is never reached.
	mockCardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return(deletedCard, nil)

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusConflict, rec.Code)

	var response DuplicateErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.Equal(t, "duplicate_barcode", response.Error)
	assert.NotNil(t, response.Duplicate)
	assert.True(t, response.Duplicate.Deleted, "expected duplicate.deleted == true")
	assert.Equal(t, deletedCard.ID.String(), response.Duplicate.ExistingID)
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Create_SharedDuplicate_Returns201WithAdvisoryWarning(t *testing.T) {
	handler, mockCardService, _, mockMerchantService, _, _, _, _, _ := setupCardsTest()
	merchantID := uuid.New()
	body := `{"merchant_id":"` + merchantID.String() + `","card_number":"1234567890","barcode_type":"CODE128"}`
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards", body)
	user := createTestUser()
	c.Set("current_user", user)

	ownerID := uuid.New()
	sharedCard := &models.Card{
		ID:           uuid.New(),
		UserID:       &ownerID,
		MerchantName: "Test Merchant",
		CardNumber:   "1234567890",
		User:         &models.User{ID: ownerID, Email: "owner@example.com", FirstName: "Owner", LastName: "Person"},
	}

	merchant := &models.Merchant{ID: merchantID, Name: "Test Merchant"}
	mockMerchantService.On("GetMerchantByID", mock.Anything, merchantID).Return(merchant, nil)
	// No owned or deleted duplicate, but a shared one exists — creation proceeds and
	// the warning is attached as advisory (family cards are intentionally allowed).
	mockCardService.On("CheckDuplicate", mock.Anything, "1234567890", user.ID, (*uuid.UUID)(nil)).Return((*models.Card)(nil), nil)
	mockCardService.On("FindDeletedDuplicate", mock.Anything, "1234567890", user.ID).Return((*models.Card)(nil), nil)
	mockCardService.On("CheckSharedDuplicate", mock.Anything, "1234567890", mock.Anything, user.ID).Return(sharedCard, nil)
	mockCardService.On("CreateCard", mock.Anything, mock.AnythingOfType("*models.Card")).Return(nil)
	mockCardService.On("GetCard", mock.Anything, mock.AnythingOfType("uuid.UUID")).Return(createTestCard(), nil)

	err := handler.Create(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusCreated, rec.Code)

	var response CardDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.NotNil(t, response.DuplicateWarning)
	assert.True(t, response.DuplicateWarning.IsShared, "expected duplicate.is_shared == true")
	assert.Equal(t, sharedCard.ID.String(), response.DuplicateWarning.ExistingID)
	assert.NotNil(t, response.DuplicateWarning.SharedBy)
	assert.Equal(t, "owner@example.com", response.DuplicateWarning.SharedBy.Email)
	mockMerchantService.AssertExpectations(t)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Restore_Success(t *testing.T) {
	handler, mockCardService, _, _, _, mockFavoriteService, _, _, _ := setupCardsTest()
	restoredCard := createTestCard()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/restore", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: restoredCard.ID.String()}})

	mockCardService.On("RestoreCard", mock.Anything, restoredCard.ID, user.ID).Return(restoredCard, nil)
	mockFavoriteService.On("IsFavorite", mock.Anything, user.ID, "card", restoredCard.ID).Return(false, nil)

	err := handler.Restore(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusOK, rec.Code)

	var response CardDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.Equal(t, restoredCard.ID.String(), response.Card.ID)
	mockCardService.AssertExpectations(t)
	mockFavoriteService.AssertExpectations(t)
}

func TestCardsHandler_Restore_NotFound(t *testing.T) {
	handler, mockCardService, _, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/restore", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	mockCardService.On("RestoreCard", mock.Anything, cardID, user.ID).Return((*models.Card)(nil), nil)

	err := handler.Restore(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_Restore_InvalidID(t *testing.T) {
	handler, _, _, _, _, _, _, _, _ := setupCardsTest()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/restore", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: "invalid-uuid"}})

	err := handler.Restore(c)

	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestCardsHandler_Restore_ServiceError(t *testing.T) {
	handler, mockCardService, _, _, _, _, _, _, _ := setupCardsTest()
	cardID := uuid.New()
	c, rec := createTestContext(http.MethodPost, "/api/v1/cards/:id/restore", "")
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}})

	mockCardService.On("RestoreCard", mock.Anything, cardID, user.ID).Return((*models.Card)(nil), errors.New("db error"))

	err := handler.Restore(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	mockCardService.AssertExpectations(t)
}

func TestCardsHandler_UpdateShare_ServiceError_NoLeakedDetails(t *testing.T) {
	handler, _, mockAuthzService, _, _, _, mockShareService, _, _ := setupCardsTest()
	cardID := uuid.New()
	sharedWithID := uuid.New()
	body := `{"can_edit":true,"can_delete":false}`
	c, rec := createTestContext(http.MethodPatch, "/api/v1/cards/:id/share/:sharedWithID", body)
	user := createTestUser()
	c.Set("current_user", user)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: cardID.String()}, {Name: "sharedWithID", Value: sharedWithID.String()}})

	perms := &services.ResourcePermissions{IsOwner: true}
	mockAuthzService.On("CheckCardAccess", mock.Anything, user.ID, cardID).Return(perms, nil)
	// Simulate a GORM error with table/column details
	mockShareService.On("UpdateCardShare", mock.Anything, mock.Anything, cardID, sharedWithID, true, false).
		Return(errors.New("record not found: SELECT * FROM \"card_shares\" WHERE card_id = $1 AND shared_with_id = $2"))

	err := handler.UpdateShare(c)

	assert.NoError(t, err)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	var response ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	assert.Equal(t, "server_error", response.Error)
	assert.Equal(t, "Failed to update share permissions", response.Message)
	assert.NotContains(t, response.Message, "card_shares")
	assert.NotContains(t, response.Message, "SELECT")
	mockShareService.AssertExpectations(t)
}

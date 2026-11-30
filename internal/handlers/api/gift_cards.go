// Package api contains JSON API handlers for gift cards.
package api

//
//nolint:revive // "api" is a meaningful package name for API handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"savvy/internal/audit"
	"savvy/internal/database"
	"savvy/internal/models"
	"savvy/internal/services"
	"savvy/internal/validation"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// GiftCardsHandler handles gift card API endpoints.
type GiftCardsHandler struct {
	giftCardService services.GiftCardServiceInterface
	authzService    services.AuthzServiceInterface
	merchantService services.MerchantServiceInterface
	userService     services.UserServiceInterface
	favoriteService services.FavoriteServiceInterface
	shareService    services.ShareServiceInterface
	transferService services.TransferServiceInterface
}

// NewGiftCardsHandler creates a new gift cards API handler.
func NewGiftCardsHandler(
	giftCardService services.GiftCardServiceInterface,
	authzService services.AuthzServiceInterface,
	merchantService services.MerchantServiceInterface,
	userService services.UserServiceInterface,
	favoriteService services.FavoriteServiceInterface,
	shareService services.ShareServiceInterface,
	transferService services.TransferServiceInterface,
) *GiftCardsHandler {
	return &GiftCardsHandler{
		giftCardService: giftCardService,
		authzService:    authzService,
		merchantService: merchantService,
		userService:     userService,
		favoriteService: favoriteService,
		shareService:    shareService,
		transferService: transferService,
	}
}

// List returns all gift cards (owned + shared)
// GET /api/v1/gift-cards
// Optional query params: ?page=1&per_page=25 for pagination
func (h *GiftCardsHandler) List(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	page, perPage, isPaginated := parsePaginationParams(c)

	if isPaginated {
		result, err := h.giftCardService.GetUserGiftCardsPaginated(c.Request().Context(), user.ID, page, perPage)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, ErrorResponse{
				Error:   "server_error",
				Message: "Failed to load gift cards",
			})
		}

		giftCardIDs := make([]uuid.UUID, len(result.Items))
		for i, gc := range result.Items {
			giftCardIDs[i] = gc.ID
		}
		favoriteIDs := getFavoriteIDsForResources(c.Request().Context(), h.favoriteService, user.ID, "gift_card", giftCardIDs)
		shareCounts, _ := h.shareService.GetGiftCardShareCounts(c.Request().Context(), giftCardIDs)

		dtos := ToGiftCardDTOs(result.Items, favoriteIDs)
		for i := range dtos {
			dtos[i].SharedWithCount = int(shareCounts[result.Items[i].ID])
			perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, result.Items[i].ID)
			if err == nil {
				dtos[i].Permissions = &PermissionDTO{
					CanView:             perms.CanView,
					CanEdit:             perms.CanEdit,
					CanDelete:           perms.CanDelete,
					CanEditTransactions: perms.CanEditTransactions,
					IsOwner:             perms.IsOwner,
				}
			}
		}

		return c.JSON(http.StatusOK, GiftCardListResponse{
			GiftCards: dtos,
			Pagination: &PaginationMeta{
				Total:      result.Total,
				Page:       result.Page,
				PerPage:    result.PerPage,
				TotalPages: result.TotalPages,
			},
		})
	}

	// Non-paginated: return all (backward-compatible)
	giftCards, err := h.giftCardService.GetUserGiftCards(c.Request().Context(), user.ID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to load gift cards",
		})
	}

	giftCardIDs := make([]uuid.UUID, len(giftCards))
	for i, giftCard := range giftCards {
		giftCardIDs[i] = giftCard.ID
	}
	favoriteIDs := getFavoriteIDsForResources(c.Request().Context(), h.favoriteService, user.ID, "gift_card", giftCardIDs)
	shareCounts, _ := h.shareService.GetGiftCardShareCounts(c.Request().Context(), giftCardIDs)

	dtos := ToGiftCardDTOs(giftCards, favoriteIDs)
	for i := range dtos {
		dtos[i].SharedWithCount = int(shareCounts[giftCards[i].ID])
		perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, giftCards[i].ID)
		if err == nil {
			dtos[i].Permissions = &PermissionDTO{
				CanView:             perms.CanView,
				CanEdit:             perms.CanEdit,
				CanDelete:           perms.CanDelete,
				CanEditTransactions: perms.CanEditTransactions,
				IsOwner:             perms.IsOwner,
			}
		}
	}

	return c.JSON(http.StatusOK, GiftCardListResponse{
		GiftCards: dtos,
	})
}

// Show returns a single gift card with permissions and transactions
// GET /api/v1/gift-cards/:id
func (h *GiftCardsHandler) Show(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	giftCardID, err := parseResourceID(c, "gift card")
	if err != nil {
		return err
	}

	// Check authorization
	perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, giftCardID)
	if err != nil {
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "You don't have access to this gift card",
		})
	}

	giftCard, err := h.giftCardService.GetGiftCard(c.Request().Context(), giftCardID)
	if err != nil {
		return c.JSON(http.StatusNotFound, ErrorResponse{
			Error:   "not_found",
			Message: "Gift card not found",
		})
	}

	// Check if favorited
	isFavorite, err := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "gift_card", giftCardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to check favorite status", "resource_type", "gift_card", "resource_id", giftCardID, "error", err)
	}

	giftCardDTO := ToGiftCardDTO(giftCard, isFavorite)
	giftCardDTO.Permissions = &PermissionDTO{
		CanView:             perms.CanView,
		CanEdit:             perms.CanEdit,
		CanDelete:           perms.CanDelete,
		CanEditTransactions: perms.CanEditTransactions,
		IsOwner:             perms.IsOwner,
	}

	// Get transactions (if available - transactions are loaded separately via Preload)
	var transactions []GiftCardTransactionDTO
	if giftCard.Transactions != nil {
		transactions = ToTransactionDTOs(giftCard.Transactions)
	}

	// Get shares if owner
	var shares []ShareDTO
	if perms.IsOwner {
		giftCardShares, err := h.shareService.GetGiftCardShares(c.Request().Context(), giftCardID)
		if err != nil {
			slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "gift_card", "resource_id", giftCardID, "error", err)
		}
		shares = ToGiftCardShareDTOs(giftCardShares)
	}

	return c.JSON(http.StatusOK, GiftCardDetailResponse{
		GiftCard:     giftCardDTO,
		Permissions:  *giftCardDTO.Permissions,
		Transactions: transactions,
		Shares:       shares,
	})
}

// validateGiftCardCreate checks required fields, lengths, and merchant presence.
// A non-nil error means the error response has been sent; callers should return it directly.
func validateGiftCardCreate(c *echo.Context, req *GiftCardCreateRequest) error {
	// Validate required fields
	if req.CardNumber == "" || req.Currency == "" {
		return writeBadRequest(c, "missing_fields", "Card number and currency are required")
	}

	// Validate string lengths
	if err := validateStringLength(req.CardNumber, "card_number"); err != nil {
		return writeBadRequest(c, "field_too_long", err.Error())
	}
	if err := validateStringLengthPtr(req.PIN, "pin"); err != nil {
		return writeBadRequest(c, "field_too_long", err.Error())
	}
	if err := validateStringLengthPtr(req.Notes, "notes"); err != nil {
		return writeBadRequest(c, "field_too_long", err.Error())
	}
	if err := validateStringLengthPtr(req.NewMerchantName, "name"); err != nil {
		return writeBadRequest(c, "field_too_long", err.Error())
	}
	if req.MerchantID != nil {
		merchantID := strings.TrimSpace(*req.MerchantID)
		req.MerchantID = &merchantID
	}
	if req.NewMerchantName != nil {
		merchantName := strings.TrimSpace(*req.NewMerchantName)
		req.NewMerchantName = &merchantName
	}
	if err := validateMerchantPresence(c, req.MerchantID, req.NewMerchantName); err != nil {
		return err
	}

	return nil
}

// Create creates a new gift card
// POST /api/v1/gift-cards
func (h *GiftCardsHandler) Create(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	var req GiftCardCreateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "Invalid request body",
		})
	}

	if err := validateGiftCardCreate(c, &req); err != nil {
		return err
	}

	// Validate enum fields
	if err := validateEnum(c, req.Currency, validCurrencies, "currency"); err != nil {
		return err
	}

	// Validate initial balance bounds
	if err := validation.ValidateMonetaryAmount(req.InitialBalance, "initial_balance"); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_amount", Message: err.Error()})
	}

	// Parse expires_at if provided
	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		expTime, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return c.JSON(http.StatusBadRequest, ErrorResponse{
				Error:   "invalid_date",
				Message: "Invalid expires_at date format (use ISO 8601/RFC3339)",
			})
		}
		expiresAt = &expTime
	}

	barcodeType := stringOrDefault(req.BarcodeType, "CODE128")
	if err := validateEnum(c, barcodeType, validBarcodeTypes, "barcode_type"); err != nil {
		return err
	}
	// Resolve an existing merchant before duplicate checks to preserve merchant errors.
	// Only a new merchant must wait until the checks have passed.
	var merchantID *uuid.UUID
	var merchantName string
	if req.MerchantID != nil && *req.MerchantID != "" {
		var err error
		merchantID, merchantName, err = resolveMerchant(c, h.merchantService, req.MerchantID, req.NewMerchantName)
		if err != nil {
			return err
		}
	}

	// Check for duplicates — blocks creation to prevent DB unique constraint violation
	giftCardInfo := func(giftCard *models.GiftCard) duplicateInfo {
		return duplicateInfo{ID: giftCard.ID, MerchantName: giftCard.MerchantName, Number: giftCard.CardNumber}
	}
	activeLookup := adaptDuplicateLookup(func() (*models.GiftCard, error) {
		return h.giftCardService.CheckDuplicate(c.Request().Context(), req.CardNumber, user.ID, nil)
	}, giftCardInfo)

	// Soft-deleted twin owned by this user → offer restore instead of a hard failure
	deletedLookup := adaptDuplicateLookup(func() (*models.GiftCard, error) {
		return h.giftCardService.FindDeletedDuplicate(c.Request().Context(), req.CardNumber, user.ID)
	}, giftCardInfo)
	guard := duplicateGuard{
		ctx:            c.Request().Context(),
		active:         activeLookup,
		deleted:        deletedLookup,
		resource:       "gift card",
		activeMessage:  "A gift card with this number already exists",
		deletedMessage: "A soft-deleted gift card with this number exists and can be restored",
	}
	if conflict := guard.check(); conflict != nil {
		return c.JSON(http.StatusConflict, conflict)
	}

	if merchantID == nil {
		var err error
		merchantID, merchantName, err = resolveMerchant(c, h.merchantService, req.MerchantID, req.NewMerchantName)
		if err != nil {
			return err
		}
	}

	// Create gift card
	giftCard := &models.GiftCard{
		UserID:         &user.ID,
		MerchantID:     merchantID,
		MerchantName:   merchantName,
		CardNumber:     req.CardNumber,
		InitialBalance: req.InitialBalance,
		CurrentBalance: req.InitialBalance, // Starts at initial balance
		Currency:       req.Currency,
		PIN:            stringOrDefault(req.PIN, ""),
		BarcodeType:    barcodeType,
		ExpiresAt:      expiresAt,
		Notes:          stringOrDefault(req.Notes, ""),
	}

	if err := h.giftCardService.CreateGiftCard(c.Request().Context(), giftCard); err != nil {
		if database.IsDuplicateError(err) {
			// TOCTOU race: re-fetch to return details
			if conflict := guard.race(); conflict != nil {
				return c.JSON(http.StatusConflict, conflict)
			}
		}
		slog.ErrorContext(c.Request().Context(), "failed to create gift card", "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to create gift card",
		})
	}

	// Reload with merchant relation
	giftCard, err := h.giftCardService.GetGiftCard(c.Request().Context(), giftCard.ID)
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to reload gift card after creation", "gift_card_id", giftCard.ID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Gift card created but failed to reload",
		})
	}

	return c.JSON(http.StatusCreated, GiftCardDetailResponse{
		GiftCard: ToGiftCardDTO(giftCard, false),
		Permissions: PermissionDTO{
			CanView:             true,
			CanEdit:             true,
			CanDelete:           true,
			CanEditTransactions: true,
			IsOwner:             true,
		},
		Transactions: []GiftCardTransactionDTO{}, // Empty initially
	})
}

// Update updates a gift card
// PUT /api/v1/gift-cards/:id
func (h *GiftCardsHandler) Update(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	giftCardID, err := parseResourceID(c, "gift card")
	if err != nil {
		return err
	}

	// Check authorization
	perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, giftCardID)
	if err != nil || !perms.CanEdit {
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "You don't have permission to edit this gift card",
		})
	}

	var req GiftCardUpdateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "Invalid request body",
		})
	}

	// Validate string lengths
	if err := validateStringLengthPtr(req.CardNumber, "card_number"); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "field_too_long", Message: err.Error()})
	}
	if err := validateStringLengthPtr(req.PIN, "pin"); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "field_too_long", Message: err.Error()})
	}
	if err := validateStringLengthPtr(req.Notes, "notes"); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "field_too_long", Message: err.Error()})
	}

	// Get existing gift card
	giftCard, err := h.giftCardService.GetGiftCard(c.Request().Context(), giftCardID)
	if err != nil {
		return c.JSON(http.StatusNotFound, ErrorResponse{
			Error:   "not_found",
			Message: "Gift card not found",
		})
	}

	// Apply updates
	if err := h.applyGiftCardUpdates(c, giftCard, &req, perms.CanEditTransactions); err != nil {
		return err
	}

	// Check for duplicates if card number changed (warning only)
	duplicateWarning := checkGiftCardDuplicate(c, h.giftCardService, req.CardNumber, user.ID, &giftCardID)

	if err := h.giftCardService.UpdateGiftCard(c.Request().Context(), giftCard); err != nil {
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to update gift card",
		})
	}

	// Reload
	giftCard, err = h.giftCardService.GetGiftCard(c.Request().Context(), giftCardID)
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to reload gift card after update", "gift_card_id", giftCardID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Gift card updated but failed to reload",
		})
	}
	isFavorite, err := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "gift_card", giftCardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to check favorite status", "resource_type", "gift_card", "resource_id", giftCardID, "error", err)
	}

	// Map transactions
	var transactions []GiftCardTransactionDTO
	if giftCard.Transactions != nil {
		transactions = ToTransactionDTOs(giftCard.Transactions)
	}

	// Get shares if owner
	var shares []ShareDTO
	if perms.IsOwner {
		giftCardShares, err := h.shareService.GetGiftCardShares(c.Request().Context(), giftCardID)
		if err != nil {
			slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "gift_card", "resource_id", giftCardID, "error", err)
		}
		shares = ToGiftCardShareDTOs(giftCardShares)
	}

	return c.JSON(http.StatusOK, GiftCardDetailResponse{
		GiftCard: ToGiftCardDTO(giftCard, isFavorite),
		Permissions: PermissionDTO{
			CanView:             perms.CanView,
			CanEdit:             perms.CanEdit,
			CanDelete:           perms.CanDelete,
			CanEditTransactions: perms.CanEditTransactions,
			IsOwner:             perms.IsOwner,
		},
		Transactions:     transactions,
		Shares:           shares,
		DuplicateWarning: duplicateWarning,
	})
}

// Delete deletes a gift card
// DELETE /api/v1/gift-cards/:id
func (h *GiftCardsHandler) Delete(c *echo.Context) error {
	return handleResourceDelete(c, "gift card", h.authzService.CheckGiftCardAccess, h.giftCardService.DeleteGiftCard)
}

// ToggleFavorite toggles favorite status
// POST /api/v1/gift-cards/:id/favorite
func (h *GiftCardsHandler) ToggleFavorite(c *echo.Context) error {
	return handleResourceToggleFavorite(c, "gift_card", h.authzService.CheckGiftCardAccess, h.favoriteService)
}

// CreateShare creates a new share
// POST /api/v1/gift-cards/:id/share
func (h *GiftCardsHandler) CreateShare(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	giftCardID, err := parseResourceID(c, "gift card")
	if err != nil {
		return err
	}

	// Check authorization - only owner can share
	perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, giftCardID)
	if err != nil || !perms.IsOwner {
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "Only the owner can share this gift card",
		})
	}

	var req ShareCreateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "Invalid request body",
		})
	}

	canEdit := req.CanEdit != nil && *req.CanEdit
	canDelete := req.CanDelete != nil && *req.CanDelete
	canEditTransactions := req.CanEditTransactions != nil && *req.CanEditTransactions

	return handleResourceMultiShare(c, "gift_card", giftCardID, req, h.userService,
		func(ctx context.Context, sharedWithID uuid.UUID) error {
			return h.shareService.CreateGiftCardShare(ctx, user.ID, giftCardID, sharedWithID, canEdit, canDelete, canEditTransactions)
		},
		func(ctx context.Context) ([]ShareDTO, error) {
			shares, err := h.shareService.GetGiftCardShares(ctx, giftCardID)
			return ToGiftCardShareDTOs(shares), err
		},
	)
}

// UpdateShare updates share permissions
// PATCH /api/v1/gift-cards/:id/share/:sharedWithID
func (h *GiftCardsHandler) UpdateShare(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	giftCardID, err := parseResourceID(c, "gift card")
	if err != nil {
		return err
	}

	sharedWithID, err := parseUUIDParam(c, "sharedWithID", "invalid_user_id", "Invalid user ID")
	if err != nil {
		return err
	}

	// Check authorization - only owner can update shares
	perms, err := h.authzService.CheckGiftCardAccess(c.Request().Context(), user.ID, giftCardID)
	if err != nil || !perms.IsOwner {
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "Only the owner can update share permissions",
		})
	}

	var req ShareUpdateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "Invalid request body",
		})
	}

	// Update share
	canEdit := req.CanEdit != nil && *req.CanEdit
	canDelete := req.CanDelete != nil && *req.CanDelete
	canEditTransactions := req.CanEditTransactions != nil && *req.CanEditTransactions

	// Add audit context (user ID, IP address, user agent) for audit logging
	ctx := audit.AddAuditContextToContext(c.Request().Context(), user.ID, c.RealIP(), c.Request().UserAgent())

	if err := h.shareService.UpdateGiftCardShare(ctx, user.ID, giftCardID, sharedWithID, canEdit, canDelete, canEditTransactions); err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to update gift card share", "gift_card_id", giftCardID, "shared_with_id", sharedWithID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to update share permissions",
		})
	}

	// Return updated shares list
	shares, err := h.shareService.GetGiftCardShares(c.Request().Context(), giftCardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "gift_card", "resource_id", giftCardID, "error", err)
	}

	return c.JSON(http.StatusOK, map[string]any{
		"message": "Share permissions updated successfully",
		"shares":  ToGiftCardShareDTOs(shares),
	})
}

// DeleteShare removes a share
// DELETE /api/v1/gift-cards/:id/share/:sharedWithID
func (h *GiftCardsHandler) DeleteShare(c *echo.Context) error {
	return handleResourceDeleteShare(c, "gift card", h.authzService.CheckGiftCardAccess, h.shareService.DeleteGiftCardShare)
}

// DeleteAllShares removes all shares for a gift card
// DELETE /api/v1/gift-cards/:id/shares
func (h *GiftCardsHandler) DeleteAllShares(c *echo.Context) error {
	return handleResourceDeleteAllShares(c, "gift card", h.authzService.CheckGiftCardAccess, h.shareService.DeleteAllGiftCardShares)
}

// Transfer transfers ownership
// POST /api/v1/gift-cards/:id/transfer
func (h *GiftCardsHandler) Transfer(c *echo.Context) error {
	return handleResourceTransfer(c, "gift card", h.authzService.CheckGiftCardAccess, h.transferService.TransferGiftCardOwnership, h.userService)
}

// Restore restores a soft-deleted gift card owned by the current user
// POST /api/v1/gift-cards/:id/restore
func (h *GiftCardsHandler) Restore(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	giftCardID, err := parseResourceID(c, "gift card")
	if err != nil {
		return err
	}

	restored, err := h.giftCardService.RestoreGiftCard(c.Request().Context(), giftCardID, user.ID)
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to restore gift card", "gift_card_id", giftCardID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to restore gift card",
		})
	}
	if restored == nil {
		return c.JSON(http.StatusNotFound, ErrorResponse{
			Error:   "not_found",
			Message: "No restorable gift card found",
		})
	}

	isFavorite, _ := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "gift_card", giftCardID)
	dto := ToGiftCardDTO(restored, isFavorite)
	// A restored gift card is always owned by the caller — return owner permissions.
	perms := PermissionDTO{CanView: true, CanEdit: true, CanDelete: true, CanEditTransactions: true, IsOwner: true}
	return c.JSON(http.StatusOK, GiftCardDetailResponse{GiftCard: dto, Permissions: perms})
}

// applyGiftCardUpdates applies partial update fields from the request to the gift card model.
// canChangeBalance is the caller's CanEditTransactions permission: changing
// initial_balance moves current_balance exactly like a transaction would.
func (h *GiftCardsHandler) applyGiftCardUpdates(c *echo.Context, giftCard *models.GiftCard, req *GiftCardUpdateRequest, canChangeBalance bool) error {
	if req.InitialBalance != nil {
		if err := validation.ValidateMonetaryAmount(*req.InitialBalance, "initial_balance"); err != nil {
			return c.JSON(http.StatusBadRequest, ErrorResponse{Error: "invalid_amount", Message: err.Error()})
		}
		// Clients resend the unchanged value on every edit, so only a real change is gated.
		if *req.InitialBalance != giftCard.InitialBalance {
			if !canChangeBalance {
				// c.JSON returns nil on success; the caller only stops on a non-nil error.
				_ = c.JSON(http.StatusForbidden, ErrorResponse{
					Error:   "forbidden",
					Message: "You don't have permission to change the balance of this gift card",
				})
				return errors.New("forbidden: initial_balance")
			}
			// Adjust current_balance by the same delta (current = initial - SUM(transactions))
			delta := *req.InitialBalance - giftCard.InitialBalance
			if giftCard.CurrentBalance+delta < 0 {
				return writeBadRequest(c, "invalid_amount", "initial_balance cannot be lower than the amount already spent")
			}
			giftCard.InitialBalance = *req.InitialBalance
			giftCard.CurrentBalance += delta
		}
	}
	if req.MerchantID != nil {
		mid, name, err := resolveMerchantUpdate(c, h.merchantService, *req.MerchantID)
		if err != nil {
			return err
		}
		giftCard.MerchantID = mid
		giftCard.MerchantName = name
		if mid != nil {
			// CRITICAL: Clear the Merchant relation to prevent GORM from overwriting MerchantID
			giftCard.Merchant = nil
		}
	}
	if req.CardNumber != nil {
		giftCard.CardNumber = *req.CardNumber
	}
	if req.Currency != nil {
		if err := validateEnum(c, *req.Currency, validCurrencies, "currency"); err != nil {
			return err
		}
		giftCard.Currency = *req.Currency
	}
	if req.PIN != nil {
		giftCard.PIN = *req.PIN
	}
	if req.ExpiresAt != nil && *req.ExpiresAt == "" {
		// An empty string removes the expiry date.
		giftCard.ExpiresAt = nil
	} else if req.ExpiresAt != nil {
		expTime, err := time.Parse(time.RFC3339, *req.ExpiresAt)
		if err != nil {
			return c.JSON(http.StatusBadRequest, ErrorResponse{
				Error:   "invalid_date",
				Message: "Invalid expires_at date format (use ISO 8601/RFC3339)",
			})
		}
		giftCard.ExpiresAt = &expTime
	}
	if req.BarcodeType != nil {
		if err := validateEnum(c, *req.BarcodeType, validBarcodeTypes, "barcode_type"); err != nil {
			return err
		}
		giftCard.BarcodeType = *req.BarcodeType
	}
	if req.Notes != nil {
		giftCard.Notes = *req.Notes
	}
	return nil
}

// checkGiftCardDuplicate checks for duplicate gift cards and returns a warning if found.
func checkGiftCardDuplicate(c *echo.Context, svc services.GiftCardServiceInterface, cardNumber *string, userID uuid.UUID, excludeID *uuid.UUID) *DuplicateWarning {
	if cardNumber == nil || *cardNumber == "" {
		return nil
	}
	duplicate, err := svc.CheckDuplicate(c.Request().Context(), *cardNumber, userID, excludeID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to check duplicate", "error", err)
		return nil
	}
	if duplicate == nil {
		return nil
	}
	return &DuplicateWarning{
		HasDuplicate:   true,
		MerchantName:   duplicate.MerchantName,
		ResourceNumber: duplicate.CardNumber,
		ExistingID:     duplicate.ID.String(),
	}
}

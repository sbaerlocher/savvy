// Package api contains JSON API handlers for cards.
package api //nolint:revive // "api" is a meaningful package name for API handlers

//

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"savvy/internal/audit"
	"savvy/internal/models"
	"savvy/internal/services"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
)

// CardsHandler handles card API endpoints.
type CardsHandler struct {
	cardService     services.CardServiceInterface
	authzService    services.AuthzServiceInterface
	userService     services.UserServiceInterface
	favoriteService services.FavoriteServiceInterface
	shareService    services.ShareServiceInterface
	transferService services.TransferServiceInterface
	adminService    services.AdminServiceInterface
}

// NewCardsHandler creates a new cards API handler.
func NewCardsHandler(
	cardService services.CardServiceInterface,
	authzService services.AuthzServiceInterface,
	_ services.MerchantServiceInterface, // merchants are resolved by the card service
	userService services.UserServiceInterface,
	favoriteService services.FavoriteServiceInterface,
	shareService services.ShareServiceInterface,
	transferService services.TransferServiceInterface,
	adminService services.AdminServiceInterface,
) *CardsHandler {
	return &CardsHandler{
		cardService:     cardService,
		authzService:    authzService,
		userService:     userService,
		favoriteService: favoriteService,
		shareService:    shareService,
		transferService: transferService,
		adminService:    adminService,
	}
}

// List returns all cards (owned + shared)
// GET /api/v1/cards
// Optional query params: ?page=1&per_page=25 for pagination
//
//	@Summary		List cards
//	@Description	Returns all cards the user owns or has been given access to. Omitting both pagination parameters returns the full list without a pagination block.
//	@Tags			cards
//	@Produce		json
//	@Param			page		query		int	false	"Page number, 1-based. Enables pagination."
//	@Param			per_page	query		int	false	"Items per page, capped at 100."	default(25)
//	@Success		200			{object}	CardListResponse
//	@Failure		401			{object}	ErrorResponse	"Not authenticated"
//	@Failure		500			{object}	ErrorResponse	"Failed to load cards"
//	@Security		cookieAuth
//	@Router			/cards [get]
func (h *CardsHandler) List(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	// Without pagination parameters perPage is 0, which returns all cards.
	page, perPage, isPaginated := parsePaginationParams(c)

	result, err := h.cardService.ListForUser(c.Request().Context(), user.ID, page, perPage)
	if err != nil {
		return mapCardServiceError(c, err, "Failed to load cards")
	}

	cardIDs := make([]uuid.UUID, len(result.Items))
	for i, card := range result.Items {
		cardIDs[i] = card.ID
	}
	favoriteIDs := getFavoriteIDsForResources(c.Request().Context(), h.favoriteService, user.ID, "card", cardIDs)
	shareCounts, _ := h.shareService.GetCardShareCounts(c.Request().Context(), cardIDs)

	dtos := ToCardDTOs(result.Items, favoriteIDs)
	for i, card := range result.Items {
		dtos[i].SharedWithCount = int(shareCounts[card.ID])
	}

	response := CardListResponse{Cards: dtos}
	if isPaginated {
		response.Pagination = &PaginationMeta{
			Total:      result.Total,
			Page:       result.Page,
			PerPage:    result.PerPage,
			TotalPages: result.TotalPages,
		}
	}

	return c.JSON(http.StatusOK, response)
}

// Show returns a single card with permissions
// GET /api/v1/cards/:id
//
//	@Summary		Get a card
//	@Description	Returns a single card including the caller's permissions. Shares are only included when the caller owns the card.
//	@Tags			cards
//	@Produce		json
//	@Param			id	path		string	true	"Card ID"	format(uuid)
//	@Success		200	{object}	CardDetailResponse
//	@Failure		400	{object}	ErrorResponse	"Invalid card ID"
//	@Failure		401	{object}	ErrorResponse	"Not authenticated"
//	@Failure		403	{object}	ErrorResponse	"No access to this card"
//	@Failure		404	{object}	ErrorResponse	"Card not found"
//	@Security		cookieAuth
//	@Router			/cards/{id} [get]
func (h *CardsHandler) Show(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	cardID, err := parseResourceID(c, "card")
	if err != nil {
		return err
	}

	card, perms, err := h.cardService.GetForUser(c.Request().Context(), user.ID, cardID)
	if err != nil {
		return mapCardServiceError(c, err, "You don't have access to this card")
	}

	// Check if favorited
	isFavorite, err := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "card", cardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to check favorite status", "resource_type", "card", "resource_id", cardID, "error", err)
	}

	cardDTO := ToCardDTO(card, isFavorite)
	permDTO := PermissionDTO{
		CanView:   perms.CanView,
		CanEdit:   perms.CanEdit,
		CanDelete: perms.CanDelete,
		IsOwner:   perms.IsOwner,
	}
	cardDTO.Permissions = &permDTO

	// Get shares if owner
	var shares []ShareDTO
	if perms.IsOwner {
		cardShares, err := h.shareService.GetCardShares(c.Request().Context(), cardID)
		if err != nil {
			slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "card", "resource_id", cardID, "error", err)
		}
		shares = ToCardShareDTOs(cardShares)
	}

	return c.JSON(http.StatusOK, CardDetailResponse{
		Card:        cardDTO,
		Permissions: permDTO,
		Shares:      shares,
	})
}

// mapCardServiceError writes the response for an error from the card use cases.
// message is the operation-specific text for forbidden and unclassified errors.
func mapCardServiceError(c *echo.Context, err error, message string) error {
	var validationErr *services.ValidationError
	var duplicateErr *services.DuplicateCardError
	var serverErr *services.ServerError

	switch {
	case errors.As(err, &validationErr):
		return writeBadRequest(c, validationErr.Code, validationErr.Message)
	case errors.As(err, &duplicateErr):
		return c.JSON(http.StatusConflict, duplicateConflictResponse(&duplicateInfo{
			ID:           duplicateErr.ExistingID,
			MerchantName: duplicateErr.MerchantName,
			Number:       duplicateErr.CardNumber,
		}, duplicateErr.Message, duplicateErr.Deleted))
	case errors.As(err, &serverErr):
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "server_error", Message: serverErr.Message})
	case errors.Is(err, services.ErrForbidden):
		return c.JSON(http.StatusForbidden, ErrorResponse{Error: "forbidden", Message: message})
	case errors.Is(err, services.ErrCardNotFound):
		return c.JSON(http.StatusNotFound, ErrorResponse{Error: "not_found", Message: "Card not found"})
	default:
		return c.JSON(http.StatusInternalServerError, ErrorResponse{Error: "server_error", Message: message})
	}
}

// sharedDuplicateWarning reports a card with this number that another owner already
// shared with the user. This is advisory only — a shared card belongs to a different
// user_id and violates no unique constraint, so creation proceeds (family cards are
// intentionally allowed).
func sharedDuplicateWarning(sharedDup *models.Card) *DuplicateWarning {
	if sharedDup == nil {
		return nil
	}
	warning := &DuplicateWarning{
		HasDuplicate:   true,
		MerchantName:   sharedDup.MerchantName,
		ResourceNumber: sharedDup.CardNumber,
		ExistingID:     sharedDup.ID.String(),
		IsShared:       true,
	}
	if sharedDup.User != nil {
		owner := ToUserDTO(sharedDup.User)
		warning.SharedBy = &owner
	}
	return warning
}

// Create creates a new card
// POST /api/v1/cards
//
//	@Summary		Create a card
//	@Description	Creates a card for the current user. Either merchant_id or new_merchant_name must be set. A card number already owned by the user is rejected with 409; a card number only shared with the user is allowed and reported back as an advisory duplicate warning.
//	@Tags			cards
//	@Accept			json
//	@Produce		json
//	@Param			X-CSRF-Token	header		string					true	"CSRF token"
//	@Param			card			body		CardCreateRequest		true	"Card to create"
//	@Success		201				{object}	CardDetailResponse
//	@Failure		400				{object}	ErrorResponse			"Invalid or missing fields"
//	@Failure		401				{object}	ErrorResponse			"Not authenticated"
//	@Failure		403				{object}	ErrorResponse			"Invalid CSRF token"
//	@Failure		409				{object}	DuplicateErrorResponse	"Card number already exists, possibly soft-deleted and restorable"
//	@Failure		500				{object}	ErrorResponse			"Failed to create card"
//	@Security		cookieAuth
//	@Router			/cards [post]
func (h *CardsHandler) Create(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	var req CardCreateRequest
	if err := c.Bind(&req); err != nil {
		return writeBadRequest(c, "invalid_request", "Invalid request body")
	}

	result, createErr := h.cardService.CreateForUser(c.Request().Context(), user.ID, services.CardCreateInput{
		MerchantID:      req.MerchantID,
		NewMerchantName: req.NewMerchantName,
		Program:         req.Program,
		CardNumber:      req.CardNumber,
		BarcodeType:     req.BarcodeType,
		Notes:           req.Notes,
		Status:          req.Status,
	})
	// A result alongside an error means the card exists and only the reload failed,
	// so it is still shared before the error is reported.
	if result == nil {
		return mapCardServiceError(c, createErr, "Failed to create card")
	}
	card := result.Card

	slog.InfoContext(c.Request().Context(), "card created", "card_id", card.ID)

	// Handle optional sharing on creation
	if req.ShareWithEmail != nil && *req.ShareWithEmail != "" {
		email := strings.ToLower(strings.TrimSpace(*req.ShareWithEmail))
		sharedUser, err := h.userService.GetUserByEmail(c.Request().Context(), email)
		if err == nil && sharedUser.ID != user.ID {
			// Create share with specified permissions
			canEdit := req.ShareCanEdit != nil && *req.ShareCanEdit
			canDelete := req.ShareCanDelete != nil && *req.ShareCanDelete
			if err := h.shareService.CreateCardShare(c.Request().Context(), user.ID, card.ID, sharedUser.ID, canEdit, canDelete); err != nil {
				slog.WarnContext(c.Request().Context(), "failed to create share on card creation", "card_id", card.ID, "error", err)
			} else {
				slog.InfoContext(c.Request().Context(), "share created on card creation", "card_id", card.ID, "shared_with_id", sharedUser.ID)
			}
		}
		// Silently ignore errors during share creation - card is still created
	}

	if createErr != nil {
		return mapCardServiceError(c, createErr, "Failed to create card")
	}

	cardDTO := ToCardDTO(card, false)
	permDTO := PermissionDTO{
		CanView:   true,
		CanEdit:   true,
		CanDelete: true,
		IsOwner:   true,
	}
	cardDTO.Permissions = &permDTO

	return c.JSON(http.StatusCreated, CardDetailResponse{
		Card:             cardDTO,
		Permissions:      permDTO,
		DuplicateWarning: sharedDuplicateWarning(result.SharedDuplicate), // advisory: same number already shared with the user
	})
}

// Update updates a card
// PATCH /api/v1/cards/:id
//
//	@Summary		Update a card
//	@Description	Applies a partial update; omitted fields keep their current value. A card number colliding with another card owned by the caller is reported as an advisory warning, not an error.
//	@Tags			cards
//	@Accept			json
//	@Produce		json
//	@Param			id				path		string				true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string				true	"CSRF token"
//	@Param			card			body		CardUpdateRequest	true	"Fields to update"
//	@Success		200				{object}	CardDetailResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid request body or card ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"No edit permission or invalid CSRF token"
//	@Failure		404				{object}	ErrorResponse	"Card not found"
//	@Failure		500				{object}	ErrorResponse	"Failed to update card"
//	@Security		cookieAuth
//	@Router			/cards/{id} [patch]
func (h *CardsHandler) Update(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	cardID, err := parseResourceID(c, "card")
	if err != nil {
		return err
	}

	// Checked before binding so that a caller without edit permission gets 403
	// even for a malformed body.
	const forbiddenMessage = "You don't have permission to edit this card"
	access, err := h.authzService.CheckCardAccess(c.Request().Context(), user.ID, cardID)
	if err != nil || !access.CanEdit {
		return mapCardServiceError(c, services.ErrForbidden, forbiddenMessage)
	}

	var req CardUpdateRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, ErrorResponse{
			Error:   "invalid_request",
			Message: "Invalid request body",
		})
	}

	result, err := h.cardService.UpdateForUser(c.Request().Context(), user.ID, cardID, services.CardUpdateInput{
		MerchantID:  req.MerchantID,
		Program:     req.Program,
		CardNumber:  req.CardNumber,
		BarcodeType: req.BarcodeType,
		Notes:       req.Notes,
		Status:      req.Status,
	})
	if err != nil {
		return mapCardServiceError(c, err, forbiddenMessage)
	}
	card, perms := result.Card, result.Permissions

	var duplicateWarning *DuplicateWarning
	if duplicate := result.Duplicate; duplicate != nil {
		duplicateWarning = &DuplicateWarning{
			HasDuplicate:   true,
			MerchantName:   duplicate.MerchantName,
			ResourceNumber: duplicate.CardNumber,
			ExistingID:     duplicate.ID.String(),
		}
	}

	isFavorite, err := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "card", cardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to check favorite status", "resource_type", "card", "resource_id", cardID, "error", err)
	}

	cardDTO := ToCardDTO(card, isFavorite)
	permDTO := PermissionDTO{
		CanView:   perms.CanView,
		CanEdit:   perms.CanEdit,
		CanDelete: perms.CanDelete,
		IsOwner:   perms.IsOwner,
	}
	cardDTO.Permissions = &permDTO

	// Get shares if owner
	var shares []ShareDTO
	if perms.IsOwner {
		cardShares, err := h.shareService.GetCardShares(c.Request().Context(), cardID)
		if err != nil {
			slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "card", "resource_id", cardID, "error", err)
		}
		shares = ToCardShareDTOs(cardShares)
	}

	return c.JSON(http.StatusOK, CardDetailResponse{
		Card:             cardDTO,
		Permissions:      permDTO,
		Shares:           shares,
		DuplicateWarning: duplicateWarning,
	})
}

// Delete deletes a card
// DELETE /api/v1/cards/:id
//
//	@Summary		Delete a card
//	@Description	Soft-deletes the card. A deleted card owned by the caller can be brought back via the restore endpoint.
//	@Tags			cards
//	@Produce		json
//	@Param			id				path		string	true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string	true	"CSRF token"
//	@Success		200				{object}	MessageResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid card ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"No delete permission or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to delete card"
//	@Security		cookieAuth
//	@Router			/cards/{id} [delete]
func (h *CardsHandler) Delete(c *echo.Context) error {
	return handleResourceDelete(c, "card", h.authzService.CheckCardAccess, h.cardService.DeleteCard)
}

// ToggleFavorite toggles favorite status
// POST /api/v1/cards/:id/favorite
//
//	@Summary		Toggle favorite
//	@Description	Flips the caller's favorite flag for this card and returns the resulting state.
//	@Tags			cards
//	@Produce		json
//	@Param			id				path		string	true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string	true	"CSRF token"
//	@Success		200				{object}	FavoriteResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid card ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"No access to this card or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to toggle favorite"
//	@Security		cookieAuth
//	@Router			/cards/{id}/favorite [post]
func (h *CardsHandler) ToggleFavorite(c *echo.Context) error {
	return handleResourceToggleFavorite(c, "card", h.authzService.CheckCardAccess, h.favoriteService)
}

// CreateShare creates a new share
// POST /api/v1/cards/:id/share
//
//	@Summary		Share a card
//	@Description	Shares the card with one or more recipients by email, all with the same permissions. Partial success returns 201 with the failures listed; if every recipient fails the status is 422.
//	@Tags			cards
//	@Accept			json
//	@Produce		json
//	@Param			id				path		string				true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string				true	"CSRF token"
//	@Param			share			body		ShareCreateRequest	true	"Recipients and permissions"
//	@Success		201				{object}	ShareCreateResponse
//	@Failure		400				{object}	ErrorResponse		"Invalid request body or card ID"
//	@Failure		401				{object}	ErrorResponse		"Not authenticated"
//	@Failure		403				{object}	ErrorResponse		"Only the owner can share, or invalid CSRF token"
//	@Failure		422				{object}	ShareCreateResponse	"Every recipient failed"
//	@Security		cookieAuth
//	@Router			/cards/{id}/share [post]
func (h *CardsHandler) CreateShare(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	cardID, err := parseResourceID(c, "card")
	if err != nil {
		return err
	}

	// Check authorization - only owner can share
	perms, err := h.authzService.CheckCardAccess(c.Request().Context(), user.ID, cardID)
	if err != nil || !perms.IsOwner {
		return c.JSON(http.StatusForbidden, ErrorResponse{
			Error:   "forbidden",
			Message: "Only the owner can share this card",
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

	return handleResourceMultiShare(c, "card", cardID, req, h.userService,
		func(ctx context.Context, sharedWithID uuid.UUID) error {
			return h.shareService.CreateCardShare(ctx, user.ID, cardID, sharedWithID, canEdit, canDelete)
		},
		func(ctx context.Context) ([]ShareDTO, error) {
			shares, err := h.shareService.GetCardShares(ctx, cardID)
			return ToCardShareDTOs(shares), err
		},
	)
}

// UpdateShare updates share permissions
// PATCH /api/v1/cards/:id/share/:sharedWithID
//
//	@Summary		Update share permissions
//	@Description	Replaces the permissions of an existing share. Omitted permission flags are treated as false, and the change is written to the audit log.
//	@Tags			cards
//	@Accept			json
//	@Produce		json
//	@Param			id				path		string				true	"Card ID"			format(uuid)
//	@Param			sharedWithID	path		string				true	"Recipient user ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string				true	"CSRF token"
//	@Param			permissions		body		ShareUpdateRequest	true	"New permissions"
//	@Success		200				{object}	SharesResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid request body, card ID or user ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"Only the owner can update shares, or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to update share permissions"
//	@Security		cookieAuth
//	@Router			/cards/{id}/share/{sharedWithID} [patch]
func (h *CardsHandler) UpdateShare(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	cardID, err := parseResourceID(c, "card")
	if err != nil {
		return err
	}

	sharedWithID, err := parseUUIDParam(c, "sharedWithID", "invalid_user_id", "Invalid user ID")
	if err != nil {
		return err
	}

	// Check authorization - only owner can update shares
	perms, err := h.authzService.CheckCardAccess(c.Request().Context(), user.ID, cardID)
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

	// Add audit context (user ID, IP address, user agent) for audit logging
	ctx := audit.AddAuditContextToContext(c.Request().Context(), user.ID, c.RealIP(), c.Request().UserAgent())

	if err := h.shareService.UpdateCardShare(ctx, user.ID, cardID, sharedWithID, canEdit, canDelete); err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to update card share", "card_id", cardID, "shared_with_id", sharedWithID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to update share permissions",
		})
	}

	// Audit log for permission change
	resourceData := map[string]any{
		"shared_with_id": sharedWithID.String(),
		"can_edit":       canEdit,
		"can_delete":     canDelete,
	}
	resourceDataJSON, _ := json.Marshal(resourceData)
	auditLog := &models.AuditLog{
		UserID:       &user.ID,
		Action:       "share_permission_update",
		ResourceType: "card_shares",
		ResourceID:   cardID,
		ResourceData: string(resourceDataJSON),
		IPAddress:    c.RealIP(),
		UserAgent:    c.Request().UserAgent(),
	}
	_ = h.adminService.CreateAuditLog(c.Request().Context(), auditLog)

	// Return updated shares list
	shares, err := h.shareService.GetCardShares(c.Request().Context(), cardID)
	if err != nil {
		slog.WarnContext(c.Request().Context(), "failed to load shares", "resource_type", "card", "resource_id", cardID, "error", err)
	}

	return c.JSON(http.StatusOK, SharesResponse{
		Message: "Share permissions updated successfully",
		Shares:  ToCardShareDTOs(shares),
	})
}

// DeleteShare removes a share
// DELETE /api/v1/cards/:id/share/:sharedWithID
//
//	@Summary		Remove a share
//	@Description	Revokes one recipient's access to the card.
//	@Tags			cards
//	@Produce		json
//	@Param			id				path		string	true	"Card ID"			format(uuid)
//	@Param			sharedWithID	path		string	true	"Recipient user ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string	true	"CSRF token"
//	@Success		200				{object}	MessageResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid card ID or user ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"Only the owner can remove shares, or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to remove share"
//	@Security		cookieAuth
//	@Router			/cards/{id}/share/{sharedWithID} [delete]
func (h *CardsHandler) DeleteShare(c *echo.Context) error {
	return handleResourceDeleteShare(c, "card", h.authzService.CheckCardAccess, h.shareService.DeleteCardShare)
}

// DeleteAllShares removes all shares for a card
// DELETE /api/v1/cards/:id/shares
//
//	@Summary		Remove all shares
//	@Description	Revokes access for every recipient of the card at once.
//	@Tags			cards
//	@Produce		json
//	@Param			id				path		string	true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string	true	"CSRF token"
//	@Success		200				{object}	MessageResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid card ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"Only the owner can remove shares, or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to remove shares"
//	@Security		cookieAuth
//	@Router			/cards/{id}/shares [delete]
func (h *CardsHandler) DeleteAllShares(c *echo.Context) error {
	return handleResourceDeleteAllShares(c, "card", h.authzService.CheckCardAccess, h.shareService.DeleteAllCardShares)
}

// Transfer transfers ownership
// POST /api/v1/cards/:id/transfer
//
//	@Summary		Transfer ownership
//	@Description	Hands the card over to another user by email. Only the current owner can transfer, and the new owner must already have an account.
//	@Tags			cards
//	@Accept			json
//	@Produce		json
//	@Param			id				path		string			true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string			true	"CSRF token"
//	@Param			transfer		body		TransferRequest	true	"New owner"
//	@Success		200				{object}	MessageResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid request body, card ID or unknown recipient"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"Only the owner can transfer, or invalid CSRF token"
//	@Failure		500				{object}	ErrorResponse	"Failed to transfer card"
//	@Security		cookieAuth
//	@Router			/cards/{id}/transfer [post]
func (h *CardsHandler) Transfer(c *echo.Context) error {
	return handleResourceTransfer(c, "card", h.authzService.CheckCardAccess, h.transferService.TransferCardOwnership, h.userService)
}

// Restore restores a soft-deleted card owned by the current user
// POST /api/v1/cards/:id/restore
//
//	@Summary		Restore a deleted card
//	@Description	Brings a soft-deleted card back. Only the original owner can restore, and the restored card always comes back with owner permissions.
//	@Tags			cards
//	@Produce		json
//	@Param			id				path		string	true	"Card ID"	format(uuid)
//	@Param			X-CSRF-Token	header		string	true	"CSRF token"
//	@Success		200				{object}	CardDetailResponse
//	@Failure		400				{object}	ErrorResponse	"Invalid card ID"
//	@Failure		401				{object}	ErrorResponse	"Not authenticated"
//	@Failure		403				{object}	ErrorResponse	"Invalid CSRF token"
//	@Failure		404				{object}	ErrorResponse	"No restorable card found"
//	@Failure		500				{object}	ErrorResponse	"Failed to restore card"
//	@Security		cookieAuth
//	@Router			/cards/{id}/restore [post]
func (h *CardsHandler) Restore(c *echo.Context) error {
	user := c.Get("current_user").(*models.User)

	cardID, err := parseResourceID(c, "card")
	if err != nil {
		return err
	}

	restored, err := h.cardService.RestoreCard(c.Request().Context(), cardID, user.ID)
	if err != nil {
		slog.ErrorContext(c.Request().Context(), "failed to restore card", "card_id", cardID, "error", err)
		return c.JSON(http.StatusInternalServerError, ErrorResponse{
			Error:   "server_error",
			Message: "Failed to restore card",
		})
	}
	if restored == nil {
		return c.JSON(http.StatusNotFound, ErrorResponse{
			Error:   "not_found",
			Message: "No restorable card found",
		})
	}

	isFavorite, _ := h.favoriteService.IsFavorite(c.Request().Context(), user.ID, "card", cardID)
	dto := ToCardDTO(restored, isFavorite)
	// A restored card is always owned by the caller — return owner permissions.
	perms := PermissionDTO{CanView: true, CanEdit: true, CanDelete: true, IsOwner: true}
	dto.Permissions = &perms
	return c.JSON(http.StatusOK, CardDetailResponse{Card: dto, Permissions: perms})
}

// stringOrDefault returns the dereferenced string or default if nil
func stringOrDefault(s *string, defaultValue string) string {
	if s == nil {
		return defaultValue
	}
	return *s
}

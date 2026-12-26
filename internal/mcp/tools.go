package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/services"
	"savvy/internal/validation"
)

// Tool names.
const (
	ToolListCards  = "list_cards"
	ToolGetCard    = "get_card"
	ToolCreateCard = "create_card"
	ToolUpdateCard = "update_card"
)

// Limit of the create tools, against probing for numbers and codes, and of
// add_gift_card_balance, against runaway top-ups: calls per tool, user and
// sliding window, across all clients and replicas. Rejected calls count too.
// The update tools count only calls that change a number or code.
const (
	LimitedCalls = 10
	LimitWindow  = time.Hour
)

// Tool error texts. None of them may name a card, its number or its notes.
const (
	msgDuplicate        = "Diese Karte existiert bereits. Bitte in savvy prüfen."
	msgRateLimited      = "Zu viele neue Karten in kurzer Zeit. Bitte später erneut versuchen."
	msgNotFound         = "Karte nicht gefunden oder keine Berechtigung."
	msgServerError      = "Interner Fehler. Bitte später erneut versuchen."
	msgInvalidArguments = "Ungültige Parameter. Bitte das Eingabeschema des Tools prüfen."
	msgInvalidCardID    = "Ungültige card_id."
	msgNumberRateLimit  = "Zu viele geänderte Nummern oder Codes in kurzer Zeit. Bitte später erneut versuchen."
	msgEmptyNumber      = "%s darf nicht leer sein."
	msgMerchantNotFound = "Händler nicht gefunden."
	msgBothMerchants    = "Bitte entweder merchant_id oder merchant_name angeben, nicht beides."
	msgUnauthenticated  = "Nicht angemeldet."
	msgMissingScope     = "Zugriff verweigert: Diese Verbindung hat die Berechtigung %s nicht. Bitte die Anwendung neu mit savvy verbinden."
)

// toolError is a tool result error (IsError) with a fixed, neutral text.
// outcome is what the call log records.
type toolError struct {
	outcome string
	msg     string
}

func (e *toolError) Error() string { return e.msg }

// MerchantOutput is the merchant of an entry. ID is empty for free-text merchants.
type MerchantOutput struct {
	ID   string `json:"id,omitempty" jsonschema:"merchant ID, empty for a free-text merchant"`
	Name string `json:"name" jsonschema:"merchant name"`
}

// OwnerOutput is the owner of an entry, by name only.
type OwnerOutput struct {
	Name string `json:"name" jsonschema:"owner's full name"`
}

// PermissionsOutput is what the calling user may do with a card or voucher.
type PermissionsOutput struct {
	CanEdit   bool `json:"can_edit" jsonschema:"the user may change it"`
	CanDelete bool `json:"can_delete" jsonschema:"the user may delete it in savvy"`
	IsOwner   bool `json:"is_owner" jsonschema:"the user owns it; otherwise it is shared with them"`
}

// CardOutput is the allow-list of card fields an agent sees. It has no card
// number, barcode, PIN or notes, on purpose.
type CardOutput struct {
	ID          string            `json:"id" jsonschema:"card ID"`
	Merchant    *MerchantOutput   `json:"merchant,omitempty" jsonschema:"merchant of the card"`
	Program     string            `json:"program" jsonschema:"loyalty program name, may be empty"`
	Status      string            `json:"status" jsonschema:"active, inactive, expired, lost or blocked"`
	Owner       *OwnerOutput      `json:"owner,omitempty" jsonschema:"owner of the card"`
	Permissions PermissionsOutput `json:"permissions" jsonschema:"what the user may do with the card"`
	HasNotes    bool              `json:"has_notes" jsonschema:"the card has notes; their text is only visible in savvy"`
}

// CardListOutput is the result of list_cards.
type CardListOutput struct {
	Cards []CardOutput `json:"cards" jsonschema:"the user's own and shared cards"`
}

// ListCardsInput takes no parameters.
type ListCardsInput struct{}

// GetCardInput selects a card.
type GetCardInput struct {
	CardID string `json:"card_id" jsonschema:"card ID from list_cards"`
}

// CreateCardInput is a new card. Exactly one of MerchantID and MerchantName.
type CreateCardInput struct {
	MerchantID   string  `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName string  `json:"merchant_name,omitempty" jsonschema:"merchant name; an unknown name creates the merchant"`
	CardNumber   string  `json:"card_number" jsonschema:"card number; stored, but never returned"`
	Program      *string `json:"program,omitempty" jsonschema:"loyalty program name"`
	Status       *string `json:"status,omitempty" jsonschema:"active (default), inactive, expired, lost or blocked"`
	BarcodeType  *string `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128 (default), QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Notes        *string `json:"notes,omitempty" jsonschema:"notes; stored, but never returned"`
}

// UpdateCardInput changes a card. Omitted fields keep their value.
type UpdateCardInput struct {
	CardID       string  `json:"card_id" jsonschema:"card ID from list_cards"`
	MerchantID   string  `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName string  `json:"merchant_name,omitempty" jsonschema:"name of an existing merchant; an update never creates a merchant"`
	Program      *string `json:"program,omitempty" jsonschema:"loyalty program name; empty clears it"`
	Status       *string `json:"status,omitempty" jsonschema:"active, inactive, expired, lost or blocked"`
	CardNumber   *string `json:"card_number,omitempty" jsonschema:"new card number; stored, but never returned"`
	BarcodeType  *string `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128, QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Notes        *string `json:"notes,omitempty" jsonschema:"replaces the whole notes; empty removes them"`
}

type cardTools struct {
	cards     services.CardServiceInterface
	authz     services.AuthzServiceInterface
	toolCalls services.MCPToolCallServiceInterface
}

func registerCardTools(server *sdk.Server, t *cardTools) {
	notDestructive, destructive := false, true
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolListCards,
		Description: "List the user's customer cards, own and shared. Card numbers and notes are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolListCards, services.ScopeCardsRead, t.listCards))
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolGetCard,
		Description: "Get one customer card by ID. The card number and notes are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolGetCard, services.ScopeCardsRead, t.getCard))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolCreateCard,
		Description: "Create a customer card owned by the user. Give merchant_id or merchant_name. " +
			"Number and notes are stored but never returned. At most 10 calls per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &notDestructive},
	}, handle(ToolCreateCard, services.ScopeCardsWrite, t.createCard))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolUpdateCard,
		Description: "Change any field of a card the user may edit; the merchant has to exist. Omitted fields stay unchanged. " +
			"Notes are replaced as a whole and you cannot read them: if has_notes is true, ask the user before overwriting. " +
			"The number can be changed at most 10 times per hour.",
		// Destructive in the MCP sense: it replaces existing values.
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, handle(ToolUpdateCard, services.ScopeCardsWrite, t.updateCard))
}

// handle checks the token's user and scope on every call, runs the tool and
// logs tool, user and outcome. Arguments are never logged.
func handle[In, Out any](tool, scope string, run func(context.Context, uuid.UUID, In) (Out, error)) sdk.ToolHandlerFor[In, Out] {
	return handleScopes(tool, func(In) ([]string, error) { return []string{scope}, nil }, run)
}

// handleScopes is handle for tools whose scopes depend on the arguments.
func handleScopes[In, Out any](tool string, scopes func(In) ([]string, error), run func(context.Context, uuid.UUID, In) (Out, error)) sdk.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
		var zero Out
		var userID uuid.UUID
		required, err := scopes(in)
		if err == nil {
			userID, err = authorize(req, required)
		}
		if err == nil {
			var out Out
			if out, err = run(ctx, userID, in); err == nil {
				logCall(ctx, tool, userID, "ok")
				return nil, out, nil
			}
		}
		var te *toolError
		if !errors.As(err, &te) {
			te = &toolError{outcome: "error", msg: msgServerError}
		}
		logCall(ctx, tool, userID, te.outcome)
		return nil, zero, te
	}
}

func authorize(req *sdk.CallToolRequest, scopes []string) (uuid.UUID, error) {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return uuid.Nil, &toolError{outcome: "unauthenticated", msg: msgUnauthenticated}
	}
	info := req.Extra.TokenInfo
	userID, err := uuid.Parse(info.UserID)
	if err != nil {
		return uuid.Nil, &toolError{outcome: "unauthenticated", msg: msgUnauthenticated}
	}
	for _, scope := range scopes {
		if !slices.Contains(info.Scopes, scope) {
			return userID, &toolError{outcome: "denied", msg: fmt.Sprintf(msgMissingScope, scope)}
		}
	}
	return userID, nil
}

func logCall(ctx context.Context, tool string, userID uuid.UUID, outcome string) {
	slog.InfoContext(ctx, "MCP tool call", "tool", tool, "user_id", userID.String(), "outcome", outcome)
}

func (t *cardTools) listCards(ctx context.Context, userID uuid.UUID, _ ListCardsInput) (CardListOutput, error) {
	result, err := t.cards.ListForUser(ctx, userID, 0, 0)
	if err != nil {
		return CardListOutput{}, cardError(err)
	}
	isShared := func(card models.Card) bool { return card.UserID == nil || *card.UserID != userID }
	var shared map[uuid.UUID]*services.ResourcePermissions
	if slices.ContainsFunc(result.Items, isShared) {
		if shared, err = t.authz.SharedCardPermissions(ctx, userID); err != nil {
			slog.ErrorContext(ctx, "MCP list_cards: share lookup failed", "error", logsafe.Error(err))
			return CardListOutput{}, err
		}
	}
	out := CardListOutput{Cards: make([]CardOutput, 0, len(result.Items))}
	for i := range result.Items {
		card := &result.Items[i]
		perms := ownerPermissions
		if isShared(*card) {
			// A share revoked since the list was read drops the card.
			var ok bool
			if perms, ok = shared[card.ID]; !ok {
				continue
			}
		}
		out.Cards = append(out.Cards, toCardOutput(card, perms))
	}
	return out, nil
}

func (t *cardTools) getCard(ctx context.Context, userID uuid.UUID, in GetCardInput) (CardOutput, error) {
	cardID, err := uuid.Parse(in.CardID)
	if err != nil {
		return CardOutput{}, &toolError{outcome: "invalid", msg: msgInvalidCardID}
	}
	card, perms, err := t.cards.GetForUser(ctx, userID, cardID)
	if err != nil {
		return CardOutput{}, cardError(err)
	}
	return toCardOutput(card, perms), nil
}

func (t *cardTools) createCard(ctx context.Context, userID uuid.UUID, in CreateCardInput) (CardOutput, error) {
	// Counted first, so every call counts, rejected ones included.
	if err := checkLimit(ctx, t.toolCalls, userID, ToolCreateCard, LimitedCalls, msgRateLimited); err != nil {
		return CardOutput{}, err
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return CardOutput{}, err
	}
	if err := checkCardEnums(in.Status, in.BarcodeType); err != nil {
		return CardOutput{}, err
	}
	result, err := t.cards.CreateForUser(ctx, userID, services.CardCreateInput{
		MerchantID:      optional(in.MerchantID),
		NewMerchantName: optional(in.MerchantName),
		Program:         trimmed(in.Program),
		CardNumber:      in.CardNumber,
		Status:          in.Status,
		BarcodeType:     in.BarcodeType,
		Notes:           trimmed(in.Notes),
	})
	// A card that was inserted but not reloaded still counts as created. A
	// shared duplicate (result.SharedDuplicate) is advisory and not reported.
	if result != nil && result.Card != nil {
		return toCardOutput(result.Card, ownerPermissions), nil
	}
	if err == nil {
		err = errors.New("create returned no card")
	}
	return CardOutput{}, cardError(err)
}

func (t *cardTools) updateCard(ctx context.Context, userID uuid.UUID, in UpdateCardInput) (CardOutput, error) {
	cardID, err := uuid.Parse(in.CardID)
	if err != nil {
		return CardOutput{}, &toolError{outcome: "invalid", msg: msgInvalidCardID}
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return CardOutput{}, err
	}
	if err := checkCardEnums(in.Status, in.BarcodeType); err != nil {
		return CardOutput{}, err
	}
	if err := checkNewNumber(ctx, t.toolCalls, userID, ToolUpdateCard, "card_number", in.CardNumber); err != nil {
		return CardOutput{}, err
	}
	result, err := t.cards.UpdateForUser(ctx, userID, cardID, services.CardUpdateInput{
		MerchantID:      optional(in.MerchantID),
		NewMerchantName: optional(in.MerchantName),
		Program:         trimmed(in.Program),
		Status:          in.Status,
		CardNumber:      in.CardNumber,
		BarcodeType:     in.BarcodeType,
		Notes:           trimmed(in.Notes),
	})
	if err != nil {
		return CardOutput{}, cardError(err)
	}
	return toCardOutput(result.Card, result.Permissions), nil
}

// checkNewNumber guards a changed number or code: not empty, and limited like
// creating, because a duplicate tells whether the number is known.
func checkNewNumber(ctx context.Context, calls services.MCPToolCallServiceInterface, userID uuid.UUID, tool, field string, number *string) error {
	if number == nil {
		return nil
	}
	if strings.TrimSpace(*number) == "" {
		return &toolError{outcome: "invalid", msg: fmt.Sprintf(msgEmptyNumber, field)}
	}
	return checkLimit(ctx, calls, userID, tool, LimitedCalls, msgNumberRateLimit)
}

// checkLimit counts the call of a limited tool and rejects it beyond limit
// calls per LimitWindow. It fails closed.
func checkLimit(ctx context.Context, calls services.MCPToolCallServiceInterface, userID uuid.UUID, tool string, limit int64, limitMsg string) error {
	if calls == nil {
		return &toolError{outcome: "error", msg: msgServerError}
	}
	allowed, err := calls.Allow(ctx, userID, tool, limit, LimitWindow)
	if err != nil {
		return &toolError{outcome: "error", msg: msgServerError}
	}
	if !allowed {
		return &toolError{outcome: "rate_limited", msg: limitMsg}
	}
	return nil
}

func checkMerchantChoice(merchantID, merchantName string) error {
	if strings.TrimSpace(merchantID) != "" && strings.TrimSpace(merchantName) != "" {
		return &toolError{outcome: "invalid", msg: msgBothMerchants}
	}
	return nil
}

// checkCardEnums validates here: the service's messages quote the value.
func checkCardEnums(status, barcodeType *string) error {
	if status != nil && !validation.ValidCardStatuses[*status] {
		return &toolError{outcome: "invalid", msg: "Ungültiger status. Erlaubt: active, inactive, expired, lost, blocked."}
	}
	if barcodeType != nil && !validation.ValidBarcodeTypes[*barcodeType] {
		return &toolError{outcome: "invalid", msg: "Ungültiger barcode_type."}
	}
	return nil
}

// cardError turns a card service error into a neutral tool error.
func cardError(err error) error { return serviceError(err, msgDuplicate, msgNotFound) }

// serviceError turns a service error into a neutral tool error. Active and
// deleted duplicates read the same, without any detail.
func serviceError(err error, duplicateMsg, notFoundMsg string) error {
	var dup *services.DuplicateCardError
	var verr *services.ValidationError
	switch {
	case errors.Is(err, services.ErrMerchantNotFound):
		return &toolError{outcome: "invalid", msg: msgMerchantNotFound}
	case errors.As(err, &dup), errors.Is(err, services.ErrDuplicate):
		return &toolError{outcome: "duplicate", msg: duplicateMsg}
	case errors.As(err, &verr):
		// Validation messages name fields and limits, never values (the card
		// status is checked before, see checkCardEnums).
		return &toolError{outcome: "invalid", msg: verr.Message}
	case errors.Is(err, services.ErrForbidden), errors.Is(err, services.ErrCardNotFound),
		errors.Is(err, services.ErrVoucherNotFound), errors.Is(err, services.ErrGiftCardNotFound):
		return &toolError{outcome: "not_found", msg: notFoundMsg}
	default:
		return &toolError{outcome: "error", msg: msgServerError}
	}
}

var ownerPermissions = &services.ResourcePermissions{CanView: true, CanEdit: true, CanDelete: true, IsOwner: true}

func toCardOutput(card *models.Card, perms *services.ResourcePermissions) CardOutput {
	out := CardOutput{
		ID:       card.ID.String(),
		Program:  card.Program,
		Status:   card.Status,
		HasNotes: strings.TrimSpace(card.Notes) != "",
	}
	if perms != nil {
		out.Permissions = PermissionsOutput{CanEdit: perms.CanEdit, CanDelete: perms.CanDelete, IsOwner: perms.IsOwner}
	}
	out.Merchant = toMerchantOutput(card.MerchantID, card.Merchant, card.MerchantName)
	out.Owner = toOwnerOutput(card.User)
	return out
}

// toMerchantOutput prefers the merchant record, which carries the current name;
// savedName is the copy from when the entry was saved, or free text without a
// merchant.
func toMerchantOutput(id *uuid.UUID, merchant *models.Merchant, savedName string) *MerchantOutput {
	name := savedName
	if merchant != nil && merchant.Name != "" {
		name = merchant.Name
	}
	if id == nil && name == "" {
		return nil
	}
	out := &MerchantOutput{Name: name}
	if id != nil {
		out.ID = id.String()
	}
	return out
}

func toOwnerOutput(user *models.User) *OwnerOutput {
	if user == nil {
		return nil
	}
	if name := strings.TrimSpace(user.DisplayName()); name != "" {
		return &OwnerOutput{Name: name}
	}
	return nil
}

// optional trims s and maps a blank result to nil, the service's "not set".
func optional(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// trimmed trims a given value; an empty result stays empty and clears the field.
func trimmed(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}

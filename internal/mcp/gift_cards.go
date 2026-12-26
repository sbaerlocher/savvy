package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"savvy/internal/models"
	"savvy/internal/services"
)

// Gift card tool names.
const (
	ToolListGiftCards      = "list_gift_cards"
	ToolGetGiftCard        = "get_gift_card"
	ToolCreateGiftCard     = "create_gift_card"
	ToolUpdateGiftCard     = "update_gift_card"
	ToolAddGiftCardBalance = "add_gift_card_balance"
)

const (
	msgGiftCardDuplicate   = "Diese Geschenkkarte existiert bereits. Bitte in savvy prüfen."
	msgGiftCardRateLimited = "Zu viele neue Geschenkkarten in kurzer Zeit. Bitte später erneut versuchen."
	msgBalanceRateLimited  = "Zu viele Aufladungen in kurzer Zeit. Bitte später erneut versuchen."
	msgBalanceNotLoaded    = "Das Guthaben wurde hinzugefügt, die Geschenkkarte konnte aber nicht geladen werden. Den Aufruf nicht wiederholen, sondern mit get_gift_card prüfen."
	msgGiftCardNotFound    = "Geschenkkarte nicht gefunden oder keine Berechtigung."
	msgInvalidGiftCardID   = "Ungültige gift_card_id."
)

// GiftCardPermissionsOutput is what the calling user may do with a gift card.
type GiftCardPermissionsOutput struct {
	CanEdit       bool `json:"can_edit" jsonschema:"the user may change it"`
	CanDelete     bool `json:"can_delete" jsonschema:"the user may delete it in savvy"`
	CanAddBalance bool `json:"can_add_balance" jsonschema:"the user may add balance"`
	IsOwner       bool `json:"is_owner" jsonschema:"the user owns it; otherwise it is shared with them"`
}

// GiftCardOutput is the allow-list of gift card fields an agent sees. It has
// no card number, PIN, barcode, notes or transactions, on purpose.
type GiftCardOutput struct {
	ID             string                    `json:"id" jsonschema:"gift card ID"`
	Merchant       *MerchantOutput           `json:"merchant,omitempty" jsonschema:"merchant of the gift card"`
	CurrentBalance float64                   `json:"current_balance" jsonschema:"balance left"`
	InitialBalance float64                   `json:"initial_balance" jsonschema:"initial balance including added balance"`
	Currency       string                    `json:"currency" jsonschema:"currency of the balances"`
	ExpiresAt      string                    `json:"expires_at,omitempty" jsonschema:"last valid day, YYYY-MM-DD; missing if it does not expire"`
	Status         string                    `json:"status" jsonschema:"active, expired or redeemed (no balance left)"`
	Owner          *OwnerOutput              `json:"owner,omitempty" jsonschema:"owner of the gift card"`
	Permissions    GiftCardPermissionsOutput `json:"permissions" jsonschema:"what the user may do with the gift card"`
	HasPIN         bool                      `json:"has_pin" jsonschema:"the gift card has a PIN; it is only visible in savvy"`
	HasNotes       bool                      `json:"has_notes" jsonschema:"the gift card has notes; their text is only visible in savvy"`
}

// GiftCardListOutput is the result of list_gift_cards.
type GiftCardListOutput struct {
	GiftCards []GiftCardOutput `json:"gift_cards" jsonschema:"the user's own and shared gift cards"`
}

// ListGiftCardsInput takes no parameters.
type ListGiftCardsInput struct{}

// GetGiftCardInput selects a gift card.
type GetGiftCardInput struct {
	GiftCardID string `json:"gift_card_id" jsonschema:"gift card ID from list_gift_cards"`
}

// CreateGiftCardInput is a new gift card. Exactly one of MerchantID and MerchantName.
type CreateGiftCardInput struct {
	MerchantID     string  `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName   string  `json:"merchant_name,omitempty" jsonschema:"merchant name; an unknown name creates the merchant"`
	CardNumber     string  `json:"card_number" jsonschema:"card number; stored, but never returned"`
	InitialBalance float64 `json:"initial_balance" jsonschema:"balance of the new gift card, greater than 0"`
	Currency       *string `json:"currency,omitempty" jsonschema:"CHF (default), EUR, USD or GBP"`
	ExpiresAt      string  `json:"expires_at,omitempty" jsonschema:"last valid day, YYYY-MM-DD"`
	PIN            *string `json:"pin,omitempty" jsonschema:"PIN; stored, but never returned"`
	BarcodeType    *string `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128 (default), QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Notes          *string `json:"notes,omitempty" jsonschema:"notes; stored, but never returned"`
}

// UpdateGiftCardInput changes a gift card. Omitted fields keep their value.
type UpdateGiftCardInput struct {
	GiftCardID     string   `json:"gift_card_id" jsonschema:"gift card ID from list_gift_cards"`
	MerchantID     string   `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName   string   `json:"merchant_name,omitempty" jsonschema:"name of an existing merchant; an update never creates a merchant"`
	Currency       *string  `json:"currency,omitempty" jsonschema:"CHF, EUR, USD or GBP; does not convert the balance"`
	ExpiresAt      *string  `json:"expires_at,omitempty" jsonschema:"last valid day, YYYY-MM-DD; empty removes it"`
	CardNumber     *string  `json:"card_number,omitempty" jsonschema:"new card number; stored, but never returned"`
	PIN            *string  `json:"pin,omitempty" jsonschema:"new PIN; empty removes it"`
	BarcodeType    *string  `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128, QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Notes          *string  `json:"notes,omitempty" jsonschema:"replaces the whole notes; empty removes them"`
	InitialBalance *float64 `json:"initial_balance,omitempty" jsonschema:"corrects the initial balance; the current balance moves by the same difference"`
}

// AddGiftCardBalanceInput tops up a gift card.
type AddGiftCardBalanceInput struct {
	GiftCardID string  `json:"gift_card_id" jsonschema:"gift card ID from list_gift_cards"`
	Amount     float64 `json:"amount" jsonschema:"amount to add in the gift card's currency, greater than 0"`
}

type giftCardTools struct {
	giftCards services.GiftCardServiceInterface
	authz     services.AuthzServiceInterface
	toolCalls services.MCPToolCallServiceInterface
}

func registerGiftCardTools(server *sdk.Server, t *giftCardTools) {
	notDestructive, destructive := false, true
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolListGiftCards,
		Description: "List the user's gift cards with their balance, own and shared. Card numbers, PINs and notes are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolListGiftCards, services.ScopeGiftCardsRead, t.list))
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolGetGiftCard,
		Description: "Get one gift card with its balance by ID. The card number, PIN and notes are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolGetGiftCard, services.ScopeGiftCardsRead, t.get))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolCreateGiftCard,
		Description: "Create a gift card owned by the user. Give merchant_id or merchant_name. " +
			"Number, PIN and notes are stored but never returned. At most 10 calls per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &notDestructive},
	}, handle(ToolCreateGiftCard, services.ScopeGiftCardsWrite, t.create))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolUpdateGiftCard,
		Description: "Change any field of a gift card the user may edit; the merchant has to exist. Omitted fields stay unchanged. " +
			"PIN and notes are replaced as a whole and you cannot read them: if has_pin or has_notes is true, ask the user before overwriting. " +
			"Use add_gift_card_balance for a top-up; initial_balance corrects a wrong amount and needs can_add_balance. " +
			"The number can be changed at most 10 times per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, handle(ToolUpdateGiftCard, services.ScopeGiftCardsWrite, t.update))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolAddGiftCardBalance,
		Description: "Add balance to a gift card after it was topped up at the merchant. This only records the top-up, it moves no money. " +
			"Every call adds the amount again: check get_gift_card before repeating a call. At most 10 calls per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &notDestructive},
	}, handle(ToolAddGiftCardBalance, services.ScopeGiftCardsWrite, t.addBalance))
}

func (t *giftCardTools) list(ctx context.Context, userID uuid.UUID, _ ListGiftCardsInput) (GiftCardListOutput, error) {
	giftCards, err := t.giftCards.GetUserGiftCards(ctx, userID)
	if err != nil {
		return GiftCardListOutput{}, giftCardError(err)
	}
	out := GiftCardListOutput{GiftCards: make([]GiftCardOutput, 0, len(giftCards))}
	for i := range giftCards {
		giftCard := &giftCards[i]
		perms := ownerGiftCardPermissions
		if giftCard.UserID == nil || *giftCard.UserID != userID {
			// ponytail: one lookup per shared gift card, like the REST list;
			// load all shares at once if users share many.
			perms, err = t.authz.CheckGiftCardAccess(ctx, userID, giftCard.ID)
			if errors.Is(err, services.ErrForbidden) {
				continue // share revoked since the list was read
			}
			if err != nil {
				return GiftCardListOutput{}, giftCardError(err)
			}
		}
		out.GiftCards = append(out.GiftCards, toGiftCardOutput(giftCard, perms))
	}
	return out, nil
}

func (t *giftCardTools) get(ctx context.Context, userID uuid.UUID, in GetGiftCardInput) (GiftCardOutput, error) {
	giftCardID, err := uuid.Parse(in.GiftCardID)
	if err != nil {
		return GiftCardOutput{}, &toolError{outcome: "invalid", msg: msgInvalidGiftCardID}
	}
	return giftCardResult(t.giftCards.GetForUser(ctx, userID, giftCardID))
}

func (t *giftCardTools) create(ctx context.Context, userID uuid.UUID, in CreateGiftCardInput) (GiftCardOutput, error) {
	// Counted first, so every call counts, rejected ones included.
	if err := checkLimit(ctx, t.toolCalls, userID, ToolCreateGiftCard, LimitedCalls, msgGiftCardRateLimited); err != nil {
		return GiftCardOutput{}, err
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return GiftCardOutput{}, err
	}
	create := services.GiftCardCreateInput{
		MerchantID:      optional(in.MerchantID),
		NewMerchantName: optional(in.MerchantName),
		CardNumber:      in.CardNumber,
		InitialBalance:  in.InitialBalance,
		Currency:        in.Currency,
		PIN:             trimmed(in.PIN),
		BarcodeType:     in.BarcodeType,
		Notes:           trimmed(in.Notes),
	}
	if strings.TrimSpace(in.ExpiresAt) != "" {
		day, err := parseDay(in.ExpiresAt, "expires_at")
		if err != nil {
			return GiftCardOutput{}, err
		}
		day = endOfDay(day)
		create.ExpiresAt = &day
	}
	giftCard, err := t.giftCards.CreateForUser(ctx, userID, create)
	return giftCardResult(giftCard, ownerGiftCardPermissions, err)
}

func (t *giftCardTools) update(ctx context.Context, userID uuid.UUID, in UpdateGiftCardInput) (GiftCardOutput, error) {
	giftCardID, err := uuid.Parse(in.GiftCardID)
	if err != nil {
		return GiftCardOutput{}, &toolError{outcome: "invalid", msg: msgInvalidGiftCardID}
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return GiftCardOutput{}, err
	}
	if err := checkNewNumber(ctx, t.toolCalls, userID, ToolUpdateGiftCard, "card_number", in.CardNumber); err != nil {
		return GiftCardOutput{}, err
	}
	update := services.GiftCardUpdateInput{
		MerchantID:     optional(in.MerchantID),
		MerchantName:   optional(in.MerchantName),
		Currency:       in.Currency,
		CardNumber:     in.CardNumber,
		PIN:            trimmed(in.PIN),
		BarcodeType:    in.BarcodeType,
		Notes:          trimmed(in.Notes),
		InitialBalance: in.InitialBalance,
	}
	if in.ExpiresAt != nil {
		var expiresAt time.Time // the zero time removes the date
		if strings.TrimSpace(*in.ExpiresAt) != "" {
			day, err := parseDay(*in.ExpiresAt, "expires_at")
			if err != nil {
				return GiftCardOutput{}, err
			}
			expiresAt = endOfDay(day)
		}
		update.ExpiresAt = &expiresAt
	}
	return giftCardResult(t.giftCards.UpdateForUser(ctx, userID, giftCardID, update))
}

func (t *giftCardTools) addBalance(ctx context.Context, userID uuid.UUID, in AddGiftCardBalanceInput) (GiftCardOutput, error) {
	if err := checkLimit(ctx, t.toolCalls, userID, ToolAddGiftCardBalance, LimitedCalls, msgBalanceRateLimited); err != nil {
		return GiftCardOutput{}, err
	}
	giftCardID, err := uuid.Parse(in.GiftCardID)
	if err != nil {
		return GiftCardOutput{}, &toolError{outcome: "invalid", msg: msgInvalidGiftCardID}
	}
	giftCard, perms, err := t.giftCards.AddBalanceForUser(ctx, userID, giftCardID, in.Amount)
	if errors.Is(err, services.ErrBalanceAddedNotLoaded) {
		// The general error text asks for a retry, which would add the amount twice.
		return GiftCardOutput{}, &toolError{outcome: "added_not_loaded", msg: msgBalanceNotLoaded}
	}
	return giftCardResult(giftCard, perms, err)
}

func giftCardResult(giftCard *models.GiftCard, perms *services.ResourcePermissions, err error) (GiftCardOutput, error) {
	if err != nil {
		return GiftCardOutput{}, giftCardError(err)
	}
	return toGiftCardOutput(giftCard, perms), nil
}

func giftCardError(err error) error {
	return serviceError(err, msgGiftCardDuplicate, msgGiftCardNotFound)
}

var ownerGiftCardPermissions = &services.ResourcePermissions{
	CanView: true, CanEdit: true, CanDelete: true, CanEditTransactions: true, IsOwner: true,
}

func toGiftCardOutput(g *models.GiftCard, perms *services.ResourcePermissions) GiftCardOutput {
	out := GiftCardOutput{
		ID:             g.ID.String(),
		Merchant:       toMerchantOutput(g.MerchantID, g.Merchant, g.MerchantName),
		CurrentBalance: g.GetCurrentBalance(),
		InitialBalance: g.InitialBalance,
		Currency:       g.Currency,
		Status:         g.GetComputedStatus(),
		Owner:          toOwnerOutput(g.User),
		Permissions: GiftCardPermissionsOutput{
			CanEdit: perms.CanEdit, CanDelete: perms.CanDelete, CanAddBalance: perms.CanAddBalance(), IsOwner: perms.IsOwner,
		},
		HasPIN:   g.PIN != "",
		HasNotes: strings.TrimSpace(g.Notes) != "",
	}
	if g.ExpiresAt != nil {
		out.ExpiresAt = g.ExpiresAt.UTC().Format(time.DateOnly)
	}
	return out
}

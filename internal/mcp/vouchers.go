package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"savvy/internal/models"
	"savvy/internal/services"
)

// Voucher tool names.
const (
	ToolListVouchers  = "list_vouchers"
	ToolGetVoucher    = "get_voucher"
	ToolCreateVoucher = "create_voucher"
	ToolUpdateVoucher = "update_voucher"
)

const (
	msgVoucherDuplicate   = "Dieser Gutschein existiert bereits. Bitte in savvy prüfen."
	msgVoucherRateLimited = "Zu viele neue Gutscheine in kurzer Zeit. Bitte später erneut versuchen."
	msgVoucherNotFound    = "Gutschein nicht gefunden oder keine Berechtigung."
	msgInvalidVoucherID   = "Ungültige voucher_id."
	msgInvalidDate        = "Ungültiges Datum in %s. Format: JJJJ-MM-TT."
)

// VoucherOutput is the allow-list of voucher fields an agent sees. It has no
// code, barcode or description text, on purpose.
type VoucherOutput struct {
	ID                string            `json:"id" jsonschema:"voucher ID"`
	Merchant          *MerchantOutput   `json:"merchant,omitempty" jsonschema:"merchant of the voucher"`
	Type              string            `json:"type" jsonschema:"percentage, fixed_amount, points_multiplier, bonus_points or free"`
	Value             float64           `json:"value" jsonschema:"percent, amount, multiplier or points, depending on type; 0 for free"`
	Currency          string            `json:"currency" jsonschema:"currency of a fixed_amount value and of min_purchase_amount"`
	MinPurchaseAmount float64           `json:"min_purchase_amount" jsonschema:"minimum purchase, 0 for none"`
	ValidFrom         string            `json:"valid_from" jsonschema:"first valid day, YYYY-MM-DD"`
	ValidUntil        string            `json:"valid_until" jsonschema:"last valid day, YYYY-MM-DD"`
	Status            string            `json:"status" jsonschema:"valid, inactive (not valid yet) or expired"`
	UsageLimitType    string            `json:"usage_limit_type" jsonschema:"single_use, one_per_customer, multiple_use_with_card or multiple_use_without_card"`
	Owner             *OwnerOutput      `json:"owner,omitempty" jsonschema:"owner of the voucher"`
	Permissions       PermissionsOutput `json:"permissions" jsonschema:"what the user may do with the voucher"`
	HasDescription    bool              `json:"has_description" jsonschema:"the voucher has a description; its text is only visible in savvy"`
}

// VoucherListOutput is the result of list_vouchers.
type VoucherListOutput struct {
	Vouchers []VoucherOutput `json:"vouchers" jsonschema:"the user's own and shared vouchers"`
}

// ListVouchersInput takes no parameters.
type ListVouchersInput struct{}

// GetVoucherInput selects a voucher.
type GetVoucherInput struct {
	VoucherID string `json:"voucher_id" jsonschema:"voucher ID from list_vouchers"`
}

// CreateVoucherInput is a new voucher. Exactly one of MerchantID and MerchantName.
type CreateVoucherInput struct {
	MerchantID        string   `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName      string   `json:"merchant_name,omitempty" jsonschema:"merchant name; an unknown name creates the merchant"`
	Code              string   `json:"code" jsonschema:"voucher code; stored, but never returned"`
	Type              string   `json:"type" jsonschema:"percentage, fixed_amount, points_multiplier, bonus_points or free"`
	Value             float64  `json:"value,omitempty" jsonschema:"percent, amount, multiplier or points; required unless type is free"`
	Currency          *string  `json:"currency,omitempty" jsonschema:"CHF (default), EUR, USD or GBP"`
	MinPurchaseAmount *float64 `json:"min_purchase_amount,omitempty" jsonschema:"minimum purchase, default 0"`
	ValidFrom         string   `json:"valid_from,omitempty" jsonschema:"first valid day, YYYY-MM-DD; default today"`
	ValidUntil        string   `json:"valid_until" jsonschema:"last valid day, YYYY-MM-DD"`
	UsageLimitType    *string  `json:"usage_limit_type,omitempty" jsonschema:"single_use (default), one_per_customer, multiple_use_with_card or multiple_use_without_card"`
	BarcodeType       *string  `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128 (default), QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Description       *string  `json:"description,omitempty" jsonschema:"description; stored, but never returned"`
}

// UpdateVoucherInput changes a voucher. Omitted fields keep their value.
type UpdateVoucherInput struct {
	VoucherID         string   `json:"voucher_id" jsonschema:"voucher ID from list_vouchers"`
	MerchantID        string   `json:"merchant_id,omitempty" jsonschema:"ID of an existing merchant"`
	MerchantName      string   `json:"merchant_name,omitempty" jsonschema:"name of an existing merchant; an update never creates a merchant"`
	Type              *string  `json:"type,omitempty" jsonschema:"percentage, fixed_amount, points_multiplier, bonus_points or free"`
	Value             *float64 `json:"value,omitempty" jsonschema:"percent, amount, multiplier or points"`
	Currency          *string  `json:"currency,omitempty" jsonschema:"CHF, EUR, USD or GBP"`
	MinPurchaseAmount *float64 `json:"min_purchase_amount,omitempty" jsonschema:"minimum purchase, 0 for none"`
	ValidFrom         string   `json:"valid_from,omitempty" jsonschema:"first valid day, YYYY-MM-DD"`
	ValidUntil        string   `json:"valid_until,omitempty" jsonschema:"last valid day, YYYY-MM-DD"`
	UsageLimitType    *string  `json:"usage_limit_type,omitempty" jsonschema:"single_use, one_per_customer, multiple_use_with_card or multiple_use_without_card"`
	Code              *string  `json:"code,omitempty" jsonschema:"new voucher code; stored, but never returned"`
	BarcodeType       *string  `json:"barcode_type,omitempty" jsonschema:"barcode type, for example CODE128, QR, EAN13, EAN8, CODE39, ITF, PDF417, AZTEC or DATAMATRIX"`
	Description       *string  `json:"description,omitempty" jsonschema:"replaces the whole description; empty removes it"`
}

type voucherTools struct {
	vouchers  services.VoucherServiceInterface
	authz     services.AuthzServiceInterface
	toolCalls services.MCPToolCallServiceInterface
	location  *time.Location
}

func registerVoucherTools(server *sdk.Server, t *voucherTools) {
	notDestructive, destructive := false, true
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolListVouchers,
		Description: "List the user's vouchers, own and shared. Codes and descriptions are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolListVouchers, services.ScopeVouchersRead, t.list))
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolGetVoucher,
		Description: "Get one voucher by ID. The code and description are never included.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handle(ToolGetVoucher, services.ScopeVouchersRead, t.get))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolCreateVoucher,
		Description: "Create a voucher owned by the user. Give merchant_id or merchant_name. " +
			"Code and description are stored but never returned. At most 10 calls per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &notDestructive},
	}, handle(ToolCreateVoucher, services.ScopeVouchersWrite, t.create))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolUpdateVoucher,
		Description: "Change any field of a voucher the user owns; the merchant has to exist. Omitted fields stay unchanged. " +
			"The description is replaced as a whole and you cannot read it: if has_description is true, ask the user before overwriting. " +
			"The code can be changed at most 10 times per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, handle(ToolUpdateVoucher, services.ScopeVouchersWrite, t.update))
}

func (t *voucherTools) list(ctx context.Context, userID uuid.UUID, _ ListVouchersInput) (VoucherListOutput, error) {
	vouchers, err := t.vouchers.GetUserVouchers(ctx, userID)
	if err != nil {
		return VoucherListOutput{}, voucherError(err)
	}
	out := VoucherListOutput{Vouchers: make([]VoucherOutput, 0, len(vouchers))}
	for i := range vouchers {
		perms := ownerPermissions
		if vouchers[i].UserID == nil || *vouchers[i].UserID != userID {
			// One lookup per shared voucher, see list_gift_cards.
			perms, err = t.authz.CheckVoucherAccess(ctx, userID, vouchers[i].ID)
			if errors.Is(err, services.ErrForbidden) {
				continue // share revoked since the list was read
			}
			if err != nil {
				return VoucherListOutput{}, voucherError(err)
			}
		}
		out.Vouchers = append(out.Vouchers, t.output(&vouchers[i], perms))
	}
	return out, nil
}

func (t *voucherTools) get(ctx context.Context, userID uuid.UUID, in GetVoucherInput) (VoucherOutput, error) {
	voucherID, err := uuid.Parse(in.VoucherID)
	if err != nil {
		return VoucherOutput{}, &toolError{outcome: "invalid", msg: msgInvalidVoucherID}
	}
	voucher, perms, err := t.vouchers.GetForUser(ctx, userID, voucherID)
	if err != nil {
		return VoucherOutput{}, voucherError(err)
	}
	return t.output(voucher, perms), nil
}

func (t *voucherTools) create(ctx context.Context, userID uuid.UUID, in CreateVoucherInput) (VoucherOutput, error) {
	// Counted first, so every call counts, rejected ones included.
	if err := checkLimit(ctx, t.toolCalls, userID, ToolCreateVoucher, LimitedCalls, msgVoucherRateLimited); err != nil {
		return VoucherOutput{}, err
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return VoucherOutput{}, err
	}
	if strings.TrimSpace(in.ValidFrom) == "" {
		in.ValidFrom = time.Now().In(t.location).Format(time.DateOnly)
	}
	validFrom, err := parseDay(in.ValidFrom, "valid_from")
	if err != nil {
		return VoucherOutput{}, err
	}
	validUntil, err := parseDay(in.ValidUntil, "valid_until")
	if err != nil {
		return VoucherOutput{}, err
	}
	voucher, err := t.vouchers.CreateForUser(ctx, userID, services.VoucherCreateInput{
		MerchantID:        optional(in.MerchantID),
		NewMerchantName:   optional(in.MerchantName),
		Code:              in.Code,
		Type:              in.Type,
		Value:             in.Value,
		Currency:          in.Currency,
		MinPurchaseAmount: in.MinPurchaseAmount,
		ValidFrom:         validFrom,
		ValidUntil:        endOfDay(validUntil),
		UsageLimitType:    in.UsageLimitType,
		BarcodeType:       in.BarcodeType,
		Description:       trimmed(in.Description),
	})
	if err != nil {
		return VoucherOutput{}, voucherError(err)
	}
	return t.output(voucher, ownerPermissions), nil
}

func (t *voucherTools) update(ctx context.Context, userID uuid.UUID, in UpdateVoucherInput) (VoucherOutput, error) {
	voucherID, err := uuid.Parse(in.VoucherID)
	if err != nil {
		return VoucherOutput{}, &toolError{outcome: "invalid", msg: msgInvalidVoucherID}
	}
	if err := checkMerchantChoice(in.MerchantID, in.MerchantName); err != nil {
		return VoucherOutput{}, err
	}
	if err := checkNewNumber(ctx, t.toolCalls, userID, ToolUpdateVoucher, "code", in.Code); err != nil {
		return VoucherOutput{}, err
	}
	update := services.VoucherUpdateInput{
		MerchantID:        optional(in.MerchantID),
		MerchantName:      optional(in.MerchantName),
		Type:              in.Type,
		Value:             in.Value,
		Currency:          in.Currency,
		MinPurchaseAmount: in.MinPurchaseAmount,
		UsageLimitType:    in.UsageLimitType,
		Code:              in.Code,
		BarcodeType:       in.BarcodeType,
		Description:       trimmed(in.Description),
	}
	if strings.TrimSpace(in.ValidFrom) != "" {
		day, err := parseDay(in.ValidFrom, "valid_from")
		if err != nil {
			return VoucherOutput{}, err
		}
		update.ValidFrom = &day
	}
	if strings.TrimSpace(in.ValidUntil) != "" {
		day, err := parseDay(in.ValidUntil, "valid_until")
		if err != nil {
			return VoucherOutput{}, err
		}
		day = endOfDay(day)
		update.ValidUntil = &day
	}
	voucher, perms, err := t.vouchers.UpdateForUser(ctx, userID, voucherID, update)
	if err != nil {
		return VoucherOutput{}, voucherError(err)
	}
	return t.output(voucher, perms), nil
}

func voucherError(err error) error {
	return serviceError(err, msgVoucherDuplicate, msgVoucherNotFound)
}

func (t *voucherTools) output(v *models.Voucher, perms *services.ResourcePermissions) VoucherOutput {
	return VoucherOutput{
		ID:                v.ID.String(),
		Merchant:          toMerchantOutput(v.MerchantID, v.Merchant, v.MerchantName),
		Type:              v.Type,
		Value:             v.Value,
		Currency:          v.Currency,
		MinPurchaseAmount: v.MinPurchaseAmount,
		ValidFrom:         v.ValidFrom.UTC().Format(time.DateOnly),
		ValidUntil:        v.ValidUntil.UTC().Format(time.DateOnly),
		Status:            v.StatusAt(time.Now().In(t.location)),
		UsageLimitType:    v.UsageLimitType,
		Owner:             toOwnerOutput(v.User),
		Permissions:       PermissionsOutput{CanEdit: perms.CanEdit, CanDelete: perms.CanDelete, IsOwner: perms.IsOwner},
		HasDescription:    strings.TrimSpace(v.Description) != "",
	}
}

// parseDay reads a YYYY-MM-DD date as the start of that day in UTC, the way
// the app stores dates.
func parseDay(raw, field string) (time.Time, error) {
	day, err := time.Parse(time.DateOnly, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, &toolError{outcome: "invalid", msg: fmt.Sprintf(msgInvalidDate, field)}
	}
	return day, nil
}

// endOfDay is how the app stores the last valid day.
func endOfDay(day time.Time) time.Time { return day.Add(24*time.Hour - time.Second) }

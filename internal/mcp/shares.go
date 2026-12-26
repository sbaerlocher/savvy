package mcp

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"savvy/internal/audit"
	"savvy/internal/logsafe"
	"savvy/internal/models"
	"savvy/internal/services"
)

// Share tool names. They serve all resources, selected by the type parameter.
const (
	ToolListShares  = "list_shares"
	ToolShareEntry  = "share_entry"
	ToolRemoveShare = "remove_share"
)

// ShareCalls limits share_entry per user and LimitWindow: every call can notify
// someone and tells whether an email address has an account.
const ShareCalls int64 = 50

const (
	msgInvalidShareType   = "Ungültiger type. Erlaubt: card, voucher, gift_card."
	msgInvalidEntryID     = "Ungültige id."
	msgEntryNotFound      = "Eintrag nicht gefunden oder keine Berechtigung."
	msgNotOwner           = "Nur der Besitzer kann Freigaben verwalten."
	msgRecipientNotFound  = "Kein savvy-Konto mit dieser E-Mail-Adresse gefunden."
	msgShareWithSelf      = "Der Eintrag gehört dir bereits."
	msgNotShared          = "Der Eintrag ist mit dieser E-Mail-Adresse nicht geteilt."
	msgVoucherShareRights = "Gutscheine lassen sich nur zum Ansehen teilen."
	msgTransactionsRight  = "can_edit_transactions gibt es nur bei Geschenkkarten."
	msgShareRateLimited   = "Zu viele Freigaben in kurzer Zeit. Bitte später erneut versuchen."
)

// EntryInput selects an entry of any resource.
type EntryInput struct {
	Type string `json:"type" jsonschema:"card, voucher or gift_card"`
	ID   string `json:"id" jsonschema:"ID of the card, voucher or gift card"`
}

// ShareEntryInput shares an entry or changes the rights of an existing share.
type ShareEntryInput struct {
	Type                string `json:"type" jsonschema:"card, voucher or gift_card"`
	ID                  string `json:"id" jsonschema:"ID of the card, voucher or gift card"`
	Email               string `json:"email" jsonschema:"email address of the recipient's savvy account"`
	CanEdit             *bool  `json:"can_edit,omitempty" jsonschema:"the recipient may change the entry; not for vouchers"`
	CanDelete           *bool  `json:"can_delete,omitempty" jsonschema:"the recipient may delete the entry; not for vouchers"`
	CanEditTransactions *bool  `json:"can_edit_transactions,omitempty" jsonschema:"the recipient may record spending; gift cards only"`
}

// RemoveShareInput ends a share.
type RemoveShareInput struct {
	Type  string `json:"type" jsonschema:"card, voucher or gift_card"`
	ID    string `json:"id" jsonschema:"ID of the card, voucher or gift card"`
	Email string `json:"email" jsonschema:"email address of the recipient, see list_shares"`
}

// ShareOutput is a recipient with their rights.
type ShareOutput struct {
	Name                string `json:"name" jsonschema:"recipient's full name"`
	Email               string `json:"email" jsonschema:"recipient's email address"`
	CanEdit             bool   `json:"can_edit" jsonschema:"the recipient may change the entry"`
	CanDelete           bool   `json:"can_delete" jsonschema:"the recipient may delete the entry"`
	CanEditTransactions bool   `json:"can_edit_transactions" jsonschema:"the recipient may record spending; gift cards only"`

	userID uuid.UUID
}

// SharesOutput is the state of an entry's shares after the call.
type SharesOutput struct {
	Shares []ShareOutput `json:"shares" jsonschema:"everyone the entry is shared with"`
}

type shareRights struct{ edit, remove, transactions bool }

// shareResource adapts one resource to the share tools. Update is nil for
// vouchers, which are always shared read-only.
type shareResource struct {
	scope  string
	access func(ctx context.Context, userID, id uuid.UUID) (*services.ResourcePermissions, error)
	list   func(ctx context.Context, id uuid.UUID) ([]ShareOutput, error)
	create func(ctx context.Context, userID, id, recipient uuid.UUID, r shareRights) error
	update func(ctx context.Context, userID, id, recipient uuid.UUID, r shareRights) error
	remove func(ctx context.Context, userID, id, recipient uuid.UUID) error
}

type shareTools struct {
	users     services.UserServiceInterface
	toolCalls services.MCPToolCallServiceInterface
	resources map[string]shareResource
}

// newShareTools covers the enabled resources. It returns nil when there is
// nothing to share.
func newShareTools(opts Options) *shareTools {
	if opts.ShareService == nil || opts.UserService == nil {
		return nil
	}
	s, authz := opts.ShareService, opts.AuthzService
	resources := map[string]shareResource{}
	if opts.EnableCards {
		resources["card"] = shareResource{
			scope: services.ScopeCardsWrite, access: authz.CheckCardAccess,
			list: func(ctx context.Context, id uuid.UUID) ([]ShareOutput, error) {
				shares, err := s.GetCardShares(ctx, id)
				return toShareOutputs(shares, func(x models.CardShare) ShareOutput {
					return shareOutput(x.SharedWithID, x.SharedWithUser, shareRights{edit: x.CanEdit, remove: x.CanDelete})
				}), err
			},
			create: func(ctx context.Context, userID, id, to uuid.UUID, r shareRights) error {
				return s.CreateCardShare(ctx, userID, id, to, r.edit, r.remove)
			},
			update: func(ctx context.Context, userID, id, to uuid.UUID, r shareRights) error {
				return s.UpdateCardShare(ctx, userID, id, to, r.edit, r.remove)
			},
			remove: s.DeleteCardShare,
		}
	}
	if opts.EnableVouchers {
		resources["voucher"] = shareResource{
			scope: services.ScopeVouchersWrite, access: authz.CheckVoucherAccess,
			list: func(ctx context.Context, id uuid.UUID) ([]ShareOutput, error) {
				shares, err := s.GetVoucherShares(ctx, id)
				return toShareOutputs(shares, func(x models.VoucherShare) ShareOutput {
					return shareOutput(x.SharedWithID, x.SharedWithUser, shareRights{})
				}), err
			},
			create: func(ctx context.Context, userID, id, to uuid.UUID, _ shareRights) error {
				return s.CreateVoucherShare(ctx, userID, id, to)
			},
			remove: s.DeleteVoucherShare,
		}
	}
	if opts.EnableGiftCards {
		resources["gift_card"] = shareResource{
			scope: services.ScopeGiftCardsWrite, access: authz.CheckGiftCardAccess,
			list: func(ctx context.Context, id uuid.UUID) ([]ShareOutput, error) {
				shares, err := s.GetGiftCardShares(ctx, id)
				return toShareOutputs(shares, func(x models.GiftCardShare) ShareOutput {
					return shareOutput(x.SharedWithID, x.SharedWithUser,
						shareRights{edit: x.CanEdit, remove: x.CanDelete, transactions: x.CanEditTransactions})
				}), err
			},
			create: func(ctx context.Context, userID, id, to uuid.UUID, r shareRights) error {
				return s.CreateGiftCardShare(ctx, userID, id, to, r.edit, r.remove, r.transactions)
			},
			update: func(ctx context.Context, userID, id, to uuid.UUID, r shareRights) error {
				return s.UpdateGiftCardShare(ctx, userID, id, to, r.edit, r.remove, r.transactions)
			},
			remove: s.DeleteGiftCardShare,
		}
	}
	if len(resources) == 0 {
		return nil
	}
	return &shareTools{users: opts.UserService, toolCalls: opts.ToolCalls, resources: resources}
}

func registerShareTools(server *sdk.Server, t *shareTools) {
	destructive := true
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolListShares,
		Description: "List who a card, voucher or gift card of the user is shared with, and their rights.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, handleScopes(ToolListShares, func(in EntryInput) ([]string, error) { return t.scopes(in.Type) }, t.listShares))
	sdk.AddTool(server, &sdk.Tool{
		Name: ToolShareEntry,
		Description: "Share a card, voucher or gift card the user owns with another savvy account, or change the rights of an existing share. " +
			"The recipient is notified and sees everything in savvy, including number or code, PIN and notes: " +
			"share only when the user asked for it and named the recipient. " +
			"Without rights the share is view-only; on an existing share omitted rights stay unchanged. At most 50 calls per hour.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, handleScopes(ToolShareEntry, func(in ShareEntryInput) ([]string, error) { return t.scopes(in.Type) }, t.share))
	sdk.AddTool(server, &sdk.Tool{
		Name:        ToolRemoveShare,
		Description: "Stop sharing a card, voucher or gift card of the user with one recipient. The entry itself stays.",
		Annotations: &sdk.ToolAnnotations{DestructiveHint: &destructive, IdempotentHint: true},
	}, handleScopes(ToolRemoveShare, func(in RemoveShareInput) ([]string, error) { return t.scopes(in.Type) }, t.remove))
}

// scopes are those a share tool needs for the resource: sharing and changing it.
func (t *shareTools) scopes(resourceType string) ([]string, error) {
	res, ok := t.resources[resourceType]
	if !ok {
		return nil, &toolError{outcome: "invalid", msg: msgInvalidShareType}
	}
	return []string{services.ScopeSharesWrite, res.scope}, nil
}

// owned resolves the entry and checks that the user owns it.
func (t *shareTools) owned(ctx context.Context, userID uuid.UUID, resourceType, rawID string) (shareResource, uuid.UUID, error) {
	res := t.resources[resourceType] // known, see scopes
	id, err := uuid.Parse(rawID)
	if err != nil {
		return res, id, &toolError{outcome: "invalid", msg: msgInvalidEntryID}
	}
	perms, err := res.access(ctx, userID, id)
	if errors.Is(err, services.ErrForbidden) {
		return res, id, &toolError{outcome: "not_found", msg: msgEntryNotFound}
	}
	if err != nil {
		return res, id, shareError(ctx, err)
	}
	if !perms.IsOwner {
		return res, id, &toolError{outcome: "denied", msg: msgNotOwner}
	}
	return res, id, nil
}

func (t *shareTools) listShares(ctx context.Context, userID uuid.UUID, in EntryInput) (SharesOutput, error) {
	res, id, err := t.owned(ctx, userID, in.Type, in.ID)
	if err != nil {
		return SharesOutput{}, err
	}
	return shareList(ctx, res, id)
}

func (t *shareTools) share(ctx context.Context, userID uuid.UUID, in ShareEntryInput) (SharesOutput, error) {
	if err := checkLimit(ctx, t.toolCalls, userID, ToolShareEntry, ShareCalls, msgShareRateLimited); err != nil {
		return SharesOutput{}, err
	}
	if err := checkShareRights(in); err != nil {
		return SharesOutput{}, err
	}
	res, id, err := t.owned(ctx, userID, in.Type, in.ID)
	if err != nil {
		return SharesOutput{}, err
	}
	recipient, err := t.users.GetUserByEmail(ctx, strings.TrimSpace(in.Email))
	if errors.Is(err, services.ErrUserNotFound) {
		return SharesOutput{}, &toolError{outcome: "invalid", msg: msgRecipientNotFound}
	}
	if err != nil {
		return SharesOutput{}, shareError(ctx, err)
	}
	if recipient.ID == userID {
		return SharesOutput{}, &toolError{outcome: "invalid", msg: msgShareWithSelf}
	}

	ctx = audit.AddUserIDToContext(ctx, userID)
	err = res.apply(ctx, userID, id, recipient.ID, in)
	if errors.Is(err, services.ErrAlreadyShared) {
		// A concurrent call created the share: now it can be updated.
		err = res.apply(ctx, userID, id, recipient.ID, in)
	}
	if err != nil {
		return SharesOutput{}, shareError(ctx, err)
	}
	return shareList(ctx, res, id)
}

// apply creates the share or changes the given rights of an existing one.
func (res shareResource) apply(ctx context.Context, userID, id, recipient uuid.UUID, in ShareEntryInput) error {
	current, err := res.list(ctx, id)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(current, func(s ShareOutput) bool { return s.userID == recipient })
	if i < 0 {
		return res.create(ctx, userID, id, recipient, in.rights(shareRights{}))
	}
	s := current[i]
	before := shareRights{edit: s.CanEdit, remove: s.CanDelete, transactions: s.CanEditTransactions}
	after := in.rights(before)
	if res.update == nil || after == before {
		return nil
	}
	return res.update(ctx, userID, id, recipient, after)
}

func (t *shareTools) remove(ctx context.Context, userID uuid.UUID, in RemoveShareInput) (SharesOutput, error) {
	res, id, err := t.owned(ctx, userID, in.Type, in.ID)
	if err != nil {
		return SharesOutput{}, err
	}
	current, err := res.list(ctx, id)
	if err != nil {
		return SharesOutput{}, shareError(ctx, err)
	}
	email := strings.TrimSpace(in.Email)
	i := slices.IndexFunc(current, func(s ShareOutput) bool { return s.Email != "" && strings.EqualFold(s.Email, email) })
	if i < 0 {
		return SharesOutput{}, &toolError{outcome: "not_found", msg: msgNotShared}
	}
	if err := res.remove(audit.AddUserIDToContext(ctx, userID), userID, id, current[i].userID); err != nil {
		return SharesOutput{}, shareError(ctx, err)
	}
	return shareList(ctx, res, id)
}

// checkShareRights refuses rights the resource does not have, instead of
// dropping them silently.
func checkShareRights(in ShareEntryInput) error {
	set := func(flag *bool) bool { return flag != nil && *flag }
	if in.Type == "voucher" && (set(in.CanEdit) || set(in.CanDelete) || set(in.CanEditTransactions)) {
		return &toolError{outcome: "invalid", msg: msgVoucherShareRights}
	}
	if in.Type != "gift_card" && set(in.CanEditTransactions) {
		return &toolError{outcome: "invalid", msg: msgTransactionsRight}
	}
	return nil
}

// rights applies the given flags to the current rights.
func (in ShareEntryInput) rights(r shareRights) shareRights {
	for _, f := range []struct {
		given *bool
		field *bool
	}{{in.CanEdit, &r.edit}, {in.CanDelete, &r.remove}, {in.CanEditTransactions, &r.transactions}} {
		if f.given != nil {
			*f.field = *f.given
		}
	}
	return r
}

// shareError maps a lost ownership or share race; everything else is internal.
func shareError(ctx context.Context, err error) error {
	if errors.Is(err, services.ErrNotOwner) {
		return &toolError{outcome: "denied", msg: msgNotOwner}
	}
	slog.ErrorContext(ctx, "MCP share tool failed", "error", logsafe.Error(err))
	return &toolError{outcome: "error", msg: msgServerError}
}

func shareList(ctx context.Context, res shareResource, id uuid.UUID) (SharesOutput, error) {
	shares, err := res.list(ctx, id)
	if err != nil {
		return SharesOutput{}, shareError(ctx, err)
	}
	return SharesOutput{Shares: shares}, nil
}

func toShareOutputs[T any](shares []T, convert func(T) ShareOutput) []ShareOutput {
	out := make([]ShareOutput, 0, len(shares))
	for _, s := range shares {
		out = append(out, convert(s))
	}
	return out
}

func shareOutput(userID uuid.UUID, user *models.User, r shareRights) ShareOutput {
	out := ShareOutput{CanEdit: r.edit, CanDelete: r.remove, CanEditTransactions: r.transactions, userID: userID}
	if user != nil {
		out.Name, out.Email = strings.TrimSpace(user.DisplayName()), user.Email
	}
	return out
}

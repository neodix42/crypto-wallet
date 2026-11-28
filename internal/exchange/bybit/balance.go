package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

type BalancePurpose uint8

const (
	BalancePurposeTransfer BalancePurpose = iota + 1
	BalancePurposeSpot
	BalancePurposeWithdrawal
)

type BalanceResponseField string

const (
	BalanceResponseShape       BalanceResponseField = "SHAPE"
	BalanceResponseAccountType BalanceResponseField = "ACCOUNT_TYPE"
	BalanceResponseAccountID   BalanceResponseField = "ACCOUNT_ID"
	BalanceResponseMemberID    BalanceResponseField = "MEMBER_ID"
	BalanceResponseCoin        BalanceResponseField = "COIN"
	BalanceResponseWallet      BalanceResponseField = "WALLET"
	BalanceResponseTransfer    BalanceResponseField = "TRANSFER"
	BalanceResponseSafe        BalanceResponseField = "SAFE"
	BalanceResponseLTV         BalanceResponseField = "LTV"
)

// BalanceResponseError contains only a closed field category. Provider values,
// credentials, account identifiers and raw JSON never become diagnostic text.
type BalanceResponseError struct{ Field BalanceResponseField }

func (e *BalanceResponseError) Error() string {
	switch e.Field {
	case BalanceResponseShape, BalanceResponseAccountType, BalanceResponseAccountID, BalanceResponseMemberID, BalanceResponseCoin, BalanceResponseWallet, BalanceResponseTransfer, BalanceResponseSafe, BalanceResponseLTV:
		return "Bybit returned a missing or invalid single-coin balance field (" + string(e.Field) + ")"
	default:
		return ErrInvalidResponse.Error()
	}
}

func (e *BalanceResponseError) Unwrap() error { return ErrInvalidResponse }

// AccountBalance retains the own-transfer compatibility contract. Spot and
// withdrawal callers use AccountBalanceForPurpose to avoid querying an unrelated
// destination wallet's transfer availability.
func (c *Client) AccountBalance(ctx context.Context, kind, coin string) (Balance, error) {
	return c.AccountBalanceForPurpose(ctx, kind, coin, BalancePurposeTransfer)
}

// AccountBalanceForPurpose constructs only documented own-UID reads. Internal
// transfers name their destination pool; spot and withdrawal observations stay
// within the selected wallet. UNIFIED exits additionally request the loan cap.
// https://bybit-exchange.github.io/docs/faq#why-is-my-balance-sufficient-but-withdrawal-or-transfer-requests-report-insufficient-balance
func (c *Client) AccountBalanceForPurpose(ctx context.Context, kind, coin string, purpose BalancePurpose) (Balance, error) {
	if !accountType(kind) || !coinName(coin) {
		return Balance{}, ErrInvalidRequest
	}
	query := url.Values{"accountType": {kind}, "coin": {coin}, "withTransferSafeAmount": {"1"}}
	switch purpose {
	case BalancePurposeTransfer:
		if kind == "UNIFIED" {
			query.Set("toAccountType", "FUND")
			query.Set("withLtvTransferSafeAmount", "1")
		} else {
			query.Set("toAccountType", "UNIFIED")
		}
	case BalancePurposeSpot:
		if kind != "UNIFIED" {
			return Balance{}, ErrInvalidRequest
		}
	case BalancePurposeWithdrawal:
		if kind != "FUND" {
			return Balance{}, ErrInvalidRequest
		}
	default:
		return Balance{}, ErrInvalidRequest
	}
	var raw map[string]json.RawMessage
	if err := c.get(ctx, "/v5/asset/transfer/query-account-coin-balance", query, true, &raw); err != nil {
		if errors.Is(err, ErrInvalidResponse) {
			return Balance{}, &BalanceResponseError{Field: BalanceResponseShape}
		}
		return Balance{}, err
	}
	return parseSingleCoinBalance(raw, kind, coin, purpose)
}

func balanceString(raw map[string]json.RawMessage, key string, required bool) (string, bool) {
	for name := range raw {
		if name != key && strings.EqualFold(name, key) {
			return "", false
		}
	}
	return inventoryString(raw, key, required)
}

func parseSingleCoinBalance(raw map[string]json.RawMessage, kind, coin string, purpose BalancePurpose) (Balance, error) {
	invalid := func(field BalanceResponseField) (Balance, error) {
		return Balance{}, &BalanceResponseError{Field: field}
	}
	var result Balance
	value, valid := balanceString(raw, "accountType", true)
	if !valid || value != kind {
		return invalid(BalanceResponseAccountType)
	}
	result.AccountType = value
	value, valid = balanceString(raw, "memberId", true)
	if !valid || !inventoryMemberID(value) {
		return invalid(BalanceResponseMemberID)
	}
	result.MemberID = value
	// accountId is a provider business-account diagnostic, not the API-key UID
	// proof. No trusted business-account ID is available for an ownership match.
	value, valid = balanceString(raw, "accountId", false)
	if valid && identifier(value, 128) {
		result.AccountID = value
	}
	var amounts map[string]json.RawMessage
	if json.Unmarshal(raw["balance"], &amounts) != nil || amounts == nil {
		return invalid(BalanceResponseShape)
	}
	value, valid = balanceString(amounts, "coin", true)
	if !valid || value != coin {
		return invalid(BalanceResponseCoin)
	}
	result.Balance.Coin = value
	for _, field := range []struct {
		key      string
		target   *string
		required bool
		category BalanceResponseField
	}{
		{"walletBalance", &result.Balance.WalletBalance, true, BalanceResponseWallet},
		{"transferBalance", &result.Balance.TransferBalance, true, BalanceResponseTransfer},
		{"transferSafeAmount", &result.Balance.TransferSafeAmount, purpose == BalancePurposeWithdrawal, BalanceResponseSafe},
		{"ltvTransferSafeAmount", &result.Balance.LtvTransferSafeAmount, false, BalanceResponseLTV},
	} {
		value, valid := balanceString(amounts, field.key, field.required)
		if !valid || field.required && value == "" || value != "" && !decimal(value, false) {
			return invalid(field.category)
		}
		*field.target = value
	}
	return result, nil
}

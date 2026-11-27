package bybit

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
)

// InventoryBalance is a venue ledger observation, not an on-chain balance or
// withdrawal authorization. An absent transferable amount stays unknown.
type InventoryBalance struct {
	Coin, WalletBalance, TransferBalance string
	Equity, BorrowAmount, SpotBorrow     string
	TransferKnown                        bool
}

type InventoryAccount struct {
	AccountType, MemberID string
	Rows                  []InventoryBalance
}

const inventoryRowLimit = 4096

func inventoryString(raw map[string]json.RawMessage, key string, required bool) (string, bool) {
	v, ok := raw[key]
	if !ok {
		return "", !required
	}
	var s string
	ok = json.Unmarshal(v, &s) == nil && string(v) != "null"
	return s, ok
}

func inventoryDecimal(s string, signed bool) bool {
	if signed && strings.HasPrefix(s, "-") {
		return decimal(strings.TrimPrefix(s, "-"), true)
	}
	return decimal(s, false)
}

func parseInventoryRows(raw json.RawMessage, unified bool) ([]InventoryBalance, error) {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > inventoryRowLimit {
		return nil, ErrInvalidResponse
	}
	out := make([]InventoryBalance, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		coin, ok := inventoryString(row, "coin", true)
		wallet, wok := inventoryString(row, "walletBalance", true)
		if !ok || !wok || !coinName(coin) || seen[coin] || !inventoryDecimal(wallet, unified) {
			return nil, ErrInvalidResponse
		}
		seen[coin] = true
		balance := InventoryBalance{Coin: coin, WalletBalance: wallet}
		if unified {
			for key, destination := range map[string]*string{"equity": &balance.Equity, "borrowAmount": &balance.BorrowAmount, "spotBorrow": &balance.SpotBorrow} {
				value, valid := inventoryString(row, key, false)
				if !valid || value != "" && !inventoryDecimal(value, key == "equity") {
					return nil, ErrInvalidResponse
				}
				*destination = value
			}
		} else {
			value, valid := inventoryString(row, "transferBalance", false)
			if !valid || value != "" && !decimal(value, false) {
				return nil, ErrInvalidResponse
			}
			balance.TransferBalance, balance.TransferKnown = value, value != ""
		}
		out = append(out, balance)
	}
	return out, nil
}

func inventoryMemberID(value string) bool {
	if value == "" || len(value) > 32 || value[0] == '0' {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func (c *Client) inventoryTransfers(ctx context.Context, kind string, coins []string) (InventoryAccount, error) {
	query := url.Values{"accountType": {kind}}
	if kind == "UNIFIED" {
		if len(coins) == 0 || len(coins) > 10 {
			return InventoryAccount{}, ErrInvalidRequest
		}
		coins = append([]string(nil), coins...)
		sort.Strings(coins)
		for i, coin := range coins {
			if !coinName(coin) || i > 0 && coin == coins[i-1] {
				return InventoryAccount{}, ErrInvalidRequest
			}
		}
		query.Set("coin", strings.Join(coins, ","))
	} else if kind != "FUND" || len(coins) != 0 {
		return InventoryAccount{}, ErrInvalidRequest
	}
	var raw map[string]json.RawMessage
	if err := c.get(ctx, "/v5/asset/transfer/query-account-coins-balance", query, true, &raw); err != nil {
		return InventoryAccount{}, err
	}
	account, ok := inventoryString(raw, "accountType", true)
	member, mok := inventoryString(raw, "memberId", true)
	if !ok || !mok || account != kind || !inventoryMemberID(member) {
		return InventoryAccount{}, ErrInvalidResponse
	}
	rows, err := parseInventoryRows(raw["balance"], false)
	if err != nil {
		return InventoryAccount{}, err
	}
	if kind == "UNIFIED" {
		for _, row := range rows {
			i := sort.SearchStrings(coins, row.Coin)
			if i >= len(coins) || coins[i] != row.Coin {
				return InventoryAccount{}, ErrInvalidResponse
			}
		}
	}
	return InventoryAccount{AccountType: kind, MemberID: member, Rows: rows}, nil
}

// FundingInventory omits coin exactly as documented to enumerate Funding.
func (c *Client) FundingInventory(ctx context.Context) (InventoryAccount, error) {
	return c.inventoryTransfers(ctx, "FUND", nil)
}

// UnifiedTransferBalances uses the documented ten-coin maximum. Missing rows
// are not synthesized and availableToWithdraw is deliberately never consumed.
func (c *Client) UnifiedTransferBalances(ctx context.Context, coins []string) (InventoryAccount, error) {
	return c.inventoryTransfers(ctx, "UNIFIED", coins)
}

// UnifiedInventory enumerates nonzero holdings/liabilities. Wallet balance and
// debt do not imply transferable availability; that is observed separately.
func (c *Client) UnifiedInventory(ctx context.Context) (InventoryAccount, error) {
	var raw map[string]json.RawMessage
	if err := c.get(ctx, "/v5/account/wallet-balance", url.Values{"accountType": {"UNIFIED"}}, true, &raw); err != nil {
		return InventoryAccount{}, err
	}
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw["list"], &list) != nil || len(list) != 1 {
		return InventoryAccount{}, ErrInvalidResponse
	}
	kind, ok := inventoryString(list[0], "accountType", true)
	if !ok || kind != "UNIFIED" {
		return InventoryAccount{}, ErrInvalidResponse
	}
	rows, err := parseInventoryRows(list[0]["coin"], true)
	if err != nil {
		return InventoryAccount{}, err
	}
	return InventoryAccount{AccountType: kind, Rows: rows}, nil
}

package walletcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
)

func transferOptionsCall(t *testing.T, c *core, from, cursor string) exchangeTransferOptionsPage {
	t.Helper()
	out, err := c.handle(message("exchangeTransferOptions", map[string]string{"fromAccountType": from, "cursor": cursor}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(exchangeTransferOptionsPage)
}

func TestTransferOptionsOnlyExposeFreshSafePositiveOwnPoolFundsWithoutWalletRoutes(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		t.Run(from, func(t *testing.T) {
			c, api, path := inventoryCoordinator(t)
			rows := []bybit.InventoryBalance{inventoryBalance("HYPE", "0", "0"), inventoryBalance("VENUECOIN", "9", "8"), inventoryBalance("TINY", "0.000000000000000001", "0.000000000000000001"), inventoryBalance("RESERVED", "3", "3")}
			if from == "FUND" {
				api.funding.Rows = rows
			} else {
				api.unified.Rows = rows
			}
			reads := []string{}
			api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
				reads = append(reads, kind+":"+coin)
				if kind != from {
					t.Error("options read another custody pool")
				}
				value := ownTransferBalance(kind, coin)
				switch coin {
				case "VENUECOIN":
					value.Balance.TransferSafeAmount = "2.000000000000000001"
				case "TINY":
					value.Balance.WalletBalance = "0.000000000000000001"
				case "RESERVED":
					value.Balance.TransferSafeAmount = "0"
				default:
					t.Error("zero ledger row acquired a false positive read")
				}
				return value, nil
			}
			page := transferOptionsCall(t, c, from, "")
			if !page.Complete || page.Total != 4 || len(page.Coins) != 2 || len(page.CheckedCoins) != 4 || len(page.Unknown) != 0 || len(reads) != 3 {
				t.Fatal(page, reads)
			}
			values := map[string]string{}
			for _, value := range page.Coins {
				values[value.Coin] = value.Available
				if value.ObservedAt == "" {
					t.Fatal("untimed safe observation")
				}
			}
			if values["VENUECOIN"] != "2.000000000000000001" || values["TINY"] != "0.000000000000000001" {
				t.Fatal(values)
			}
			if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("options read changed economic state")
			}
			encoded, _ := json.Marshal(page)
			if strings.Contains(string(encoded), "memberId") || strings.Contains(string(encoded), "credential") {
				t.Fatal("private account scope exposed")
			}
		})
	}
}

func TestTransferOptionsIsolateUnknownAmountsAndRequireExactUIDCoinPool(t *testing.T) {
	for _, failure := range []string{"uid", "coin", "pool", "missing-account", "malformed-safe", "unavailable"} {
		t.Run(failure, func(t *testing.T) {
			c, api, _ := inventoryCoordinator(t)
			api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("GOOD", "2", "2"), inventoryBalance("BAD", "2", "2")}
			api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
				value := ownTransferBalance(kind, coin)
				if coin == "BAD" {
					switch failure {
					case "uid":
						value.MemberID = "456"
					case "coin":
						value.Balance.Coin = "GOOD"
					case "pool":
						value.AccountType = "UNIFIED"
					case "missing-account":
						value.AccountID = ""
					case "malformed-safe":
						value.Balance.TransferSafeAmount = "NaN"
					case "unavailable":
						return bybit.Balance{}, bybit.ErrUnavailable
					}
				}
				return value, nil
			}
			page := transferOptionsCall(t, c, "FUND", "")
			if len(page.Coins) != 1 || page.Coins[0].Coin != "GOOD" || len(page.Unknown) != 1 || page.Unknown[0].Coin != "BAD" || page.Unknown[0].Error == "" {
				t.Fatal(page)
			}
		})
	}
}

func TestTransferOptionsEnumeratePast256WithBoundedFreshReadsAndScopedCursors(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	for i := 0; i < 300; i++ {
		api.funding.Rows = append(api.funding.Rows, inventoryBalance(fmt.Sprintf("C%04d", i), "1", "1"))
	}
	reads := 0
	api.balanceHook = func(kind, coin string) (bybit.Balance, error) { reads++; return ownTransferBalance(kind, coin), nil }
	page := transferOptionsCall(t, c, "FUND", "")
	first, next := page.Cursor, page.NextCursor
	seen := map[string]bool{}
	for {
		if len(page.Coins) > 32 || len(page.CheckedCoins) > 32 || page.Total != 300 {
			t.Fatal(page)
		}
		for _, value := range page.Coins {
			if seen[value.Coin] {
				t.Fatal("duplicate option")
			}
			seen[value.Coin] = true
		}
		if page.Complete {
			break
		}
		page = transferOptionsCall(t, c, "FUND", page.NextCursor)
	}
	if len(seen) != 300 || reads != 300 || api.fundingReads != 1 || api.unifiedReads != 0 {
		t.Fatal("options truncated or mixed enumerations", len(seen), reads)
	}
	previous := transferOptionsCall(t, c, "FUND", first)
	if previous.Cursor != first || previous.NextCursor != next || api.fundingReads != 1 || reads != 332 {
		t.Fatal("Previous reenumerated or reused stale safe amounts")
	}
	for _, from := range []string{"UNIFIED", "FUND"} {
		if from == "FUND" {
			c.transferOptions[from].created = time.Now().Add(-11 * time.Minute)
		}
		body, _ := json.Marshal(map[string]string{"fromAccountType": from, "cursor": next})
		if _, err := c.exchangeTransferOptionsAt(0, body); err == nil {
			t.Fatal("foreign or expired transfer-options cursor accepted")
		}
	}
}

func TestTransferOptionsRejectCallerScopeAndDiscardChangedConnection(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	for _, body := range []string{`{}`, `{"fromAccountType":"FUND","coin":"BTC"}`, `{"fromAccountType":"FUND","memberId":"123"}`, `{"fromAccountType":"SPOT"}`, `{"FromAccountType":"FUND"}`, `{"fromAccountType":null}`, `{"fromAccountType":"FUND","cursor":null}`} {
		if _, err := c.exchangeTransferOptionsAt(0, []byte(body)); err == nil {
			t.Fatal("caller supplied unreviewed transfer-read authority", body)
		}
	}
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("BTC", "1", "1")}
	api.onRead = func(context.Context) {
		state := readPublicState(t, path)
		state["exchangeConnected"] = false
		writePublicState(t, path, state)
	}
	if _, err := c.handle(message("exchangeTransferOptions", map[string]string{"fromAccountType": "FUND"})); err == nil {
		t.Fatal("disconnected safe options published")
	}
	if api.posts != 0 {
		t.Fatal("failed observation acquired transfer authority")
	}
}

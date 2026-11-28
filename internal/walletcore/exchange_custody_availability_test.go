package walletcore

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"localwallet/internal/exchange/bybit"
)

func TestCustodyAvailabilityDistinguishesInternalSpotAndWithdrawalPurposes(t *testing.T) {
	for _, purpose := range []exchangeCustodyPurpose{exchangeTransferToUnified, exchangeTransferToFunding, exchangeSpotNoBorrow} {
		for _, scenario := range []struct{ name, wallet, transfer, safe, ltv, want, outgoing string }{
			{"conditional empty", "1549.606", "1549.606", "", "", "1549.606", "1549.606"},
			{"transfer ceiling", "1549.606", "1200", "", "", "1200", "1200"},
			{"wallet ceiling", "20", "30", "", "", "20", "20"},
			{"withdrawal cap not internal", "1549.606", "1549.606", "1000", "", "1549.606", "1549.606"},
			{"ltv applies only to outgoing", "1549.606", "1549.606", "", "1000.00000001", "1549.606", "1000.00000001"},
			{"withdrawal zero not internal", "1549.606", "1549.606", "0", "", "1549.606", "1549.606"},
			{"ltv zero not spot", "1549.606", "1549.606", "", "0", "1549.606", "0"},
			{"zero transfer", "1549.606", "0", "", "", "0", "0"},
			{"unknown transfer", "1549.606", "", "", "", "", ""},
			{"unknown wallet", "", "1549.606", "", "", "", ""},
			{"malformed safe", "1549.606", "1549.606", "NaN", "", "", ""},
			{"malformed ltv", "1549.606", "1549.606", "", "NaN", "", ""},
		} {
			t.Run(fmt.Sprintf("%s/purpose%d", scenario.name, purpose), func(t *testing.T) {
				balance := ownTransferBalance("UNIFIED", "USDT")
				balance.Balance.WalletBalance, balance.Balance.TransferBalance = scenario.wallet, scenario.transfer
				balance.Balance.TransferSafeAmount, balance.Balance.LtvTransferSafeAmount = scenario.safe, scenario.ltv
				want := scenario.want
				if purpose == exchangeTransferToFunding {
					want = scenario.outgoing
				}
				got, err := exchangeCustodyAvailable(balance, purpose)
				if want == "" && err == nil || want != "" && (err != nil || got != want) {
					t.Fatal("custody availability confused the action's actual limits", got, err, scenario, purpose)
				}
				if scenario.safe == "" {
					if _, err := exchangeSafeBalance(balance); err == nil {
						t.Fatal("withdrawal inherited the conditional-field custody policy")
					}
				} else if scenario.safe == "0" {
					if safe, err := exchangeSafeBalance(balance); err != nil || safe != "0" {
						t.Fatal("withdrawal bypassed its explicit zero safe cap", safe, err)
					}
				}
			})
		}
	}
}

func TestTransferOptionsShowUSDTWithConditionalWithdrawalCap(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		c, api, path := inventoryCoordinator(t)
		rows := []bybit.InventoryBalance{inventoryBalance("HYPE", "0", "0"), inventoryBalance("USDT", "1549.606", "1549.606")}
		if from == "FUND" {
			api.funding.Rows = rows
		} else {
			api.unified.Rows = rows
		}
		api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
			balance := ownTransferBalance(pool, coin)
			balance.Balance.WalletBalance, balance.Balance.TransferBalance, balance.Balance.TransferSafeAmount = "1549.606", "1549.606", "0"
			return balance, nil
		}
		page := transferOptionsCall(t, c, from, "")
		if len(page.Coins) != 1 || page.Coins[0].Coin != "USDT" || page.Coins[0].Available != "1549.606" || len(page.Unknown) != 0 || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
			t.Fatal("positive USDT was hidden by a conditionally empty withdrawal cap", page)
		}
	}
}

func TestTransferOptionsPrioritizeSelectedLedgerCoinPastFirstPage(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	for i := 0; i < 100; i++ {
		api.funding.Rows = append(api.funding.Rows, inventoryBalance(fmt.Sprintf("COIN%03d", i), "1", "1"))
	}
	api.funding.Rows = append(api.funding.Rows, inventoryBalance("USDT", "1549.606", "1549.606"))
	reads := []string{}
	api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
		reads = append(reads, coin)
		return ownTransferBalance(pool, coin), nil
	}
	out, err := c.handle(message("exchangeTransferOptions", map[string]string{"fromAccountType": "FUND", "cursor": "", "coin": "USDT"}))
	if err != nil {
		t.Fatal(err)
	}
	page := out.(exchangeTransferOptionsPage)
	if len(reads) != 32 || reads[0] != "USDT" || page.CheckedCoins[0] != "USDT" || page.Coins[0].Coin != "USDT" || page.Total != 101 || page.Complete {
		t.Fatal("clicked ledger coin waited behind unrelated pages", page, reads)
	}
	seen := map[string]bool{}
	for {
		for _, coin := range page.CheckedCoins {
			if seen[coin] {
				t.Fatal("prioritized pagination duplicated a coin", coin)
			}
			seen[coin] = true
		}
		if page.Complete {
			break
		}
		page = transferOptionsCall(t, c, "FUND", page.NextCursor)
	}
	if len(seen) != 101 {
		t.Fatal("priority selection truncated the source inventory", len(seen))
	}
	for _, body := range []string{`{"fromAccountType":"FUND","coin":"UNKNOWN"}`, `{"fromAccountType":"FUND","coin":"USDT","cursor":"nonempty"}`, `{"fromAccountType":"FUND","Coin":"USDT"}`, `{"fromAccountType":"FUND","coin":null}`, `{"fromAccountType":"FUND","coin":"lowercase"}`} {
		if _, err := c.exchangeTransferOptionsAt(0, []byte(body)); err == nil {
			t.Fatal("caller fabricated a selected asset or mixed pagination scopes", body)
		}
	}
}

func TestVenueTransfersExecuteExactFreshUSDTDespiteConditionalWithdrawalCap(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		c, api, _, path := venueCoordinator(t)
		reads := 0
		api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
			reads++
			balance := ownTransferBalance(pool, coin)
			balance.Balance.WalletBalance, balance.Balance.TransferBalance, balance.Balance.TransferSafeAmount = "1549.606", "1549.606", "0"
			return balance, nil
		}
		out, err := c.handle(message("exchangeVenueTransfer", map[string]string{"coin": "USDT", "amount": "1549.606", "fromAccountType": from}))
		if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 || reads != 2 || api.transfer.Coin != "USDT" || api.transfer.Amount != "1549.606" || api.transfer.FromAccountType != from || independentExchangeOperationCount(t, path) != 1 {
			t.Fatal("known same-UID transfer funds were refused or submitted differently", out, err, api.transfer, reads)
		}
		out, err = c.handle(message("exchangeReconcile", map[string]string{"provider": "bybit", "id": out.(exchangeResult).ID}))
		if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 {
			t.Fatal("reconciling a transfer replayed the original", out, err)
		}
	}
}

func TestVenueSpotQuoteAndOrderUseFreshNoBorrowFundsWithConditionalCaps(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		c, api, _, _ := venueCoordinator(t)
		available := "10"
		if side == "Buy" {
			available = "0.001"
		}
		api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
			balance := ownTransferBalance(pool, coin)
			balance.Balance.WalletBalance, balance.Balance.TransferBalance, balance.Balance.TransferSafeAmount = available, available, "0"
			balance.Balance.LtvTransferSafeAmount = "0"
			return balance, nil
		}
		out, err := c.handle(message("exchangeSpotQuote", map[string]string{"symbol": "DOGEBTC", "side": side}))
		if err != nil || out.(exchangeSpotQuote).UnifiedAvailable != available || api.posts != 0 {
			t.Fatal("conditional safe field invalidated the spot balance read", out, err)
		}
		out, err = c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": side, "amount": available, "slippage": "0.5"}))
		if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 || api.order.IsLeverage != 0 || api.order.Qty != available {
			t.Fatal("no-borrow spot order changed its exact verified budget", out, err, api.order)
		}
	}
}

func TestVenueCustodyReadsCannotUseWalletOnlyOrForeignFunds(t *testing.T) {
	for _, action := range []string{"exchangeSpotOrder", "exchangeVenueTransfer"} {
		for _, scenario := range []string{"zero", "unknown", "foreign", "malformed-safe", "malformed-ltv"} {
			c, api, _, path := venueCoordinator(t)
			api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
				balance := ownTransferBalance(pool, coin)
				balance.Balance.TransferSafeAmount = ""
				switch scenario {
				case "zero":
					balance.Balance.TransferBalance = "0"
				case "unknown":
					balance.Balance.TransferBalance = ""
				case "foreign":
					balance.MemberID = "456"
				case "malformed-safe":
					balance.Balance.TransferSafeAmount = "NaN"
				case "malformed-ltv":
					balance.Balance.LtvTransferSafeAmount = "NaN"
				}
				return balance, nil
			}
			request := map[string]string{"coin": "DOGE", "amount": "1", "fromAccountType": "FUND"}
			if action == "exchangeSpotOrder" {
				request = map[string]string{"symbol": "DOGEBTC", "side": "Sell", "amount": "1", "slippage": "0.5"}
			}
			if _, err := c.handle(message(action, request)); err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("unknown, zero or foreign funds reached preparation", action, scenario, err)
			}
		}
	}
}

func TestVenueSpotRechecksConditionalSpendCapAfterConfirmation(t *testing.T) {
	c, api, _, path := venueCoordinator(t)
	api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
		balance := ownTransferBalance(pool, coin)
		balance.Balance.TransferSafeAmount = ""
		balance.Balance.WalletBalance, balance.Balance.TransferBalance = "0.001", "0.001"
		if api.instrumentReads >= 2 {
			balance.Balance.TransferBalance = "0.0005"
		}
		return balance, nil
	}
	if _, err := c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": "Buy", "amount": "0.001", "slippage": "0.5"})); err == nil || api.posts != 0 {
		t.Fatal("pre-confirmation spend funds were reused for submission", err)
	}
	state := readExchangeFixtureState(path)
	raw, _ := json.Marshal(state["exchangeOps"])
	var operations []struct{ State string }
	if json.Unmarshal(raw, &operations) != nil || len(operations) != 1 || operations[0].State != "CANCELLED" {
		t.Fatal("fresh cap refusal did not preserve the original prepared record", string(raw))
	}
	// Legacy observations used by withdrawal authorization still require the
	// explicit withdrawal-safe field, even on the very same account response.
	if _, err := exchangeBalances(context.Background(), api, "USDT"); err == nil {
		t.Fatal("withdrawal accepted conditionally unknown safe funds")
	}
}

func TestLTVExitCapBlocksReturnButNotFundingEntryOrNoBorrowSpot(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot"} {
		c, api, _, path := venueCoordinator(t)
		api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
			balance := ownTransferBalance(pool, coin)
			balance.Balance.TransferSafeAmount, balance.Balance.LtvTransferSafeAmount = "0", "0"
			return balance, nil
		}
		method, request := "exchangeVenueTransfer", map[string]string{"coin": "DOGE", "amount": "10", "fromAccountType": "FUND"}
		if action == "return" {
			request["fromAccountType"] = "UNIFIED"
		} else if action == "spot" {
			method, request = "exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": "Sell", "amount": "10", "slippage": "0.5"}
		}
		out, err := c.handle(message(method, request))
		if action == "return" {
			if err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("return escaped its LTV risk-unit exit cap", out, err)
			}
		} else if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 {
			t.Fatal("withdrawal/risk-unit exit cap blocked an unrelated within-account action", action, out, err)
		}
	}
	for _, from := range []string{"FUND", "UNIFIED"} {
		c, api, _ := inventoryCoordinator(t)
		rows := []bybit.InventoryBalance{inventoryBalance("USDT", "1549.606", "1549.606")}
		if from == "FUND" {
			api.funding.Rows = rows
		} else {
			api.unified.Rows = rows
		}
		api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
			balance := ownTransferBalance(pool, coin)
			balance.Balance.WalletBalance, balance.Balance.TransferBalance = "1549.606", "1549.606"
			balance.Balance.TransferSafeAmount, balance.Balance.LtvTransferSafeAmount = "0", "0"
			return balance, nil
		}
		page := transferOptionsCall(t, c, from, "")
		if from == "FUND" && (len(page.Coins) != 1 || page.Coins[0].Available != "1549.606") || from == "UNIFIED" && len(page.Coins) != 0 || len(page.Unknown) != 0 {
			t.Fatal("transfer options confused wallet entry and LTV exit purposes", from, page)
		}
	}
}

func TestLegacyUnifiedOnlySpotUsesSpotBalancePurposeWithoutChangingCombinedWithdrawalQuote(t *testing.T) {
	c, api, _, _ := fixtureExchangeCoordinator(t)
	api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
		balance := ownTransferBalance(pool, coin)
		balance.Balance.TransferSafeAmount, balance.Balance.LtvTransferSafeAmount = "0", "0"
		return balance, nil
	}
	for _, spotOnly := range []bool{true, false} {
		out, err := c.handle(exchangeMessage("exchangeQuote", map[string]any{"side": "Sell", "unifiedOnly": spotOnly}))
		if err != nil {
			t.Fatal(err)
		}
		quote := out.(exchangeQuote)
		want := "0"
		if spotOnly {
			want = "10"
		}
		if exchangeAvailable(quote.Balances, "UNIFIED", "ETH") != want || api.posts != 0 {
			t.Fatal("legacy spot used a withdrawal cap or combined quote dropped it", spotOnly, quote)
		}
	}
}

package signer

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

func venueSwapIntent(side string) VenueExchangeIntent {
	unit, feeCoin, qty := "baseCoin", "BTC", "10"
	if side == "Buy" {
		unit, feeCoin, qty = "quoteCoin", "DOGE", "0.001"
	}
	return VenueExchangeIntent{Kind: "swap", Venue: exchange.VenueLedger{UID: "123", AccountType: "UNIFIED", Symbol: "DOGEBTC", BaseCoin: "DOGE", QuoteCoin: "BTC"}, Order: &bybit.SpotOrder{Category: "spot", Symbol: "DOGEBTC", Side: side, OrderType: "Market", Qty: qty, MarketUnit: unit, SlippageToleranceType: "Percent", SlippageTolerance: "0.5"}, LastPrice: "0.0001", Fee: "0.000001", FeeCoin: feeCoin}
}

func TestVenueSpotExactApprovalWorksWithoutOwnedAssetAndPersistsOriginalIdentity(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			e, ui, _ := exchangeEngine(t) // Only Ethereum wallets: neither DOGE nor BTC is an owned descriptor.
			intent := venueSwapIntent(side)
			// A three-digit UID can appear by chance in the unrelated random
			// operation ID displayed for approval. Use a distinct long fixture
			// for this privacy assertion rather than matching random ID digits.
			intent.Venue.UID = "827364918205736491"
			op, err := e.PrepareVenueExchange(intent)
			if err != nil || op.Venue == nil || op.AccountID != "" || op.AssetID != "" || op.Digest != vault.ExchangeDigest(op) {
				t.Fatal("typed venue preparation", op, err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(op)); err == nil {
				t.Fatal("prepared trade signed without exact confirmation")
			}
			before := len(ui.summaries)
			op = authorizeExchange(t, e, ui, op)
			if len(ui.summaries) != before+1 {
				t.Fatal("spot order skipped confirmation")
			}
			summary := ui.summaries[len(ui.summaries)-1]
			spend := "DOGE"
			if side == "Buy" {
				spend = "BTC"
			}
			for _, field := range []string{"Bybit", "DOGEBTC", "Base asset: DOGE", "Quote asset: BTC", "Exact spending quantity: " + intent.Order.Qty + " " + spend, "Maximum slippage: 0.5%", "Margin and borrowing: disabled"} {
				if !strings.Contains(summary, field) {
					t.Fatal("approval lost exact authority", field, summary)
				}
			}
			if strings.Contains(summary, "Wallet network:") || strings.Contains(summary, intent.Venue.UID) {
				t.Fatal("venue approval invented wallet identity or leaked private UID", summary)
			}
			req := exchangeRequest(op)
			auth, err := e.ExchangeAuth(req)
			if err != nil {
				t.Fatal(err)
			}
			assertExchangeHMAC(t, req, auth)
			stored, _ := e.ExchangeOperation(op.ID)
			if stored.State != "SUBMITTING" {
				t.Fatal("HMAC preceded durable submission")
			}
			if _, err = e.ExchangeAuth(req); err == nil {
				t.Fatal("one-use capability replayed")
			}
			if err = e.UpdateExchange(op.ID, "UNKNOWN", ""); err != nil {
				t.Fatal(err)
			}
			stored, _ = e.ExchangeOperation(op.ID)
			// All externally returned records are copies; metadata cannot mutate a journal.
			returned, _ := e.ExchangeOperation(op.ID)
			returned.Venue.BaseCoin = "FOREIGN"
			status, _ := e.ExchangeStatus()
			status.Operations[0].Venue.UID = "999"
			again, _ := e.ExchangeOperation(op.ID)
			if !reflect.DeepEqual(again, stored) {
				t.Fatal("venue pointer escaped encrypted ledger")
			}
			for _, name := range []string{"vault.lwv", "vault.previous.lwv"} {
				raw, err := e.Files.Read(name)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(raw, []byte(`"uid":"`+intent.Venue.UID+`"`)) || bytes.Contains(raw, []byte(exchangeTestSecret)) {
					t.Fatal("private venue identity outside encryption")
				}
			}
			e.Lock()
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err = e.Unlock(); err != nil {
				t.Fatal(err)
			}
			restored, err := e.ExchangeOperation(op.ID)
			if err != nil || !reflect.DeepEqual(restored, stored) {
				t.Fatal("restart changed original venue identity", err)
			}
			if _, err = e.AuthorizeExchange(op.ID); err == nil {
				t.Fatal("unknown order reauthorized")
			}
			if _, err = e.ExchangeAuth(req); err == nil {
				t.Fatal("restart replayed original order")
			}
		})
	}
}

func TestVenueTransferUnownedCoinKeepsNoConfirmAndOneUsePolicy(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		t.Run(from, func(t *testing.T) {
			e, ui, _ := exchangeEngine(t)
			to := "UNIFIED"
			if from == "UNIFIED" {
				to = "FUND"
			}
			intent := VenueExchangeIntent{Kind: "transfer", Venue: exchange.VenueLedger{UID: "123", AccountType: from, Coin: "DOGE"}, Transfer: &bybit.TransferRequest{Coin: "DOGE", Amount: "12.3456789", FromAccountType: from, ToAccountType: to}, Fee: "0", FeeCoin: "DOGE"}
			op, err := e.PrepareVenueExchange(intent)
			if err != nil {
				t.Fatal(err)
			}
			before := len(ui.summaries)
			op = authorizeExchange(t, e, ui, op)
			if len(ui.summaries) != before {
				t.Fatal("internal move asked for confirmation")
			}
			req := exchangeRequest(op)
			auth, err := e.ExchangeAuth(req)
			if err != nil {
				t.Fatal(err)
			}
			assertExchangeHMAC(t, req, auth)
			if _, err = e.ExchangeAuth(req); err == nil {
				t.Fatal("own transfer replayed")
			}
		})
	}
}

func TestVenueScopeMutationRefusalAndSessionGuards(t *testing.T) {
	for _, scenario := range []string{"cancel", "lock", "recovery", "generation", "credential", "persist", "identity", "amount", "fee", "margin", "slippage"} {
		t.Run(scenario, func(t *testing.T) {
			e, ui, _ := exchangeEngine(t)
			op, err := e.PrepareVenueExchange(venueSwapIntent("Sell"))
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "cancel":
				ui.approve = false
			case "lock":
				e.UI = &exchangeHookUI{testUI: ui, confirmHook: e.Lock}
			case "recovery":
				e.UI = &exchangeHookUI{testUI: ui, confirmHook: func() { e.data.RecoveryConfirmed = false }}
			case "generation":
				e.UI = &exchangeHookUI{testUI: ui, confirmHook: func() { e.data.Generation++ }}
			case "credential":
				e.UI = &exchangeHookUI{testUI: ui, confirmHook: func() { e.data.Exchange.Credentials.APIKey = []byte("PUBLIC_DIFFERENT_KEY") }}
			case "persist":
				e.UI = &exchangeHookUI{testUI: ui, confirmHook: func() { e.parameters = vault.Parameters{} }}
			default:
				op = authorizeExchange(t, e, ui, op)
				stored, _ := e.exchangeOperation(op.ID)
				if scenario == "identity" {
					stored.Venue.UID = "999"
				} else if scenario == "fee" {
					stored.FeeCoin = "MNT"
				} else {
					var order bybit.SpotOrder
					_ = json.Unmarshal([]byte(stored.Payload), &order)
					switch scenario {
					case "amount":
						order.Qty = "11"
					case "margin":
						order.IsLeverage = 1
					case "slippage":
						order.SlippageTolerance = "2"
					}
					raw, _ := json.Marshal(order)
					stored.Payload = string(raw)
				}
				stored.Digest = vault.ExchangeDigest(*stored)
				if _, err = e.ExchangeAuth(exchangeRequest(*stored)); err == nil {
					t.Fatal("changed typed authority used original consent")
				}
				return
			}
			if out, err := e.AuthorizeExchange(op.ID); err == nil || out.ID != "" {
				t.Fatal("failed session/consent released operation", scenario)
			}
			if auth, err := e.ExchangeAuth(exchangeRequest(op)); err == nil || auth.Signature != "" {
				t.Fatal("failed session/consent signed")
			}
			if scenario == "persist" && (!e.Snapshot().Locked || !e.persistFailed) {
				t.Fatal("failed storage did not quarantine session")
			}
		})
	}
	for _, mutate := range []func(*VenueExchangeIntent){
		func(v *VenueExchangeIntent) { v.Venue.UID = "0123" }, func(v *VenueExchangeIntent) { v.Venue.AccountType = "FUND" }, func(v *VenueExchangeIntent) { v.Venue.BaseCoin = "DOGEB" }, func(v *VenueExchangeIntent) { v.Order.IsLeverage = 1 }, func(v *VenueExchangeIntent) { v.Order.SlippageTolerance = "1.01" }, func(v *VenueExchangeIntent) { v.FeeCoin = "MNT" }, func(v *VenueExchangeIntent) { v.Kind = "withdraw" },
	} {
		e, _, _ := exchangeEngine(t)
		intent := venueSwapIntent("Sell")
		mutate(&intent)
		if _, err := e.PrepareVenueExchange(intent); err == nil {
			t.Fatal("invalid typed scope prepared")
		}
	}
	e, _, account := exchangeEngine(t)
	legacy := exchangeSwap(account)
	legacy.Order.Symbol = "DOGEBTC"
	if _, err := e.PrepareExchangeCurrentFunds(legacy); err == nil {
		t.Fatal("legacy wallet identity authorized arbitrary venue pair")
	}
	e.Lock()
	if _, err := e.PrepareVenueExchange(venueSwapIntent("Sell")); err == nil {
		t.Fatal("locked venue preparation")
	}
}

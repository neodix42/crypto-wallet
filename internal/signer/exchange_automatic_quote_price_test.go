package signer

import (
	"strings"
	"testing"
)

func TestAutomaticQuotePriceExactCumulativePrivateBound(t *testing.T) {
	for _, test := range []struct {
		side, current, reference, requested, maximum string
		want                                         bool
	}{
		{"Buy", "100", "100", "0.50", "0.50", true},
		{"Buy", "100.000000000000000000000000000000000001", "100", "0.50", "0.50", false},
		{"Buy", "100.39", "100", "0.10", "0.50", true},
		{"Buy", "100.40", "100", "0.10", "0.50", false},
		{"Sell", "99.60", "100", "0.10", "0.50", true},
		{"Sell", "99.59", "100", "0.10", "0.50", false},
		{"Sell", "101", "100", "0.50", "0.50", true},
		{"Buy", "99", "100", "0.50", "0.50", true},
		{"Buy", "0", "100", "0.10", "0.50", false},
		{"Buy", "100", "100", "0", "0.50", false},
		{"Buy", "100", "100", "0.51", "0.50", false},
		{"Buy", "NaN", "100", "0.10", "0.50", false},
		{"Buy", "", "", "0.10", "0.50", true},
	} {
		if got := automaticQuotePriceWithin(test.current, test.reference, test.side, test.requested, test.maximum); got != test.want {
			t.Fatalf("%+v got %v", test, got)
		}
	}
}

func TestAutomaticQuotePricePersistsAndRejectsOutOfBoundPrivateOrder(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			e, ui, source, target, plan, policy := automaticDestinationFixture(t, side)
			policy.Slippage, policy.QuotePrice = "0.50", "2.5"
			if side == "Sell" {
				policy.QuotePrice = "2500"
			}
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(ui.summaries[len(ui.summaries)-1], "Original quote price: "+policy.QuotePrice) {
				t.Fatal("approval omitted the original quote reference")
			}
			automaticDestinationDeposit(t, e, plan, policy, grant)
			automaticDestinationRemote(t, e, source, target, policy, grant, 2)
			fresh := automaticRestart(t, e, ui)
			saved, err := fresh.SavedAutomaticSwaps()
			if err != nil || len(saved) != 1 || saved[0].Policy != policy {
				t.Fatal("restart changed the frozen quote policy", err)
			}
			resumed, err := fresh.ResumeAutomaticSwap(grant.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(ui.summaries[len(ui.summaries)-1], "Original quote price: "+policy.QuotePrice) {
				t.Fatal("fresh Resume omitted the original price")
			}
			intent := automaticDestinationIntent(source, target, policy, 3)
			intent.Order.SlippageTolerance = "0.01"
			intent.LastPrice = "2.6"
			if side == "Sell" {
				intent.LastPrice = "2400"
			}
			if _, err = fresh.PrepareAutomaticExchange(resumed.ID, 3, intent); err == nil {
				t.Fatal("private signer accepted price drift beyond the original maximum")
			}
			if len(fresh.exchangeAuthorizations) != 0 {
				t.Fatal("out-of-bound quote acquired POST authority")
			}
			for _, op := range fresh.data.Exchange.Operations {
				if op.Kind == "swap" && op.State != "CANCELLED" {
					t.Fatal("out-of-bound request remained executable", op.State)
				}
			}
		})
	}
}

func TestAutomaticQuotePriceExactOrderSurvivesRestartWithoutRepricingOrReplay(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			e, ui, source, target, plan, policy := automaticDestinationFixture(t, side)
			policy.Slippage, policy.QuotePrice = "0.50", "2.5"
			if side == "Sell" {
				policy.QuotePrice = "2500"
			}
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal(err)
			}
			automaticDestinationDeposit(t, e, plan, policy, grant)
			automaticDestinationRemote(t, e, source, target, policy, grant, 2)
			intent := automaticDestinationIntent(source, target, policy, 3)
			intent.Order.SlippageTolerance, intent.LastPrice = "0.01", "2.51"
			if side == "Sell" {
				intent.LastPrice = "2490"
			}
			prepared, err := e.PrepareAutomaticExchange(grant.ID, 3, intent)
			if err != nil {
				t.Fatal("within-bound exact order was refused", err)
			}
			authorized, err := e.AuthorizeAutomaticExchange(grant.ID, 3, prepared.ID)
			if err != nil {
				t.Fatal(err)
			}
			request := exchangeRequest(authorized)
			auth, err := e.ExchangeAuth(request)
			if err != nil {
				t.Fatal(err)
			}
			assertExchangeHMAC(t, request, auth)
			if _, err = e.ExchangeAuth(request); err == nil {
				t.Fatal("price-bound exact POST replayed")
			}
			if err = e.UpdateExchange(prepared.ID, "UNKNOWN", ""); err != nil {
				t.Fatal(err)
			}
			fresh := automaticRestart(t, e, ui)
			saved, err := fresh.SavedAutomaticSwaps()
			stored, lookupErr := fresh.ExchangeOperation(prepared.ID)
			if err != nil || lookupErr != nil || len(saved) != 1 || saved[0].Policy != policy || saved[0].StageIDs[2] != prepared.ID || stored.LastPrice != intent.LastPrice || stored.Payload != prepared.Payload || stored.Digest != prepared.Digest {
				t.Fatal("restart changed original price, exact execution observation or pending order", err, lookupErr)
			}
			if _, err = fresh.ResumeAutomaticSwap(grant.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = fresh.ExchangeAuth(request); err == nil {
				t.Fatal("fresh quote-bound approval replayed a submitted original")
			}
			if _, err = fresh.PrepareAutomaticExchange(grant.ID, 3, intent); err == nil {
				t.Fatal("fresh approval prepared a replacement for the ambiguous original")
			}
			if fresh.automaticSwap.policy != policy || len(fresh.data.Operations) != 1 || len(fresh.data.Exchange.Operations) != 2 {
				t.Fatal("quote persistence repriced or duplicated economic records")
			}
		})
	}
}

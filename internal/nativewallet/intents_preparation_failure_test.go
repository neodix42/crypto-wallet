package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func nativeNEARUSDTIntentsPreview(t *testing.T) (*App, *testFrontend, *testBackend, intentsFlow) {
	t.Helper()
	a, ui, core, flow := nativeIntentsFixture(t)
	account := defaultTokenOwnedAccount(t, a, "near-mainnet")
	flow.SourceAccountID, flow.TargetAccountID = account.ID, account.ID
	flow.SourceAssetID, flow.TargetAssetID = account.Network+":native", near.USDTAsset
	flow.SourceCoin, flow.TargetCoin = "NEAR", "USDT"
	flow.RecipientAddress, flow.RefundAddress = account.Address, account.Address
	flow.ExpectedOutput, flow.MinimumOutput = "3.244960", "3.228735"
	flow.GasFee = "Calculated for the exact deposit at Review"
	a.fields["intentsSourceAccount"], a.fields["intentsTargetAccount"] = account.ID, account.ID
	a.fields["intentsSourceAsset"], a.fields["intentsTargetAsset"] = flow.SourceAssetID, flow.TargetAssetID
	a.intents.assets = []intentsAsset{
		{AssetID: flow.SourceAssetID, Network: account.Network, Symbol: "NEAR", Decimals: 24, Enabled: true, Send: true, Receive: true, Refund: true},
		{AssetID: flow.TargetAssetID, Network: account.Network, Symbol: "USDT", Decimals: 6, Enabled: true, Send: true, Receive: true, Refund: true},
	}
	a.intents.result = &flow
	if !a.validIntentsFlow(flow) {
		t.Fatal("invalid NEAR to USDT fixture")
	}
	return a, ui, core, flow
}

func TestNearIntentsSourcePreparationFailureRequiresFreshQuoteWithoutPaymentUncertainty(t *testing.T) {
	for _, cause := range []string{"NEAR_NATIVE_FUNDS_INSUFFICIENT", "PAYMENT_QUOTE_UNAVAILABLE", "PAYMENT_QUOTE_INSUFFICIENT_FUNDS", "PAYMENT_QUOTE_BALANCE_UNAVAILABLE", "PAYMENT_QUOTE_INVALID_PLAN"} {
		t.Run(cause, func(t *testing.T) {
			a, ui, core, original := nativeNEARUSDTIntentsPreview(t)
			methods := []string{}
			fresh := original
			fresh.ID, fresh.Amount = strings.Repeat("b", 32), "0.8"
			core.handler = func(_ uint64, method string, body, out any) error {
				methods = append(methods, method)
				switch method {
				case "intentsReview":
					if len(methods) == 1 {
						assertIntentsMethod(t, method, body, original.ID)
						return ipc.NewIntentsSourcePrepareError(cause)
					}
					assertIntentsMethod(t, method, body, fresh.ID)
					result := fresh
					result.State, result.DepositOperationID, result.DepositTransaction = "SOURCE_PENDING", strings.Repeat("c", 32), "public-new-source-payment"
					return answer(out, result)
				case "intentsQuote":
					if request := body.(intentsQuoteRequest); !request.matches(fresh) {
						t.Error("fresh quote lost current fields")
					}
					return answer(out, fresh)
				default:
					t.Error("preparation failure requested an original payment check", method)
					return errors.New("forbidden")
				}
			}
			a.event(webui.Event{ID: "intentsReview"})
			ui.apply(t)
			if a.intents.result != nil || a.intents.uncertain || a.intents.idleUncertain || a.intents.reviewing || a.busy || a.intents.pending != nil || len(a.errorQueue) != 1 {
				t.Fatal("known source preparation failure invented a possibly sent payment")
			}
			text := viewText(a.intentsPage())
			if cause == "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
				for _, detail := range []string{"Not enough NEAR", "entered amount", "network fees", "wallet storage", "Reduce the amount"} {
					if !strings.Contains(text, detail) || !strings.Contains(a.errorQueue[0].Message, detail) {
						t.Fatal("native NEAR budget failure omitted readable guidance", detail, text)
					}
				}
				if strings.Contains(text, "configured network provider") || strings.Contains(text, "minimum of 1") {
					t.Fatal("native funds failure invented a provider failure or one-NEAR minimum", text)
				}
			}
			if !strings.Contains(text, "No payment was prepared or sent") || strings.Contains(text, "original payment may need") || strings.Contains(text, "Check this original swap") || strings.Contains(text, "Ready for your review") {
				t.Fatal("preparation failure displayed uncertain or reusable old review", text)
			}
			quote, ok := findNode(a.intentsPage(), "intentsQuote")
			if !ok || quote.Disabled {
				t.Fatal("preparation failure blocked a fresh quote")
			}
			a.event(webui.Event{ID: "ackError", Value: a.errorQueue[0].ID})
			a.event(webui.Event{ID: "intentsReview"})
			if !reflect.DeepEqual(methods, []string{"intentsReview"}) {
				t.Fatal("consumed review identity was replayed", methods)
			}
			a.event(webui.Event{ID: "field/intentsAmount", Value: "0.8"})
			a.event(webui.Event{ID: "intentsQuote"})
			ui.apply(t)
			if a.intents.result == nil || a.intents.result.ID != fresh.ID || a.intents.uncertain || len(methods) != 2 {
				t.Fatal("fresh quote did not recover editable review", methods)
			}
			a.event(webui.Event{ID: "intentsReview"})
			ui.apply(t)
			if a.intents.result == nil || a.intents.result.State != "SOURCE_PENDING" || a.intents.uncertain || len(a.errorQueue) != 0 || !reflect.DeepEqual(methods, []string{"intentsReview", "intentsQuote", "intentsReview"}) {
				t.Fatal("fresh explicit review did not use its own exact new identity", methods)
			}
		})
	}
}

func TestNearIntentsUnstagedFailureKeepsOriginalPaymentUncertainty(t *testing.T) {
	for _, cause := range []string{"REQUEST_FAILED_STATE_UNKNOWN", "NETWORK_TIMEOUT", "PROVIDER_RATE_LIMITED", "REQUEST_DENIED", "PAYMENT_QUOTE_UNAVAILABLE", "NEAR_NATIVE_FUNDS_INSUFFICIENT"} {
		t.Run(cause, func(t *testing.T) {
			a, ui, core, original := nativeNEARUSDTIntentsPreview(t)
			reviews := 0
			core.handler = func(_ uint64, method string, body, out any) error {
				if method != "intentsReview" {
					t.Error("unexpected original-state call", method)
				}
				reviews++
				return ipc.NewRequestError(cause)
			}
			a.event(webui.Event{ID: "intentsReview"})
			ui.apply(t)
			a.event(webui.Event{ID: "intentsReview"})
			a.event(webui.Event{ID: "intentsQuote"})
			a.event(webui.Event{ID: "intentsNew"})
			if !a.intents.uncertain || a.intents.result == nil || a.intents.result.ID != original.ID || reviews != 1 || len(a.errorQueue) != 1 {
				t.Fatal("unstaged failure released an original identity for replacement")
			}
			if !strings.Contains(viewText(a.intentsPage()), "original payment may need a status check") {
				t.Fatal("possibly sent payment lost its status guidance")
			}
		})
	}
}

func TestNearIntentsUntrustedPreparationErrorTextCannotReleaseOriginalPayment(t *testing.T) {
	const private = "PRIVATE_PROVIDER_BODY_CANARY"
	for _, failure := range []error{
		errors.New("INTENTS_SOURCE_PREPARE__PAYMENT_QUOTE_UNAVAILABLE"),
		errors.New("INTENTS_SOURCE_PREPARE__NEAR_NATIVE_FUNDS_INSUFFICIENT " + private),
		ipc.NewRequestError("INTENTS_SOURCE_PREPARE__PAYMENT_QUOTE_UNAVAILABLE " + private),
	} {
		a, ui, core, original := nativeNEARUSDTIntentsPreview(t)
		reviews := 0
		core.handler = func(_ uint64, method string, body, out any) error {
			reviews++
			return failure
		}
		a.event(webui.Event{ID: "intentsReview"})
		ui.apply(t)
		a.event(webui.Event{ID: "intentsReview"})
		a.event(webui.Event{ID: "intentsNew"})
		if !a.intents.uncertain || a.intents.result == nil || a.intents.result.ID != original.ID || reviews != 1 || len(a.errorQueue) != 1 || a.errorQueue[0].Code != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("untrusted text forged proof that no payment was prepared")
		}
		if strings.Contains(viewText(a.intentsPage()), private) || strings.Contains(a.errorQueue[0].Message, private) {
			t.Fatal("untrusted provider text escaped into preparation guidance")
		}
	}
}

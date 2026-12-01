package nativewallet

import (
	"strings"
	"testing"
	"time"
)

func TestIntentsProgressKeepsSourceProviderAndReceiptProofSeparate(t *testing.T) {
	for _, test := range []struct {
		name, source, provider, state, count string
		stages                               []string
	}{
		{"submitted", "SUBMITTED", "", "SOURCE_PENDING", "2", []string{"complete", "complete", "current", "waiting", "waiting"}},
		{"processing", "CONFIRMED", "PROCESSING", "PROCESSING", "3", []string{"complete", "complete", "complete", "current", "waiting"}},
		{"provider-success-before-source-finality", "SUBMITTED", "SUCCESS", "SOURCE_PENDING", "3", []string{"complete", "complete", "current", "complete", "current"}},
		{"unknown-source-provider-success", "UNKNOWN", "SUCCESS", "PROVIDER_SUCCESS", "2", []string{"complete", "unknown", "waiting", "complete", "current"}},
		{"verified-delivery", "CONFIRMED", "SUCCESS", "CONFIRMED", "5", []string{"complete", "complete", "complete", "complete", "complete"}},
		{"reported-refund", "CONFIRMED", "REFUNDED", "PROVIDER_REFUNDED", "4", []string{"complete", "complete", "complete", "complete", "current"}},
		{"verified-refund", "CONFIRMED", "REFUNDED", "REFUNDED", "5", []string{"complete", "complete", "complete", "complete", "complete"}},
		{"cancelled", "CANCELLED", "", "FAILED", "1", []string{"complete", "failed", "waiting", "waiting", "waiting"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			flow := intentsFlow{SourceState: test.source, ProviderStatus: test.provider, State: test.state}
			progress := intentsProgress(flow)
			if progress.ID != "intentsProgress" || progress.Value != test.count || len(progress.Children) != 5 {
				t.Fatal("incorrect verified progress", progress)
			}
			for i, state := range test.stages {
				if progress.Children[i].Value != state || len(progress.Children[i].Children) != 2 || progress.Children[i].Children[1].Text == "" {
					t.Fatal("progress inferred an unverified stage", i, progress.Children[i])
				}
			}
		})
	}
}

func TestIntentsProgressMetadataIsBoundAndLegacyRowsRemainReadable(t *testing.T) {
	a, _, _, flow := nativeIntentsFixture(t)
	if !a.validIntentsFlow(flow) {
		t.Fatal("legacy flow rejected")
	}
	flow.DepositOperationID = "evm:" + strings.Repeat("b", 64)
	flow.SourceState = "SUBMITTED"
	flow.SourceObservedAt = time.Now().Unix()
	flow.ProviderObservedAt = flow.SourceObservedAt
	flow.DeliveryTransaction = "near-public-original-delivery"
	if !a.validIntentsFlow(flow) {
		t.Fatal("valid bound observation rejected")
	}
	for _, change := range []func(*intentsFlow){
		func(f *intentsFlow) { f.DepositOperationID = "" }, func(f *intentsFlow) { f.SourceObservedAt = -1 }, func(f *intentsFlow) { f.ProviderObservedAt = time.Now().Add(time.Hour).Unix() }, func(f *intentsFlow) { f.DeliveryTransaction = "unsafe\ntransaction" },
	} {
		copy := flow
		change(&copy)
		if a.validIntentsFlow(copy) {
			t.Fatal("malformed progress observation accepted")
		}
	}
	flow.State = "SOURCE_PENDING"
	a.intents.result = &flow
	text := viewText(a.intentsPage())
	for _, want := range []string{"Source payment sent", "Source payment confirmed", "NEAR Intents processing", "Wallet receipt verified", flow.DepositOperationID, "Source status last checked", "Receiving transaction:"} {
		if !strings.Contains(text, want) {
			t.Fatal("original progress detail missing", want)
		}
	}
	if strings.Contains(text, "State: SOURCE_PENDING") {
		t.Fatal("machine state replaced the step descriptions")
	}
}

func TestMainAccountLoadingUSDValuesContainNoLoadingTextOrStaleValue(t *testing.T) {
	a := valuationFixture(time.Now())
	a.fields = map[string]string{}
	a.marketPricesLoading = true
	page := a.groupPage(0)
	for _, account := range a.state.Accounts {
		value, ok := findNode(page.Nodes, "usdBalance/"+account.ID)
		if !ok || value.Value != "loading" || value.Text != "" || value.Tooltip == "" {
			t.Fatal("loading value must use the accessible spinner alone", value)
		}
	}
	a.marketPricesLoading = false
	value, _ := findNode(a.groupPage(0).Nodes, "usdBalance/eth")
	if value.Text != "$3,015.53" {
		t.Fatal("completed value did not return", value)
	}
}

func TestIntentsKeepsFinalizingOriginalSourceAfterVerifiedDeliveryOrRefund(t *testing.T) {
	for _, state := range []string{"CONFIRMED", "REFUNDED"} {
		t.Run(state, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			flow.State, flow.SourceState, flow.DepositOperationID = state, "SUBMITTED", "evm:"+strings.Repeat("c", 64)
			a.intents.result = &flow
			a.intents.statusChecked = time.Now().Add(-time.Minute)
			reads := 0
			core.handler = func(_ uint64, method string, body, out any) error {
				if method != "intentsStatus" {
					t.Error("source finalization requested a write", method)
				}
				assertIntentsMethod(t, method, body, flow.ID)
				reads++
				copy := flow
				copy.SourceState = "CONFIRMED"
				copy.SourceObservedAt = time.Now().Unix()
				return answer(out, copy)
			}
			a.nextIntentsRead()
			if !a.intents.loading {
				t.Fatal("verified payout hid unfinished source journal")
			}
			ui.apply(t)
			if reads != 1 || a.intents.result.State != state || a.intents.result.SourceState != "CONFIRMED" {
				t.Fatal("original source was not finalized independently")
			}
			a.intents.statusChecked = time.Now().Add(-time.Minute)
			a.intents.savedChecked = time.Now() // Saved-list refresh is tested separately.
			a.nextIntentsRead()
			if reads != 1 || a.intents.loading {
				t.Fatal("terminal original source was polled indefinitely")
			}
		})
	}
}

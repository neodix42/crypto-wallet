package nativewallet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func nativeIntentsFixture(t *testing.T) (*App, *testFrontend, *testBackend, intentsFlow) {
	t.Helper()
	a, ui, core := fixture(t)
	source := ethAccount(t, a)
	var target model.Account
	for _, account := range a.state.Accounts {
		if account.Network == "aptos-mainnet" {
			target = account
		}
	}
	if target.ID == "" {
		t.Fatal("Aptos missing")
	}
	a.active = "wallet/" + source.ID
	a.view()
	a.openNearIntents()
	input := a.network(source.Network).Assets[0]
	output := a.network(target.Network).Assets[0]
	r := a.intentsData()
	r.assets = []intentsAsset{{AssetID: input.ID, Network: source.Network, Symbol: input.Symbol, Decimals: input.Decimals, Enabled: true, Send: true, Refund: true}, {AssetID: output.ID, Network: target.Network, Symbol: output.Symbol, Decimals: output.Decimals, Enabled: true, Receive: true, Send: true, Refund: true}}
	r.assetsChecked, r.savedChecked = time.Now(), time.Now()
	a.fields["intentsSourceAsset"], a.fields["intentsTargetAccount"], a.fields["intentsTargetAsset"], a.fields["intentsAmount"] = input.ID, target.ID, output.ID, "1"
	flow := intentsFlow{ID: strings.Repeat("a", 32), State: "PREVIEW", SourceAccountID: source.ID, SourceAssetID: input.ID, TargetAccountID: target.ID, TargetAssetID: output.ID, SourceCoin: input.Symbol, TargetCoin: output.Symbol, Amount: "1", Slippage: "0.5", ExpectedOutput: "200", MinimumOutput: "199", GasFee: "0.0002 ETH", Costs: []string{"Delivery included in quoted output"}, RecipientAddress: target.Address, RefundAddress: source.Address, ExpiresAt: time.Now().Add(time.Minute).Unix()}
	if !a.validIntentsFlow(flow) {
		t.Fatal("synthetic public flow invalid")
	}
	return a, ui, core, flow
}
func assertIntentsMethod(t *testing.T, method string, body any, id string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	if string(raw) != `{"id":"`+id+`"}` {
		t.Errorf("%s accepted mutable swap instructions: %s", method, raw)
	}
}
func TestNearIntentsHeaderPreservesMainAndImportedContextWithoutExchange(t *testing.T) {
	for _, imported := range []bool{false, true} {
		t.Run(map[bool]string{false: "main", true: "imported"}[imported], func(t *testing.T) {
			a, _, core := fixture(t)
			source := ethAccount(t, a)
			if imported {
				source = model.WithImportedGroup(source, model.ImportedGroupStart)
				a.state.Accounts = append(a.state.Accounts, source)
			}
			a.active = "wallet/" + source.ID
			a.tabs = []string{source.ID}
			a.exchange = nil
			a.view()
			before := append([]model.Account(nil), a.state.Accounts...)
			group := a.view().AccountGroupID
			core.handler = func(_ uint64, m string, body, out any) error {
				t.Errorf("header navigation made backend call %s", m)
				return errors.New("forbidden")
			}
			for i := 0; i < 3; i++ {
				a.event(webui.Event{ID: "nearIntents"})
			}
			v := a.view()
			count := 0
			for _, page := range v.Pages {
				if page.ID == "intents" {
					count++
				}
			}
			header, ok := findNode(v.HeaderActions, "nearIntents")
			if !ok || header.Text != "Near intents" || header.Disabled || count != 1 || v.Active != "intents" || v.AccountGroupID != group || a.fields["intentsSourceAccount"] != source.ID || a.fields["intentsTargetAccount"] != source.ID || !reflect.DeepEqual(before, a.state.Accounts) || !reflect.DeepEqual(a.tabs, []string{source.ID}) {
				t.Fatal("header changed wallet context or duplicated a page", v.Active, v.AccountGroupID, group)
			}
			a.fields["intentsAmount"] = "123"
			a.event(webui.Event{ID: "nearIntents"})
			if a.fields["intentsAmount"] != "123" {
				t.Fatal("repeated open discarded draft")
			}
		})
	}
}
func TestNearIntentsQuoteIsReadOnlyAndReviewUsesExactOriginalID(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	methods := []string{}
	core.handler = func(_ uint64, m string, body, out any) error {
		methods = append(methods, m)
		switch m {
		case "intentsQuote":
			q := body.(intentsQuoteRequest)
			if !q.matches(flow) {
				t.Error("quote input changed")
			}
			return answer(out, flow)
		case "intentsReview":
			assertIntentsMethod(t, m, body, flow.ID)
			result := flow
			result.State = "SOURCE_PENDING"
			result.DepositOperationID = flow.ID
			result.DepositTransaction = "public-original-tx"
			return answer(out, result)
		case "intentsStatus":
			assertIntentsMethod(t, m, body, flow.ID)
			result := flow
			result.State = "CONFIRMED"
			result.DepositOperationID = flow.ID
			result.DepositTransaction = "public-original-tx"
			return answer(out, result)
		}
		t.Errorf("unexpected method %s", m)
		return errors.New("forbidden")
	}
	a.event(webui.Event{ID: "intentsQuote"})
	ui.apply(t)
	if !reflect.DeepEqual(methods, []string{"intentsQuote"}) || a.intents.result == nil || a.intents.result.State != "PREVIEW" || a.busy {
		t.Fatal("read-only quote created a payment", methods)
	}
	text := viewText(a.intentsPage())
	for _, want := range []string{"Expected received: 200 APT", "Minimum received: 199 APT", "0.0002 ETH", "Delivery included", "Quote expires:", "Receiving address", "Refund address"} {
		if !strings.Contains(text, want) {
			t.Error("missing quote detail", want)
		}
	}
	a.event(webui.Event{ID: "intentsReview"})
	if !a.busy {
		t.Fatal("review bypassed normal foreground approval lifecycle")
	}
	ui.apply(t)
	if a.intents.result.State != "SOURCE_PENDING" || a.intents.uncertain {
		t.Fatal("review result not retained")
	}
	a.event(webui.Event{ID: "field/intentsTargetAccount", Value: flow.SourceAccountID})
	if a.fields["intentsTargetAccount"] != flow.TargetAccountID {
		t.Fatal("active recipient changed")
	}
	a.event(webui.Event{ID: "intentsReview"})
	if a.busy {
		t.Fatal("pending original got another review")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.result.State != "CONFIRMED" || !reflect.DeepEqual(methods, []string{"intentsQuote", "intentsReview", "intentsStatus"}) {
		t.Fatal("status replayed payment", methods)
	}
}
func TestNearIntentsSavedReopenIsReadOnlyAndUnrecognizedStateStaysExplicit(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	flow.State = "FUTURE_STATUS"
	flow.DepositOperationID = flow.ID
	methods := []string{}
	core.handler = func(_ uint64, m string, body, out any) error {
		methods = append(methods, m)
		switch m {
		case "intentsList":
			return answer(out, map[string]any{"swaps": []intentsFlow{flow}})
		case "intentsStatus":
			assertIntentsMethod(t, m, body, flow.ID)
			return answer(out, flow)
		}
		return errors.New("write forbidden")
	}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	a.event(webui.Event{ID: "intentsOpen/" + flow.ID})
	if a.intents.result == nil || a.intents.result.ID != flow.ID || !strings.Contains(viewText(a.intentsPage()), "Unknown state: FUTURE_STATUS") {
		t.Fatal("saved unknown state was treated as success")
	}
	review, _ := findNode(a.intentsPage(), "intentsReview")
	if !review.Disabled {
		t.Fatal("saved unknown state can send")
	}
	a.event(webui.Event{ID: "intentsReview"})
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if !reflect.DeepEqual(methods, []string{"intentsList", "intentsStatus"}) {
		t.Fatal("opening original repeated a write", methods)
	}
}
func TestNearIntentsUncertainReviewRetainsOriginalUntilStatus(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	a.intents.result = &flow
	reviews, status := 0, 0
	core.handler = func(_ uint64, m string, body, out any) error {
		switch m {
		case "intentsReview":
			reviews++
			return ipc.NewRequestError("REQUEST_FAILED_STATE_UNKNOWN")
		case "intentsStatus":
			status++
			assertIntentsMethod(t, m, body, flow.ID)
			result := flow
			result.State = "SOURCE_PENDING"
			return answer(out, result)
		}
		return errors.New("forbidden")
	}
	a.event(webui.Event{ID: "intentsReview"})
	ui.apply(t)
	if !a.intents.uncertain || a.busy || len(a.errorQueue) != 1 {
		t.Fatal("lost response not surfaced or controls stuck")
	}
	a.event(webui.Event{ID: "intentsReview"})
	a.event(webui.Event{ID: "intentsNew"})
	a.event(webui.Event{ID: "field/intentsAmount", Value: "2"})
	a.event(webui.Event{ID: "intentsQuote"})
	if a.intents.result == nil || a.intents.result.ID != flow.ID || a.fields["intentsAmount"] != "1" || reviews != 1 {
		t.Fatal("uncertainty permitted replacement")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.uncertain || a.intents.result.State != "SOURCE_PENDING" || status != 1 || reviews != 1 || len(a.errorQueue) != 1 {
		t.Fatal("read-only recovery reposted or repeated failure dialog")
	}
}
func TestNearIntentsResponseValidationRejectsForeignAddressesAndMalformedLists(t *testing.T) {
	for _, change := range []string{"recipient", "refund", "asset", "amount", "costs", "state-control", "slippage", "duplicate"} {
		t.Run(change, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			saved := flow
			saved.State = "WAITING"
			switch change {
			case "recipient":
				saved.RecipientAddress = "foreign"
			case "refund":
				saved.RefundAddress = "foreign"
			case "asset":
				saved.TargetAssetID = flow.SourceAssetID
			case "amount":
				saved.MinimumOutput = "201"
			case "costs":
				saved.Costs = []string{"PUBLIC\nCONTROL"}
			case "state-control":
				saved.State = "SUCCESS\nCONFIRMED"
			case "slippage":
				saved.Slippage = "50.01"
			}
			core.handler = func(_ uint64, m string, body, out any) error {
				if m != "intentsList" {
					return errors.New("forbidden")
				}
				rows := []intentsFlow{saved}
				if change == "duplicate" {
					rows = append(rows, saved)
				}
				return answer(out, map[string]any{"swaps": rows})
			}
			a.event(webui.Event{ID: "intentsRefreshSaved"})
			ui.apply(t)
			if len(a.intents.saved) != 0 || a.intents.readReasons["list"] == "" || len(a.errorQueue) != 0 {
				t.Fatal("malformed saved row acquired a selectable control")
			}
		})
	}
}

type intentsContextTestBackend struct {
	*testBackend
	read func(context.Context, uint64, string, any, any) error
}

func (b *intentsContextTestBackend) CallIntentsReadAt(ctx context.Context, g uint64, m string, body, out any) error {
	return b.read(ctx, g, m, body, out)
}
func TestNearIntentsDropsStaleAsyncResultsAndReleasesReadSlots(t *testing.T) {
	for _, change := range []string{"amount", "wallet", "navigation", "cancel", "lock", "generation"} {
		t.Run(change, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			ready := make(chan context.Context, 1)
			release := make(chan struct{})
			a.core = &intentsContextTestBackend{testBackend: core, read: func(ctx context.Context, _ uint64, m string, body, out any) error {
				if m != "intentsQuote" {
					return errors.New("forbidden")
				}
				ready <- ctx
				<-release
				return answer(out, flow)
			}}
			a.event(webui.Event{ID: "intentsQuote"})
			ctx := <-ready
			switch change {
			case "amount":
				a.event(webui.Event{ID: "field/intentsAmount", Value: "2"})
			case "wallet":
				a.event(webui.Event{ID: "field/intentsTargetAccount", Value: flow.SourceAccountID})
			case "navigation":
				a.event(webui.Event{ID: "tab", Value: "group/0"})
			case "cancel":
				a.event(webui.Event{ID: "intentsCancelRead"})
			case "lock":
				a.lock()
			case "generation":
				core.generation.Add(1)
			}
			if change != "generation" && ctx.Err() == nil {
				t.Fatal("stale read context not cancelled")
			}
			close(release)
			ui.apply(t)
			if a.intents != nil && (a.intents.loading || a.intents.result != nil) {
				t.Fatal("old result acquired current draft or blocked next read")
			}
			if change == "generation" && !a.state.Locked {
				t.Fatal("foreign coordinator generation remained unlocked")
			}
		})
	}
}
func TestNearIntentsLockRecoveryAndExpiryBlockApproval(t *testing.T) {
	for _, condition := range []string{"locked", "recovery", "busy", "expired"} {
		t.Run(condition, func(t *testing.T) {
			a, _, core, flow := nativeIntentsFixture(t)
			a.intents.result = &flow
			switch condition {
			case "locked":
				a.state.Locked = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			case "busy":
				a.busy = true
			case "expired":
				a.intents.result.ExpiresAt = time.Now().Add(-time.Second).Unix()
			}
			core.handler = func(_ uint64, m string, body, out any) error {
				t.Errorf("blocked condition sent %s", m)
				return errors.New("forbidden")
			}
			a.event(webui.Event{ID: "intentsReview"})
			if condition != "expired" {
				a.event(webui.Event{ID: "nearIntents"})
			}
			if a.intents.uncertain {
				t.Fatal("blocked flow entered review")
			}
		})
	}
	a, _, _, _ := nativeIntentsFixture(t)
	a.lock()
	if a.intents != nil {
		t.Fatal("lock retained draft")
	}
	for key := range a.fields {
		if strings.HasPrefix(key, "intents") {
			t.Fatal("lock retained public swap data", key)
		}
	}
}
func TestNearIntentsCatalogueRequiresReviewedExactAssetAndDirectionalSupport(t *testing.T) {
	a, ui, core, _ := nativeIntentsFixture(t)
	valid := intentsAssetsResult{Assets: append([]intentsAsset(nil), a.intents.assets...), ObservedAt: time.Now().Unix()}
	core.handler = func(_ uint64, m string, body, out any) error {
		if m != "intentsAssets" {
			return errors.New("forbidden")
		}
		return answer(out, valid)
	}
	a.event(webui.Event{ID: "intentsRefreshAssets"})
	ui.apply(t)
	if len(a.intentsLocalAssets(a.fields["intentsSourceAccount"], false)) != 1 || len(a.intentsLocalAssets(a.fields["intentsTargetAccount"], true)) != 1 {
		t.Fatal("exact directional assets missing")
	}
	for _, change := range []string{"symbol", "network", "decimal", "duplicate", "time"} {
		copy := valid
		copy.Assets = append([]intentsAsset(nil), valid.Assets...)
		switch change {
		case "symbol":
			copy.Assets[0].Symbol = "FAKE"
		case "network":
			copy.Assets[0].Network = "foreign"
		case "decimal":
			copy.Assets[0].Decimals++
		case "duplicate":
			copy.Assets = append(copy.Assets, copy.Assets[0])
		case "time":
			copy.ObservedAt = 0
		}
		if a.validIntentsAssets(copy) {
			t.Fatal("malformed catalogue accepted", change)
		}
	}
	a.intents.assets[0].Refund = false
	a.intents.assets[0].Reason = "The exact refund route is unavailable."
	if !strings.Contains(viewText(a.intentsPage()), "The exact refund route is unavailable.") {
		t.Fatal("reviewed route reason hidden")
	}
	if _, ok := a.intentsRequest(); ok {
		t.Fatal("unsupported exact refund path enabled quote")
	}
}

func TestNearIntentsNumericBindingAcceptsFormattingWithoutChangingBudget(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	q, ok := a.intentsRequest()
	if !ok {
		t.Fatal("valid request unavailable")
	}
	normalized := flow
	normalized.Amount = "1.000000000000000000"
	normalized.Slippage = "0.50"
	if !q.matches(normalized) || !intentsSameBinding(flow, normalized) {
		t.Fatal("equivalent persisted precision rejected")
	}
	for _, wrong := range []string{"1.000000000000000001", "0.999999999999999999", "+1", "1e0"} {
		bad := normalized
		bad.Amount = wrong
		if q.matches(bad) || intentsSameBinding(flow, bad) {
			t.Fatal("different or non-decimal budget accepted", wrong)
		}
	}
	bad := normalized
	bad.Slippage = "0.51"
	if q.matches(bad) || intentsSameBinding(flow, bad) {
		t.Fatal("different slippage accepted")
	}
	a.intents.result = &flow
	core.handler = func(_ uint64, m string, body, out any) error {
		if m != "intentsReview" {
			return errors.New("forbidden")
		}
		normalized.State = "WAITING"
		return answer(out, normalized)
	}
	a.event(webui.Event{ID: "intentsReview"})
	ui.apply(t)
	if a.intents.uncertain || a.intents.result.State != "WAITING" {
		t.Fatal("normal persisted representation stranded reviewed swap")
	}
}

func TestNearIntentsSavedHiddenSiblingIsRetainedUnavailableWithoutPoisoningList(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	flow.State = "WAITING"
	hidden, _ := a.account(flow.SourceAccountID)
	hidden.ID = "public-hidden-owned-wallet"
	hidden.Address = "public-hidden-owned-refund"
	hidden.Hidden = true
	a.state.Accounts = append(a.state.Accounts, hidden)
	archived := flow
	archived.ID = strings.Repeat("b", 32)
	archived.SourceAccountID = hidden.ID
	archived.RefundAddress = hidden.Address
	if !a.unavailableIntentsFlow(archived) || a.validIntentsFlow(archived) {
		t.Fatal("hidden ownership classification changed executable validation")
	}
	rows := []intentsFlow{flow, archived}
	core.handler = func(_ uint64, m string, body, out any) error {
		if m != "intentsList" {
			return errors.New("write forbidden")
		}
		return answer(out, map[string]any{"swaps": rows})
	}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	if len(a.intents.saved) != 1 || a.intents.saved[0].ID != flow.ID || a.intents.unavailable != 1 || a.intents.readReasons["list"] != "" {
		t.Fatal("hidden sibling poisoned compatible row", a.intents.readReasons["list"])
	}
	if _, found := findNode(a.intentsPage(), "intentsOpen/"+archived.ID); found {
		t.Fatal("unavailable row acquired Open authority")
	}
	a.event(webui.Event{ID: "intentsOpen/" + archived.ID})
	if a.intents.result != nil {
		t.Fatal("unavailable original opened")
	}
	a.event(webui.Event{ID: "intentsOpen/" + flow.ID})
	if a.intents.result == nil || a.intents.result.ID != flow.ID {
		t.Fatal("compatible original could not reopen")
	}
	forged := archived
	forged.RefundAddress = "foreign"
	if a.unavailableIntentsFlow(forged) {
		t.Fatal("foreign refund classified as historical ownership")
	}
	rows = []intentsFlow{archived, archived}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	if a.intents.readReasons["list"] == "" {
		t.Fatal("duplicate identities bypassed batch rejection")
	}
}

func TestNearIntentsErrorsUseSafeActionableReasons(t *testing.T) {
	for _, code := range []string{"INTENTS_MAINNET_REQUIRED", "INTENTS_ROUTE_UNAVAILABLE", "INTENTS_SIGNATURE_INVALID", "INTENTS_QUOTE_EXPIRED", "INTENTS_QUOTE_CHANGED", "INTENTS_STATE_INVALID"} {
		reason := safeError(ipc.NewRequestError(code))
		if reason == "" || strings.Contains(reason, "without a classified") {
			t.Fatal("intents failure lost its safe reason", code)
		}
	}
	if strings.Contains(safeError(errors.New("PUBLIC_PROVIDER_BODY_CANARY")), "PUBLIC_PROVIDER_BODY_CANARY") {
		t.Fatal("provider raw error escaped")
	}
}

// A cancelled public request can still leave a durable payment; the literal
// native-confirmation cancellation contract is covered by the composed test.
func TestNearIntentsCancelledRequestChecksOriginalBeforeNewDraft(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	a.intents.result = &flow
	methods := []string{}
	core.handler = func(_ uint64, m string, body, out any) error {
		methods = append(methods, m)
		assertIntentsMethod(t, m, body, flow.ID)
		if m == "intentsReview" {
			return ipc.NewRequestError("REQUEST_CANCELLED")
		}
		if m == "intentsStatus" {
			result := flow
			result.State = "FAILED"
			result.Message = "No durable payment exists for this reviewed draft."
			return answer(out, result)
		}
		return errors.New("forbidden")
	}
	a.event(webui.Event{ID: "intentsReview"})
	ui.apply(t)
	if a.busy || !a.intents.uncertain || len(a.errorQueue) != 0 || a.status != "Request cancelled." {
		t.Fatal("cancel acquired success, failed dialog or stuck modal")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.result.State != "FAILED" || a.intents.uncertain || !reflect.DeepEqual(methods, []string{"intentsReview", "intentsStatus"}) {
		t.Fatal("cancel recovery replaced original payment", methods)
	}
	a.event(webui.Event{ID: "intentsNew"})
	if a.intents.result != nil {
		t.Fatal("verified unsent/cancelled draft could not be cleared")
	}
}

func TestNearIntentsIndependentReadSuccessCannotEraseAnAssetsFailure(t *testing.T) {
	a, ui, core, _ := nativeIntentsFixture(t)
	core.handler = func(_ uint64, m string, body, out any) error {
		switch m {
		case "intentsAssets":
			return ipc.NewRequestError("NETWORK_TIMEOUT")
		case "intentsList":
			return answer(out, map[string]any{"swaps": []intentsFlow{}})
		}
		return errors.New("forbidden")
	}
	a.event(webui.Event{ID: "intentsRefreshAssets"})
	ui.apply(t)
	before := a.intents.readReasons["assets"]
	if before == "" {
		t.Fatal("assets failure missing")
	}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	if a.intents.readReasons["assets"] != before || !strings.Contains(viewText(a.intentsPage()), before) || a.intents.readReasons["list"] != "" {
		t.Fatal("independent saved-list success erased catalogue failure")
	}
}

func TestNearIntentsSavedPaginationAppendsWithoutReplayingAndRefreshResets(t *testing.T) {
	a, ui, core, first := nativeIntentsFixture(t)
	first.State = "WAITING"
	second := first
	second.ID = strings.Repeat("b", 32)
	methods := []string{}
	requests := []string{}
	core.handler = func(_ uint64, m string, body, out any) error {
		methods = append(methods, m)
		raw, _ := json.Marshal(body)
		requests = append(requests, string(raw))
		if m != "intentsList" {
			return errors.New("write forbidden")
		}
		switch string(raw) {
		case `{}`:
			return answer(out, map[string]any{"swaps": []intentsFlow{first}, "nextCursor": "1"})
		case `{"cursor":"1"}`:
			return answer(out, map[string]any{"swaps": []intentsFlow{second}, "nextCursor": ""})
		}
		return errors.New("unknown cursor")
	}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	if len(a.intents.saved) != 1 || a.intents.nextCursor != "1" {
		t.Fatal("first page cursor missing")
	}
	older, found := findNode(a.intentsPage(), "intentsOlder")
	if !found || older.Disabled || older.Text != "Load older swaps" {
		t.Fatal("next page not reachable")
	}
	a.event(webui.Event{ID: "intentsOlder"})
	ui.apply(t)
	if len(a.intents.saved) != 2 || a.intents.saved[0].ID != first.ID || a.intents.saved[1].ID != second.ID || a.intents.nextCursor != "" {
		t.Fatal("older page replaced or duplicated newer rows")
	}
	a.event(webui.Event{ID: "intentsOpen/" + second.ID})
	if a.intents.result == nil || a.intents.result.ID != second.ID {
		t.Fatal("older saved original not reopenable")
	}
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	if a.intents.nextCursor != "" {
		t.Fatal("refresh retained obsolete next-page cursor")
	}
	ui.apply(t)
	if len(a.intents.saved) != 1 || len(a.intents.savedIDs) != 1 || !reflect.DeepEqual(requests, []string{`{}`, `{"cursor":"1"}`, `{}`}) {
		t.Fatal("refresh did not reset accumulated pages", requests)
	}
	for _, m := range methods {
		if m != "intentsList" {
			t.Fatal("pagination acquired write authority")
		}
	}
}
func TestNearIntentsSavedPaginationRejectsCursorAndCrossPageIdentityCorruption(t *testing.T) {
	for _, change := range []string{"duplicate", "leading-zero", "same-offset", "oversized", "empty-loop", "global-cap"} {
		t.Run(change, func(t *testing.T) {
			a, ui, core, first := nativeIntentsFixture(t)
			first.State = "WAITING"
			second := first
			second.ID = strings.Repeat("b", 32)
			a.intents.saved = []intentsFlow{first}
			a.intents.savedIDs = map[string]bool{first.ID: true}
			a.intents.nextCursor = "1"
			cursor := ""
			rows := []intentsFlow{second}
			switch change {
			case "duplicate":
				rows = []intentsFlow{first}
			case "leading-zero":
				cursor = "02"
			case "same-offset":
				cursor = "1"
			case "oversized":
				cursor = "1001"
			case "empty-loop":
				rows = nil
				cursor = "2"
			case "global-cap":
				for i := 0; i < 999; i++ {
					known := first
					known.ID = fmt.Sprintf("%032x", i+1)
					a.intents.saved = append(a.intents.saved, known)
					a.intents.savedIDs[known.ID] = true
				}
			}
			initialCount := len(a.intents.saved)
			core.handler = func(_ uint64, m string, body, out any) error {
				if m != "intentsList" {
					return errors.New("forbidden")
				}
				return answer(out, map[string]any{"swaps": rows, "nextCursor": cursor})
			}
			a.event(webui.Event{ID: "intentsOlder"})
			ui.apply(t)
			if len(a.intents.saved) != initialCount || a.intents.saved[0].ID != first.ID || a.intents.readReasons["listMore"] == "" {
				t.Fatal("corrupt older page replaced known valid originals", change)
			}
		})
	}
}

func TestNearIntentsPeriodicRetentionPurgesOnlyOldReadMetadataOffPage(t *testing.T) {
	for _, mode := range []string{"old-preview", "current-preview", "funded", "saved"} {
		t.Run(mode, func(t *testing.T) {
			a, _, core, flow := nativeIntentsFixture(t)
			a.active = "settings"
			a.busy = true
			flow.ExpiresAt = time.Now().Add(-24 * time.Hour).Unix()
			switch mode {
			case "current-preview":
				flow.ExpiresAt = time.Now().Add(time.Minute).Unix()
			case "funded":
				flow.State = "SOURCE_PENDING"
				flow.DepositOperationID = flow.ID
			case "saved":
				flow.State = "WAITING"
				a.intents.saved = []intentsFlow{flow}
			}
			a.intents.result = &flow
			a.intents.uncertain = true
			originalSaved := append([]intentsFlow(nil), a.intents.saved...)
			core.handler = func(_ uint64, m string, body, out any) error {
				t.Errorf("off-page retention requested %s", m)
				return errors.New("forbidden")
			}
			a.tick()
			if mode == "old-preview" {
				if a.intents.result != nil || a.intents.uncertain {
					t.Fatal("old provider preview survived periodic off-page retention")
				}
			} else if a.intents.result == nil || a.intents.result.ID != flow.ID || !a.intents.uncertain {
				t.Fatal("retention erased current or funded original", mode)
			}
			if len(originalSaved) > 0 && !reflect.DeepEqual(a.intents.saved, originalSaved) {
				t.Fatal("read metadata purge erased saved original evidence")
			}
		})
	}
}
func TestNearIntentsAssetRetentionUsesObservationAgeNotFailedRefreshTime(t *testing.T) {
	a, _, core, _ := nativeIntentsFixture(t)
	a.active = "settings"
	a.busy = true
	a.intents.assetsObservedAt = time.Now().Add(-24 * time.Hour).Unix()
	a.intents.assetsChecked = time.Now()
	core.handler = func(_ uint64, m string, body, out any) error {
		t.Errorf("retention read from other page: %s", m)
		return errors.New("forbidden")
	}
	a.tick()
	if len(a.intents.assets) != 0 || !a.intents.assetsChecked.IsZero() || a.intents.assetsObservedAt != 0 {
		t.Fatal("recent failed refresh extended old asset metadata retention")
	}
	a.intents.assets = []intentsAsset{{AssetID: "public-current-route"}}
	a.intents.assetsObservedAt = time.Now().Unix()
	a.tick()
	if len(a.intents.assets) != 1 {
		t.Fatal("current asset flags purged early")
	}
}

func TestNearIntentsNavigationPreservesAlreadyApprovedBybitProgression(t *testing.T) {
	a, ui, core, _, original := automaticSwapNativeFixture(t)
	original.State = "WAITING"
	r := a.bybitAutomaticData()
	r.result = &original
	r.driving = true
	r.generation = core.Generation()
	r.lastTick = time.Now().Add(-6 * time.Second)
	a.active = "intents"
	a.intentsData().assetsChecked = time.Now()
	a.intents.savedChecked = time.Now()
	calls := 0
	core.handler = func(_ uint64, m string, body, out any) error {
		calls++
		if m != "exchangeAutomaticSwapTick" {
			t.Errorf("new page acquired unrelated provider request %s", m)
			return errors.New("forbidden")
		}
		assertIntentsMethod(t, m, body, original.ID)
		return answer(out, original)
	}
	a.tick()
	if !a.busy {
		t.Fatal("Near intents page paused an already approved Bybit flow while other pages preserve it")
	}
	ui.apply(t)
	if calls != 1 || !r.driving || r.result.ID != original.ID {
		t.Fatal("existing provider flow changed on independent navigation")
	}
}

func TestNearIntentsDistinctCanonicalPaymentIDSurvivesReviewStatusAndSavedOpen(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	a.intents.result = &flow
	originalPayment := "ethereum-mainnet:" + strings.Repeat("c", 64)
	replacePayment := false
	core.handler = func(_ uint64, m string, body, out any) error {
		result := flow
		result.State = "SOURCE_PENDING"
		result.DepositOperationID = originalPayment
		if replacePayment && m == "intentsStatus" {
			result.DepositOperationID = "foreign-payment:" + strings.Repeat("d", 64)
		}
		switch m {
		case "intentsReview", "intentsStatus":
			assertIntentsMethod(t, m, body, flow.ID)
			return answer(out, result)
		case "intentsList":
			return answer(out, map[string]any{"swaps": []intentsFlow{result}, "nextCursor": ""})
		}
		return errors.New("forbidden")
	}
	a.event(webui.Event{ID: "intentsReview"})
	ui.apply(t)
	if a.intents.uncertain || a.intents.result.ID != flow.ID || a.intents.result.DepositOperationID != originalPayment {
		t.Fatal("canonical payment ID was rewritten to public flow ID")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	a.event(webui.Event{ID: "intentsRefreshSaved"})
	ui.apply(t)
	a.event(webui.Event{ID: "intentsOpen/" + flow.ID})
	if a.intents.result.ID != flow.ID || a.intents.result.DepositOperationID != originalPayment || !strings.Contains(viewText(a.intentsPage()), "Original payment: "+originalPayment) {
		t.Fatal("saved open lost distinct canonical source identity")
	}
	replacePayment = true
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.result.DepositOperationID != originalPayment || a.intents.readReasons["status"] == "" {
		t.Fatal("status rewrote already known original payment identity")
	}
}

func TestNearIntentsSavedFundedAssetLabelsDoNotDependOnFreshCatalogue(t *testing.T) {
	a, _, _, flow := nativeIntentsFixture(t)
	source, _ := a.account(flow.SourceAccountID)
	for _, asset := range a.network(source.Network).Assets {
		if asset.Symbol == "USDT" {
			flow.SourceAssetID = asset.ID
			flow.SourceCoin = asset.Symbol
		}
	}
	flow.State = "SOURCE_PENDING"
	flow.DepositOperationID = strings.Repeat("d", 64)
	a.intents.result = &flow
	a.intents.assets = nil
	a.fields["intentsSourceAsset"] = flow.SourceAssetID
	input, found := findNode(a.intentsPage(), "field/intentsSourceAsset")
	visible := false
	for _, option := range input.Options {
		if option.ID == flow.SourceAssetID && option.Text == flow.SourceCoin {
			visible = true
		}
	}
	if !found || !input.Disabled || !visible {
		t.Fatal("saved funded source asset becomes blank without a new provider catalogue")
	}
	quote, _ := findNode(a.intentsPage(), "intentsQuote")
	output, _ := findNode(a.intentsPage(), "field/intentsTargetAsset")
	if !quote.Disabled || !output.Disabled || len(output.Options) != 1 || output.Options[0].ID != flow.TargetAssetID || output.Options[0].Text != flow.TargetCoin {
		t.Fatal("static saved labels granted a route or lost target identity")
	}
	if _, ok := a.intentsRequest(); ok {
		t.Fatal("saved label fallback enabled an unavailable new quote")
	}
}

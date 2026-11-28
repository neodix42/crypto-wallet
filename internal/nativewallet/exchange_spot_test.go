package nativewallet

// Public synthetic catalogue/quote fixtures test native request authority and
// lifecycle only. They do not contact Bybit or claim funded trading acceptance.
import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func nativeSpotMarkets() []freeSpotMarket {
	return []freeSpotMarket{{Symbol: "ZENBTC", BaseCoin: "ZEN", QuoteCoin: "BTC", Status: "Trading", Tradable: true}, {Symbol: "BTCETH", BaseCoin: "BTC", QuoteCoin: "ETH", Status: "Trading", Tradable: true}, {Symbol: "UNKNOWNXYZ", BaseCoin: "UNKNOWN", QuoteCoin: "XYZ", Status: "Trading", Reason: "Current rules unavailable"}}
}
func nativeSpotFixture(t *testing.T, side string) (*App, *testFrontend, *testBackend, freeSpotMarket) {
	t.Helper()
	a, ui, backend, _, _ := automaticNativeFixture(t)
	a.event(webui.Event{ID: "wizardStep/3"})
	connection, _, valid := a.freeTrackingStatus()
	if !valid {
		t.Fatal("fixture connection missing")
	}
	r := a.freeSpotState()
	r.connection, r.endpoint, r.markets, r.catalogueAt = connection, a.exchangeEndpoint(), nativeSpotMarkets(), time.Now()
	a.fields["freePair"], a.fields["freeSpotSide"], a.fields["freeTradeAmount"], a.fields["slippage"] = r.markets[0].Symbol, side, "0.5", "0.5"
	return a, ui, backend, r.markets[0]
}
func nativeSpotQuote(m freeSpotMarket, side, available string) freeSpotQuote {
	spend, receive := m.BaseCoin, m.QuoteCoin
	if side == "Buy" {
		spend, receive = receive, spend
	}
	return freeSpotQuote{Provider: "bybit", Symbol: m.Symbol, BaseCoin: m.BaseCoin, QuoteCoin: m.QuoteCoin, Side: side, SpendCoin: spend, ReceiveCoin: receive, UnifiedAvailable: available, LastPrice: "2", BidPrice: "1.99", AskPrice: "2.01", BasePrecision: "0.001", QuotePrecision: "0.00000001", MinOrderAmount: "0.001", MaxOrderQty: "100", FeeRate: "0.001", FeeCoin: receive, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
}
func nativeSpotCatalogue(out any, markets []freeSpotMarket) error {
	return answer(out, map[string]any{"provider": "bybit", "complete": true, "observedAt": time.Now().UTC().Format(time.RFC3339Nano), "markets": markets})
}

func TestNativeSpotCompleteCatalogueAndBothDirectionsUseOnlyExactVenueIdentity(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			a, ui, backend, m := nativeSpotFixture(t, side)
			r := a.freeSpotState()
			r.markets, r.catalogueAt = nil, time.Time{}
			a.fields["freeTradeAmount"] = "NaN" // Never gate a public catalogue read on a draft.
			before := viewText(a.wizard.state)
			var methods []string
			backend.handler = func(g uint64, method string, body, out any) error {
				methods = append(methods, method)
				if g != 1 {
					t.Error("another signer session used")
				}
				switch method {
				case "exchangeSpotCatalogue":
					if len(freeRequestFields(t, body)) != 0 {
						t.Error("catalogue acquired wallet, quote or payment authority", body)
					}
					return nativeSpotCatalogue(out, nativeSpotMarkets())
				case "exchangeSpotQuote":
					if !reflect.DeepEqual(freeRequestFields(t, body), map[string]any{"symbol": m.Symbol, "side": side}) {
						t.Error("quote did not use only the exact selected market and side", body)
					}
					return answer(out, nativeSpotQuote(m, side, "10"))
				case "exchangeSpotOrder":
					if !reflect.DeepEqual(freeRequestFields(t, body), map[string]any{"symbol": m.Symbol, "side": side, "amount": "0.5", "slippage": "0.5"}) {
						t.Error("order acquired wallet IDs or substituted market/amount", body)
					}
					return answer(out, wizardResult{ID: "independent-venue-order", Kind: "swap", State: "CONFIRMED", RemoteID: "public-venue-order", FilledBase: "1", FilledQuote: "2"})
				default:
					t.Error("Spot unexpectedly requested another endpoint", method)
					return errors.New("unexpected authority")
				}
			}
			activity := a.lastActivity
			if !a.nextFreeSpotRead() || a.busy || a.background {
				t.Fatal("catalogue blocked the page")
			}
			ui.apply(t)
			selectMarket, found := findNode(a.exchangePage(), "field/freePair")
			if !found || len(selectMarket.Options) != 3 || selectMarket.Options[0].ID != "ZENBTC" || selectMarket.Options[1].ID != "BTCETH" || !strings.Contains(selectMarket.Options[2].Text, "unavailable") {
				t.Fatal("arbitrary quote/unowned or unavailable markets disappeared", selectMarket)
			}
			if !a.lastActivity.Equal(activity) || len(a.freeData().operations) != 0 || viewText(a.wizard.state) != before {
				t.Fatal("catalogue changed activity or durable chronology")
			}
			a.event(webui.Event{ID: "field/freePair", Value: m.Symbol})
			a.event(webui.Event{ID: "field/freeSpotSide", Value: side})
			if !a.nextFreeSpotRead() {
				t.Fatal("exact selected venue market was not quoted")
			}
			ui.apply(t)
			a.event(webui.Event{ID: "field/freeTradeAmount", Value: "0.5"})
			field, _ := findNode(a.exchangePage(), "field/freeTradeAmount")
			if !strings.Contains(field.Text, a.freeSpotState().quote.SpendCoin) || !a.freeSpotValidation().SwapValid {
				t.Fatal("spending unit or independent venue eligibility missing", field, a.freeSpotValidation())
			}
			a.wizardAction("freeSwap")
			ui.apply(t)
			if strings.Join(methods, ",") != "exchangeSpotCatalogue,exchangeSpotQuote,exchangeSpotOrder" || viewText(a.wizard.state) != before || len(a.freeData().operations) != 1 || a.freeData().operations[0].ID != "independent-venue-order" {
				t.Fatal("Spot reused on-chain/wizard policy, repeated authority or lost original result", methods)
			}
		})
	}
}

func TestNativeSpotZeroUnifiedAndInvalidRulesNeverRequestAnOrder(t *testing.T) {
	for _, scenario := range []string{"zero", "negative", "expired", "future", "provider", "symbol", "base", "quote", "side", "spend", "receive", "fee-coin", "fee-rate", "precision", "minimum", "unavailable-market"} {
		t.Run(scenario, func(t *testing.T) {
			a, _, backend, m := nativeSpotFixture(t, "Buy")
			q := nativeSpotQuote(m, "Buy", "10")
			switch scenario {
			case "zero":
				q.UnifiedAvailable = "0"
			case "negative":
				q.UnifiedAvailable = "-1"
			case "expired":
				q.ObservedAt = time.Now().Add(-2 * time.Minute).Format(time.RFC3339Nano)
			case "future":
				q.ObservedAt = time.Now().Add(5 * time.Second).Format(time.RFC3339Nano)
			case "provider":
				q.Provider = "foreign"
			case "symbol":
				q.Symbol = "BTCETH"
			case "base":
				q.BaseCoin = "OTHER"
			case "quote":
				q.QuoteCoin = "OTHER"
			case "side":
				q.Side = "Sell"
			case "spend":
				q.SpendCoin = "OTHER"
			case "receive":
				q.ReceiveCoin = "OTHER"
			case "fee-coin":
				q.FeeCoin = "OTHER"
			case "fee-rate":
				q.FeeRate = "1.1"
			case "precision":
				q.QuotePrecision = "0"
			case "minimum":
				q.MinOrderAmount = "100"
			case "unavailable-market":
				a.freeSpotState().markets[0].Tradable = false
			}
			a.freeSpotState().quote = &q
			calls := 0
			backend.handler = func(_ uint64, method string, _, _ any) error {
				calls++
				t.Error("invalid form acquired backend authority", method)
				return errors.New("forbidden")
			}
			button, _ := findNode(a.exchangePage(), "freeSwap")
			if !button.Disabled || a.freeSpotValidation().SwapValid {
				t.Fatal("zero or unbound rules enabled a venue order", scenario)
			}
			a.wizardAction("freeSwap")
			if calls != 0 || a.busy || len(a.freeData().operations) != 0 {
				t.Fatal("invalid form created authority")
			}
		})
	}
}

func TestNativeSpotLateQuoteRejectsEveryChangedReadContext(t *testing.T) {
	for _, change := range []string{"pair", "side", "provider", "endpoint", "connection", "profile", "session", "navigation", "view", "foreground", "background", "recovery", "locked", "closed"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, m := nativeSpotFixture(t, "Sell")
			r := a.freeSpotState()
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeSpotQuote" {
					t.Error("unexpected read", method)
				}
				return answer(out, nativeSpotQuote(m, "Sell", "10"))
			}
			if !a.startFreeSpotQuote(false) {
				t.Fatal("quote read did not start")
			}
			callback := depositPollCallback(t, ui)
			switch change {
			case "pair":
				a.event(webui.Event{ID: "field/freePair", Value: "BTCETH"})
			case "side":
				a.event(webui.Event{ID: "field/freeSpotSide", Value: "Buy"})
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "endpoint":
				a.fields["region"] = "https://api.bybit.eu"
			case "connection":
				autoStatus(t, a)
				var status map[string]any
				_ = json.Unmarshal(a.exchange, &status)
				status["keySuffix"] = "changed"
				a.exchange, _ = json.Marshal(status)
			case "profile":
				a.epoch++
			case "session":
				backend.generation.Add(1)
			case "navigation":
				a.event(webui.Event{ID: "wizardStep/2"})
			case "view":
				a.wizard.viewStep = 2
			case "foreground":
				a.busy = true
			case "background":
				a.background = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			case "locked":
				a.state.Locked = true
			case "closed":
				a.closed = true
			}
			callback()
			if r.quote != nil {
				t.Fatal("stale quote entered the current form", change)
			}
			if change == "session" && !a.state.Locked {
				t.Fatal("new signer generation did not invalidate the view")
			}
		})
	}
}

func TestNativeSpotOldQuoteCannotAdoptAfterNewCredentialCatalogueReusesSameMarket(t *testing.T) {
	a, ui, backend, m := nativeSpotFixture(t, "Sell")
	r := a.freeSpotState()
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method == "exchangeSpotCatalogue" {
			return nativeSpotCatalogue(out, nativeSpotMarkets())
		}
		return answer(out, nativeSpotQuote(m, "Sell", "9"))
	}
	if !a.startFreeSpotQuote(false) {
		t.Fatal("old quote not started")
	}
	old := depositPollCallback(t, ui)
	var status map[string]any
	_ = json.Unmarshal(a.exchange, &status)
	status["keySuffix"] = "new-credential"
	a.exchange, _ = json.Marshal(status)
	if !a.startFreeSpotCatalogue(false) {
		t.Fatal("new connection catalogue not started")
	}
	ui.apply(t)
	if !a.freeSpotCurrent(r) || len(r.markets) != 3 {
		t.Fatal("new catalogue fixture did not load")
	}
	old()
	if r.quote != nil {
		t.Fatal("old credential quote was accepted under a later catalogue connection")
	}
}

func TestNativeSpotAmountTypingAcceptsCurrentQuoteWithoutChangingDraftOrStableGearSlots(t *testing.T) {
	for _, draft := range []string{"2.5", ""} {
		t.Run("draft-"+draft, func(t *testing.T) {
			a, ui, backend, m := nativeSpotFixture(t, "Sell")
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeSpotQuote" {
					t.Error("unexpected authority", method)
				}
				return answer(out, nativeSpotQuote(m, "Sell", "10"))
			}
			if !a.startFreeSpotQuote(false) {
				t.Fatal("quote read not started")
			}
			loading := a.freeSpotPage(false)
			callback := depositPollCallback(t, ui)
			a.event(webui.Event{ID: "field/freeTradeAmount", Value: draft})
			callback()
			if !a.freeSpotQuoteCurrent() || a.fields["freeTradeAmount"] != draft {
				t.Fatal("typing discarded a valid read or replaced draft")
			}
			ready := a.freeSpotPage(false)
			for _, id := range []string{"observationStatus/spotCatalogue", "observationStatus/spotMarket", "field/freePair", "field/freeSpotSide", "freeSpotPrice", "freeSpotAvailable", "field/freeTradeAmount", "field/slippage", "freeSwap"} {
				before, had := findNode(loading, id)
				after, has := findNode(ready, id)
				if !had || !has || before.Kind != after.Kind {
					t.Fatal("read changed a stable control/status slot", id)
				}
			}
			gear, _ := findNode(ready, "observationStatus/spotMarket")
			if gear.Kind != "label" || gear.Value != "ready" || gear.Text != "Market data" || gear.Tooltip == "" || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 {
				t.Fatal("ready observation lost compact status semantics")
			}
		})
	}
}

func TestNativeSpotCatalogueMalformedOrAutomaticErrorKeepsClassifiedGearAndNoModal(t *testing.T) {
	for _, reason := range []string{"incomplete", "duplicate", "wrong-symbol", "null", "private-error"} {
		t.Run(reason, func(t *testing.T) {
			a, ui, backend, _ := nativeSpotFixture(t, "Sell")
			a.freeSpotState().markets = nil
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeSpotCatalogue" {
					t.Error("unexpected catalogue authority", method)
				}
				if reason == "private-error" {
					return errors.New("PRIVATE_PROVIDER_BODY_CANARY")
				}
				markets, complete := nativeSpotMarkets(), true
				if reason == "incomplete" {
					complete = false
				}
				if reason == "duplicate" {
					markets = append(markets, markets[0])
				}
				if reason == "wrong-symbol" {
					markets[0].Symbol = "FORGED"
				}
				if reason == "null" {
					markets = nil
				}
				return answer(out, map[string]any{"provider": "bybit", "complete": complete, "markets": markets})
			}
			a.startFreeSpotCatalogue(false)
			ui.apply(t)
			gear, ok := findNode(a.freeSpotPage(false), "observationStatus/spotCatalogue")
			if !ok || gear.Value != "error" || gear.Tooltip == "" || len(a.errorQueue) != 0 || strings.Contains(viewText(a.view()), "PRIVATE_PROVIDER_BODY_CANARY") || len(a.freeSpotState().markets) != 0 {
				t.Fatal("failed/partial catalogue hid its error, leaked body or became current data")
			}
		})
	}
}

func TestNativeSpotHiddenOrBackgroundOrderCannotAcquireAuthority(t *testing.T) {
	for _, change := range []string{"tab", "step", "background", "recovery"} {
		t.Run(change, func(t *testing.T) {
			a, _, backend, m := nativeSpotFixture(t, "Sell")
			q := nativeSpotQuote(m, "Sell", "10")
			a.freeSpotState().quote = &q
			switch change {
			case "tab":
				a.event(webui.Event{ID: "tab", Value: "root/0"})
			case "step":
				a.event(webui.Event{ID: "wizardStep/1"})
			case "background":
				a.background = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			}
			calls := 0
			backend.handler = func(_ uint64, method string, _, _ any) error {
				calls++
				t.Error("hidden/stale UI requested economic authority", method)
				return ipc.NewRequestError("REQUEST_DENIED")
			}
			a.wizardAction("freeSwap")
			if calls != 0 || a.busy || len(a.freeData().operations) != 0 {
				t.Fatal("hidden/background order acquired authority")
			}
		})
	}
}

func TestNativeSpotCatalogueDropsLateLifecycleContextsWithoutClearingNewerRead(t *testing.T) {
	for _, change := range []string{"provider", "connection", "endpoint", "profile", "session", "navigation", "tab", "foreground", "background", "recovery", "locked", "closed"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, _ := nativeSpotFixture(t, "Sell")
			r := a.freeSpotState()
			r.markets = nil
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeSpotCatalogue" {
					t.Error("unexpected authority", method)
				}
				return nativeSpotCatalogue(out, nativeSpotMarkets())
			}
			if !a.startFreeSpotCatalogue(false) {
				t.Fatal("catalogue did not start")
			}
			callback := depositPollCallback(t, ui)
			switch change {
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "connection":
				var status map[string]any
				_ = json.Unmarshal(a.exchange, &status)
				status["keySuffix"] = "changed"
				a.exchange, _ = json.Marshal(status)
			case "endpoint":
				a.fields["region"] = "https://api.bybit.eu"
			case "profile":
				a.epoch++
			case "session":
				backend.generation.Add(1)
			case "navigation":
				a.wizard.viewStep = 1
			case "tab":
				a.event(webui.Event{ID: "tab", Value: "root/0"})
			case "foreground":
				a.busy = true
			case "background":
				a.background = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			case "locked":
				a.state.Locked = true
			case "closed":
				a.closed = true
			}
			callback()
			if len(r.markets) != 0 {
				t.Fatal("late catalogue was attributed to a different UI context", change)
			}
		})
	}
	// Side changes invalidate only the selected quote, and an old completion
	// cannot clear the progress flag belonging to its replacement read.
	a, ui, backend, m := nativeSpotFixture(t, "Sell")
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeSpotQuote" {
			return errors.New("unexpected authority")
		}
		side, _ := freeRequestFields(t, body)["side"].(string)
		return answer(out, nativeSpotQuote(m, side, "10"))
	}
	a.startFreeSpotQuote(false)
	old := depositPollCallback(t, ui)
	a.event(webui.Event{ID: "field/freeSpotSide", Value: "Buy"})
	if !a.startFreeSpotQuote(false) {
		t.Fatal("new side waited for an obsolete read")
	}
	current := depositPollCallback(t, ui)
	old()
	if !a.freeSpotState().quoteLoading || a.freeSpotState().quote != nil {
		t.Fatal("old side completion cleared/replaced the newer read")
	}
	current()
	if !a.freeSpotQuoteCurrent() || a.freeSpotState().quote.Side != "Buy" {
		t.Fatal("current exact side did not adopt its quote")
	}
}

func TestNativeSpotBuyMaximumUsesConservativeBidAndSelectionEditsClearTheOldSpendUnit(t *testing.T) {
	a, _, _, m := nativeSpotFixture(t, "Buy")
	q := nativeSpotQuote(m, "Buy", "10")
	q.MaxOrderQty = "1"
	a.freeSpotState().quote = &q
	a.fields["freeTradeAmount"] = "1.99"
	if !a.freeSpotValidation().SwapValid {
		t.Fatal("the exact conservative maximum Buy budget was rejected", a.freeSpotValidation())
	}
	a.fields["freeTradeAmount"] = "1.99000001"
	if a.freeSpotValidation().SwapValid {
		t.Fatal("quote spend exceeding the authoritative conservative maximum was accepted")
	}
	a.event(webui.Event{ID: "field/freeSpotSide", Value: "Sell"})
	if a.fields["freeTradeAmount"] != "" || a.freeSpotState().quote != nil {
		t.Fatal("side change retained an amount or quote for the opposite spending coin")
	}
	a.fields["freeTradeAmount"] = "3"
	a.event(webui.Event{ID: "field/freePair", Value: "BTCETH"})
	if a.fields["freeTradeAmount"] != "" || a.freeSpotState().quote != nil {
		t.Fatal("market change retained an amount or quote in another spending currency")
	}
}

func TestNativeSpotPendingOrderReconcilesOnlyOriginalVenueIDWithoutWalletProceeds(t *testing.T) {
	for _, restored := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-order", true: "restored-venue-record"}[restored], func(t *testing.T) {
			a, ui, backend, m := nativeSpotFixture(t, "Sell")
			q := nativeSpotQuote(m, "Sell", "10")
			a.freeSpotState().quote = &q
			id := strings.Repeat("a", 32)
			orders, checks := 0, 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "exchangeSpotOrder":
					orders++
					return answer(out, wizardResult{ID: id, Kind: "swap", State: "PENDING", RemoteID: "original-public-venue-order"})
				case "exchangeReconcile":
					if !reflect.DeepEqual(freeRequestFields(t, body), map[string]any{"provider": "bybit", "id": id}) {
						t.Error("pending Spot lookup changed original identity", body)
					}
					checks++
					return answer(out, wizardResult{ID: id, Kind: "swap", State: "CONFIRMED", RemoteID: "original-public-venue-order", FilledBase: "1", FilledQuote: "100.123456789", Fees: map[string]string{"BTC": "0.1"}})
				default:
					t.Error("pending reconciliation requested financial or wallet authority", method)
					return errors.New("unexpected authority")
				}
			}
			if restored {
				autoStatus(t, a, freePublicOperation{Provider: "bybit", ID: id, Kind: "swap", State: "UNKNOWN", Venue: true})
				if !a.resumeFreeExchangeOperations() {
					t.Fatal("valid durable venue record was lost on frontend restore")
				}
			} else {
				a.wizardAction("freeSwap")
				ui.apply(t)
			}
			a.event(webui.Event{ID: "field/freePair", Value: "BTCETH"})
			if !a.nextFreeExchangeCheck() {
				t.Fatal("pending original venue order stopped polling")
			}
			ui.apply(t)
			wantOrders := 1
			if restored {
				wantOrders = 0
			}
			if orders != wantOrders || checks != 1 || len(a.freeData().operations) != 1 || a.freeData().operations[0].ID != id || a.freeData().operations[0].State != "CONFIRMED" || a.freeData().operations[0].FilledQuote != "100.123456789" || a.freeData().operations[0].Fees["BTC"] != "0.1" {
				t.Fatal("pending order replayed, changed identity or lost exact reported outcome")
			}
			if a.fields["freePair"] != "BTCETH" || a.freeData().outputAccount != "" || a.freeData().outputCoin != "" || a.freeData().outputAmount != "" {
				t.Fatal("late venue order changed current market or fabricated owned-wallet proceeds")
			}
		})
	}
}

func TestNativeSpotExplicitReadFailureUsesSafeClassifiedDialogAndStableErrorGear(t *testing.T) {
	a, ui, backend, _ := nativeSpotFixture(t, "Sell")
	backend.handler = func(_ uint64, method string, _, _ any) error {
		if method != "exchangeSpotQuote" {
			t.Error("unexpected authority", method)
		}
		return ipc.NewRequestError("PROVIDER_RATE_LIMITED")
	}
	if !a.startFreeSpotQuote(true) {
		t.Fatal("explicit current market read not started")
	}
	ui.apply(t)
	gear, _ := findNode(a.freeSpotPage(false), "observationStatus/spotMarket")
	if len(a.errorQueue) != 1 || a.errorQueue[0].Operation != "Read spot market" || a.errorQueue[0].Code != "PROVIDER_RATE_LIMITED" || gear.Value != "error" || gear.Tooltip != safeError(ipc.NewRequestError("PROVIDER_RATE_LIMITED")) || a.fields["freeTradeAmount"] != "0.5" || a.busy {
		t.Fatal("explicit failure lost its safe dialog, compact detail or current draft")
	}
}

package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestBybitAutomaticMarketCatalogueIsCompleteReadOnlyAndIndependentOfManualDraft(t *testing.T) {
	a, ui, backend, _, _ := automaticSwapNativeFixture(t)
	a.wizard.viewStep = 1 // Automatic markets do not require manual Swap open.
	a.fields["freePair"], a.fields["freeSpotSide"] = "ZENBTC", "Buy"
	r := a.automaticSwapMarkets()
	r.markets, r.catalogueAt = nil, time.Time{}
	markets := append([]freeSpotMarket{{Symbol: "ETHUSDT", BaseCoin: "ETH", QuoteCoin: "USDT", Status: "Trading", Tradable: true}}, nativeSpotMarkets()...)
	methods := []string{}
	backend.handler = func(g uint64, method string, body, out any) error {
		methods = append(methods, method)
		if g != a.core.Generation() || method != "exchangeSpotCatalogue" || len(freeRequestFields(t, body)) != 0 {
			t.Error("automatic catalogue gained wallet or write authority", method, body)
		}
		return nativeSpotCatalogue(out, markets)
	}
	activity := a.lastActivity
	if !a.nextBybitAutomaticMarket() || a.busy || a.background {
		t.Fatal("automatic catalogue did not start its independent read")
	}
	ui.apply(t)
	selectMarket, found := findNode(a.exchangePage(), "field/autoSwapMarket")
	if !found || selectMarket.Text != "Spot market" || len(selectMarket.Options) != len(markets) || selectMarket.Options[1].ID != "ZENBTC" || !strings.Contains(selectMarket.Options[3].Text, "unavailable") {
		t.Fatal("automatic searchable catalogue filtered out unowned markets", selectMarket)
	}
	if _, found := findNode(a.exchangePage(), "field/autoSwapTargetAsset"); found {
		t.Fatal("obsolete receive-asset dropdown is still displayed")
	}
	if side, found := findNode(a.exchangePage(), "field/autoSwapSide"); !found || len(side.Options) != 2 || side.Options[0].ID != "Buy" || side.Options[1].ID != "Sell" {
		t.Fatal("automatic direction selector missing", side)
	}
	if !a.lastActivity.Equal(activity) || len(a.freeData().operations) != 0 || !reflect.DeepEqual(methods, []string{"exchangeSpotCatalogue"}) || a.fields["freePair"] != "ZENBTC" || a.fields["freeSpotSide"] != "Buy" || a.fields["autoSwapAmount"] != "0.1" {
		t.Fatal("catalogue changed activity, manual selection, automatic amount or operations")
	}
}

func TestBybitAutomaticMarketDirectionDeterminesExactSpendAndReceive(t *testing.T) {
	a, _, backend, _, quote := automaticSwapNativeFixture(t)
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("invalid selection gained backend authority", method)
		return errors.New("unexpected request")
	}
	_, source, target, valid := a.automaticSwapSource()
	if !valid || source.Symbol != "ETH" || target.Symbol != "USDT" {
		t.Fatal("Sell did not derive base spending and quote receiving", source, target)
	}
	a.autoSwap.result = &quote
	a.event(webui.Event{ID: "field/autoSwapSide", Value: "Buy"})
	if a.autoSwap.result != nil || a.fields["freeSpotSide"] != "" {
		t.Fatal("direction edit retained old quote or changed manual direction")
	}
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled || !strings.Contains(viewText(a.exchangePage()), "spends USDT") {
		t.Fatal("Buy silently spent the selected ETH instead of its quote coin", viewText(a.exchangePage()))
	}
	a.bybitAutomaticSwapAction("autoSwapQuote")
	a.event(webui.Event{ID: "field/autoSwapSourceAsset", Value: quote.TargetAssetID})
	account, _ := a.account(quote.SourceAccountID)
	seedAutomaticDestination(t, a, account, "ETH", "ETH")
	_, source, target, valid = a.automaticSwapSource()
	if !valid || source.Symbol != "USDT" || target.Symbol != "ETH" {
		t.Fatal("Buy did not derive quote spending and base receiving", source, target)
	}
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); estimate.Disabled {
		t.Fatal("valid Buy route was unavailable", viewText(a.exchangePage()))
	}
	a.event(webui.Event{ID: "field/autoSwapSide", Value: "Borrow"})
	if a.fields["autoSwapSide"] != "Buy" {
		t.Fatal("unknown direction replaced exact Buy/Sell selection")
	}
	// Catalogue visibility is not proof of a same-address withdrawal route.
	a.automaticSwapMarkets().markets = append(a.automaticSwapMarkets().markets, freeSpotMarket{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Tradable: true})
	a.event(webui.Event{ID: "field/autoSwapMarket", Value: "APTUSDT"})
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled || !strings.Contains(viewText(a.exchangePage()), "withdrawal network") {
		t.Fatal("unowned target gained an automatic route", viewText(a.exchangePage()))
	}
	a.automaticSwapMarkets().markets = append(a.automaticSwapMarkets().markets, freeSpotMarket{Symbol: "USDTETH", BaseCoin: "USDT", QuoteCoin: "ETH", Tradable: true})
	a.event(webui.Event{ID: "field/autoSwapSourceAsset", Value: quote.SourceAssetID})
	a.event(webui.Event{ID: "field/autoSwapMarket", Value: "USDTETH"})
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled || !strings.Contains(viewText(a.exchangePage()), "quoted in USDT or USDC") {
		t.Fatal("unsupported quote gained an automatic route even though its assets share a wallet", viewText(a.exchangePage()))
	}
}

func TestBybitAutomaticMarketAndDirectionCannotEditActiveOriginal(t *testing.T) {
	a, _, _, _, result := automaticSwapNativeFixture(t)
	result.State = "WAITING"
	a.autoSwap.result = &result
	for _, edit := range []webui.Event{{ID: "field/autoSwapMarket", Value: "ETHUSDC"}, {ID: "field/autoSwapSide", Value: "Buy"}} {
		a.event(edit)
	}
	if a.fields["autoSwapMarket"] != "ETHUSDT" || a.fields["autoSwapSide"] != "Sell" || a.autoSwap.result.ID != result.ID {
		t.Fatal("active original market/direction changed")
	}
}

func TestBybitAutomaticCatalogueRefreshKeepsSelectionAndInvalidatesRemovedRoute(t *testing.T) {
	a, ui, backend, _, quote := automaticSwapNativeFixture(t)
	a.autoSwap.result = &quote
	markets := append([]freeSpotMarket(nil), a.automaticSwapMarkets().markets...)
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method != "exchangeSpotCatalogue" {
			t.Error("catalogue gained another method", method)
		}
		return nativeSpotCatalogue(out, markets)
	}
	for _, present := range []bool{true, false} {
		if !present {
			markets = []freeSpotMarket{}
		}
		a.bybitAutomaticSwapAction("autoSwapRefreshMarkets")
		ui.apply(t)
		if a.fields["autoSwapMarket"] != "ETHUSDT" || a.fields["autoSwapSide"] != "Sell" || a.fields["autoSwapAmount"] != "0.1" || (a.autoSwap.result != nil) != present {
			t.Fatal("catalogue replacement overwrote draft or retained a removed route", present, a.autoSwap.result)
		}
	}
}

func TestBybitAutomaticCatalogueDropsStaleObservationContexts(t *testing.T) {
	for _, change := range []string{"endpoint", "screen", "generation", "lock", "active-flow"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, _, quote := automaticSwapNativeFixture(t)
			r := a.automaticSwapMarkets()
			r.markets, r.catalogueAt = nil, time.Time{}
			ready, release := make(chan struct{}), make(chan struct{})
			backend.handler = func(_ uint64, _ string, _, out any) error {
				close(ready)
				<-release
				return nativeSpotCatalogue(out, []freeSpotMarket{{Symbol: "ETHUSDT", BaseCoin: "ETH", QuoteCoin: "USDT", Tradable: true}})
			}
			if !a.nextBybitAutomaticMarket() {
				t.Fatal("catalogue read did not start")
			}
			waitAutomaticRequest(t, ready)
			switch change {
			case "endpoint":
				a.fields["region"] = "https://api.bybit.ae"
			case "screen":
				a.bybitScreenAction("bybitScreen/step-by-step")
			case "generation":
				backend.generation.Add(1)
			case "lock":
				a.lock()
			case "active-flow":
				quote.State = "WAITING"
				a.autoSwap.result = &quote
			}
			close(release)
			ui.apply(t)
			if len(r.markets) != 0 {
				t.Fatal("stale catalogue applied to another scope", change)
			}
		})
	}
}

func TestBybitAutomaticDisconnectedCatalogueDoesNotHideAmountPrecisionFeedback(t *testing.T) {
	a, ui, backend, _, _ := automaticSwapNativeFixture(t)
	a.exchange = nil
	r := a.automaticSwapMarkets()
	r.markets, r.catalogueAt = nil, time.Time{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeSpotCatalogue" || len(freeRequestFields(t, body)) != 0 {
			t.Fatal("disconnected market discovery gained private authority", method)
		}
		return nativeSpotCatalogue(out, nativeSpotMarkets())
	}
	a.fields["autoSwapAmount"] = "NaN"
	if value, _ := findNode(a.exchangePage(), "field/autoSwapAmount"); value.Error == "" {
		t.Fatal("invalid disconnected amount lost feedback")
	}
	a.fields["autoSwapAmount"] = "0.1"
	if value, _ := findNode(a.exchangePage(), "field/autoSwapAmount"); value.Error != "" {
		t.Fatal("valid amount was mislabeled because no market is loaded", value)
	}
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled {
		t.Fatal("disconnected selection acquired execution authority")
	}
	if refresh, _ := findNode(a.exchangePage(), "autoSwapRefreshMarkets"); refresh.Disabled || !a.nextBybitAutomaticMarket() {
		t.Fatal("public market discovery required an authenticated API key")
	}
	ui.apply(t)
	if options := a.automaticSwapMarketOptions(); len(options) != len(nativeSpotMarkets()) {
		t.Fatal("disconnected catalogue hid markets", options)
	}
}

func TestBybitAutomaticCatalogueSurvivesFailedCredentialVerificationAndSourceEdits(t *testing.T) {
	a, ui, backend, _, _ := automaticSwapNativeFixture(t)
	r := a.automaticSwapMarkets()
	r.markets, r.catalogueAt = nil, time.Time{}
	ready, release := make(chan struct{}), make(chan struct{})
	backend.handler = func(_ uint64, _ string, _, out any) error {
		close(ready)
		<-release
		return nativeSpotCatalogue(out, nativeSpotMarkets())
	}
	if !a.nextBybitAutomaticMarket() {
		t.Fatal("catalogue read did not start")
	}
	waitAutomaticRequest(t, ready)
	a.exchange = []byte(`{"provider":"bybit","connected":false,"configured":true,"keySuffix":"saved-key"}`)
	a.fields["autoSwapAccount"], a.fields["autoSwapSourceAsset"] = "", ""
	close(release)
	ui.apply(t)
	if options := a.automaticSwapMarketOptions(); len(options) != len(nativeSpotMarkets()) {
		t.Fatal("credential failure or source selection filtered public markets", options)
	}
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled {
		t.Fatal("public catalogue granted private execution authority")
	}
}

package nativewallet

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func seedAutomaticDestination(t *testing.T, a *App, account model.Account, coin, chain string) wizardDestination {
	t.Helper()
	var asset model.Asset
	for _, candidate := range a.network(account.Network).Assets {
		if exchange.LedgerAsset(candidate).Symbol == coin {
			asset = candidate
			break
		}
	}
	if asset.ID == "" {
		t.Fatal("missing destination asset fixture", account.Network, coin)
	}
	r, current := a.automaticSwapWithdrawalState()
	if !current {
		t.Fatal("invalid automatic market fixture")
	}
	d := wizardDestination{AccountID: account.ID, AssetID: asset.ID, Network: account.Network, NetworkName: a.network(account.Network).Name, Coin: coin, Address: account.Address, Chain: chain, Minimum: "0.001", Fee: "0.0002", PercentageFee: "0", Precision: fmt.Sprint(asset.Decimals)}
	n := freeCoinWithdrawNetwork{ID: account.ID + "|" + chain + "|" + asset.Contract, Chain: chain, ChainType: d.NetworkName, ContractAddress: asset.Contract, Network: account.Network, NetworkName: d.NetworkName, AccountID: account.ID, Address: account.Address, State: "ready"}
	r.page = &freeCoinWithdrawResponse{Provider: "bybit", Coin: coin, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), State: "ready", FundingState: "ready", FundingAvailable: "0", Networks: []freeCoinWithdrawNetwork{n}, Destinations: []wizardDestination{d}}
	r.at = time.Now()
	a.fields["autoSwapWithdrawalNetwork"], a.fields["autoSwapDestination"], a.fields["autoSwapTargetAsset"] = automaticWithdrawalNetworkKey(n), automaticWithdrawalWalletKey(d), asset.ID
	verified := true
	r.address = &freeWithdrawalAddress{Coin: coin, Chain: chain, Address: account.Address, State: "listed", Verified: &verified, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	r.addressScope, r.addressAt = freeWithdrawalScope(d), time.Now()
	return d
}

func automaticCrossNetworkFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account, model.Account, bybitAutomaticSwapResult) {
	t.Helper()
	a, ui, backend, _, quote := automaticSwapNativeFixture(t)
	var source, target model.Account
	for _, account := range a.state.Accounts {
		switch account.Network {
		case "ton-mainnet":
			source = account
		case "aptos-mainnet":
			target = account
		}
	}
	if source.ID == "" || target.ID == "" {
		t.Fatal("missing TON/Aptos fixture accounts")
	}
	a.fields["autoSwapAccount"], a.fields["autoSwapSourceAsset"], a.fields["autoSwapAmount"] = source.ID, "ton-mainnet:USDT", "12.345678"
	a.fields["autoSwapMarket"], a.fields["autoSwapSide"] = "APTUSDT", "Buy"
	a.autoSwap.markets.markets = []freeSpotMarket{{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Status: "Trading", Tradable: true}}
	destination := seedAutomaticDestination(t, a, target, "APT", "APT")
	quote.SourceAccountID, quote.SourceAssetID, quote.SourceCoin, quote.Amount = source.ID, "ton-mainnet:USDT", "USDT", a.fields["autoSwapAmount"]
	quote.TargetAccountID, quote.TargetAssetID, quote.TargetCoin = target.ID, destination.AssetID, "APT"
	quote.Symbol, quote.Side, quote.ReturnAddress, quote.WithdrawalNetwork, quote.WithdrawalChain = "APTUSDT", "Buy", target.Address, target.Network, "APT"
	return a, ui, backend, source, target, quote
}

func TestBybitAutomaticDestinationSelectionIsExplicitAndIndependentOfExistingFunding(t *testing.T) {
	a, ui, backend, source, account, _ := automaticCrossNetworkFixture(t)
	r := a.autoSwap.withdrawal
	page := *r.page
	page.FundingState, page.FundingAvailable = "unavailable", ""
	r.page, r.address, r.at = nil, nil, time.Time{}
	delete(a.fields, "autoSwapWithdrawalNetwork")
	delete(a.fields, "autoSwapDestination")
	reads := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		reads++
		if method != "exchangeWithdrawOptions" {
			t.Error("route selection acquired another request", method)
		}
		fields := freeRequestFields(t, body)
		if fields["coin"] != "APT" || fields["sourceAccountId"] != source.ID || fields["coinBased"] != true || fields["existingFunds"] != true {
			t.Error("route lookup changed source/coin", fields)
		}
		return answer(out, page)
	}
	if _, selected := a.automaticSwapDestination(); selected {
		t.Fatal("unselected route became a destination")
	}
	if !a.nextBybitAutomaticWithdrawal() {
		t.Fatal("received coin routes did not load")
	}
	ui.apply(t)
	if reads != 1 || len(a.autoSwap.withdrawal.page.Networks) != 1 {
		t.Fatal("route observation missing")
	}
	if _, selected := a.automaticSwapDestination(); selected {
		t.Fatal("network auto-selected without explicit action")
	}
	network := a.autoSwap.withdrawal.page.Networks[0]
	a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: automaticWithdrawalNetworkKey(network)})
	destination, selected := a.automaticSwapDestination()
	if !selected || destination.AccountID != account.ID || a.fields["autoSwapDestination"] != automaticWithdrawalWalletKey(destination) {
		t.Fatal("unique owned wallet was not resolved from explicitly selected network")
	}
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled {
		t.Fatal("unchecked Bybit eligibility enabled estimate")
	}
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeWithdrawalAddressStatus" {
			t.Error("eligibility check acquired another method", method)
		}
		fields := freeRequestFields(t, body)
		if fields["accountId"] != destination.AccountID || fields["assetId"] != destination.AssetID {
			t.Error("eligibility checked another destination", fields)
		}
		verified := true
		return answer(out, freeWithdrawalAddress{Coin: "APT", Chain: "APT", Address: account.Address, State: "listed", Verified: &verified, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	}
	if !a.nextBybitAutomaticWithdrawal() {
		t.Fatal("selected destination eligibility not checked")
	}
	ui.apply(t)
	if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); estimate.Disabled {
		t.Fatal("zero existing Funding incorrectly blocked the future swap proceeds", viewText(a.exchangePage()))
	}
	if !strings.Contains(viewText(a.exchangePage()), "listed · verified") {
		t.Fatal("Bybit eligibility not displayed")
	}
}

func TestBybitAutomaticTONUSDTBuysAPTIntoSelectedAptosWallet(t *testing.T) {
	a, ui, backend, source, target, quote := automaticCrossNetworkFixture(t)
	backend.handler = func(_ uint64, method string, body, out any) error {
		fields := freeRequestFields(t, body)
		if method != "exchangeAutomaticSwapQuote" || fields["sourceAccountId"] != source.ID || fields["sourceAssetId"] != "ton-mainnet:USDT" || fields["targetAccountId"] != target.ID || fields["targetAssetId"] != "aptos-mainnet:native" || fields["withdrawalChain"] != "APT" || fields["symbol"] != "APTUSDT" || fields["side"] != "Buy" {
			t.Error("cross-network quote changed source, receive coin, or selected route", method, fields)
		}
		return answer(out, quote)
	}
	page := a.exchangePage()
	if estimate, _ := findNode(page, "autoSwapQuote"); estimate.Disabled {
		t.Fatal("eligible Aptos destination was restricted to TON", viewText(page))
	}
	if address, found := findNode(page, "autoSwapReturnAddress"); !found || address.Value != target.Address || address.Text != "Withdrawal address" {
		t.Fatal("selected Aptos address was not displayed", address)
	}
	a.event(webui.Event{ID: "autoSwapQuote"})
	ui.apply(t)
	if !a.automaticSwapQuoteBound(a.autoSwap) || a.autoSwap.result.TargetAccountID == source.ID {
		t.Fatal("cross-network estimate did not bind the selected Aptos wallet")
	}
	for _, key := range []string{"autoSwapWithdrawalNetwork", "autoSwapDestination"} {
		a.autoSwap.result = &quote
		a.fields["freeWithdrawCoin"], a.fields["freeDestination"] = "ETH", "independent-manual-draft"
		a.event(webui.Event{ID: "field/" + key, Value: "another-selection"})
		if a.autoSwap.result != nil || a.fields["freeWithdrawCoin"] != "ETH" || a.fields["freeDestination"] != "independent-manual-draft" {
			t.Fatal("destination edit retained an estimate or changed the manual withdrawal draft", key)
		}
	}
}

func TestBybitAutomaticQNTBuySelectsOwnedEthereumWithdrawal(t *testing.T) {
	a, ui, backend, account, quote := automaticSwapNativeFixture(t)
	a.fields["autoSwapSourceAsset"], a.fields["autoSwapMarket"], a.fields["autoSwapSide"], a.fields["autoSwapAmount"] = evm.USDTAsset, "QNTUSDT", "Buy", "200"
	a.autoSwap.markets.markets = []freeSpotMarket{{Symbol: "QNTUSDT", BaseCoin: "QNT", QuoteCoin: "USDT", Status: "Trading", Tradable: true}}
	destination := seedAutomaticDestination(t, a, account, "QNT", "ETH")
	r := a.autoSwap.withdrawal
	page, address := *r.page, *r.address
	page.Networks[0].ContractAddress = strings.ToLower(evm.QNTContract)
	r.page, r.address, r.at = nil, nil, time.Time{}
	delete(a.fields, "autoSwapWithdrawalNetwork")
	delete(a.fields, "autoSwapDestination")
	quote.Symbol, quote.Side, quote.Amount = "QNTUSDT", "Buy", "200"
	quote.SourceAssetID, quote.SourceCoin = evm.USDTAsset, "USDT"
	quote.TargetAssetID, quote.TargetCoin, quote.TradeFee = evm.QNTAsset, "QNT", "0.1 QNT"
	backend.handler = func(_ uint64, method string, body, out any) error {
		fields := freeRequestFields(t, body)
		switch method {
		case "exchangeWithdrawOptions":
			if fields["coin"] != "QNT" || fields["sourceAccountId"] != account.ID || fields["coinBased"] != true {
				t.Error("route lookup did not request QNT", fields)
			}
			return answer(out, page)
		case "exchangeWithdrawalAddressStatus":
			if fields["assetId"] != evm.QNTAsset || fields["accountId"] != account.ID {
				t.Error("address check used a different QNT wallet", fields)
			}
			return answer(out, address)
		case "exchangeAutomaticSwapQuote":
			if fields["symbol"] != "QNTUSDT" || fields["side"] != "Buy" || fields["sourceAssetId"] != evm.USDTAsset || fields["targetAccountId"] != account.ID || fields["targetAssetId"] != evm.QNTAsset || fields["withdrawalChain"] != "ETH" {
				t.Error("estimate changed the selected QNT route", fields)
			}
			return answer(out, quote)
		default:
			return fmt.Errorf("unexpected QNT workflow request %s", method)
		}
	}
	if !a.nextBybitAutomaticWithdrawal() {
		t.Fatal("QNT route discovery did not start")
	}
	ui.apply(t)
	key := automaticWithdrawalNetworkKey(page.Networks[0])
	network, found := findNode(a.exchangePage(), "field/autoSwapWithdrawalNetwork")
	if !found || len(network.Options) != 1 || network.Options[0].ID != key || network.Options[0].Text != "Ethereum · ETH" {
		t.Fatal("QNT Ethereum network was omitted or disabled", network)
	}
	a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: key})
	if selected, ok := a.automaticSwapDestination(); !ok || selected != destination {
		t.Fatal("QNT did not select the owned Ethereum wallet", selected)
	}
	if !a.nextBybitAutomaticWithdrawal() {
		t.Fatal("QNT address verification did not start")
	}
	ui.apply(t)
	if estimate, found := findNode(a.exchangePage(), "autoSwapQuote"); !found || estimate.Disabled {
		t.Fatal("verified QNT route did not enable the estimate", viewText(a.exchangePage()))
	}
	a.event(webui.Event{ID: "autoSwapQuote"})
	ui.apply(t)
	if !a.automaticSwapQuoteBound(a.autoSwap) {
		t.Fatal("QNT estimate did not remain bound to the chosen Ethereum route")
	}
}

func TestBybitAutomaticExplainsUnregisteredWithdrawalOption(t *testing.T) {
	a, _, _, source, _ := automaticSwapNativeFixture(t)
	a.fields["autoSwapSourceAsset"], a.fields["autoSwapMarket"], a.fields["autoSwapSide"] = evm.USDTAsset, "SLPUSDT", "Buy"
	a.autoSwap.markets.markets = []freeSpotMarket{{Symbol: "SLPUSDT", BaseCoin: "SLP", QuoteCoin: "USDT", Status: "Trading", Tradable: true}}
	r, current := a.automaticSwapWithdrawalState()
	if !current {
		t.Fatal("invalid automatic market fixture")
	}
	network := freeCoinWithdrawNetwork{ID: source.ID + "|ETH|" + withdrawalSLPContract, Chain: "ETH", ChainType: "Ethereum", ContractAddress: withdrawalSLPContract, Network: source.Network, NetworkName: "Ethereum", AccountID: source.ID, Address: source.Address, State: "ready"}
	destination := wizardDestination{AccountID: source.ID, AssetID: source.Network + ":erc20:" + withdrawalSLPContract, Network: source.Network, Coin: "SLP", Address: source.Address, Chain: "ETH", Unregistered: true}
	r.at = time.Now()
	r.page = &freeCoinWithdrawResponse{State: "ready", Networks: []freeCoinWithdrawNetwork{network}, Destinations: []wizardDestination{destination}}
	a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: automaticWithdrawalNetworkKey(network)})
	page := a.exchangePage()
	if estimate, _ := findNode(page, "autoSwapQuote"); !estimate.Disabled || !strings.Contains(viewText(page), "This token is available in Withdraw from Funding.") {
		t.Fatal("standalone withdrawal was not distinguished from an automatic destination", viewText(page))
	}
	if wallet, _ := findNode(page, "field/autoSwapDestination"); len(wallet.Options) != 0 || !wallet.Disabled {
		t.Fatal("unregistered token became an automatic wallet", wallet)
	}
}

func TestBybitAutomaticWithdrawalRequiresExactFreshEligibleDestination(t *testing.T) {
	for _, change := range []string{"unknown", "notListed", "locked24h", "unverified", "verification-missing", "read-error", "foreign-coin", "foreign-chain", "foreign-address", "expired-address", "expired-route", "unavailable-network", "untracked-asset", "foreign-group"} {
		t.Run(change, func(t *testing.T) {
			a, _, _, _, target, quote := automaticCrossNetworkFixture(t)
			r := a.autoSwap.withdrawal
			a.autoSwap.result = &quote
			switch change {
			case "unknown", "notListed", "locked24h":
				r.address.State = change
			case "unverified":
				verified := false
				r.address.Verified = &verified
			case "verification-missing":
				r.address.Verified = nil
			case "read-error":
				r.address.ReadError = "PROVIDER_UNAVAILABLE"
			case "foreign-coin":
				r.address.Coin = "USDT"
			case "foreign-chain":
				r.address.Chain = "TON"
			case "foreign-address":
				r.address.Address = "different-owned-address"
			case "expired-address":
				r.addressAt = time.Now().Add(-time.Minute)
			case "expired-route":
				r.at = time.Now().Add(-time.Minute)
			case "unavailable-network":
				r.page.Networks[0].State = "unavailable"
			case "untracked-asset":
				r.page.Destinations[0].AssetID = "aptos-mainnet:untracked"
			case "foreign-group":
				for i := range a.state.Accounts {
					if a.state.Accounts[i].ID == target.ID {
						a.state.Accounts[i].Index++
					}
				}
			}
			if estimate, _ := findNode(a.exchangePage(), "autoSwapQuote"); !estimate.Disabled || a.automaticSwapQuoteBound(a.autoSwap) {
				t.Fatal("unavailable, unchecked, foreign, or expired destination retained estimate authority", change)
			}
		})
	}
}

func TestBybitAutomaticWithdrawalDropsStaleReadContexts(t *testing.T) {
	for _, kind := range []string{"routes", "address"} {
		for _, change := range []string{"connection", "endpoint", "screen", "generation", "lock", "active-flow", "source", "destination"} {
			t.Run(kind+"/"+change, func(t *testing.T) {
				a, ui, backend, _, _, quote := automaticCrossNetworkFixture(t)
				r := a.autoSwap.withdrawal
				page, address := *r.page, *r.address
				r.address, r.addressAt = nil, time.Time{}
				if kind == "routes" {
					r.page, r.at = nil, time.Time{}
				}
				ready, release := make(chan struct{}), make(chan struct{})
				backend.handler = func(_ uint64, method string, _, out any) error {
					close(ready)
					<-release
					if kind == "routes" {
						return answer(out, page)
					}
					return answer(out, address)
				}
				if !a.nextBybitAutomaticWithdrawal() {
					t.Fatal("withdrawal read did not start")
				}
				waitAutomaticRequest(t, ready)
				switch change {
				case "connection":
					a.exchange = []byte(`{"provider":"bybit","connected":true,"keySuffix":"new-key"}`)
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
				case "source":
					a.fields["autoSwapSourceAsset"] = "ton-mainnet:TON"
				case "destination":
					if kind == "routes" {
						// Route discovery depends on the receive coin, not a draft selection.
						a.fields["autoSwapMarket"] = "ETHUSDT"
					} else {
						a.event(webui.Event{ID: "field/autoSwapDestination", Value: "different-wallet"})
					}
				}
				close(release)
				ui.apply(t)
				if kind == "routes" && r.page != nil || kind == "address" && r.address != nil {
					t.Fatal("stale withdrawal observation applied to another scope", kind, change)
				}
			})
		}
	}
}

func TestBybitAutomaticActiveWithdrawalDestinationRemainsVisibleAndImmutable(t *testing.T) {
	a, _, backend, _, target, quote := automaticCrossNetworkFixture(t)
	quote.State = "WAITING"
	a.autoSwap.result = &quote
	a.autoSwap.withdrawal.at, a.autoSwap.withdrawal.addressAt = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	network, wallet := a.fields["autoSwapWithdrawalNetwork"], a.fields["autoSwapDestination"]
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("active destination acquired a new selection request", method)
		return nil
	}
	a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: "TON"})
	a.event(webui.Event{ID: "field/autoSwapDestination", Value: "another-wallet"})
	page := a.exchangePage()
	if a.fields["autoSwapWithdrawalNetwork"] != network || a.fields["autoSwapDestination"] != wallet || a.nextBybitAutomaticWithdrawal() {
		t.Fatal("active withdrawal destination was edited or reloaded")
	}
	if address, found := findNode(page, "autoSwapReturnAddress"); !found || address.Value != target.Address {
		t.Fatal("active approved address disappeared after observation expiry", address)
	}
	for _, id := range []string{"field/autoSwapWithdrawalNetwork", "field/autoSwapDestination"} {
		if selector, found := findNode(page, id); !found || !selector.Disabled || len(selector.Options) != 1 {
			t.Fatal("active destination selector lost its frozen value", selector)
		}
	}
}

func TestBybitAutomaticWithdrawalDoesNotGuessBetweenOwnedWallets(t *testing.T) {
	a, _, _, _, target, _ := automaticCrossNetworkFixture(t)
	r := a.autoSwap.withdrawal
	second := target
	second.ID, second.Address = "public-second-aptos-profile", "public-second-aptos-address"
	a.state.Accounts = append(a.state.Accounts, second)
	destination, network := r.page.Destinations[0], r.page.Networks[0]
	destination.AccountID, destination.Address = second.ID, second.Address
	network.ID, network.AccountID, network.Address = second.ID+"|APT", second.ID, second.Address
	r.page.Destinations, r.page.Networks = append(r.page.Destinations, destination), append(r.page.Networks, network)
	delete(a.fields, "autoSwapWithdrawalNetwork")
	delete(a.fields, "autoSwapDestination")
	a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: automaticWithdrawalNetworkKey(network)})
	if _, selected := a.automaticSwapDestination(); selected {
		t.Fatal("network selection guessed one of several owned wallets")
	}
	if selector, _ := findNode(a.exchangePage(), "field/autoSwapDestination"); len(selector.Options) != 2 || selector.Disabled {
		t.Fatal("explicit wallet selection did not expose both owned choices", selector)
	}
	a.event(webui.Event{ID: "field/autoSwapDestination", Value: automaticWithdrawalWalletKey(destination)})
	if selected, ok := a.automaticSwapDestination(); !ok || selected.AccountID != second.ID || a.automaticWithdrawalEligible(selected) {
		t.Fatal("chosen wallet was replaced or inherited another address's eligibility", selected)
	}
}

func TestBybitAutomaticWithdrawalRejectsForeignGroupFromRouteRead(t *testing.T) {
	a, ui, backend, _, target, _ := automaticCrossNetworkFixture(t)
	r := a.autoSwap.withdrawal
	page := *r.page
	for i := range a.state.Accounts {
		if a.state.Accounts[i].ID == target.ID {
			a.state.Accounts[i].Index++
		}
	}
	r.page, r.at = nil, time.Time{}
	backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, page) }
	if !a.nextBybitAutomaticWithdrawal() {
		t.Fatal("route check did not start")
	}
	ui.apply(t)
	if r.page != nil || r.reason == "" {
		t.Fatal("foreign-group route observation was accepted")
	}
}

func TestBybitAutomaticUnloadedWithdrawalControlsStayVisibleWithoutInventedDestination(t *testing.T) {
	for _, disconnected := range []bool{false, true} {
		a, _, _, _, _, _ := automaticCrossNetworkFixture(t)
		a.autoSwap.withdrawal.page, a.autoSwap.withdrawal.address = nil, nil
		if disconnected {
			a.exchange = nil
		}
		page := a.exchangePage()
		for _, id := range []string{"field/autoSwapWithdrawalNetwork", "field/autoSwapDestination"} {
			if selector, found := findNode(page, id); !found || !selector.Disabled || len(selector.Options) != 0 {
				t.Fatal("unloaded destination controls disappeared or invented a route", selector)
			}
		}
		if _, found := findNode(page, "autoSwapReturnAddress"); found {
			t.Fatal("unselected destination displayed the source or another invented address")
		}
		a.fields["autoSwapAmount"] = "0.0000001"
		if value, _ := findNode(a.exchangePage(), "field/autoSwapAmount"); value.Error == "" {
			t.Fatal("unloaded route hid TON USDT's six-decimal precision error")
		}
	}
}

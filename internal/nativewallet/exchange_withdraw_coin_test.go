package nativewallet

// These disposable wire fixtures describe public ledger/route observations.
// They never contact an exchange, register a real token or claim funded UI
// execution. Mutations are accepted only after the matching explicit event.
import (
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

const withdrawalSLPContract = "0x1111111111111111111111111111111111111111"

func coinWithdrawalFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account) {
	t.Helper()
	a, ui, backend := transferNativeFixture(t, 5)
	source, _, ok := a.freeSource()
	if !ok || source.Network != "ethereum-mainnet" {
		t.Fatal("withdrawal fixture lacks its real owned Ethereum source")
	}
	return a, ui, backend, source
}

func coinWithdrawalLedger() freeInventoryPage {
	page := nativeInventoryPage("SLP", "USDT", "ZERO")
	page.Rows[0].Funding = freeInventoryPool{State: "observed", WalletBalance: "1549.606"}
	page.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: "0"}
	page.Rows[1].Funding = freeInventoryPool{State: "observed", WalletBalance: "5.0940127"}
	page.Rows[2].Funding = freeInventoryPool{State: "observed", WalletBalance: "0"}
	page.Rows[2].Unified = freeInventoryPool{State: "observed", WalletBalance: "100"}
	return page
}

func coinTrackingRoute(account model.Account) map[string]any {
	return map[string]any{"id": account.ID + "|ETH|" + withdrawalSLPContract, "chain": "ETH", "chainType": "Ethereum", "contractAddress": withdrawalSLPContract, "network": account.Network, "networkName": "Ethereum", "accountId": account.ID, "address": account.Address, "state": "tracking-required", "reason": "Track and verify this exact token contract in the owned wallet before withdrawing.", "trackingRequired": true}
}

func coinUnsupportedRoute() map[string]any {
	return map[string]any{"id": "RON|" + withdrawalSLPContract, "chain": "RON", "chainType": "Ronin", "contractAddress": withdrawalSLPContract, "state": "unsupported", "reason": "This exchange network has no supported owned wallet destination. No alternative network is inferred.", "trackingRequired": false}
}

func coinWithdrawalReply(account model.Account, coin string, networks ...map[string]any) map[string]any {
	return map[string]any{"provider": "bybit", "coin": coin, "observedAt": time.Now().UTC().Format(time.RFC3339Nano), "state": "tracking-required", "fundingState": "ready", "fundingAvailable": "1549.606", "destinations": []wizardDestination{}, "networks": networks}
}

func assertCoinWithdrawalRead(t *testing.T, method string, body any, source model.Account, coin string) {
	t.Helper()
	want := map[string]any{"coin": coin, "sourceAccountId": source.ID, "existingFunds": true, "coinBased": true}
	if method != "exchangeWithdrawOptions" || !reflect.DeepEqual(freeRequestFields(t, body), want) {
		t.Error("coin withdrawal observation acquired unrelated authority", method, body)
	}
}

func observeCoinWithdrawalLedger(t *testing.T, a *App, ui *testFrontend, backend *testBackend) {
	t.Helper()
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		return answer(out, coinWithdrawalLedger())
	}
	if !a.nextFreeInventory() {
		t.Fatal("withdrawal ledger observation did not start")
	}
	ui.apply(t)
}

func TestCoinWithdrawalSelectsUntrackedSLPFromPublishedFundingWithoutImportOrPayment(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	for _, choice := range a.freeOwnedAssets() {
		if choice.asset.Symbol == "SLP" {
			t.Fatal("fixture accidentally registered the untracked withdrawal token")
		}
	}
	reads := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		assertCoinWithdrawalRead(t, method, body, source, "SLP")
		reads++
		return answer(out, coinWithdrawalReply(source, "SLP", coinTrackingRoute(source), coinUnsupportedRoute()))
	}
	button, found := findNode(a.exchangePage(), "freeSelectWithdrawal/SLP")
	if !found || button.Disabled {
		t.Fatal("untracked positive Funding coin is absent or unselectable", button)
	}
	a.event(webui.Event{ID: button.ID})
	if a.fields["freeWithdrawCoin"] != "SLP" || a.fields["freeWithdrawAmount"] != "1549.606" || a.busy || a.background || len(a.freeData().operations) != 0 {
		t.Fatal("coin click lost exact Funding MAX or acquired a mutation", a.fields)
	}
	ui.apply(t)
	page := a.exchangePage()
	networks, found := findNode(page, "field/freeWithdrawalNetwork")
	withdraw, _ := findNode(page, "freeWithdraw")
	if !found || len(networks.Options) != 2 || networks.Value != "" || !withdraw.Disabled || a.fields["freeWithdrawAmount"] != "1549.606" || reads != 1 || len(a.freeData().operations) != 0 {
		t.Fatal("route read hid actual networks, auto-selected a route, overwrote MAX or granted withdrawal", networks, withdraw, a.fields)
	}
	if _, found := findNode(page, "field/freeWithdrawAsset"); found {
		t.Fatal("owned-wallet-only asset selector still hides the selected exchange coin")
	}
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	track, found := findNode(a.exchangePage(), "freeTrackWithdrawalToken")
	withdraw, _ = findNode(a.exchangePage(), "freeWithdraw")
	if !found || track.Disabled || !withdraw.Disabled || reads != 1 || len(ui.queue) != 0 || a.fields["freeWithdrawAmount"] != "1549.606" {
		t.Fatal("network selection imported automatically or failed to offer explicit tracking", track, withdraw)
	}
}

func TestCoinWithdrawalRejectsForgedZeroUnifiedOnlyAndForeignLedgerRows(t *testing.T) {
	for _, change := range []string{"wrong-step", "zero-funding", "missing-coin", "invalid-coin", "foreign-connection", "missing-source", "locked", "recovery", "provider"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, _ := coinWithdrawalFixture(t)
			observeCoinWithdrawalLedger(t, a, ui, backend)
			id := "freeSelectWithdrawal/SLP"
			switch change {
			case "wrong-step":
				a.event(webui.Event{ID: "wizardStep/2"})
			case "zero-funding":
				id = "freeSelectWithdrawal/ZERO"
			case "missing-coin":
				id = "freeSelectWithdrawal/FORGED"
			case "invalid-coin":
				id = "freeSelectWithdrawal/SLP/more"
			case "foreign-connection":
				a.freeData().inventory.connection.KeySuffix = "another-key"
			case "missing-source":
				a.fields["freeAccount"] = "not-owned"
			case "locked":
				a.state.Locked = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			case "provider":
				a.fields["exchangeProvider"] = "kucoin"
			}
			backend.handler = func(_ uint64, method string, _, _ any) error {
				t.Error("forged row acquired backend authority", change, method)
				return fmt.Errorf("unexpected forged withdrawal request")
			}
			a.event(webui.Event{ID: id})
			if a.fields["freeWithdrawCoin"] != "" || a.fields["freeWithdrawAmount"] != "" || len(ui.queue) != 0 || a.busy || len(a.freeData().operations) != 0 {
				t.Fatal("foreign/zero/forged row became a withdrawal draft", change, a.fields)
			}
		})
	}
}

func TestCoinWithdrawalRoninOnlyReportsUnsupportedWithoutEthereumFallback(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	backend.handler = func(_ uint64, method string, body, out any) error {
		assertCoinWithdrawalRead(t, method, body, source, "SLP")
		reply := coinWithdrawalReply(source, "SLP", coinUnsupportedRoute())
		reply["state"] = "unsupported"
		return answer(out, reply)
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	page := a.exchangePage()
	network, found := findNode(page, "field/freeWithdrawalNetwork")
	if !found || len(network.Options) != 1 || !strings.Contains(network.Options[0].Text, "Ronin") || strings.Contains(network.Options[0].Text, "Ethereum") {
		t.Fatal("actual unsupported Ronin route was hidden or substituted", network)
	}
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: "RON|" + withdrawalSLPContract})
	page = a.exchangePage()
	withdraw, _ := findNode(page, "freeWithdraw")
	track, canTrack := findNode(page, "freeTrackWithdrawalToken")
	if !withdraw.Disabled || canTrack && !track.Disabled || a.fields["freeWithdrawAmount"] != "1549.606" || len(ui.queue) != 0 {
		t.Fatal("unsupported Ronin choice fabricated an Ethereum destination/import", withdraw, track)
	}
}

func TestCoinWithdrawalDropsQueuedReadAfterCoinSourceConnectionOrSessionChange(t *testing.T) {
	for _, change := range []string{"coin", "source", "view", "connection", "provider", "session", "cancel", "write"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, source := coinWithdrawalFixture(t)
			observeCoinWithdrawalLedger(t, a, ui, backend)
			backend.handler = func(_ uint64, method string, body, out any) error {
				coin, _ := freeRequestFields(t, body)["coin"].(string)
				assertCoinWithdrawalRead(t, method, body, source, coin)
				return answer(out, coinWithdrawalReply(source, coin, coinTrackingRoute(source)))
			}
			a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
			old := depositPollCallback(t, ui)
			switch change {
			case "coin":
				a.event(webui.Event{ID: "freeSelectWithdrawal/USDT"})
			case "source":
				bitcoin, _ := freeBitcoinSource(t, a)
				a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
			case "view":
				a.event(webui.Event{ID: "wizardStep/2"})
			case "connection":
				var status map[string]any
				_ = json.Unmarshal(a.exchange, &status)
				status["keySuffix"] = "changed"
				a.exchange, _ = json.Marshal(status)
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "session":
				backend.generation.Add(1)
			case "cancel":
				a.stopFreeObservationReads()
			case "write":
				a.invalidateFreeVenueObservations()
			}
			old()
			if change == "coin" {
				if a.fields["freeWithdrawCoin"] != "USDT" || a.fields["freeWithdrawAmount"] != "5.0940127" {
					t.Fatal("old SLP observation replaced newly selected USDT", a.fields)
				}
				ui.apply(t)
			}
			if change != "coin" && a.wizard != nil && a.wizard.viewStep == 5 && a.active == "exchange" {
				withdraw, shown := findNode(a.exchangePage(), "freeWithdraw")
				if shown && !withdraw.Disabled {
					t.Fatal("stale coin response granted a withdrawal action", change)
				}
			}
			if a.fields["freeWithdrawalNetwork"] != "" || len(a.freeData().operations) != 0 {
				t.Fatal("stale response selected a network or registered an economic action", change)
			}
		})
	}
}

func TestCoinWithdrawalExplicitTrackingCancelKeepsExactUnregisteredDraft(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	imports := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "exchangeWithdrawOptions":
			assertCoinWithdrawalRead(t, method, body, source, "SLP")
			return answer(out, coinWithdrawalReply(source, "SLP", coinTrackingRoute(source)))
		case "importToken":
			imports++
			want := map[string]any{"accountId": source.ID, "contract": withdrawalSLPContract}
			if !reflect.DeepEqual(freeRequestFields(t, body), want) {
				t.Error("tracking supplied asset metadata/another identity", body)
			}
			return ipc.NewRequestError("REQUEST_DENIED")
		default:
			t.Error("tracking cancellation acquired unrelated authority", method)
			return errors.New("unexpected tracking request")
		}
	}
	before := viewText(a.networks)
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	if imports != 0 {
		t.Fatal("selecting an untracked route automatically registered it")
	}
	a.event(webui.Event{ID: "freeTrackWithdrawalToken"})
	ui.apply(t)
	if imports != 1 || before != viewText(a.networks) || a.fields["freeWithdrawAmount"] != "1549.606" || a.fields["freeWithdrawCoin"] != "SLP" || len(a.freeData().operations) != 0 || a.busy {
		t.Fatal("cancelled explicit tracking changed token policy, draft or funds", imports, a.fields)
	}
}

func registerWithdrawalSLPFixture(a *App, source model.Account) model.Asset {
	asset := model.Asset{ID: source.Network + ":erc20:" + withdrawalSLPContract, Symbol: "SLP", Contract: withdrawalSLPContract, Decimals: 18}
	for i := range a.networks {
		if a.networks[i].ID == source.Network {
			a.networks[i].Assets = append(append([]model.Asset(nil), a.networks[i].Assets...), asset)
		}
	}
	return asset
}

func readyCoinWithdrawalReply(source model.Account, asset model.Asset) map[string]any {
	response := coinWithdrawalReply(source, "SLP", coinTrackingRoute(source))
	route := response["networks"].([]map[string]any)[0]
	route["state"], route["trackingRequired"], route["reason"] = "ready", false, ""
	response["state"] = "ready"
	response["destinations"] = []wizardDestination{{AccountID: source.ID, AssetID: asset.ID, Coin: asset.Symbol, Network: source.Network, NetworkName: "Ethereum", Address: source.Address, Chain: "ETH", Minimum: "1", Fee: "0.1", PercentageFee: "0", Precision: "8", Index: source.GroupIndex()}}
	return response
}

func readyRegisteredWithdrawalReply(destination wizardDestination, contract, available string) map[string]any {
	route := map[string]any{"id": destination.AccountID + "|" + destination.Chain + "|" + contract, "chain": destination.Chain, "chainType": destination.NetworkName, "contractAddress": contract, "network": destination.Network, "networkName": destination.NetworkName, "accountId": destination.AccountID, "address": destination.Address, "state": "ready", "reason": "", "trackingRequired": false}
	response := coinWithdrawalReply(model.Account{}, destination.Coin, route)
	response["state"], response["fundingAvailable"], response["destinations"] = "ready", available, []wizardDestination{destination}
	return response
}

func TestCoinWithdrawalReadyRegisteredRouteRequiresExplicitChoiceAndExactFundingOnlyAction(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	asset := registerWithdrawalSLPFixture(a, source)
	reads, withdrawals := 0, 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "exchangeWithdrawOptions":
			assertCoinWithdrawalRead(t, method, body, source, "SLP")
			reads++
			return answer(out, readyCoinWithdrawalReply(source, asset))
		case "exchangeWithdraw":
			withdrawals++
			want := map[string]any{"provider": "bybit", "accountId": source.ID, "assetId": asset.ID, "amount": "5.125", "existingFunds": true, "fundingOnly": true}
			if !reflect.DeepEqual(freeRequestFields(t, body), want) {
				t.Error("withdrawal changed exact registered destination or added public address/coin authority", body)
			}
			return answer(out, wizardResult{ID: strings.Repeat("a", 32), Kind: "withdraw", State: "SUBMITTED"})
		case "exchangeWizardLoad":
			return answer(out, map[string]any{"operations": []any{}})
		default:
			t.Error("registered coin selection implicitly imported or moved funds", method)
			return errors.New("unexpected registered withdrawal authority")
		}
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	withdraw, _ := findNode(a.exchangePage(), "freeWithdraw")
	if !withdraw.Disabled || a.fields["freeWithdrawalNetwork"] != "" || a.fields["freeWithdrawAmount"] != "1549.606" || withdrawals != 0 {
		t.Fatal("ready response automatically chose a withdrawal destination or altered MAX", withdraw, a.fields)
	}
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	a.event(webui.Event{ID: "field/freeWithdrawAmount", Value: "5.125"})
	withdraw, _ = findNode(a.exchangePage(), "freeWithdraw")
	if withdraw.Disabled || withdrawals != 0 || reads != 1 {
		t.Fatal("real registered destination remained blocked or selection sent funds", withdraw)
	}
	a.event(webui.Event{ID: "freeWithdraw"})
	ui.apply(t)
	if withdrawals != 1 || len(a.freeData().operations) != 1 || a.freeData().operations[0].ID != strings.Repeat("a", 32) || a.busy {
		t.Fatal("explicit withdrawal lost its single original identity", withdrawals, a.freeData().operations)
	}
}

func TestCoinWithdrawalUnregisteredERC20UsesExactOwnedRouteAndRequestsNoImport(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	asset := model.Asset{ID: source.Network + ":erc20:" + withdrawalSLPContract, Symbol: "SLP"}
	response := readyCoinWithdrawalReply(source, asset)
	response["destinations"].([]wizardDestination)[0].Unregistered = true
	withdrawals, addressReads := 0, 0
	before := viewText(a.networks)
	backend.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "exchangeWithdrawOptions":
			assertCoinWithdrawalRead(t, method, body, source, "SLP")
			return answer(out, response)
		case "exchangeWithdrawals":
			return answer(out, freeWithdrawalHistory{})
		case "exchangeWithdrawalAddressStatus":
			addressReads++
			want := map[string]any{"accountId": source.ID, "assetId": asset.ID, "coin": "SLP"}
			if !reflect.DeepEqual(freeRequestFields(t, body), want) {
				t.Error("address check used another unregistered token route", body)
			}
			return answer(out, freeWithdrawalAddress{Coin: "SLP", Chain: "ETH", Address: source.Address, State: "listed"})
		case "exchangeWithdraw":
			withdrawals++
			want := map[string]any{"provider": "bybit", "accountId": source.ID, "assetId": asset.ID, "coin": "SLP", "amount": "5.125", "existingFunds": true, "fundingOnly": true}
			if !reflect.DeepEqual(freeRequestFields(t, body), want) {
				t.Error("unregistered token withdrawal changed the selected route or widened Funding authority", body)
			}
			return answer(out, wizardResult{ID: strings.Repeat("a", 32), Kind: "withdraw", State: "SUBMITTED"})
		case "exchangeWizardLoad":
			return answer(out, map[string]any{"operations": []any{}})
		default:
			t.Error("unregistered withdrawal acquired unrelated authority", method)
			return errors.New("unexpected withdrawal action")
		}
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	withdraw, _ := findNode(a.exchangePage(), "freeWithdraw")
	if !withdraw.Disabled || a.fields["freeWithdrawalNetwork"] != "" || withdrawals != 0 {
		t.Fatal("unregistered destination was selected or used before explicit choice")
	}
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	a.event(webui.Event{ID: "field/freeWithdrawAmount", Value: "5.125"})
	if !a.nextFreeWithdrawalRefresh(true) {
		t.Fatal("exact address check did not start")
	}
	ui.apply(t)
	page := a.exchangePage()
	withdraw, _ = findNode(page, "freeWithdraw")
	contract, shown := findNode(page, "freeWithdrawalTokenContract")
	_, tracking := findNode(page, "freeTrackWithdrawalToken")
	if withdraw.Disabled || !shown || contract.Value != withdrawalSLPContract || tracking || addressReads != 1 || withdrawals != 0 {
		t.Fatal("verified unregistered route did not expose exact contract and withdrawal action", withdraw, contract, addressReads)
	}
	a.event(webui.Event{ID: "freeWithdraw"})
	ui.apply(t)
	if withdrawals != 1 || len(a.freeData().operations) != 1 || before != viewText(a.networks) {
		t.Fatal("withdrawal did not preserve the untouched wallet registry and one original request", withdrawals, a.freeData().operations)
	}
}

func TestCoinWithdrawalUnregisteredERC20RejectsChangedIdentity(t *testing.T) {
	for _, change := range []string{"contract", "chain", "address", "coin", "group", "registered"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, source := coinWithdrawalFixture(t)
			observeCoinWithdrawalLedger(t, a, ui, backend)
			asset := model.Asset{ID: source.Network + ":erc20:" + withdrawalSLPContract, Symbol: "SLP"}
			response := readyCoinWithdrawalReply(source, asset)
			destination := &response["destinations"].([]wizardDestination)[0]
			destination.Unregistered = true
			route := response["networks"].([]map[string]any)[0]
			switch change {
			case "contract":
				route["contractAddress"] = "0x2222222222222222222222222222222222222222"
			case "chain":
				route["chain"], destination.Chain = "RON", "RON"
			case "address":
				route["address"], destination.Address = "not-owned", "not-owned"
			case "coin":
				destination.Coin = "OTHER"
			case "group":
				destination.Index++
			case "registered":
				registerWithdrawalSLPFixture(a, source)
			}
			backend.handler = func(_ uint64, method string, body, out any) error {
				assertCoinWithdrawalRead(t, method, body, source, "SLP")
				return answer(out, response)
			}
			a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
			ui.apply(t)
			a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: fmt.Sprint(route["id"])})
			withdraw, _ := findNode(a.exchangePage(), "freeWithdraw")
			if !withdraw.Disabled || a.fields["freeDestination"] != "" {
				t.Fatal("unregistered route acquired withdrawal eligibility after its identity changed", change, withdraw)
			}
		})
	}
}

func TestCoinWithdrawalReadyResponseCannotRebindOwnedContractOrFundingAuthority(t *testing.T) {
	for _, change := range []string{"foreign-group", "foreign-address", "native-asset", "wrong-contract", "wrong-chain", "wrong-network", "wrong-coin", "zero-funding", "unknown-funding", "expired"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, source := coinWithdrawalFixture(t)
			observeCoinWithdrawalLedger(t, a, ui, backend)
			asset := registerWithdrawalSLPFixture(a, source)
			response := readyCoinWithdrawalReply(source, asset)
			destinations := response["destinations"].([]wizardDestination)
			route := response["networks"].([]map[string]any)[0]
			switch change {
			case "foreign-group":
				foreign := source
				foreign.ID, foreign.Index, foreign.Address = "other-owned-account", 1, "other-owned-address"
				a.state.Accounts = append(a.state.Accounts, foreign)
				destinations[0].AccountID, destinations[0].Address, destinations[0].Index = foreign.ID, foreign.Address, foreign.GroupIndex()
				route["accountId"], route["address"], route["id"] = foreign.ID, foreign.Address, foreign.ID+"|ETH|"+withdrawalSLPContract
			case "foreign-address":
				destinations[0].Address, route["address"] = "not-owned-address", "not-owned-address"
			case "native-asset":
				destinations[0].AssetID = source.Network + ":native"
			case "wrong-contract":
				route["contractAddress"] = "0x2222222222222222222222222222222222222222"
			case "wrong-chain":
				route["chain"] = "RON"
			case "wrong-network":
				route["network"] = "base-mainnet"
			case "wrong-coin":
				response["coin"] = "USDT"
			case "zero-funding":
				response["fundingAvailable"] = "0"
			case "unknown-funding":
				response["fundingState"] = "unavailable"
				delete(response, "fundingAvailable")
			case "expired":
				response["observedAt"] = time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano)
			}
			backend.handler = func(_ uint64, method string, body, out any) error {
				assertCoinWithdrawalRead(t, method, body, source, "SLP")
				return answer(out, response)
			}
			a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
			ui.apply(t)
			a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: fmt.Sprint(route["id"])})
			withdraw, _ := findNode(a.exchangePage(), "freeWithdraw")
			if !withdraw.Disabled || a.fields["freeWithdrawAmount"] != "1549.606" || len(a.freeData().operations) != 0 || a.busy {
				t.Fatal("unverified coin response authorized a different wallet/contract or unknown funds", change, withdraw, a.fields)
			}
		})
	}
}

func TestCoinWithdrawalIncompleteNetworkDiagnosticPreservesOtherValidatedRoutes(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	backend.handler = func(_ uint64, method string, body, out any) error {
		assertCoinWithdrawalRead(t, method, body, source, "SLP")
		incomplete := map[string]any{"id": "unidentified-0", "state": "unavailable", "reason": "The exchange returned an incomplete network identity.", "trackingRequired": false}
		return answer(out, coinWithdrawalReply(source, "SLP", coinTrackingRoute(source), incomplete))
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	networks, found := findNode(a.exchangePage(), "field/freeWithdrawalNetwork")
	if !found || len(networks.Options) != 2 || len(a.errorQueue) != 0 || a.fields["freeWithdrawAmount"] != "1549.606" {
		t.Fatal("one incomplete diagnostic discarded another supported route or erased the draft", networks, a.fields)
	}
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	track, found := findNode(a.exchangePage(), "freeTrackWithdrawalToken")
	if !found || track.Disabled || len(ui.queue) != 0 {
		t.Fatal("incomplete independent metadata disabled valid explicit token tracking", track)
	}
}

func TestCoinWithdrawalExplicitTrackingRefreshesCanonicalPolicyBeforeReadyDestination(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	asset := model.Asset{ID: source.Network + ":erc20:" + withdrawalSLPContract, Symbol: "SLP", Contract: withdrawalSLPContract, Decimals: 18}
	networks := append([]model.Network(nil), a.networks...)
	for i := range networks {
		if networks[i].ID == source.Network {
			networks[i].Assets = append(append([]model.Asset(nil), networks[i].Assets...), asset)
		}
	}
	state := a.state
	tracked := false
	var calls []string
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method == "marketPrices" {
			// A normal imported-token snapshot refresh also refreshes public
			// valuation; this observation carries no withdrawal authority.
			return ipc.NewRequestError("PROVIDER_UNAVAILABLE")
		}
		calls = append(calls, method)
		switch method {
		case "exchangeWithdrawOptions":
			assertCoinWithdrawalRead(t, method, body, source, "SLP")
			if tracked {
				return answer(out, readyCoinWithdrawalReply(source, asset))
			}
			return answer(out, coinWithdrawalReply(source, "SLP", coinTrackingRoute(source)))
		case "importToken":
			want := map[string]any{"accountId": source.ID, "contract": withdrawalSLPContract}
			if !reflect.DeepEqual(freeRequestFields(t, body), want) {
				t.Error("explicit tracking supplied another policy identity or metadata", body)
			}
			return answer(out, state)
		case "accounts":
			return answer(out, state)
		case "networks":
			tracked = true
			return answer(out, networks)
		default:
			t.Error("tracking refresh acquired payment/transfer authority", method)
			return errors.New("unexpected tracking lifecycle authority")
		}
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|" + withdrawalSLPContract})
	a.event(webui.Event{ID: "freeTrackWithdrawalToken"})
	ui.apply(t)
	for a.marketPricesLoading {
		ui.apply(t)
	}
	if !reflect.DeepEqual(calls, []string{"exchangeWithdrawOptions", "importToken", "accounts", "networks"}) || a.fields["freeWithdrawCoin"] != "SLP" || a.fields["freeWithdrawAmount"] != "1549.606" {
		t.Fatal("tracking skipped canonical policy refresh or lost its selected coin/amount", calls, a.fields)
	}
	withdraw, _ := findNode(a.exchangePage(), "freeWithdraw")
	if !withdraw.Disabled {
		t.Fatal("registration alone authorized a stale exchange withdrawal route")
	}
	a.event(webui.Event{ID: "freeRefreshWithdraw"})
	ui.apply(t)
	withdraw, _ = findNode(a.exchangePage(), "freeWithdraw")
	if withdraw.Disabled || len(a.freeData().operations) != 0 || a.fields["freeWithdrawAmount"] != "1549.606" || a.fields["freeDestination"] != source.ID+"|"+asset.ID {
		t.Fatal("fresh exact-contract route after approved registration stayed unusable or moved funds", withdraw, a.fields)
	}
}

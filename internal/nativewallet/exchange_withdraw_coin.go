package nativewallet

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

type freeCoinWithdrawNetwork struct {
	ID, Chain, ChainType, ContractAddress, Network, NetworkName, AccountID, Address, State, Reason string
	TrackingRequired                                                                               bool
}

type freeCoinWithdrawResponse struct {
	Provider, Coin, ObservedAt, State, FundingState, FundingAvailable, FundingError string
	Destinations                                                                    []wizardDestination
	Networks                                                                        []freeCoinWithdrawNetwork
}

type freeCoinWithdrawal struct {
	coin                        string
	source                      model.Account
	connection                  freeTrackingConnection
	page                        *freeCoinWithdrawResponse
	loading                     bool
	reason                      string
	at                          time.Time
	serial, generation, version uint64
	ctx                         context.Context
}

func (a *App) freeCoinWithdrawalSource() (model.Account, bool) {
	a.ensureFreeSource()
	return a.account(a.fields["freeAccount"])
}

func (a *App) freeCoinWithdrawalCurrent() bool {
	r := a.freeData().coinWithdrawal
	if r == nil || r.coin != a.fields["freeWithdrawCoin"] || r.generation != a.core.Generation() {
		return false
	}
	source, owned := a.freeCoinWithdrawalSource()
	connection, _, valid := a.freeTrackingStatus()
	return owned && reflect.DeepEqual(source, r.source) && valid && connection.Connected && connection.Provider == "bybit" && connection == r.connection && a.selectedExchangeProvider().ID == "bybit"
}

func (a *App) freeCoinWithdrawalPageCurrent() bool {
	r := a.freeData().coinWithdrawal
	return a.freeCoinWithdrawalCurrent() && r.page != nil && r.reason == "" && r.version == a.freeData().transferVersion && time.Since(r.at) >= 0 && time.Since(r.at) < time.Minute
}

func (a *App) nextFreeCoinWithdrawalRead() bool {
	if a.wizard == nil || a.wizard.viewStep != 5 || !a.freeCoinWithdrawalCurrent() {
		return false
	}
	r := a.freeData().coinWithdrawal
	if r.loading {
		return false
	}
	if !r.at.IsZero() && r.version == a.freeData().transferVersion && time.Since(r.at) < 30*time.Second {
		return false
	}
	return a.startFreeCoinWithdrawalRead(false)
}

func (a *App) startFreeCoinWithdrawalRead(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 5 || !a.freeCoinWithdrawalCurrent() {
		return false
	}
	u := a.freeData()
	r := u.coinWithdrawal
	if r.loading {
		return false
	}
	r.serial++
	r.loading, r.reason = true, ""
	serial, epoch, generation, version := r.serial, a.epoch, a.core.Generation(), u.transferVersion
	ctx, cancel := a.freeReadContext("withdrawCoin")
	r.ctx = ctx
	a.render()
	go func() {
		var out freeCoinWithdrawResponse
		err := a.callExchangeRead(ctx, generation, "exchangeWithdrawOptions", map[string]any{"coin": r.coin, "sourceAccountId": r.source.ID, "existingFunds": true, "coinBased": true}, &out)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.loading = false
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.coinWithdrawal != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			if ctx.Err() != nil || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard.viewStep != 5 || version != u.transferVersion || !a.freeCoinWithdrawalCurrent() {
				return
			}
			if err == nil && !validFreeCoinWithdrawal(out, r.coin) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			r.at, r.version, r.page, u.destinations = time.Now(), version, nil, nil
			if err != nil {
				r.reason = safeError(err)
				if user {
					a.reportError("Reading owned withdrawal routes", err)
				}
			} else {
				r.page = &out
				for _, destination := range out.Destinations {
					if a.freeDestinationAllowed(destination) {
						u.destinations = append(u.destinations, destination)
					}
				}
				a.syncFreeCoinWithdrawalDestination()
				if out.FundingState != "ready" {
					code := out.FundingError
					if code == "" {
						code = "EXCHANGE_READ_BALANCE__PROVIDER_UNAVAILABLE"
					}
					failure := ipc.NewRequestError(code)
					if user {
						a.reportError("Reading Funding withdrawal balance", failure)
					} else {
						a.notice("Withdrawal balance unavailable. " + safeError(failure))
					}
				}
			}
			a.render()
		})
	}()
	return true
}

func validFreeCoinWithdrawal(page freeCoinWithdrawResponse, coin string) bool {
	at, err := time.Parse(time.RFC3339Nano, page.ObservedAt)
	if page.Provider != "bybit" || page.Coin != coin || err != nil || time.Since(at) < -5*time.Second || time.Since(at) >= 2*time.Minute || len(page.Networks) > 512 || len(page.Destinations) > 512 {
		return false
	}
	switch page.State {
	case "ready", "tracking-required", "unsupported", "unavailable":
	default:
		return false
	}
	if page.FundingState == "ready" {
		value, bad := exchangeInputAtomic(page.FundingAvailable)
		if bad != nil || value.Sign() < 0 {
			return false
		}
	} else if page.FundingState != "unavailable" {
		return false
	}
	seen := map[string]bool{}
	for _, network := range page.Networks {
		if network.ID == "" || len(network.ID) > 1024 || seen[network.ID] || network.Chain == "" && network.State != "unavailable" {
			return false
		}
		seen[network.ID] = true
		switch network.State {
		case "ready", "tracking-required", "unsupported", "unavailable":
		default:
			return false
		}
		if network.TrackingRequired != (network.State == "tracking-required") {
			return false
		}
	}
	return true
}

func (a *App) freeCoinWithdrawalNetwork() (freeCoinWithdrawNetwork, bool) {
	if !a.freeCoinWithdrawalPageCurrent() {
		return freeCoinWithdrawNetwork{}, false
	}
	for _, network := range a.freeData().coinWithdrawal.page.Networks {
		if network.ID == a.fields["freeWithdrawalNetwork"] {
			return network, true
		}
	}
	return freeCoinWithdrawNetwork{}, false
}

func (a *App) freeCoinNetworkOwned(network freeCoinWithdrawNetwork) bool {
	account, owned := a.account(network.AccountID)
	source, sourceOK := a.freeCoinWithdrawalSource()
	return owned && sourceOK && !account.Hidden && !source.Hidden && account.GroupIndex() == source.GroupIndex() && account.Network == network.Network && account.Address == network.Address
}

func (a *App) freeCoinDestinationMatches(network freeCoinWithdrawNetwork, destination wizardDestination) bool {
	if network.State != "ready" || !a.freeCoinNetworkOwned(network) || destination.AccountID != network.AccountID || destination.Network != network.Network || destination.Address != network.Address || destination.Chain != network.Chain || destination.Coin != a.fields["freeWithdrawCoin"] {
		return false
	}
	account, _ := a.account(destination.AccountID)
	definition := a.network(account.Network)
	if destination.Unregistered {
		chain := bybit.Chain{Chain: network.Chain, ChainType: network.ChainType, ContractAddress: network.ContractAddress}
		if definition.Family != "evm" || definition.Testnet || destination.Index != account.GroupIndex() || !exchange.ERC20ReceivingNetwork(account, chain) || destination.AssetID != account.Network+":erc20:"+common.HexToAddress(chain.ContractAddress).Hex() {
			return false
		}
		for _, asset := range definition.Assets {
			if asset.ID == destination.AssetID || exchange.ContractMatches(account.Network, asset.Contract, chain.ContractAddress) {
				return false
			}
		}
		return true
	}
	for _, asset := range definition.Assets {
		if asset.ID == destination.AssetID && exchange.LedgerAsset(asset).Symbol == destination.Coin {
			if !exchangeAssetAllowed(account, asset) && (account.Family != "evm" || asset.Contract == "") {
				return false
			}
			if asset.Contract == "" || network.ContractAddress == "" {
				return asset.Contract == "" && network.ContractAddress == ""
			}
			return exchange.ContractMatches(account.Network, asset.Contract, network.ContractAddress)
		}
	}
	return false
}

func (a *App) syncFreeCoinWithdrawalDestination() {
	delete(a.fields, "freeDestination")
	network, selected := a.freeCoinWithdrawalNetwork()
	if !selected {
		return
	}
	for _, destination := range a.freeData().destinations {
		if a.freeCoinDestinationMatches(network, destination) {
			a.fields["freeDestination"] = destination.AccountID + "|" + destination.AssetID
			a.fields["freeWithdrawAsset"] = a.fields["freeDestination"]
			return
		}
	}
}

func (a *App) freeCoinWithdrawalField(key string) bool {
	if key != "freeWithdrawalNetwork" {
		return false
	}
	a.exchangeRevision++
	a.syncFreeCoinWithdrawalDestination()
	a.render()
	return true
}

func (a *App) freeCoinWithdrawalAction(id string) bool {
	if strings.HasPrefix(id, "freeSelectWithdrawal/") {
		coin := strings.TrimPrefix(id, "freeSelectWithdrawal/")
		if !freeTransferCoin(coin) || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 5 || a.selectedExchangeProvider().ID != "bybit" {
			return true
		}
		asset, exists := a.freeInventoryAsset(coin)
		source, owned := a.freeCoinWithdrawalSource()
		connection, _, valid := a.freeTrackingStatus()
		if !exists || !inventoryPoolPositive(asset.Funding) || !owned || !valid || !connection.Connected {
			return true
		}
		if cancel := a.freeData().readCancels["withdrawCoin"]; cancel != nil {
			cancel()
		}
		a.freeData().coinWithdrawal = &freeCoinWithdrawal{coin: coin, source: source, connection: connection, generation: a.core.Generation(), version: a.freeData().transferVersion}
		a.freeData().destinations = nil
		a.fields["freeWithdrawCoin"], a.fields["freeWithdrawAmount"] = coin, asset.Funding.WalletBalance
		delete(a.fields, "freeDestination")
		delete(a.fields, "freeWithdrawalNetwork")
		delete(a.fields, "freeWithdrawAsset")
		a.exchangeRevision++
		a.stopBalanceRefresh(true)
		a.startFreeCoinWithdrawalRead(true)
		a.render()
		return true
	}
	if id == "freeRefreshWithdraw" && a.fields["freeWithdrawCoin"] != "" {
		a.startFreeCoinWithdrawalRead(true)
		return true
	}
	if id == "freeTrackWithdrawalToken" {
		if a.busy || a.closed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 5 || a.state.Locked || !a.state.RecoveryConfirmed {
			return true
		}
		network, exists := a.freeCoinWithdrawalNetwork()
		account, owned := a.account(network.AccountID)
		if !exists || !owned || account.Family != "evm" || network.State != "tracking-required" || !network.TrackingRequired || network.ContractAddress == "" || !a.freeCoinNetworkOwned(network) {
			return true
		}
		r := a.freeData().coinWithdrawal
		r.page, r.at = nil, time.Time{}
		a.freeData().destinations = nil
		a.mutation("importToken", map[string]string{"accountId": network.AccountID, "contract": network.ContractAddress})
		return true
	}
	if id != "freeWithdraw" {
		return false
	}
	if a.fields["freeWithdrawCoin"] == "" {
		a.errorText("Withdraw from Bybit", "Select an asset in the balances table and choose its withdrawal network.")
		return true
	}
	if a.busy || a.closed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 5 || a.state.Locked || !a.state.RecoveryConfirmed {
		return true
	}
	destination, valid := a.freeDestination()
	network, selected := a.freeCoinWithdrawalNetwork()
	value := a.fields["freeWithdrawAmount"]
	precision, err := strconv.ParseUint(destination.Precision, 10, 8)
	if !valid || !selected || !a.freeCoinDestinationMatches(network, destination) || err != nil || precision > 36 || !wizardPositive(value, uint8(precision)) || !exchangeInputAtLeast(value, destination.Minimum) || !exchangeInputAtLeast(a.freeWithdrawalAvailable(destination.Coin), value) || a.freeWithdrawalBlocked(destination) {
		a.errorText("Withdraw from Bybit", "Select a verified owned withdrawal network and enter an affordable amount within its limits.")
		return true
	}
	a.freeWork("Preparing withdrawal to owned wallet", true, func(g uint64) (freeExchangeUpdate, error) {
		var result wizardResult
		request := map[string]any{"provider": "bybit", "accountId": destination.AccountID, "assetId": destination.AssetID, "amount": value, "existingFunds": true, "fundingOnly": true}
		if destination.Unregistered {
			request["coin"] = destination.Coin
		}
		err := a.callAt(g, "exchangeWithdraw", request, &result)
		if err == nil && (result.ID == "" || result.Kind != "withdraw") {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		update := freeExchangeUpdate{}
		if result.ID != "" {
			update.result = &freeExchangeOperation{Stage: 5, AccountID: destination.AccountID, AssetID: destination.AssetID, wizardResult: result}
		}
		return update, err
	})
	return true
}

func (a *App) freeCoinWithdrawalPage(disabled bool) []webui.Node {
	selected := a.freeCoinWithdrawalCurrent()
	selection := node("label", "freeWithdrawCoinSelection", "", "")
	if selected {
		selection.Text = "Selected asset: " + a.fields["freeWithdrawCoin"]
	}
	nodes := []webui.Node{heading("5. Withdraw to wallet"), selection}
	nodes = append(nodes, a.freeInventoryNodes(5, disabled)...)
	nodes = append(nodes, a.button("freeRefreshWithdraw", "Refresh withdrawal networks and balances", disabled || !selected))
	options := []webui.Option{}
	if selected && a.freeCoinWithdrawalPageCurrent() {
		for _, network := range a.freeData().coinWithdrawal.page.Networks {
			name := network.NetworkName
			if name == "" {
				name = network.ChainType
			}
			if name == "" {
				name = network.Chain
			}
			if name == "" {
				name = "Unidentified network"
			}
			if network.State != "ready" {
				name += " · " + network.State
			}
			options = append(options, webui.Option{ID: network.ID, Text: name})
		}
	}
	nodes = append(nodes, a.combo("freeWithdrawalNetwork", "Withdrawal network / wallet", options))
	network, networkSelected := a.freeCoinWithdrawalNetwork()
	if networkSelected && network.State != "ready" {
		nodes = append(nodes, label(network.Reason))
	}
	if networkSelected && network.TrackingRequired {
		nodes = append(nodes, a.button("freeTrackWithdrawalToken", "Enable token in wallet", disabled || !a.freeCoinNetworkOwned(network)))
	}
	destination, destinationOK := a.freeDestination()
	if destinationOK && networkSelected && a.freeCoinDestinationMatches(network, destination) {
		nodes = append(nodes, row(node("address", "", "Owned receiving address", destination.Address), node("button", "copyReceive/exchange-free-withdrawal", "Copy address", destination.Address)), label("Withdrawal fee: "+destination.Fee+" "+destination.Coin+" · Percentage fee: "+destination.PercentageFee+" · Minimum: "+destination.Minimum+" · Decimals: "+destination.Precision))
		if destination.Unregistered {
			nodes = append(nodes, node("address", "freeWithdrawalTokenContract", "Token contract", network.ContractAddress))
		}
		nodes = append(nodes, a.freeWithdrawalAddressNodes(destination)...)
	}
	coin := a.fields["freeWithdrawCoin"]
	title := "Total withdrawal debit"
	if selected {
		title += " (" + coin + ")"
	}
	input := a.entry("freeWithdrawAmount", title)
	input.InputMode = "decimal"
	available := a.freeWithdrawalAvailable(coin)
	if available != "" {
		nodes = append(nodes, label("Funding available: "+available+" "+coin))
	}
	precision, err := strconv.ParseUint(destination.Precision, 10, 8)
	valid := destinationOK && networkSelected && a.freeCoinDestinationMatches(network, destination) && err == nil && precision <= 36 && wizardPositive(input.Value, uint8(precision)) && exchangeInputAtLeast(input.Value, destination.Minimum) && exchangeInputAtLeast(available, input.Value)
	if input.Value != "" && destinationOK && !valid {
		input.Error = "Use the selected network's minimum and precision, within the verified Funding balance."
	}
	controls := row(input, a.button("freeWithdraw", "Withdraw", disabled || !valid || a.freeWithdrawalBlocked(destination)))
	controls.ID = "freeWithdrawalAmountRow"
	return append(nodes, controls)
}

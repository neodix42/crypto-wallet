package walletcore

import (
	"context"
	"errors"
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

type exchangeCoinWithdrawNetwork struct {
	ID               string `json:"id"`
	Chain            string `json:"chain"`
	ChainType        string `json:"chainType"`
	ContractAddress  string `json:"contractAddress"`
	Network          string `json:"network,omitempty"`
	NetworkName      string `json:"networkName,omitempty"`
	AccountID        string `json:"accountId,omitempty"`
	Address          string `json:"address,omitempty"`
	State            string `json:"state"`
	Reason           string `json:"reason"`
	TrackingRequired bool   `json:"trackingRequired"`
}

type exchangeCoinWithdrawOptions struct {
	Provider         string                        `json:"provider"`
	Coin             string                        `json:"coin"`
	ObservedAt       string                        `json:"observedAt"`
	State            string                        `json:"state"`
	FundingState     string                        `json:"fundingState"`
	FundingAvailable string                        `json:"fundingAvailable,omitempty"`
	FundingError     string                        `json:"fundingError,omitempty"`
	Destinations     []exchangeWithdrawalChoice    `json:"destinations"`
	Networks         []exchangeCoinWithdrawNetwork `json:"networks"`
}

// Coin selection describes the exchange's actual routes even if the wallet
// has not registered that coin. Reads never import a policy, approve or submit.
func (c *core) exchangeCoinWithdrawalChoicesAt(epoch uint64, ctx context.Context, client exchangeAPI, status exchangePrivateStatus, name string, group uint32) (exchangeCoinWithdrawOptions, error) {
	out := exchangeCoinWithdrawOptions{Provider: "bybit", Coin: name, State: "unsupported", FundingState: "unavailable", Destinations: []exchangeWithdrawalChoice{}, Networks: []exchangeCoinWithdrawNetwork{}}
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	if !bybit.ValidCoin(name) {
		return out, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	state, err := c.current()
	if err != nil {
		return out, err
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return out, exchangeReadFailure("KEY", err)
	}
	if info.UserID <= 0 {
		return out, exchangeReadFailure("KEY", bybit.ErrInvalidResponse)
	}
	coin, err := client.CoinInfo(ctx, name)
	if err != nil {
		if errors.Is(err, bybit.ErrNotListed) {
			out.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
			return out, nil
		}
		return out, exchangeReadFailure("COIN", err)
	}
	if coin.Coin != name {
		return out, exchangeReadFailure("COIN", bybit.ErrInvalidResponse)
	}
	available, err := c.exchangeOwnedFundingAvailable(ctx, client, info, name)
	if err != nil {
		out.FundingError = inventoryReadCode("BALANCE", err)
	} else {
		out.FundingState, out.FundingAvailable = "ready", available
	}
	allowed := exchangeWithdrawalAuthority("bybit", info) && exchangePermission(info, "Withdraw") && exchangeWithdrawalRegionSupported(client.Endpoint())
	type owned struct {
		account model.Account
		network model.Network
	}
	accounts := []owned{}
	for _, account := range state.Accounts {
		if account.Hidden || account.GroupIndex() != group {
			continue
		}
		adapter, err := c.adapter(account.Network)
		if err != nil {
			continue
		}
		for _, network := range adapter.Networks() {
			if network.ID == account.Network && !network.Testnet {
				accounts = append(accounts, owned{account, network})
			}
		}
	}
	seenDestinations := map[string]bool{}
	for _, chain := range coin.Chains {
		matched := false
		for _, own := range accounts {
			var choice *exchangeWithdrawalChoice
			mismatchedTracked, trackedContract := false, false
			for _, registered := range own.network.Assets {
				if registered.Contract != "" && exchange.ContractMatches(own.account.Network, registered.Contract, chain.ContractAddress) {
					trackedContract = true
				}
				if registered.Contract != "" && exchange.ContractMatches(own.account.Network, registered.Contract, chain.ContractAddress) && exchange.LedgerAsset(registered).Symbol != name {
					mismatchedTracked = true
				}
				account, asset, _, lookupErr := c.exchangeWithdrawalAsset(own.account.ID, registered.ID)
				if lookupErr != nil || asset.Symbol != name {
					continue
				}
				actual, routeErr := exchange.MatchProviderRoute("bybit", account, asset, coin)
				if routeErr != nil || actual.Chain != chain.Chain || !withdrawalContractMatches(account, asset, actual.ContractAddress, chain.ContractAddress) {
					continue
				}
				precision, precisionErr := strconv.ParseUint(actual.MinAccuracy, 10, 8)
				if precisionErr != nil || precision > 36 {
					continue
				}
				if precision > uint64(asset.Decimals) {
					precision = uint64(asset.Decimals)
				}
				candidate := exchangeWithdrawalChoice{AccountID: account.ID, AssetID: asset.ID, Network: account.Network, NetworkName: own.network.Name, Index: account.GroupIndex(), Coin: name, Address: account.Address, Chain: actual.Chain, Minimum: actual.WithdrawMin, Fee: actual.WithdrawFee, PercentageFee: actual.WithdrawPercentageFee, Precision: strconv.FormatUint(precision, 10)}
				choice = &candidate
			}
			tracking := choice == nil && exchange.ERC20ReceivingNetwork(own.account, chain)
			if choice == nil && !tracking {
				continue
			}
			matched = true
			row := exchangeCoinWithdrawNetwork{ID: own.account.ID + "|" + chain.Chain + "|" + chain.ContractAddress, Chain: chain.Chain, ChainType: chain.ChainType, ContractAddress: chain.ContractAddress, Network: own.account.Network, NetworkName: own.network.Name, AccountID: own.account.ID, Address: own.account.Address, State: "ready"}
			switch {
			case !allowed:
				row.State, row.Reason = "unavailable", "This API connection cannot withdraw from Funding to an owned wallet."
			case coin.InvalidChains[chain.Chain] != "":
				row.State, row.Reason = "unavailable", "The exchange returned incomplete withdrawal metadata for this network."
			case chain.ChainWithdraw != "1" || chain.WithdrawFee == "":
				row.State, row.Reason = "unavailable", "Withdrawals on this network are currently unavailable."
			case tracking && mismatchedTracked:
				row.State, row.Reason = "unavailable", "The tracked contract has a different token symbol; it is not an approved identity for this coin."
			case tracking && trackedContract:
				row.State, row.Reason = "unavailable", "The existing token policy or offered route does not permit this withdrawal."
			case tracking:
				asset, err := c.inspectBybitReceivingToken(ctx, own.account, coin, chain)
				precision, precisionErr := bybitWithdrawalPrecision(chain, asset)
				if err != nil || precisionErr != nil {
					row.State, row.Reason = "unavailable", "The token contract, symbol or withdrawal precision could not be verified on this network."
				} else {
					choice = &exchangeWithdrawalChoice{AccountID: own.account.ID, AssetID: asset.ID, Network: own.account.Network, NetworkName: own.network.Name, Index: own.account.GroupIndex(), Coin: name, Address: own.account.Address, Chain: chain.Chain, Minimum: chain.WithdrawMin, Fee: chain.WithdrawFee, PercentageFee: chain.WithdrawPercentageFee, Precision: strconv.Itoa(int(precision)), Unregistered: true}
				}
			}
			if row.State == "ready" && choice != nil && !seenDestinations[choice.AccountID+"|"+choice.AssetID] {
				out.Destinations = append(out.Destinations, *choice)
				seenDestinations[choice.AccountID+"|"+choice.AssetID] = true
			}
			out.Networks = append(out.Networks, row)
		}
		if !matched {
			out.Networks = append(out.Networks, exchangeCoinWithdrawNetwork{ID: chain.Chain + "|" + chain.ContractAddress, Chain: chain.Chain, ChainType: chain.ChainType, ContractAddress: chain.ContractAddress, State: "unsupported", Reason: "This exchange network has no supported owned wallet destination. No alternative network is inferred."})
		}
	}
	for index := range coin.UnidentifiedChains {
		out.Networks = append(out.Networks, exchangeCoinWithdrawNetwork{ID: "unidentified-" + strconv.Itoa(index), State: "unavailable", Reason: "The exchange returned an incomplete network identity."})
	}
	for _, network := range out.Networks {
		if network.State == "tracking-required" {
			out.State = "tracking-required"
		} else if network.State == "unavailable" && out.State == "unsupported" {
			out.State = "unavailable"
		}
	}
	if len(out.Destinations) > 0 {
		out.State = "ready"
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err := c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
		return out, err
	}
	out.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return out, nil
}

func (c *core) exchangeOwnedFundingAvailable(ctx context.Context, client exchangeAPI, info bybit.APIKeyInformation, coin string) (string, error) {
	balance, err := exchangeBalanceForPurpose(ctx, client, "FUND", coin, bybit.BalancePurposeWithdrawal)
	if err != nil {
		return "", err
	}
	if info.UserID <= 0 {
		return "", &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMissing}
	}
	if err := exchangeBalanceIdentityError(balance, info, client.Endpoint(), "FUND", coin); err != nil {
		return "", err
	}
	return exchangeSafeBalance(balance)
}

// Native currencies have an exact empty contract identity. TON's token master
// comparison deliberately requires parsed addresses, so use it only for tokens.
// The caller must still validate the full registered route before comparing.
func withdrawalContractMatches(account model.Account, asset model.Asset, actual, expected string) bool {
	if asset.Contract == "" {
		return actual == "" && expected == ""
	}
	return exchange.ContractMatches(account.Network, actual, expected)
}

func (c *core) recheckOwnedWithdrawalBeforeSubmit(epoch uint64, client exchangeAPI, operation vault.ExchangeOperation, uid int64) error {
	provider, known := exchange.ProviderForEndpoint(client.Endpoint())
	if !known || provider.ID != "bybit" || uid <= 0 || operation.Kind != "withdraw" {
		return exchangeReadFailure("KEY", bybit.ErrInvalidResponse)
	}
	var request bybit.WithdrawalRequest
	if strictjson.Decode([]byte(operation.Payload), &request) != nil || request.AccountType != "FUND" {
		return errExchange
	}
	ctx, cancel := c.networkContextAt(60*time.Second, epoch)
	defer cancel()
	var account model.Account
	var asset model.Asset
	var chain bybit.Chain
	var err error
	if operation.ReceivingAsset != nil {
		account, asset, chain, err = c.unregisteredBybitWithdrawalRoute(ctx, client, operation.AccountID, operation.AssetID, request.Coin)
		if err != nil || asset != *operation.ReceivingAsset || !operation.ValidReceivingAsset(account) {
			return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
		}
		if err = verifyBybitReceivingAddress(ctx, client, account, asset, chain); err != nil {
			return err
		}
	} else {
		account, asset, _, err = c.exchangeWithdrawalAsset(operation.AccountID, operation.AssetID)
	}
	if err != nil || request.Coin != asset.Symbol || request.Address != account.Address {
		return errExchange
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return exchangeReadFailure("KEY", err)
	}
	if info.UserID != uid || !exchangeWithdrawalAuthority("bybit", info) || !exchangePermission(info, "Withdraw") || !exchangeWithdrawalRegionSupported(client.Endpoint()) {
		return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	if operation.ReceivingAsset == nil {
		coin, err := client.CoinInfo(ctx, asset.Symbol)
		if err != nil {
			return exchangeReadFailure("COIN", err)
		}
		chain, err = exchange.MatchProviderRoute("bybit", account, asset, coin)
		if err != nil {
			return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
		}
	}
	if chain.Chain != request.Chain || chain.ChainType != operation.ChainType || !withdrawalContractMatches(account, asset, chain.ContractAddress, operation.ContractAddress) || chain.ChainWithdraw != "1" || !exchangeAtLeast(request.Amount, chain.WithdrawMin) || chain.WithdrawMax != "-1" && !exchangeAtLeast(chain.WithdrawMax, request.Amount) {
		return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	precision, err := bybitWithdrawalPrecision(chain, asset)
	if err != nil {
		return exchangeReadFailure("COIN", bybit.ErrInvalidResponse)
	}
	if value, err := amount.Parse(request.Amount, precision); err != nil || value == "0" {
		return ipc.NewRequestError("INVALID_ARGUMENT")
	}
	fee, err := exchangeWithdrawalFee(request.Amount, chain.WithdrawFee, chain.WithdrawPercentageFee, precision)
	if err != nil || operation.FeeCoin != asset.Symbol || !exchangeAtLeast(operation.Fee, fee) {
		return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	available, err := c.exchangeOwnedFundingAvailable(ctx, client, info, asset.Symbol)
	if err != nil {
		return exchangeReadFailure("BALANCE", err)
	}
	if !exchangeAtLeast(available, request.Amount) {
		return ipc.NewRequestError("EXCHANGE_FUNDING_INSUFFICIENT")
	}
	return nil
}

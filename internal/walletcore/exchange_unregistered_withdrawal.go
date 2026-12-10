package walletcore

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// This observation is scoped to receiving a Bybit withdrawal. It does not add
// a token to the adapter or establish permission for a wallet transaction.
func (c *core) inspectBybitReceivingToken(ctx context.Context, account model.Account, coin bybit.Coin, chain bybit.Chain) (model.Asset, error) {
	if account.Hidden || exchange.ValidateUntrackedERC20ReceivingRoute(account, coin, chain) != nil {
		return model.Asset{}, errExchange
	}
	adapter, err := c.adapter(account.Network)
	if err != nil {
		return model.Asset{}, err
	}
	ethereum, ok := adapter.(*evm.Adapter)
	if !ok {
		return model.Asset{}, errExchange
	}
	for _, network := range ethereum.Networks() {
		if network.ID != account.Network {
			continue
		}
		for _, asset := range network.Assets {
			if strings.EqualFold(exchange.LedgerAsset(asset).Symbol, coin.Coin) {
				return model.Asset{}, errExchange
			}
		}
	}
	token, err := ethereum.InspectToken(ctx, account, chain.ContractAddress)
	if err != nil || !strings.EqualFold(token.Asset.Symbol, coin.Coin) {
		return model.Asset{}, errExchange
	}
	token.Asset.Symbol = coin.Coin
	if exchange.ValidateProviderRoute("bybit", account, token.Asset, chain.Chain, chain.ChainType, chain.ContractAddress) != nil {
		return model.Asset{}, errExchange
	}
	return token.Asset, nil
}

func (c *core) unregisteredBybitWithdrawalRoute(ctx context.Context, client exchangeAPI, accountID, assetID, symbol string) (model.Account, model.Asset, bybit.Chain, error) {
	service, known := exchange.ProviderForEndpoint(client.Endpoint())
	account, err := c.account(accountID)
	if !known || service.ID != "bybit" || err != nil || account.Hidden || !bybit.ValidCoin(symbol) {
		return model.Account{}, model.Asset{}, bybit.Chain{}, errExchange
	}
	contract, ok := strings.CutPrefix(assetID, account.Network+":erc20:")
	if !ok || len(contract) != 42 {
		return account, model.Asset{}, bybit.Chain{}, errExchange
	}
	coin, err := client.CoinInfo(ctx, symbol)
	if err != nil {
		return account, model.Asset{}, bybit.Chain{}, exchangeReadFailure("COIN", err)
	}
	if coin.Coin == symbol {
		for _, chain := range coin.Chains {
			if !strings.EqualFold(chain.ContractAddress, contract) || chain.ChainWithdraw != "1" || chain.WithdrawFee == "" {
				continue
			}
			asset, err := c.inspectBybitReceivingToken(ctx, account, coin, chain)
			if err == nil && asset.ID == assetID {
				return account, asset, chain, nil
			}
		}
	}
	return account, model.Asset{}, bybit.Chain{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
}

func (c *core) withdrawUnregisteredBybitERC20(epoch uint64, client exchangeAPI, accountID, assetID, coin, value string) (exchangeResult, error) {
	ctx, cancel := c.networkContextAt(60*time.Second, epoch)
	defer cancel()
	account, asset, chain, err := c.unregisteredBybitWithdrawalRoute(ctx, client, accountID, assetID, coin)
	if err != nil {
		return exchangeResult{}, err
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return exchangeResult{}, exchangeReadFailure("KEY", err)
	}
	if info.UserID <= 0 || !exchangeWithdrawalAuthority("bybit", info) || !exchangePermission(info, "Withdraw") || !exchangeWithdrawalRegionSupported(client.Endpoint()) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	precision, err := bybitWithdrawalPrecision(chain, asset)
	if err != nil {
		return exchangeResult{}, exchangeReadFailure("COIN", err)
	}
	atomic, err := amount.Parse(value, precision)
	if err != nil || atomic == "0" || !exchangeAtLeast(value, chain.WithdrawMin) || chain.WithdrawMax != "-1" && !exchangeAtLeast(chain.WithdrawMax, value) {
		return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	fee, err := exchangeWithdrawalFee(value, chain.WithdrawFee, chain.WithdrawPercentageFee, precision)
	if err != nil {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	if err = verifyBybitReceivingAddress(ctx, client, account, asset, chain); err != nil {
		return exchangeResult{}, err
	}
	available, err := c.exchangeOwnedFundingAvailable(ctx, client, info, coin)
	if err != nil {
		return exchangeResult{}, exchangeReadFailure("BALANCE", err)
	}
	if !exchangeAtLeast(available, value) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_FUNDING_INSUFFICIENT")
	}
	withdrawal := bybit.WithdrawalRequest{Coin: coin, Chain: chain.Chain, Address: account.Address, Amount: value, ForceChain: 1, AccountType: "FUND", FeeType: 1}
	return c.executeExchangeCurrentFundsAt(epoch, client, exchangeIntent{Kind: "withdraw", AccountID: account.ID, AssetID: asset.ID, Withdrawal: &withdrawal, Fee: fee, FeeCoin: coin, ChainType: chain.ChainType, ContractAddress: chain.ContractAddress, ReceivingAsset: &asset, withdrawalUID: info.UserID})
}

func bybitWithdrawalPrecision(chain bybit.Chain, asset model.Asset) (uint8, error) {
	precision, err := strconv.ParseUint(chain.MinAccuracy, 10, 8)
	if err != nil || precision > 36 {
		return 0, bybit.ErrInvalidResponse
	}
	return min(uint8(precision), asset.Decimals), nil
}

func verifyBybitReceivingAddress(ctx context.Context, client exchangeAPI, account model.Account, asset model.Asset, chain bybit.Chain) error {
	view, err := readBybitWithdrawalAddress(ctx, client, account, asset, chain, exchangeWithdrawalAddressStatus{})
	if err != nil || view.State != "listed" || view.Verified == nil || !*view.Verified || view.ReadError != "" {
		return ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	return nil
}

func sameAuthorizedReceivingWithdrawal(prepared, authorized vault.ExchangeOperation) bool {
	if authorized.State != "AUTHORIZED" || authorized.ExternalID != "" || authorized.Digest != vault.ExchangeDigest(authorized) {
		return false
	}
	var approvedRequest, originalRequest bybit.WithdrawalRequest
	if strictjson.Decode([]byte(authorized.Payload), &approvedRequest) != nil || strictjson.Decode([]byte(prepared.Payload), &originalRequest) != nil {
		return false
	}
	approvedRequest.Timestamp = originalRequest.Timestamp
	authorized.Payload = prepared.Payload
	return reflect.DeepEqual(approvedRequest, originalRequest) && vault.ExchangeDigest(authorized) == prepared.Digest
}

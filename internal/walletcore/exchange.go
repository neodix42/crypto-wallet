package walletcore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/binance"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/exchange/kucoin"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// This interface permits deterministic hostile-provider tests. Production has
// no endpoint/transport override: only fixed reviewed service clients are constructed.
type exchangeAPI interface {
	Close()
	Endpoint() string
	APIKeyInfo(context.Context) (bybit.APIKeyInformation, error)
	CoinInfo(context.Context, string) (bybit.Coin, error)
	DepositAddress(context.Context, string, string) (bybit.Deposit, error)
	AccountBalance(context.Context, string, string) (bybit.Balance, error)
	SpotInstrument(context.Context, string) (bybit.Instrument, error)
	SpotTicker(context.Context, string) (bybit.Ticker, error)
	SpotFeeRate(context.Context, string) (bybit.FeeRate, error)
	CreateOrder(context.Context, bybit.SpotOrder) (bybit.OrderAcknowledgement, error)
	FindOrder(context.Context, string, string) (*bybit.Order, error)
	Executions(context.Context, string, string, string) (bybit.ExecutionPage, error)
	Transfer(context.Context, bybit.TransferRequest) (bybit.TransferAcknowledgement, error)
	TransferStatus(context.Context, string) (*bybit.TransferRecord, error)
	Withdraw(context.Context, bybit.WithdrawalRequest) (bybit.WithdrawalAcknowledgement, error)
	WithdrawalRecords(context.Context, string, string, string) (bybit.WithdrawalPage, error)
	DepositRecords(context.Context, string, string, string) (bybit.DepositPage, error)
}
type exchangeFactory func(string, bybit.Authorizer) (exchangeAPI, error)
type exchangePrivateStatus struct {
	Wizard             *exchange.WizardState     `json:"wizard,omitempty"`
	WizardDepositState string                    `json:"wizardDepositState,omitempty"`
	Provider           string                    `json:"provider"`
	Providers          []exchangeConnection      `json:"providers"`
	Connected          bool                      `json:"connected"`
	Endpoint           string                    `json:"endpoint"`
	CredentialID       string                    `json:"credentialId"`
	KeySuffix          string                    `json:"keySuffix"`
	Operations         []vault.ExchangeOperation `json:"operations"`
	OperationCount     int                       `json:"operationCount"`
}
type exchangeConnection struct {
	Provider  string `json:"provider"`
	Connected bool   `json:"connected"`
	Endpoint  string `json:"endpoint,omitempty"`
	KeySuffix string `json:"keySuffix,omitempty"`
}
type exchangePublicOperation struct {
	Venue     bool   `json:"venue,omitempty"`
	Provider  string `json:"provider"`
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	AccountID string `json:"accountId"`
	AssetID   string `json:"assetId"`
	Coin      string `json:"coin"`
	Symbol    string `json:"symbol,omitempty"`
	Amount    string `json:"amount"`
	RemoteID  string `json:"remoteId,omitempty"`
	CreatedAt string `json:"createdAt"`
}
type exchangePublicStatus struct {
	Wizard             *exchange.WizardState     `json:"wizard,omitempty"`
	WizardDepositState string                    `json:"wizardDepositState,omitempty"`
	Provider           string                    `json:"provider"`
	Providers          []exchangeConnection      `json:"providers"`
	Connected          bool                      `json:"connected"`
	Configured         bool                      `json:"configured"`
	Endpoint           string                    `json:"endpoint"`
	KeySuffix          string                    `json:"keySuffix"`
	Environment        string                    `json:"environment"`
	Message            string                    `json:"message"`
	Operations         []exchangePublicOperation `json:"operations"`
}
type exchangeWizardSnapshot struct {
	Wizard       *exchange.WizardState     `json:"wizard"`
	DepositState string                    `json:"wizardDepositState"`
	Operations   []exchangePublicOperation `json:"operations"`
}
type exchangeRoute struct {
	Supported             bool   `json:"supported"`
	Reason                string `json:"reason"`
	Chain                 string `json:"chain"`
	ChainType             string `json:"chainType"`
	DepositEnabled        bool   `json:"depositEnabled"`
	WithdrawEnabled       bool   `json:"withdrawEnabled"`
	MinDeposit            string `json:"minDeposit"`
	MinWithdraw           string `json:"minWithdraw"`
	WithdrawFee           string `json:"withdrawFee"`
	WithdrawPercentageFee string `json:"withdrawPercentageFee"`
	ContractAddress       string `json:"contractAddress"`
}
type exchangeBalance struct {
	AccountType   string `json:"accountType"`
	Coin          string `json:"coin"`
	Available     string `json:"available"`
	WalletBalance string `json:"walletBalance"`
	parsedBalance bybit.Balance
}
type exchangeQuote struct {
	Provider           string            `json:"provider"`
	AccountID          string            `json:"accountId"`
	AssetID            string            `json:"assetId"`
	Coin               string            `json:"coin"`
	QuoteCoin          string            `json:"quoteCoin"`
	Symbol             string            `json:"symbol"`
	Side               string            `json:"side"`
	LastPrice          string            `json:"lastPrice"`
	BidPrice           string            `json:"bidPrice"`
	AskPrice           string            `json:"askPrice"`
	BasePrecision      string            `json:"basePrecision"`
	QuotePrecision     string            `json:"quotePrecision"`
	PricePrecision     string            `json:"pricePrecision,omitempty"`
	TradingUnavailable string            `json:"tradingUnavailable,omitempty"`
	MinOrderAmount     string            `json:"minOrderAmount"`
	MaxOrderQty        string            `json:"maxOrderQty"`
	FeeRate            string            `json:"feeRate"`
	Route              exchangeRoute     `json:"route"`
	Balances           []exchangeBalance `json:"balances"`
	ObservedAt         string            `json:"observedAt"`
}
type exchangeResult struct {
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	State          string            `json:"state"`
	Message        string            `json:"message"`
	Code           string            `json:"code,omitempty"`
	RemoteID       string            `json:"remoteId,omitempty"`
	TransactionID  string            `json:"transactionId,omitempty"`
	FilledBase     string            `json:"filledBase,omitempty"`
	FilledQuote    string            `json:"filledQuote,omitempty"`
	Fees           map[string]string `json:"fees,omitempty"`
	ReportedAmount string            `json:"reportedAmount,omitempty"`
	ReportedFee    string            `json:"reportedFee,omitempty"`
	Symbol         string            `json:"symbol,omitempty"`
	BaseCoin       string            `json:"baseCoin,omitempty"`
	QuoteCoin      string            `json:"quoteCoin,omitempty"`
}
type exchangeIntent struct {
	automaticID         string
	automaticStage      int
	WizardID            string                   `json:"wizardId,omitempty"`
	Kind                string                   `json:"kind"`
	AccountID           string                   `json:"accountId"`
	AssetID             string                   `json:"assetId"`
	Order               *bybit.SpotOrder         `json:"order,omitempty"`
	Transfer            *bybit.TransferRequest   `json:"transfer,omitempty"`
	Withdrawal          *bybit.WithdrawalRequest `json:"withdrawal,omitempty"`
	LastPrice           string                   `json:"lastPrice,omitempty"`
	Fee                 string                   `json:"fee,omitempty"`
	FeeCoin             string                   `json:"feeCoin,omitempty"`
	ChainType           string                   `json:"chainType,omitempty"`
	ContractAddress     string                   `json:"contractAddress,omitempty"`
	ReceivingAsset      *model.Asset             `json:"receivingAsset,omitempty"`
	transferObservation *exchangeTransferObservation
	venue               *exchange.VenueLedger
	withdrawalUID       int64
}

var errExchange = errors.New("exchange request unavailable or invalid; inspect original operation before retrying")

func (c *core) exchangeClientAt(epoch uint64) (exchangeAPI, exchangePrivateStatus, error) {
	var status exchangePrivateStatus
	if c.child.Environment != "mainnet" {
		return nil, status, ipc.NewRequestError("EXCHANGE_MAINNET_REQUIRED")
	}
	s, err := c.current()
	if err != nil {
		return nil, status, err
	}
	if s.Locked {
		return nil, status, ipc.NewRequestError("WALLET_LOCKED")
	}
	if !s.RecoveryConfirmed {
		return nil, status, ipc.NewRequestError("EXCHANGE_RECOVERY_REQUIRED")
	}
	if err = c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil {
		return nil, status, err
	}
	if !status.Connected {
		return nil, status, ipc.NewRequestError("EXCHANGE_CONNECTION_REQUIRED")
	}
	if !exchange.ValidateProviderEndpoint(status.Provider, status.Endpoint) {
		return nil, status, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	authorize := func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
		var auth bybit.Auth
		if err := ctx.Err(); err != nil {
			return auth, err
		}
		if request.Endpoint != status.Endpoint {
			return auth, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		c.mu.Lock()
		valid := c.active && c.epoch == epoch
		c.mu.Unlock()
		if !valid {
			return auth, ipc.NewRequestError("WALLET_LOCKED")
		}
		if err := c.childCallAt(epoch, "exchangeAuth", request, &auth); err != nil {
			return bybit.Auth{}, err
		}
		c.mu.Lock()
		valid = c.active && c.epoch == epoch
		c.mu.Unlock()
		if !valid {
			return bybit.Auth{}, ipc.NewRequestError("WALLET_LOCKED")
		}
		if err := ctx.Err(); err != nil {
			return bybit.Auth{}, err
		}
		return auth, nil
	}
	if c.newExchange != nil {
		client, err := c.newExchange(status.Endpoint, authorize)
		return client, status, err
	}
	switch status.Provider {
	case "binance":
		client, err := binance.New(status.Endpoint, authorize)
		return client, status, err
	case "kucoin":
		client, err := kucoin.New(status.Endpoint, authorize)
		return client, status, err
	default:
		client, err := bybit.New(status.Endpoint, authorize)
		return client, status, err
	}
}
func (c *core) exchangeAsset(id, assetID string) (model.Account, model.Asset, model.Adapter, error) {
	account, err := c.account(id)
	if err != nil {
		return model.Account{}, model.Asset{}, nil, errExchange
	}
	adapter, err := c.adapter(account.Network)
	if err != nil {
		return account, model.Asset{}, nil, errExchange
	}
	if _, ethereum := adapter.(*evm.Adapter); ethereum && !evm.IsPinnedAsset(account.Network, assetID) {
		return account, model.Asset{}, nil, errExchange
	}
	if account.Family == "near" && assetID != account.Network+":native" {
		return account, model.Asset{}, nil, errExchange
	}
	for _, network := range adapter.Networks() {
		if network.ID != account.Network || network.Testnet {
			continue
		}
		for _, asset := range network.Assets {
			if asset.ID == assetID {
				return account, exchange.LedgerAsset(asset), adapter, nil
			}
		}
	}
	return account, model.Asset{}, nil, errExchange
}
func exchangePermission(info bybit.APIKeyInformation, permission string) bool {
	if info.ReadOnly != 0 {
		return false
	}
	values := info.Permissions.Wallet
	if permission == "SpotTrade" {
		values = info.Permissions.Spot
	}
	for _, value := range values {
		if value == permission {
			return true
		}
	}
	return false
}

func exchangeWithdrawalRegionSupported(endpoint string) bool {
	switch endpoint {
	case "https://api.bybit.tr", "https://api.bybit.kz", "https://api.bybit.eu", "https://api.bybit.id":
		return false
	}
	return true
}

func exchangeWithdrawalAuthority(provider string, info bybit.APIKeyInformation) bool {
	// Binance's API restrictions expose actual withdrawal permission rather
	// than Bybit's master-UID flag. Do not fabricate that flag in observations.
	return provider == "binance" || info.IsMaster
}
func exchangePublicOperations(operations []vault.ExchangeOperation) []exchangePublicOperation {
	out := make([]exchangePublicOperation, 0, len(operations))
	for _, op := range operations {
		row := exchangePublicOperation{ID: op.ID, Kind: op.Kind, State: op.State, AccountID: op.AccountID, AssetID: op.AssetID, RemoteID: op.ExternalID, CreatedAt: strconv.FormatInt(op.CreatedAt, 10)}
		if provider, ok := exchange.ProviderForEndpoint(op.Endpoint); ok {
			row.Provider = provider.ID
		} else {
			continue
		}
		if op.Venue != nil {
			if row.Provider != "bybit" || !op.CurrentFunds || op.AccountID != "" || op.AssetID != "" || op.ChainType != "" || op.ContractAddress != "" || op.Digest != vault.ExchangeDigest(op) || !op.Venue.ValidPayload(op.Kind, op.ID, op.Payload) {
				continue
			}
			row.Venue = true
		}
		switch op.Kind {
		case "swap":
			var request bybit.SpotOrder
			if strictjson.Decode([]byte(op.Payload), &request) != nil {
				continue
			}
			row.Symbol, row.Amount = request.Symbol, request.Qty
			row.Coin, _, _ = bybit.SpotPair(request.Symbol)
			if row.Venue {
				row.Coin = op.Venue.BaseCoin
			}
		case "transfer":
			var request bybit.TransferRequest
			if strictjson.Decode([]byte(op.Payload), &request) != nil {
				continue
			}
			row.Coin, row.Amount = request.Coin, request.Amount
		case "withdraw":
			var request bybit.WithdrawalRequest
			if strictjson.Decode([]byte(op.Payload), &request) != nil {
				continue
			}
			row.Coin, row.Amount = request.Coin, request.Amount
			if row.State == "CONFIRMED" {
				row.State = "EXCHANGE_COMPLETED"
			}
		default:
			continue
		}
		out = append(out, row)
	}
	return out
}
func (c *core) exchangeStatusAt(epoch uint64) (exchangePublicStatus, error) {
	result := exchangePublicStatus{Environment: c.child.Environment, Operations: []exchangePublicOperation{}, Message: "Bybit is disconnected. Credentials are entered only in the dedicated wallet dialog."}
	result.Provider = "bybit"
	if c.child.Environment != "mainnet" {
		result.Message = "Exchange uses a mainnet wallet profile and production exchange account. This testnet profile cannot move exchange funds."
		return result, nil
	}
	client, status, err := c.exchangeClientAt(epoch)
	result.Provider, result.Providers = status.Provider, status.Providers
	if result.Provider == "" {
		result.Provider = "bybit"
	}
	result.Configured, result.Endpoint, result.KeySuffix = status.Connected, status.Endpoint, status.KeySuffix
	result.Wizard = status.Wizard
	result.WizardDepositState = status.WizardDepositState
	result.Operations = exchangePublicOperations(status.Operations)
	if result.Provider != "bybit" {
		if client != nil {
			client.Close()
		}
		return c.exchangeProviderStatusAt(epoch, status, result)
	}
	if err != nil {
		if status.Connected {
			return result, errExchange
		}
		return result, nil
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(30*time.Second, epoch)
	defer cancel()
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		result.Message = "Bybit could not verify the configured API key. Check its regional endpoint, permissions, IP restrictions and availability. Pending operations still require reconciliation."
		return result, exchangeReadFailure("KEY", err)
	}
	result.Connected = true
	result.Message = "Bybit connection verified. Deposits use the wallet's confirmation and transaction history. Trading uses unleveraged spot only; withdrawal destinations must be whitelisted on Bybit."
	if !exchangePermission(info, "SpotTrade") {
		result.Message += " This key lacks spot trading permission."
	}
	if !info.IsMaster || !exchangePermission(info, "Withdraw") {
		result.Message += " Withdrawals require a master-account key with withdrawal permission."
	}
	return result, nil
}

// Configuration must remain reachable when the currently selected service
// rejects its saved key. This reads only authenticated local metadata; it does
// not verify a connection or grant trading/deposit/withdrawal authority.
func (c *core) exchangeSettingsAt(epoch uint64) (exchangePublicStatus, error) {
	result := exchangePublicStatus{Environment: c.child.Environment, Provider: "bybit", Operations: []exchangePublicOperation{}}
	if c.child.Environment != "mainnet" {
		result.Message = "Exchange connections require the mainnet wallet profile."
		return result, nil
	}
	wallet, err := c.current()
	if err != nil {
		return result, err
	}
	if wallet.Locked {
		return result, ipc.NewRequestError("WALLET_LOCKED")
	}
	if !wallet.RecoveryConfirmed {
		return result, ipc.NewRequestError("EXCHANGE_RECOVERY_REQUIRED")
	}
	var status exchangePrivateStatus
	if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil {
		return result, err
	}
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	provider, known := exchange.ProviderByID(status.Provider)
	if !known || status.Connected && !exchange.ValidateProviderEndpoint(provider.ID, status.Endpoint) {
		return result, errExchange
	}
	result.Provider, result.Providers = provider.ID, status.Providers
	result.Configured = status.Connected
	result.Wizard, result.WizardDepositState = status.Wizard, status.WizardDepositState
	result.Operations = exchangePublicOperations(status.Operations)
	result.Message = provider.Name + " is disconnected. Enter API credentials in Settings to configure it."
	if result.Configured {
		result.Endpoint, result.KeySuffix = status.Endpoint, status.KeySuffix
		result.Message = provider.Name + " credentials are configured locally but have not been verified. Refresh connection to check them."
	}
	return result, nil
}

func (c *core) exchangeProviderStatusAt(epoch uint64, status exchangePrivateStatus, result exchangePublicStatus) (exchangePublicStatus, error) {
	provider, known := exchange.ProviderByID(result.Provider)
	if !known {
		return result, errExchange
	}
	result.Message = provider.Name + " is disconnected. Credentials are entered only in the wallet dialog."
	if !status.Connected {
		return result, nil
	}
	if !exchange.ValidateProviderEndpoint(provider.ID, status.Endpoint) {
		return result, errExchange
	}
	authorize := func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
		if ctx.Err() != nil || request.Endpoint != status.Endpoint {
			return bybit.Auth{}, errExchange
		}
		c.mu.Lock()
		valid := c.active && c.epoch == epoch
		c.mu.Unlock()
		if !valid {
			return bybit.Auth{}, errExchange
		}
		var auth bybit.Auth
		if err := c.childCallAt(epoch, "exchangeAuth", request, &auth); err != nil {
			return bybit.Auth{}, errExchange
		}
		c.mu.Lock()
		valid = c.active && c.epoch == epoch
		c.mu.Unlock()
		if !valid || ctx.Err() != nil {
			return bybit.Auth{}, errExchange
		}
		return auth, nil
	}
	client, err := exchange.NewAccess(status.Endpoint, authorize)
	if err != nil {
		return result, errExchange
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(30*time.Second, epoch)
	defer cancel()
	_, err = client.APIKeyInfo(ctx)
	if err != nil {
		result.Message = provider.Name + " could not verify the configured API credentials. Check the key, secret, permissions, IP restrictions and service availability."
		return result, nil
	}
	result.Connected = true
	result.Message = provider.Name + " connection verified."
	return result, nil
}
func (c *core) exchangeAt(message ipc.Message, epoch uint64) (any, error) {
	switch message.Method {
	case "exchangeAutomaticSwapList", "exchangeAutomaticSwapResume", "exchangeAutomaticSwapQuote", "exchangeAutomaticSwapExecute", "exchangeAutomaticSwapStatus", "exchangeAutomaticSwapTick", "exchangeAutomaticSwapCancel", "exchangeAutomaticSwapDelete":
		return c.exchangeAutomaticSwapAt(message, epoch)
	case "exchangeRecentSwaps":
		return c.exchangeRecentSwapsAt(message, epoch)
	case "exchangeTransferOptions":
		return c.exchangeTransferOptionsAt(epoch, message.Body)
	case "exchangeVenueTransfer", "exchangeSpotCatalogue", "exchangeSpotQuote", "exchangeSpotOrder":
		return c.exchangeVenueAt(message, epoch)
	case "exchangeInventory":
		return c.exchangeInventoryAt(epoch, message.Body)
	case "exchangeWithdrawals", "exchangeWithdrawalAddressStatus":
		return c.exchangeWithdrawalViewAt(message, epoch)
	case "exchangeCancel":
		var in struct {
			ID       strictjson.Text `json:"id"`
			Provider strictjson.Text `json:"provider,omitempty"`
		}
		if strictjson.Decode(message.Body, &in) != nil || len(in.ID) != 32 || !lowerHex(string(in.ID)) {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		var status exchangePrivateStatus
		if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil {
			return nil, err
		}
		if !exchangeProviderMatches(string(in.Provider), status.Provider) || !status.Connected {
			return nil, errExchange
		}
		var original vault.ExchangeOperation
		if err := c.childCallAt(epoch, "exchangeOperation", struct {
			ID string `json:"id"`
		}{string(in.ID)}, &original); err != nil {
			return nil, err
		}
		if original.ID != string(in.ID) || original.CredentialID != status.CredentialID || original.Endpoint != status.Endpoint || original.State != "PREPARED" && original.State != "AUTHORIZED" {
			return nil, errExchange
		}
		if err := c.childCallAt(epoch, "exchangeCancelConfirmed", struct {
			ID string `json:"id"`
		}{string(in.ID)}, &status); err != nil {
			return nil, err
		}
		return exchangeWizardSnapshot{status.Wizard, status.WizardDepositState, exchangePublicOperations(status.Operations)}, nil
	case "exchangeWizardCancel":
		var in struct {
			ID strictjson.Text `json:"id"`
		}
		if strictjson.Decode(message.Body, &in) != nil || in.ID == "" {
			return nil, errExchange
		}
		var status exchangePrivateStatus
		if err := c.childCallAt(epoch, "exchangeWizardCancel", in, &status); err != nil {
			return nil, err
		}
		return exchangeWizardSnapshot{status.Wizard, status.WizardDepositState, exchangePublicOperations(status.Operations)}, nil
	case "exchangeWizardLoad":
		if strictjson.Decode(message.Body, &struct{}{}) != nil {
			return nil, errExchange
		}
		var status exchangePrivateStatus
		if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil {
			return nil, err
		}
		return exchangeWizardSnapshot{status.Wizard, status.WizardDepositState, exchangePublicOperations(status.Operations)}, nil
	case "exchangeFundingBalances", "exchangeFundingTransfer", "exchangeFundingMove", "exchangeUnifiedMove", "exchangeSwapOptions", "exchangeWithdrawOptions", "exchangeDepositCheck":
		return c.exchangeWizardAt(message, epoch)
	case "exchangeWizardSave":
		var in exchange.WizardState
		if strictjson.Decode(message.Body, &in) != nil || !in.Valid() {
			return nil, errExchange
		}
		var status exchangePrivateStatus
		if err := c.childCallAt(epoch, "exchangeWizardSave", in, &status); err != nil {
			return nil, err
		}
		return exchangeWizardSnapshot{status.Wizard, status.WizardDepositState, exchangePublicOperations(status.Operations)}, nil
	case "exchangeSettings":
		if strictjson.Decode(message.Body, &struct{}{}) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		return c.exchangeSettingsAt(epoch)
	case "exchangeStatus", "exchangeDisconnect":
		if strictjson.Decode(message.Body, &struct{}{}) != nil {
			return nil, errExchange
		}
		if message.Method == "exchangeDisconnect" {
			if err := c.childCallAt(epoch, "exchangeDisconnect", struct{}{}, nil); err != nil {
				return nil, err
			}
			c.mu.Lock()
			c.clearExchangeInventory()
			c.mu.Unlock()
		}
		return c.exchangeStatusAt(epoch)
	case "exchangeConnect":
		var in struct {
			Provider strictjson.Text `json:"provider,omitempty"`
			Endpoint strictjson.Text `json:"endpoint"`
		}
		if strictjson.Decode(message.Body, &in) != nil || !exchange.ValidateProviderEndpoint(string(in.Provider), string(in.Endpoint)) || c.child.Environment != "mainnet" {
			return nil, errExchange
		}
		if err := c.childCallAt(epoch, "exchangeConnect", in, nil); err != nil {
			return nil, err
		}
		c.mu.Lock()
		c.clearExchangeInventory()
		c.mu.Unlock()
		return c.exchangeStatusAt(epoch)
	case "exchangeSelect":
		var in struct {
			Provider strictjson.Text `json:"provider"`
		}
		if strictjson.Decode(message.Body, &in) != nil || in.Provider == "" {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		if _, ok := exchange.ProviderByID(string(in.Provider)); !ok {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		if c.child.Environment != "mainnet" {
			return nil, ipc.NewRequestError("EXCHANGE_MAINNET_REQUIRED")
		}
		if err := c.childCallAt(epoch, "exchangeSelect", in, nil); err != nil {
			return nil, err
		}
		c.mu.Lock()
		c.clearExchangeInventory()
		c.mu.Unlock()
		return c.exchangeSettingsAt(epoch)
	case "exchangeReconcile":
		var in struct {
			ID       strictjson.Text `json:"id"`
			Provider strictjson.Text `json:"provider,omitempty"`
		}
		if strictjson.Decode(message.Body, &in) != nil || in.ID == "" {
			return nil, errExchange
		}
		if len(in.ID) != 32 || !lowerHex(string(in.ID)) {
			return c.paymentAt("reconcile", string(in.ID), epoch)
		}
		client, status, err := c.exchangeClientAt(epoch)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		if !exchangeProviderMatches(string(in.Provider), status.Provider) {
			return nil, errExchange
		}
		var operation vault.ExchangeOperation
		if err = c.childCallAt(epoch, "exchangeOperation", struct {
			ID string `json:"id"`
		}{string(in.ID)}, &operation); err != nil {
			return nil, err
		}
		if operation.CredentialID != status.CredentialID || operation.Endpoint != status.Endpoint {
			return nil, errExchange
		}
		return c.reconcileExchangeAt(epoch, client, operation)
	case "exchangeDepositPreview":
		var in struct {
			Provider  strictjson.Text `json:"provider,omitempty"`
			AccountID strictjson.Text `json:"accountId"`
			AssetID   strictjson.Text `json:"assetId"`
		}
		if strictjson.Decode(message.Body, &in) != nil {
			return nil, errExchange
		}
		client, status, err := c.exchangeClientAt(epoch)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		if !exchangeProviderMatches(string(in.Provider), status.Provider) {
			return nil, errExchange
		}
		return c.exchangeDepositPreviewAt(epoch, client, string(in.AccountID), string(in.AssetID))
	case "exchangeQuote":
		var in struct {
			Provider    strictjson.Text    `json:"provider,omitempty"`
			AccountID   strictjson.Text    `json:"accountId"`
			AssetID     strictjson.Text    `json:"assetId"`
			Side        strictjson.Text    `json:"side"`
			QuoteCoin   strictjson.Text    `json:"quoteCoin,omitempty"`
			UnifiedOnly exchangeActionFlag `json:"unifiedOnly,omitempty"`
		}
		if strictjson.Decode(message.Body, &in) != nil || !exactExchangeModeField(message.Body, "unifiedOnly") {
			return nil, errExchange
		}
		client, status, err := c.exchangeClientAt(epoch)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		if !exchangeProviderMatches(string(in.Provider), status.Provider) {
			return nil, errExchange
		}
		quote, _, _, err := c.exchangeQuoteModeAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Side), bool(in.UnifiedOnly), string(in.QuoteCoin))
		return quote, err
	case "exchangeDeposit", "exchangeWithdraw":
		var in struct {
			Provider        strictjson.Text    `json:"provider,omitempty"`
			AccountID       strictjson.Text    `json:"accountId"`
			AssetID         strictjson.Text    `json:"assetId"`
			Amount          strictjson.Text    `json:"amount"`
			WizardID        strictjson.Text    `json:"wizardId,omitempty"`
			ExpectedAddress strictjson.Text    `json:"expectedAddress,omitempty"`
			ExpectedMemo    strictjson.Text    `json:"expectedMemo,omitempty"`
			ExistingFunds   exchangeActionFlag `json:"existingFunds,omitempty"`
			FundingOnly     exchangeActionFlag `json:"fundingOnly,omitempty"`
			Coin            strictjson.Text    `json:"coin,omitempty"`
		}
		if strictjson.Decode(message.Body, &in) != nil || !exactExchangeModeField(message.Body, "existingFunds") || !exactExchangeModeField(message.Body, "fundingOnly") || bool(in.ExistingFunds) && (message.Method != "exchangeWithdraw" || in.WizardID != "") || bool(in.FundingOnly) && (!bool(in.ExistingFunds) || message.Method != "exchangeWithdraw" || in.WizardID != "") {
			return nil, errExchange
		}
		client, status, err := c.exchangeClientAt(epoch)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		if !exchangeProviderMatches(string(in.Provider), status.Provider) {
			return nil, errExchange
		}
		if in.Coin != "" {
			if message.Method != "exchangeWithdraw" || !bool(in.FundingOnly) || in.ExpectedAddress != "" || in.ExpectedMemo != "" || !exchangeProviderMatches("bybit", status.Provider) {
				return nil, errExchange
			}
			return c.withdrawUnregisteredBybitERC20(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Coin), string(in.Amount))
		}
		if message.Method == "exchangeDeposit" {
			return c.exchangeDepositAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Amount), exchangeDepositExpectation{WizardID: string(in.WizardID), Address: string(in.ExpectedAddress), Memo: string(in.ExpectedMemo)})
		}
		if in.ExpectedAddress != "" || in.ExpectedMemo != "" {
			return nil, errExchange
		}
		if bool(in.ExistingFunds) {
			if !exchangeProviderMatches("bybit", status.Provider) {
				return nil, errExchange
			}
			return c.exchangeWithdrawWithPolicyAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Amount), "", true, bool(in.FundingOnly))
		}
		return c.exchangeWithdrawWizardAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Amount), string(in.WizardID))
	case "exchangeSwap":
		var in struct {
			Provider    strictjson.Text    `json:"provider,omitempty"`
			AccountID   strictjson.Text    `json:"accountId"`
			AssetID     strictjson.Text    `json:"assetId"`
			Side        strictjson.Text    `json:"side"`
			Amount      strictjson.Text    `json:"amount"`
			Slippage    strictjson.Text    `json:"slippage"`
			QuoteCoin   strictjson.Text    `json:"quoteCoin,omitempty"`
			WizardID    strictjson.Text    `json:"wizardId,omitempty"`
			UnifiedOnly exchangeActionFlag `json:"unifiedOnly,omitempty"`
		}
		if strictjson.Decode(message.Body, &in) != nil || !exactExchangeModeField(message.Body, "unifiedOnly") || bool(in.UnifiedOnly) && in.WizardID != "" {
			return nil, errExchange
		}
		client, status, err := c.exchangeClientAt(epoch)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		if !exchangeProviderMatches(string(in.Provider), status.Provider) {
			return nil, errExchange
		}
		if bool(in.UnifiedOnly) {
			if !exchangeProviderMatches("bybit", status.Provider) {
				return nil, errExchange
			}
			return c.exchangeSwapWithFundsAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Side), string(in.Amount), string(in.Slippage), "", true, string(in.QuoteCoin))
		}
		return c.exchangeSwapWizardAt(epoch, client, string(in.AccountID), string(in.AssetID), string(in.Side), string(in.Amount), string(in.Slippage), string(in.WizardID), string(in.QuoteCoin))
	}
	return nil, errExchange
}

func exchangeProviderMatches(requested, selected string) bool {
	if selected == "" {
		selected = "bybit"
	}
	return requested == selected || requested == "" && selected == "bybit"
}

// All exchange arithmetic uses a common bounded integer scale; no float or
// JSON number represents a monetary quantity across the public boundary.
func exchangeAtomic(value string) (*big.Int, error) {
	text, err := amount.Parse(value, 36)
	if err != nil {
		return nil, errExchange
	}
	return amount.Atomic(text)
}
func exchangeDecimal(value *big.Int) (string, error) {
	if value == nil {
		return "", errExchange
	}
	text, err := amount.Format(value.String(), 36)
	if err != nil {
		return "", errExchange
	}
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	return text, nil
}
func exchangeScale() *big.Int { return new(big.Int).Exp(big.NewInt(10), big.NewInt(36), nil) }
func exchangeAtLeast(value, minimum string) bool {
	a, e := exchangeAtomic(value)
	b, f := exchangeAtomic(minimum)
	return e == nil && f == nil && a.Cmp(b) >= 0
}
func exchangeSafeBalance(balance bybit.Balance) (string, error) {
	var safe *big.Int
	values := []string{balance.Balance.WalletBalance, balance.Balance.TransferBalance, balance.Balance.TransferSafeAmount}
	if balance.Balance.LtvTransferSafeAmount != "" {
		values = append(values, balance.Balance.LtvTransferSafeAmount)
	}
	for index, raw := range values {
		n, err := exchangeAtomic(raw)
		if err != nil {
			return "", &bybit.BalanceResponseError{Field: []bybit.BalanceResponseField{bybit.BalanceResponseWallet, bybit.BalanceResponseTransfer, bybit.BalanceResponseSafe, bybit.BalanceResponseLTV}[index]}
		}
		if safe == nil || n.Cmp(safe) < 0 {
			safe = n
		}
	}
	return exchangeDecimal(safe)
}
func exchangeBalances(ctx context.Context, client exchangeAPI, coins ...string) ([]exchangeBalance, error) {
	out := []exchangeBalance{}
	seen := map[string]bool{}
	for _, coin := range coins {
		if seen[coin] {
			continue
		}
		seen[coin] = true
		for _, kind := range []string{"FUND", "UNIFIED"} {
			purpose := bybit.BalancePurposeTransfer
			if kind == "FUND" {
				purpose = bybit.BalancePurposeWithdrawal
			}
			b, err := exchangeBalanceForPurpose(ctx, client, kind, coin, purpose)
			if err != nil {
				return nil, err
			}
			if b.AccountType != kind {
				return nil, &bybit.BalanceResponseError{Field: "ACCOUNT_TYPE"}
			}
			if b.Balance.Coin != coin {
				return nil, &bybit.BalanceResponseError{Field: "COIN"}
			}
			safe, err := exchangeSafeBalance(b)
			if err != nil {
				return nil, err
			}
			out = append(out, exchangeBalance{AccountType: kind, Coin: coin, Available: safe, WalletBalance: b.Balance.WalletBalance, parsedBalance: b})
		}
	}
	return out, nil
}
func (c *core) exchangeQuoteAt(epoch uint64, client exchangeAPI, accountID, assetID, side string, selectedQuote ...string) (exchangeQuote, bybit.Chain, bybit.APIKeyInformation, error) {
	return c.exchangeQuoteModeAt(epoch, client, accountID, assetID, side, false, selectedQuote...)
}

// A custody spot quote needs an exact ledger instrument, not a deposit or
// withdrawal network. Route metadata is deliberately retained for legacy
// combined views only; every withdrawal still verifies its own exact route.
func (c *core) exchangeQuoteModeAt(epoch uint64, client exchangeAPI, accountID, assetID, side string, unifiedOnly bool, selectedQuote ...string) (exchangeQuote, bybit.Chain, bybit.APIKeyInformation, error) {
	quoteCoin := "USDT"
	if len(selectedQuote) == 1 && selectedQuote[0] != "" {
		quoteCoin = selectedQuote[0]
	}
	quote := exchangeQuote{AccountID: accountID, AssetID: assetID, Side: side, QuoteCoin: quoteCoin, Balances: []exchangeBalance{}, ObservedAt: strconv.FormatInt(time.Now().UnixMilli(), 10)}
	service, ok := exchange.ProviderForEndpoint(client.Endpoint())
	if !ok {
		return quote, bybit.Chain{}, bybit.APIKeyInformation{}, errExchange
	}
	quote.Provider = service.ID
	if !exchange.SupportsWalletAsset(service.ID, assetID) || unifiedOnly && service.ID != "bybit" {
		return quote, bybit.Chain{}, bybit.APIKeyInformation{}, errExchange
	}
	if len(selectedQuote) > 1 || !bybit.SpotQuote(quoteCoin) || side != "Buy" && side != "Sell" {
		return quote, bybit.Chain{}, bybit.APIKeyInformation{}, errExchange
	}
	account, asset, _, err := c.exchangeAsset(accountID, assetID)
	if err != nil {
		return quote, bybit.Chain{}, bybit.APIKeyInformation{}, err
	}
	quote.Coin = asset.Symbol
	ctx, cancel := c.networkContextAt(90*time.Second, epoch)
	defer cancel()
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return quote, bybit.Chain{}, info, exchangeReadFailure("KEY", err)
	}
	var chain bybit.Chain
	if !unifiedOnly {
		coin, err := client.CoinInfo(ctx, asset.Symbol)
		if err != nil {
			return quote, bybit.Chain{}, info, exchangeReadFailure("COIN", err)
		}
		var routeErr error
		chain, routeErr = exchange.MatchProviderRoute(service.ID, account, asset, coin)
		if routeErr == nil {
			quote.Route = exchangeRoute{Supported: true, Chain: chain.Chain, ChainType: chain.ChainType, DepositEnabled: chain.ChainDeposit == "1", WithdrawEnabled: chain.ChainWithdraw == "1" && exchangeWithdrawalAuthority(service.ID, info) && exchangePermission(info, "Withdraw"), MinDeposit: chain.DepositMin, MinWithdraw: chain.WithdrawMin, WithdrawFee: chain.WithdrawFee, WithdrawPercentageFee: chain.WithdrawPercentageFee, ContractAddress: chain.ContractAddress}
			if !exchangeWithdrawalRegionSupported(client.Endpoint()) {
				quote.Route.WithdrawEnabled = false
				quote.Route.Reason = "This Bybit region requires an additional withdrawal questionnaire which is not implemented. Deposit and spot trading remain separate; withdraw through Bybit after completing its required information."
			}
		} else {
			quote.Route.Reason = "No unambiguous selected-exchange deposit/withdrawal route matches this exact wallet network and token contract."
		}
	}
	if service.ID == "bybit" && unifiedOnly {
		quote.Balances, err = exchangeSpotBalances(ctx, client, asset.Symbol, quoteCoin)
	} else {
		quote.Balances, err = exchangeBalances(ctx, client, asset.Symbol, quoteCoin)
	}
	if err != nil {
		return quote, chain, info, exchangeReadFailure("BALANCE", err)
	}
	if err := exchangeBalancesUIDError(client, info, quote.Balances); err != nil {
		return quote, chain, info, exchangeReadFailure("BALANCE", err)
	}
	if asset.Symbol == quoteCoin {
		return quote, chain, info, nil
	}
	if service.ID == "kucoin" {
		// Classic fills can report a quote-currency fee while KCS is debited
		// later from another account. No reviewed read-only Classic endpoint
		// proves that setting is disabled, so do not authorize a spot debit.
		quote.TradingUnavailable = "KuCoin spot trading is unavailable because the Classic API cannot verify whether additional KCS fee debits are disabled. Deposit and owned-wallet withdrawal remain separate."
		return quote, chain, info, nil
	}
	symbol := asset.Symbol + quoteCoin
	instrument, err := client.SpotInstrument(ctx, symbol)
	if err != nil {
		var apiErr *bybit.APIError
		if errors.Is(err, bybit.ErrNotListed) || errors.As(err, &apiErr) && apiErr.Code == 10001 {
			return quote, chain, info, nil
		}
		return quote, chain, info, exchangeReadFailure("INSTRUMENT", err)
	}
	if instrument.Symbol != symbol || instrument.BaseCoin != asset.Symbol || instrument.QuoteCoin != quoteCoin || instrument.Status != "Trading" || unifiedOnly && !exchangeValidSpotInstrument(instrument, asset.Symbol, quoteCoin) {
		return quote, chain, info, exchangeReadFailure("INSTRUMENT", bybit.ErrInvalidResponse)
	}
	ticker, err := client.SpotTicker(ctx, symbol)
	if err != nil {
		return quote, chain, info, exchangeReadFailure("TICKER", err)
	}
	fee, err := client.SpotFeeRate(ctx, symbol)
	if err != nil {
		if errors.Is(err, binance.ErrFeeCurrency) {
			quote.TradingUnavailable = "Binance BNB fee payment is enabled for this pair. Change that fee setting at Binance before trading; this wallet does not authorize spending BNB. Deposit and withdrawal remain separate."
			return quote, chain, info, nil
		}
		return quote, chain, info, exchangeReadFailure("FEE", err)
	}
	if ticker.Symbol != symbol || fee.Symbol != symbol {
		return quote, chain, info, exchangeReadFailure("FEE", bybit.ErrInvalidResponse)
	}
	quote.Symbol, quote.LastPrice, quote.BidPrice, quote.AskPrice, quote.FeeRate = symbol, ticker.LastPrice, ticker.Bid1Price, ticker.Ask1Price, fee.TakerFeeRate
	quote.BasePrecision, quote.QuotePrecision, quote.MinOrderAmount, quote.MaxOrderQty = instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision, instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty
	quote.PricePrecision = instrument.PriceFilter.TickSize
	return quote, chain, info, nil
}
func (c *core) exchangeDepositAt(epoch uint64, client exchangeAPI, accountID, assetID, value string, expectations ...exchangeDepositExpectation) (exchangeResult, error) {
	if len(expectations) > 1 {
		return exchangeResult{}, errExchange
	}
	var expected exchangeDepositExpectation
	if len(expectations) == 1 {
		expected = expectations[0]
	}
	var wizard *exchange.WizardState
	if expected.WizardID != "" {
		if expected.Address == "" {
			return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		var status exchangePrivateStatus
		if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil || status.Wizard == nil || status.Wizard.ID != expected.WizardID || status.Wizard.Step != 1 || status.Wizard.DepositOperation != "" || status.Wizard.SourceAccount != accountID || status.Wizard.SourceAsset != assetID || status.Wizard.DepositAmount != value {
			return exchangeResult{}, errExchange
		}
		copy := *status.Wizard
		wizard = &copy
	}
	target, err := c.exchangeDepositTargetAt(epoch, client, accountID, assetID)
	if err != nil {
		return exchangeResult{}, err
	}
	if expected.Address != "" && (expected.Address != target.deposit.Address || expected.Memo != target.deposit.Tag) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_DEPOSIT_DESTINATION_CHANGED")
	}
	if expected.Address == "" && expected.Memo != "" {
		return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if wizard != nil {
		if !target.info.IsMaster || target.info.UTA != 1 {
			return exchangeResult{}, ipc.NewRequestError("EXCHANGE_UNIFIED_REQUIRED")
		}
		if !exchangePermission(target.info, "AccountTransfer") || !exchangePermission(target.info, "SpotTrade") || !exchangePermission(target.info, "Withdraw") || !exchangeWithdrawalRegionSupported(client.Endpoint()) {
			return exchangeResult{}, ipc.NewRequestError("EXCHANGE_WIZARD_PERMISSIONS")
		}
	}
	account, asset, adapter, chain, deposit := target.account, target.asset, target.adapter, target.chain, target.deposit
	if wizard == nil {
		reservation, lookupErr := c.accountPaymentReservationAt(epoch, account)
		if lookupErr != nil {
			return exchangeResult{}, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
		}
		if reservation != nil {
			return exchangeResult{}, ipc.NewRequestError("PAYMENT_PENDING")
		}
	}
	atomic, err := amount.Parse(value, asset.Decimals)
	if err != nil || atomic == "0" {
		return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if !exchangeAtLeast(value, chain.DepositMin) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_DEPOSIT_BELOW_MINIMUM")
	}

	transfer := model.Transfer{AccountID: account.ID, Asset: asset.ID, Recipient: deposit.Address, Amount: atomic, Memo: deposit.Tag}
	ctx, cancel := c.networkContextAt(45*time.Second, epoch)
	plan, err := adapter.Prepare(ctx, account, transfer)
	cancel()
	if err != nil {
		return exchangeResult{}, exchangeWalletFeeFailure(err)
	}
	if plan.ID == "" {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return exchangeResult{}, err
		}
		plan.ID = hex.EncodeToString(id[:])
	}
	if plan.Expires == 0 {
		plan.Expires = time.Now().Add(time.Minute).Unix()
	}
	if wizard != nil {
		wizard.DepositOperation = plan.ID
		if err = c.childCallAt(epoch, "exchangeWizardSave", *wizard, nil); err != nil {
			return exchangeResult{}, err
		}
	}
	prepareMethod, sendMethod := "prepare", "send"
	if service, known := exchange.ProviderForEndpoint(client.Endpoint()); known && service.ID == "bybit" {
		// This private path is selected only after authenticating and freezing
		// the exact Bybit deposit route; public wallet Send has no bypass flag.
		prepareMethod, sendMethod = "prepareBybitDeposit", "sendBybitDeposit"
	}
	if err = c.childCallAt(epoch, prepareMethod, plan, nil); err != nil {
		return exchangeResult{}, err
	}
	result, err := c.paymentAt(sendMethod, plan.ID, epoch)
	if err != nil {
		return exchangeResult{}, err
	}
	receipt, ok := result.(model.Receipt)
	if !ok {
		return exchangeResult{}, errExchange
	}
	message := "Original deposit status: " + receipt.State + ". Its identity is retained in encrypted operation records. Confirmation and Bybit credit are checked automatically in the wizard; no replacement deposit is sent."
	if account.Family == "ton" {
		message += " The submitted TON identifier is its signed external-message hash; its transaction hash is shown after chain confirmation."
		if plan.Memo == "" {
			message += " This verified deposit address explicitly requires no memo."
		} else {
			message += " The required deposit memo is included in the signed payment."
		}
	}
	return exchangeResult{ID: plan.ID, Kind: "deposit", State: receipt.State, TransactionID: receipt.Identity, Message: message}, nil
}
func exchangeAvailable(balances []exchangeBalance, kind, coin string) string {
	for _, b := range balances {
		if b.AccountType == kind && b.Coin == coin {
			return b.Available
		}
	}
	return ""
}
func exchangeFeeEstimate(quote exchangeQuote, value, side string) (string, string, error) {
	qty, e := exchangeAtomic(value)
	rate, f := exchangeAtomic(quote.FeeRate)
	price, g := exchangeAtomic(quote.LastPrice)
	if e != nil || f != nil || g != nil || qty.Sign() <= 0 || price.Sign() <= 0 || rate.Cmp(exchangeScale()) >= 0 || side != "Buy" && side != "Sell" {
		return "", "", errExchange
	}
	fee := new(big.Int)
	coin := quote.Coin
	if side == "Sell" {
		fee.Mul(qty, price)
		fee.Mul(fee, rate)
		fee.Div(fee, new(big.Int).Mul(exchangeScale(), exchangeScale()))
		coin = quote.QuoteCoin
		// Older internal callers construct USDT quotes without the newer field.
		if coin == "" {
			coin = "USDT"
		}
	} else {
		fee.Mul(qty, rate)
		fee.Div(fee, price)
	}
	formatted, err := exchangeDecimal(fee)
	if err != nil {
		return "", "", err
	}
	return formatted, coin, nil
}
func validateExchangeOrder(quote exchangeQuote, value, slippage string) error {
	qty, err := exchangeAtomic(value)
	slip, e := amount.Parse(slippage, 2)
	if err != nil || qty.Sign() <= 0 || e != nil {
		return errExchange
	}
	s, _ := amount.Atomic(slip)
	if s.Sign() <= 0 || s.Cmp(big.NewInt(100)) > 0 {
		return errExchange
	}
	step := quote.BasePrecision
	if quote.Side == "Buy" {
		step = quote.QuotePrecision
	}
	precision, err := exchangeAtomic(step)
	if err != nil || precision.Sign() <= 0 || new(big.Int).Mod(qty, precision).Sign() != 0 {
		return errExchange
	}
	minimum, err := exchangeAtomic(quote.MinOrderAmount)
	if err != nil {
		return errExchange
	}
	max, err := exchangeAtomic(quote.MaxOrderQty)
	if err != nil || max.Sign() <= 0 {
		return errExchange
	}
	if quote.Side == "Buy" {
		if qty.Cmp(minimum) < 0 {
			return errExchange
		}
		bid, err := exchangeAtomic(quote.BidPrice)
		if err != nil || bid.Sign() <= 0 {
			return errExchange
		}
		if new(big.Int).Mul(qty, exchangeScale()).Cmp(new(big.Int).Mul(max, bid)) > 0 {
			return errExchange
		}
	} else {
		bid, err := exchangeAtomic(quote.BidPrice)
		if err != nil || bid.Sign() <= 0 || qty.Cmp(max) > 0 {
			return errExchange
		}
		// Minimum notional is checked at the worst approved sell price.
		notional := new(big.Int).Mul(qty, bid)
		notional.Mul(notional, new(big.Int).Sub(big.NewInt(10000), s))
		notional.Div(notional, new(big.Int).Mul(exchangeScale(), big.NewInt(10000)))
		if notional.Cmp(minimum) < 0 {
			return errExchange
		}
	}
	return nil
}
func (c *core) ensureExchangeFunds(epoch uint64, client exchangeAPI, info bybit.APIKeyInformation, accountID, assetID, coin, value, target string) (*exchangeResult, error) {
	ctx, cancel := c.networkContextAt(30*time.Second, epoch)
	balances, err := exchangeBalances(ctx, client, coin)
	cancel()
	if err != nil {
		return nil, err
	}
	if err := exchangeBalancesUIDError(client, info, balances); err != nil {
		return nil, exchangeReadFailure("BALANCE", err)
	}
	available := exchangeAvailable(balances, target, coin)
	if exchangeAtLeast(available, value) {
		return nil, nil
	}
	if provider, known := exchange.ProviderForEndpoint(client.Endpoint()); known && provider.ID == "kucoin" {
		accountName := "Funding"
		if target == "UNIFIED" {
			accountName = "Spot"
		}
		return &exchangeResult{Kind: "transfer", State: "FUNDING_REQUIRED", Message: "Move the required " + value + " " + coin + " to your KuCoin " + accountName + " account first. Automatic internal transfer is unavailable because the Classic API has no verified exact status lookup. Refresh the balance before authorizing this operation."}, nil
	}
	if !exchangePermission(info, "AccountTransfer") {
		return nil, errExchange
	}
	from := "FUND"
	if target == "FUND" {
		from = "UNIFIED"
	}
	qty, err := exchangeAtomic(value)
	existing, e := exchangeAtomic(available)
	if err != nil || e != nil {
		return nil, errExchange
	}
	difference, err := exchangeDecimal(new(big.Int).Sub(qty, existing))
	if err != nil {
		return nil, err
	}
	if !exchangeAtLeast(exchangeAvailable(balances, from, coin), difference) {
		return nil, errExchange
	}
	transfer := bybit.TransferRequest{Coin: coin, Amount: difference, FromAccountType: from, ToAccountType: target}
	result, err := c.executeExchangeAt(epoch, client, exchangeIntent{Kind: "transfer", AccountID: accountID, AssetID: assetID, Transfer: &transfer, Fee: "0", FeeCoin: coin, transferObservation: ownTransferObservation(epoch, client, info, balances)})
	if err != nil {
		return nil, err
	}
	if result.State != "CONFIRMED" {
		return &result, nil
	}
	ctx, cancel = c.networkContextAt(30*time.Second, epoch)
	balances, err = exchangeBalances(ctx, client, coin)
	cancel()
	if err != nil {
		return nil, err
	}
	if err := exchangeBalancesUIDError(client, info, balances); err != nil {
		return nil, exchangeReadFailure("BALANCE", err)
	}
	if !exchangeAtLeast(exchangeAvailable(balances, target, coin), value) {
		return &exchangeResult{ID: result.ID, Kind: "transfer", State: "CONFIRMED", Message: "The internal transfer is confirmed. Refresh balances and approve a new swap/withdrawal only after the target balance is available."}, nil
	}
	return nil, nil
}
func (c *core) exchangeSwapAt(epoch uint64, client exchangeAPI, accountID, assetID, side, value, slippage string, selectedQuote ...string) (exchangeResult, error) {
	return c.exchangeSwapWizardAt(epoch, client, accountID, assetID, side, value, slippage, "", selectedQuote...)
}

func (c *core) exchangeSwapWizardAt(epoch uint64, client exchangeAPI, accountID, assetID, side, value, slippage string, wizardID string, selectedQuote ...string) (exchangeResult, error) {
	return c.exchangeSwapWithFundsAt(epoch, client, accountID, assetID, side, value, slippage, wizardID, false, selectedQuote...)
}

func (c *core) exchangeSwapWithFundsAt(epoch uint64, client exchangeAPI, accountID, assetID, side, value, slippage, wizardID string, unifiedOnly bool, selectedQuote ...string) (exchangeResult, error) {
	quote, _, info, err := c.exchangeQuoteModeAt(epoch, client, accountID, assetID, side, unifiedOnly, selectedQuote...)
	if err != nil {
		return exchangeResult{}, err
	}
	if quote.Symbol == "" || quote.TradingUnavailable != "" || !exchangePermission(info, "SpotTrade") || validateExchangeOrder(quote, value, slippage) != nil {
		return exchangeResult{}, errExchange
	}
	coin, unit := quote.Coin, "baseCoin"
	if side == "Buy" {
		coin, unit = quote.QuoteCoin, "quoteCoin"
	}
	fee, feeCoin, err := exchangeFeeEstimate(quote, value, side)
	if err != nil {
		return exchangeResult{}, err
	}
	order := bybit.SpotOrder{Category: "spot", Symbol: quote.Symbol, Side: side, OrderType: "Market", Qty: value, MarketUnit: unit, IsLeverage: 0, SlippageToleranceType: "Percent", SlippageTolerance: slippage}
	if quote.Provider != "" && quote.Provider != "bybit" {
		order, fee, feeCoin, err = exchangeIOCOrder(quote, order)
		if err != nil {
			return exchangeResult{}, err
		}
	}
	if unifiedOnly {
		if quote.Provider != "bybit" || wizardID != "" || info.UTA != 1 {
			return exchangeResult{}, ipc.NewRequestError("EXCHANGE_UNIFIED_REQUIRED")
		}
		if !exchangeAtLeast(exchangeAvailable(quote.Balances, "UNIFIED", coin), value) {
			return exchangeResult{}, ipc.NewRequestError("EXCHANGE_UNIFIED_INSUFFICIENT")
		}
	} else {
		if transfer, err := c.ensureExchangeFunds(epoch, client, info, accountID, assetID, coin, value, "UNIFIED"); err != nil {
			return exchangeResult{}, err
		} else if transfer != nil {
			return *transfer, nil
		}
	}
	intent := exchangeIntent{WizardID: wizardID, Kind: "swap", AccountID: accountID, AssetID: assetID, Order: &order, LastPrice: quote.LastPrice, Fee: fee, FeeCoin: feeCoin}
	if unifiedOnly {
		return c.executeExchangeCurrentFundsAt(epoch, client, intent)
	}
	return c.executeExchangeAt(epoch, client, intent)
}

func exchangeIOCOrder(quote exchangeQuote, order bybit.SpotOrder) (bybit.SpotOrder, string, string, error) {
	qty, e := exchangeAtomic(order.Qty)
	step, f := exchangeAtomic(quote.BasePrecision)
	tick, g := exchangeAtomic(quote.PricePrecision)
	slip, h := amount.Parse(order.SlippageTolerance, 2)
	bps, _ := new(big.Int).SetString(slip, 10)
	if e != nil || f != nil || g != nil || h != nil || bps == nil || bps.Sign() <= 0 || bps.Cmp(big.NewInt(100)) > 0 || qty.Sign() <= 0 || step.Sign() <= 0 || tick.Sign() <= 0 {
		return order, "", "", errExchange
	}
	priceText := quote.BidPrice
	if order.Side == "Buy" {
		priceText = quote.AskPrice
	}
	price, err := exchangeAtomic(priceText)
	if err != nil || price.Sign() <= 0 {
		return order, "", "", errExchange
	}
	factor := new(big.Int).Sub(big.NewInt(10000), bps)
	if order.Side == "Buy" {
		factor.Add(big.NewInt(10000), bps)
	}
	numerator := new(big.Int).Mul(price, factor)
	denominator := new(big.Int).Mul(big.NewInt(10000), tick)
	if order.Side == "Sell" {
		numerator.Add(numerator, new(big.Int).Sub(denominator, big.NewInt(1)))
	}
	price.Div(numerator, denominator)
	price.Mul(price, tick)
	if price.Sign() <= 0 {
		return order, "", "", errExchange
	}
	base := new(big.Int).Set(qty)
	rate, err := exchangeAtomic(quote.FeeRate)
	if err != nil || rate.Cmp(exchangeScale()) >= 0 {
		return order, "", "", errExchange
	}
	if order.Side == "Buy" {
		divisor := new(big.Int).Mul(price, step)
		budget := new(big.Int).Mul(qty, exchangeScale())
		if quote.Provider == "kucoin" {
			// KuCoin standard spot fees may use quote currency on a buy. Keep
			// the fee inside the original quote spending ceiling.
			budget.Mul(budget, exchangeScale())
			divisor.Mul(divisor, new(big.Int).Add(exchangeScale(), rate))
		}
		base.Div(budget, divisor)
		base.Mul(base, step)
	}
	if base.Sign() <= 0 || new(big.Int).Mod(base, step).Sign() != 0 {
		return order, "", "", errExchange
	}
	minimum, minErr := exchangeAtomic(quote.MinOrderAmount)
	maximum, maxErr := exchangeAtomic(quote.MaxOrderQty)
	if minErr != nil || maxErr != nil || maximum.Sign() <= 0 || base.Cmp(maximum) > 0 || new(big.Int).Mul(base, price).Cmp(new(big.Int).Mul(minimum, exchangeScale())) < 0 {
		return order, "", "", errExchange
	}
	baseText, err := exchangeDecimal(base)
	if err != nil {
		return order, "", "", err
	}
	limitText, err := exchangeDecimal(price)
	if err != nil {
		return order, "", "", err
	}
	order.OrderType, order.BaseQty, order.LimitPrice = "Limit", baseText, limitText
	// The signer assigns the durable ID after validating this exact policy.
	validation := order
	validation.OrderLinkID = "pending-exact-id"
	if exchange.ValidateIOCOrder(validation) != nil {
		return order, "", "", errExchange
	}
	feeCoin := quote.QuoteCoin
	fee := new(big.Int).Mul(base, price)
	fee.Mul(fee, rate)
	fee.Div(fee, new(big.Int).Mul(exchangeScale(), exchangeScale()))
	if order.Side == "Buy" && quote.Provider != "kucoin" {
		feeCoin = quote.Coin
		fee.Mul(base, rate)
		fee.Div(fee, exchangeScale())
	}
	feeText, err := exchangeDecimal(fee)
	return order, feeText, feeCoin, err
}
func (c *core) exchangeWithdrawAt(epoch uint64, client exchangeAPI, accountID, assetID, value string) (exchangeResult, error) {
	return c.exchangeWithdrawWizardAt(epoch, client, accountID, assetID, value, "")
}

func (c *core) exchangeWithdrawWizardAt(epoch uint64, client exchangeAPI, accountID, assetID, value string, wizardID string) (exchangeResult, error) {
	return c.exchangeWithdrawWithFundsAt(epoch, client, accountID, assetID, value, wizardID, false)
}

func (c *core) exchangeWithdrawWithFundsAt(epoch uint64, client exchangeAPI, accountID, assetID, value, wizardID string, existingFunds bool) (exchangeResult, error) {
	return c.exchangeWithdrawWithPolicyAt(epoch, client, accountID, assetID, value, wizardID, existingFunds, false)
}

func (c *core) exchangeWithdrawWithPolicyAt(epoch uint64, client exchangeAPI, accountID, assetID, value, wizardID string, existingFunds, fundingOnly bool) (exchangeResult, error) {
	return c.exchangeWithdrawWithPolicyModeAt(epoch, client, accountID, assetID, value, wizardID, existingFunds, fundingOnly, "")
}

func (c *core) exchangeWithdrawWithPolicyModeAt(epoch uint64, client exchangeAPI, accountID, assetID, value, wizardID string, existingFunds, fundingOnly bool, automaticID string) (exchangeResult, error) {
	if fundingOnly && (!existingFunds || wizardID != "") {
		return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	var quote exchangeQuote
	var chain bybit.Chain
	var info bybit.APIKeyInformation
	var err error
	if wizardID != "" || existingFunds {
		quote, chain, info, err = c.exchangeWithdrawalQuoteAt(epoch, client, accountID, assetID)
	} else {
		quote, chain, info, err = c.exchangeQuoteAt(epoch, client, accountID, assetID, "Sell")
	}
	if err != nil {
		return exchangeResult{}, err
	}
	if !quote.Route.Supported || !quote.Route.WithdrawEnabled || !exchangeWithdrawalAuthority(quote.Provider, info) || !exchangePermission(info, "Withdraw") || chain.WithdrawFee == "" || !exchangeAtLeast(value, chain.WithdrawMin) {
		return exchangeResult{}, errExchange
	}
	account, asset, _, err := c.exchangeWithdrawalAsset(accountID, assetID)
	if err != nil {
		return exchangeResult{}, err
	}
	if policy, ok := client.(interface{ WithdrawalAllowed(context.Context) error }); ok {
		ctx, cancel := c.networkContextAt(30*time.Second, epoch)
		err = policy.WithdrawalAllowed(ctx)
		cancel()
		if err != nil {
			return exchangeResult{}, err
		}
	}
	precision, err := strconv.ParseUint(chain.MinAccuracy, 10, 8)
	if err != nil || precision > 36 {
		return exchangeResult{}, errExchange
	}
	if precision > uint64(asset.Decimals) {
		precision = uint64(asset.Decimals)
	}
	atomic, err := amount.Parse(value, uint8(precision))
	if err != nil || atomic == "0" {
		return exchangeResult{}, errExchange
	}
	fee, e := exchangeWithdrawalFee(value, chain.WithdrawFee, chain.WithdrawPercentageFee, uint8(precision))
	fundsValue, target := value, "FUND"
	if quote.Provider != "" && quote.Provider != "bybit" {
		fee, e = exchangeNativeWithdrawalFee(value, chain.WithdrawFee, chain.WithdrawPercentageFee, uint8(precision))
		if e == nil {
			gross, _ := exchangeAtomic(value)
			cost, _ := exchangeAtomic(fee)
			fundsValue, e = exchangeDecimal(new(big.Int).Add(gross, cost))
		}
	}
	if e != nil || chain.WithdrawMax != "-1" && !exchangeAtLeast(chain.WithdrawMax, value) {
		return exchangeResult{}, errExchange
	}
	if fundingOnly {
		// Step 5 authorizes a Funding withdrawal only. Do not ask for, infer,
		// prepare or send an internal transfer from Unified in this action.
		if quote.Provider != "bybit" {
			return exchangeResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		ctx, cancel := c.networkContextAt(30*time.Second, epoch)
		available, err := c.exchangeOwnedFundingAvailable(ctx, client, info, asset.Symbol)
		cancel()
		if err != nil {
			return exchangeResult{}, exchangeReadFailure("BALANCE", err)
		}
		if !exchangeAtLeast(available, fundsValue) {
			return exchangeResult{}, ipc.NewRequestError("EXCHANGE_FUNDING_INSUFFICIENT")
		}
	} else {
		if transfer, err := c.ensureExchangeFunds(epoch, client, info, accountID, assetID, asset.Symbol, fundsValue, target); err != nil {
			return exchangeResult{}, err
		} else if transfer != nil {
			return *transfer, nil
		}
	}
	w := bybit.WithdrawalRequest{Coin: asset.Symbol, Chain: chain.Chain, Address: account.Address, Amount: value, ForceChain: 1, AccountType: "FUND", FeeType: 1}
	if quote.Provider == "binance" {
		w.FeeType = 0
		w.FeeMode = "binance-native"
	} else if quote.Provider == "kucoin" {
		w.FeeType = 0
		w.FeeMode = "kucoin-external"
	}
	intent := exchangeIntent{WizardID: wizardID, Kind: "withdraw", AccountID: accountID, AssetID: assetID, Withdrawal: &w, Fee: fee, FeeCoin: asset.Symbol, ChainType: chain.ChainType, ContractAddress: chain.ContractAddress}
	intent.automaticID, intent.automaticStage = automaticID, 5
	if fundingOnly {
		intent.withdrawalUID = info.UserID
		return c.executeExchangeCurrentFundsAt(epoch, client, intent)
	}
	return c.executeExchangeAt(epoch, client, intent)
}

func exchangeNativeWithdrawalFee(value, fixed, percentage string, precision uint8) (string, error) {
	qty, e := exchangeAtomic(value)
	flat, f := exchangeAtomic(fixed)
	rate, g := exchangeAtomic(percentage)
	if e != nil || f != nil || g != nil || precision > 36 || qty.Sign() <= 0 || rate.Cmp(exchangeScale()) >= 0 {
		return "", errExchange
	}
	fee := new(big.Int).Mul(qty, rate)
	fee.Add(fee, new(big.Int).Sub(exchangeScale(), big.NewInt(1)))
	fee.Div(fee, exchangeScale())
	fee.Add(fee, flat)
	step := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(36-precision)), nil)
	fee.Add(fee, new(big.Int).Sub(step, big.NewInt(1)))
	fee.Div(fee, step)
	fee.Mul(fee, step)
	return exchangeDecimal(fee)
}

// Bybit's documented feeType=1 formula is fixed+(input-fixed)*rate.
// Round the estimate upward at the withdrawal precision, without rounding the
// user's amount. The service still determines its actual fee at processing.
func exchangeWithdrawalFee(value, fixed, percentage string, precision uint8) (string, error) {
	gross, e := exchangeAtomic(value)
	flat, f := exchangeAtomic(fixed)
	rate, g := exchangeAtomic(percentage)
	if e != nil || f != nil || g != nil || precision > 36 || gross.Cmp(flat) <= 0 || rate.Cmp(exchangeScale()) >= 0 {
		return "", errExchange
	}
	fee := new(big.Int).Sub(gross, flat)
	fee.Mul(fee, rate)
	fee.Add(fee, new(big.Int).Sub(exchangeScale(), big.NewInt(1)))
	fee.Div(fee, exchangeScale())
	fee.Add(fee, flat)
	step := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(36-precision)), nil)
	fee.Add(fee, new(big.Int).Sub(step, big.NewInt(1)))
	fee.Div(fee, step)
	fee.Mul(fee, step)
	if fee.Cmp(gross) >= 0 {
		return "", errExchange
	}
	return exchangeDecimal(fee)
}
func (c *core) updateExchangeAt(epoch uint64, id, state, externalID string) (vault.ExchangeOperation, error) {
	var operation vault.ExchangeOperation
	err := c.childCallAt(epoch, "exchangeUpdate", struct {
		ID         string `json:"id"`
		State      string `json:"state"`
		ExternalID string `json:"externalId"`
	}{id, state, externalID}, &operation)
	return operation, err
}
func (c *core) executeExchangeAt(epoch uint64, client exchangeAPI, intent exchangeIntent) (exchangeResult, error) {
	return c.executeExchangeModeAt(epoch, client, intent, false)
}

func (c *core) executeExchangeCurrentFundsAt(epoch uint64, client exchangeAPI, intent exchangeIntent) (exchangeResult, error) {
	return c.executeExchangeModeAt(epoch, client, intent, true)
}

func (c *core) executeExchangeModeAt(epoch uint64, client exchangeAPI, intent exchangeIntent, currentFunds bool) (exchangeResult, error) {
	if intent.automaticID != "" && !c.automaticSwapCapabilityCurrent(epoch, intent.automaticID) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	if err := c.verifyOwnBybitTransferAt(epoch, client, intent); err != nil {
		return exchangeResult{}, err
	}
	prepareMethod := "exchangePrepare"
	if currentFunds {
		prepareMethod = "exchangePrepareCurrentFunds"
	}
	var prepareBody any = intent
	if intent.venue != nil {
		prepareMethod = "exchangePrepareVenue"
		prepareBody = venuePrepareBody(intent)
	}
	if intent.automaticID != "" {
		prepareMethod = "exchangeAutomaticPrepare"
		prepareBody = struct {
			WorkflowID string         `json:"workflowId"`
			Stage      int            `json:"stage"`
			Intent     exchangeIntent `json:"intent"`
		}{intent.automaticID, intent.automaticStage, intent}
	}
	var operation vault.ExchangeOperation
	if err := c.childCallAt(epoch, prepareMethod, prepareBody, &operation); err != nil {
		return exchangeResult{}, err
	}
	if intent.automaticID != "" {
		c.markAutomaticSwapOperation(epoch, intent.automaticID, intent.automaticStage, operation.ID)
		if !c.automaticSwapCapabilityCurrent(epoch, intent.automaticID) {
			return exchangeResult{ID: operation.ID, Kind: operation.Kind}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
	}
	if intent.venue != nil && (operation.State != "PREPARED" || !validPreparedVenue(operation, intent, client.Endpoint())) {
		return exchangeResult{}, errExchange
	}
	if intent.ReceivingAsset != nil && (operation.ReceivingAsset == nil || *operation.ReceivingAsset != *intent.ReceivingAsset || operation.State != "PREPARED" || operation.AccountID != intent.AccountID || operation.AssetID != intent.AssetID || operation.Endpoint != client.Endpoint() || operation.Digest != vault.ExchangeDigest(operation)) {
		return exchangeResult{}, errExchange
	}
	prepared := operation
	authorizeMethod := "exchangeAuthorize"
	var authorizeBody any = struct {
		ID string `json:"id"`
	}{operation.ID}
	if intent.automaticID != "" {
		authorizeMethod = "exchangeAutomaticAuthorize"
		authorizeBody = struct {
			WorkflowID string `json:"workflowId"`
			Stage      int    `json:"stage"`
			ID         string `json:"id"`
		}{intent.automaticID, intent.automaticStage, operation.ID}
	}
	if err := c.childCallAt(epoch, authorizeMethod, authorizeBody, &operation); err != nil {
		return exchangeResult{}, err
	}
	if intent.ReceivingAsset != nil && !sameAuthorizedReceivingWithdrawal(prepared, operation) {
		return exchangeResult{}, errExchange
	}
	if intent.venue != nil {
		if operation.State != "AUTHORIZED" || operation.ID != prepared.ID || operation.Digest != prepared.Digest || operation.Payload != prepared.Payload || operation.ExternalID != "" || !validPreparedVenue(operation, intent, client.Endpoint()) {
			return exchangeResult{}, errExchange
		}
		if err := c.recheckVenueBeforeSubmit(epoch, client, operation); err != nil {
			if failure := c.childCallAt(epoch, "exchangeCancel", struct {
				ID string `json:"id"`
			}{operation.ID}, nil); failure != nil {
				return exchangeResult{}, failure
			}
			return exchangeResult{}, err
		}
		var err error
		client, err = venueTradeClientFor(client, operation)
		if err != nil {
			return exchangeResult{}, err
		}
	}
	if currentFunds && operation.Kind == "withdraw" {
		if err := c.recheckOwnedWithdrawalBeforeSubmit(epoch, client, operation, intent.withdrawalUID); err != nil {
			if cancelErr := c.childCallAt(epoch, "exchangeCancel", struct {
				ID string `json:"id"`
			}{operation.ID}, nil); cancelErr != nil {
				return exchangeResult{}, cancelErr
			}
			return exchangeResult{}, err
		}
	}
	ctx, cancel := c.networkContextAt(30*time.Second, epoch)
	defer cancel()
	if intent.automaticID != "" && !c.automaticSwapCapabilityCurrent(epoch, intent.automaticID) {
		return exchangeResult{ID: operation.ID, Kind: operation.Kind}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	externalID := ""
	var err error
	switch operation.Kind {
	case "swap":
		var order bybit.SpotOrder
		if strictjson.Decode([]byte(operation.Payload), &order) != nil {
			return exchangeResult{}, errExchange
		}
		var ack bybit.OrderAcknowledgement
		ack, err = client.CreateOrder(ctx, order)
		externalID = ack.OrderID
	case "transfer":
		var transfer bybit.TransferRequest
		if strictjson.Decode([]byte(operation.Payload), &transfer) != nil {
			return exchangeResult{}, errExchange
		}
		var ack bybit.TransferAcknowledgement
		ack, err = client.Transfer(ctx, transfer)
		externalID = ack.TransferID
	case "withdraw":
		var withdrawal bybit.WithdrawalRequest
		if strictjson.Decode([]byte(operation.Payload), &withdrawal) != nil {
			return exchangeResult{}, errExchange
		}
		var ack bybit.WithdrawalAcknowledgement
		ack, err = client.Withdraw(ctx, withdrawal)
		externalID = ack.ID
	default:
		return exchangeResult{}, errExchange
	}
	state := "PENDING"
	if err != nil {
		var apiError *bybit.APIError
		if service, ok := exchange.ProviderForEndpoint(client.Endpoint()); ok && service.ID == "bybit" && !errors.Is(err, bybit.ErrAuthorization) && errors.As(err, &apiError) && apiError.HTTPStatus == 0 {
			if message := exchangeRejectionMessage(apiError.Code); message != "" && (!withdrawalOnlyRejection(apiError.Code) || operation.Kind == "withdraw") {
				var rejected vault.ExchangeOperation
				failure := c.childCallAt(epoch, "exchangeReject", struct {
					ID   string `json:"id"`
					Code int64  `json:"code"`
				}{operation.ID, apiError.Code}, &rejected)
				if failure != nil {
					return exchangeResult{}, failure
				}
				return exchangeResult{ID: operation.ID, Kind: operation.Kind, State: rejected.State, Message: message, Code: exchangeRejectionCode(apiError.Code)}, nil
			}
		}
		state = "UNKNOWN"
		externalID = ""
	}
	updated, persistErr := c.updateExchangeAt(epoch, operation.ID, state, externalID)
	if persistErr != nil {
		return exchangeResult{}, persistErr
	}
	if state == "UNKNOWN" && operation.CurrentFunds {
		code := publicRequestErrorCode(err)
		if operation.Kind == "withdraw" {
			code = "EXCHANGE_WITHDRAWAL_UNKNOWN"
		}
		return exchangeResult{ID: operation.ID, Kind: operation.Kind, State: state, Message: "The service did not return a confirmed result. This separate request remains in local history and is not retried automatically.", Code: code}, nil
	}
	if state == "UNKNOWN" {
		return exchangeResult{ID: operation.ID, Kind: operation.Kind, State: state, Message: "The request result is unknown. Its original operation is retained and new exchange writes are blocked. Reconcile it; never create a replacement after a timeout. A missing acknowledgement can only be recovered when the selected service exposes the exact original request identity."}, nil
	}
	return c.reconcileExchangeAt(epoch, client, updated)
}

func exchangeRejectionMessage(code int64) string {
	switch code {
	case 10001:
		return "Bybit rejected the request parameters before acceptance. Check amount limits, the exact whitelisted destination and any regional withdrawal requirements."
	case 10003:
		return "Bybit rejected the API key. Check the account's regional API endpoint and key validity."
	case 10004:
		return "Bybit rejected request authentication. Check the API key and secret in the dedicated connection dialog."
	case 10005:
		return "Bybit denied the required API permission. Adjust the key permissions in Bybit before approving another operation."
	case 131093:
		return "Bybit refused this withdrawal because its exact destination is not in the withdrawal address whitelist. Add the exact network, address and memo in Bybit, then check its address status. No accepted withdrawal is established by this refusal."
	case 131098:
		return "Bybit refused this withdrawal because the newly added destination is not yet available for withdrawals. Check the address's restriction in Bybit; this response does not establish an accepted withdrawal."
	case 131089:
		return "Bybit refused this withdrawal because a sensitive account operation triggered a 24-hour withdrawal restriction. Check the account restriction in Bybit; this response does not establish an accepted withdrawal."
	}
	return ""
}

func withdrawalOnlyRejection(code int64) bool {
	return code == 131093 || code == 131098 || code == 131089
}

func exchangeRejectionCode(code int64) string {
	if exchangeRejectionMessage(code) == "" {
		return ""
	}
	return "EXCHANGE_BYBIT_" + strconv.FormatInt(code, 10)
}
func (c *core) reconcileExchangeAt(epoch uint64, client exchangeAPI, operation vault.ExchangeOperation) (exchangeResult, error) {
	if operation.Venue != nil {
		var err error
		client, err = venueTradeClientFor(client, operation)
		if err != nil {
			return exchangeResult{}, err
		}
		ctx, cancel := c.networkContextAt(30*time.Second, epoch)
		info, readErr := client.APIKeyInfo(ctx)
		cancel()
		if readErr != nil || strconv.FormatInt(info.UserID, 10) != operation.Venue.UID {
			if readErr == nil {
				readErr = bybit.ErrInvalidResponse
			}
			return exchangeResult{}, exchangeReadFailure("KEY", readErr)
		}
	}
	result := exchangeResult{ID: operation.ID, Kind: operation.Kind, State: operation.State, RemoteID: operation.ExternalID}
	if operation.Venue != nil {
		result.Symbol, result.BaseCoin, result.QuoteCoin = operation.Venue.Symbol, operation.Venue.BaseCoin, operation.Venue.QuoteCoin
	}
	// A resumed wizard needs the original executed amounts and fees, which
	// aren't part of the immutable operation payload. Re-read this exact order
	// and executions; never replace it or reopen its terminal local state.
	settledSwap := operation.State == "CONFIRMED" && operation.Kind == "swap"
	if operation.State == "CONFIRMED" && !settledSwap || operation.State == "FAILED" || operation.State == "CANCELLED" {
		if operation.Kind == "withdraw" && operation.State == "CONFIRMED" {
			result.State = "EXCHANGE_COMPLETED"
		}
		result.Message = "Recorded exchange result. A completed withdrawal is the exchange's report, not independent on-chain finality."
		if operation.State == "FAILED" && operation.RejectionCode != 0 {
			result.Message, result.Code = exchangeRejectionMessage(operation.RejectionCode), exchangeRejectionCode(operation.RejectionCode)
		}
		return result, nil
	}
	if !settledSwap && operation.State != "SUBMITTING" && operation.State != "UNKNOWN" && operation.State != "PENDING" {
		return result, errExchange
	}
	ctx, cancel := c.networkContextAt(45*time.Second, epoch)
	defer cancel()
	state := "UNKNOWN"
	externalID := operation.ExternalID
	provider, _ := exchange.ProviderForEndpoint(operation.Endpoint)
	// A successful create acknowledgement is evidence that this exact request
	// exists at Bybit, even when its asynchronous status/fills are not visible
	// yet. A failed follow-up read cannot erase that acknowledgement.
	if provider.ID == "bybit" && externalID != "" {
		state = "PENDING"
	}
	switch operation.Kind {
	case "swap":
		var request bybit.SpotOrder
		if strictjson.Decode([]byte(operation.Payload), &request) != nil || request.OrderLinkID == "" || request.Symbol == "" {
			return result, errExchange
		}
		order, err := client.FindOrder(ctx, request.Symbol, request.OrderLinkID)
		if err != nil || order == nil {
			if err != nil {
				result.Code = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", err))
				result.Message = "The original order's status could not be verified. Its original request identity is retained; no order was sent again."
			} else if provider.ID == "bybit" && externalID == "" {
				result.Code = "EXCHANGE_AUTOMATIC_ORDER_UNCONFIRMED"
				result.Message = "Bybit has not returned this original order by its exact request ID, and no acknowledgement was recorded. Its outcome remains unconfirmed. Resume checks that same ID; it does not send another order."
			}
			break
		}
		quantity, unit := request.Qty, request.MarketUnit
		if request.LimitPrice != "" {
			quantity, unit = request.BaseQty, "baseCoin"
		}
		if order.OrderLinkID != request.OrderLinkID || order.Symbol != request.Symbol || order.Side != request.Side || !sameExchangeAmount(order.Qty, quantity) || order.MarketUnit != unit || order.OrderType != request.OrderType || order.IsLeverage != "0" || externalID != "" && order.OrderID != externalID || request.LimitPrice != "" && (!sameExchangeAmount(order.BaseQty, request.BaseQty) || !sameExchangeAmount(order.LimitPrice, request.LimitPrice) || order.TimeInForce != "IOC") {
			result.Code = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", bybit.ErrInvalidResponse))
			result.Message = "The returned order record does not match the original request. Completion is unverified; the original identity was not replaced."
			break
		}
		externalID = order.OrderID
		switch order.OrderStatus {
		case "New", "Created", "Untriggered", "Triggered", "PartiallyFilled":
			state = "PENDING"
		case "Filled", "Cancelled", "Canceled", "PartiallyFilledCanceled", "Rejected", "Deactivated":
			base, quote, fees, err := verifiedExchangeExecutions(ctx, client, request, *order, operation.Venue)
			if err != nil {
				result.Code = publicRequestErrorCode(exchangeReadFailure("EXECUTIONS", err))
				result.Message = "The original order was found, but its exact executed amounts and fees could not yet be verified. No completion was assumed and no new order was sent."
				break
			}
			result.FilledBase, result.FilledQuote, result.Fees = base, quote, fees
			switch order.OrderStatus {
			case "Filled":
				if base == "0" {
					break
				}
				state = "CONFIRMED"
				result.Message = "Spot execution and fee records match the original order; the executed price may differ from the last quote."
			case "Cancelled", "Canceled", "PartiallyFilledCanceled", "Rejected", "Deactivated":
				state = "FAILED"
				result.Message = "The exchange confirms the unfilled order is terminal."
				if base != "0" {
					state = "CONFIRMED"
					result.Message = "The order filled partially and the remainder was cancelled. Only the reported executed amounts were exchanged."
				}
			}
		default:
			result.Code = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", bybit.ErrInvalidResponse))
			result.Message = "The original order was found with an unrecognized status. Its completion remains unverified; no new order was sent."
		}
	case "transfer":
		var request bybit.TransferRequest
		if strictjson.Decode([]byte(operation.Payload), &request) != nil || request.TransferID == "" {
			return result, errExchange
		}
		var record *bybit.TransferRecord
		var err error
		if native, ok := client.(interface {
			TransferStatusFor(context.Context, bybit.TransferRequest, string) (*bybit.TransferRecord, error)
		}); ok {
			record, err = native.TransferStatusFor(ctx, request, externalID)
		} else {
			record, err = client.TransferStatus(ctx, request.TransferID)
		}
		if err != nil || record == nil {
			if err != nil {
				result.Code = publicRequestErrorCode(exchangeReadFailure("TRANSFER_STATUS", err))
				result.Message = "The original internal transfer's status could not be verified. Its original request identity is retained; no transfer was sent again."
			}
			break
		}
		if record.TransferID != request.TransferID || record.Coin != request.Coin || !sameExchangeAmount(record.Amount, request.Amount) || record.FromAccountType != request.FromAccountType || record.ToAccountType != request.ToAccountType {
			result.Code = publicRequestErrorCode(exchangeReadFailure("TRANSFER_STATUS", bybit.ErrInvalidResponse))
			result.Message = "The returned internal transfer record does not match the original request. Completion is unverified; the original identity was not replaced."
			break
		}
		if externalID == "" {
			externalID = record.TransferID
		}
		switch record.Status {
		case "SUCCESS":
			state = "CONFIRMED"
			result.Message = "The exact internal Funding/spot transfer is confirmed."
		case "FAILED":
			state = "FAILED"
		case "PENDING":
			state = "PENDING"
		}
	case "withdraw":
		var request bybit.WithdrawalRequest
		if strictjson.Decode([]byte(operation.Payload), &request) != nil || request.Coin == "" || request.Chain == "" || request.Address == "" || request.RequestID == "" {
			return result, errExchange
		}
		var page bybit.WithdrawalPage
		var err error
		if native, ok := client.(interface {
			WithdrawalRecordsFor(context.Context, bybit.WithdrawalRequest, string, string) (bybit.WithdrawalPage, error)
		}); ok {
			// Some services expose the original client request ID. Their adapter
			// must query that exact identity, never amount/address/time heuristics.
			page, err = native.WithdrawalRecordsFor(ctx, request, externalID, "")
		} else {
			if externalID == "" {
				result.Message = "Withdrawal acknowledgement was lost. This service does not expose a safe original-request lookup here; do not retry or infer a match from amount/address. Verify the original request independently with the exchange."
				break
			}
			page, err = client.WithdrawalRecords(ctx, request.Coin, externalID, "")
		}
		if err != nil {
			result.Code = publicRequestErrorCode(exchangeReadFailure("WITHDRAWALS", err))
			result.Message = "The original withdrawal status could not be verified. Its original identity is retained; the request was not sent again."
			break
		}
		// Bybit may include generic pagination metadata for an exact, globally
		// unique withdrawID query. Its bounded client already checks that every
		// returned row has that ID; the original acknowledgement and all record
		// fields below still have to match. A cursor alone cannot hide this
		// exact withdrawal's successful result or cause another withdrawal.
		if len(page.Rows) != 1 || provider.ID != "bybit" && page.NextPageCursor != "" {
			break
		}
		record := page.Rows[0]
		if record.WithdrawID == "" || externalID != "" && record.WithdrawID != externalID || record.Coin != request.Coin || record.Chain != request.Chain || record.ToAddress != request.Address || record.Tag != request.Tag {
			result.Code = publicRequestErrorCode(exchangeReadFailure("WITHDRAWALS", bybit.ErrInvalidResponse))
			result.Message = "The returned withdrawal record does not match the original request. Completion is unverified; the original identity was not replaced."
			break
		}
		if request.FeeMode == "binance-native" && record.RequestID != request.RequestID || externalID == "" && record.RequestID != request.RequestID {
			return result, errExchange
		}
		externalID = record.WithdrawID
		// The record API does not define whether `amount` is gross or net for
		// feeType=1. Never invent that relation or infer an on-chain credit.
		if _, e := exchangeAtomic(record.Amount); e != nil {
			result.Code = publicRequestErrorCode(exchangeReadFailure("WITHDRAWALS", bybit.ErrInvalidResponse))
			result.Message = "The original withdrawal's reported amount is invalid. Completion remains unverified; its original identity is retained."
			break
		}
		if _, e := exchangeAtomic(record.WithdrawFee); e != nil {
			result.Code = publicRequestErrorCode(exchangeReadFailure("WITHDRAWALS", bybit.ErrInvalidResponse))
			result.Message = "The original withdrawal's reported fee is invalid. Completion remains unverified; its original identity is retained."
			break
		}
		result.ReportedAmount, result.ReportedFee = record.Amount, record.WithdrawFee
		result.TransactionID = record.TxID
		switch record.Status {
		case "success", "successConfirmed":
			state = "CONFIRMED"
			result.Message = "The exchange reports this exact withdrawal completed. This does not independently establish on-chain credit/finality; refresh the destination wallet balance."
		case "SecurityCheck", "Pending", "BlockchainConfirmed", "MoreInformationRequired", "Unknown":
			state = "PENDING"
			_, result.Message = providerWithdrawalReason(record.Status)
		case "CancelByUser", "Reject", "Fail":
			state = "FAILED"
			_, result.Message = providerWithdrawalReason(record.Status)
			result.Code = "EXCHANGE_WITHDRAWAL_REJECTED"
			if record.Status == "Fail" {
				result.Code = "EXCHANGE_WITHDRAWAL_FAILED"
			}
		}
	default:
		return result, errExchange
	}
	if provider.ID == "bybit" && state == "UNKNOWN" && externalID != "" {
		state = "PENDING" // An exact provider record also establishes existence.
	}
	if settledSwap {
		if state != "CONFIRMED" || externalID != operation.ExternalID || result.FilledBase == "" || result.FilledQuote == "" {
			return result, exchangeReadFailure("EXECUTIONS", bybit.ErrInvalidResponse)
		}
		return result, nil
	}
	updated, err := c.updateExchangeAt(epoch, operation.ID, state, externalID)
	if err != nil {
		return result, err
	}
	result.State, result.RemoteID = updated.State, updated.ExternalID
	if operation.Kind == "withdraw" && result.State == "CONFIRMED" {
		result.State = "EXCHANGE_COMPLETED"
	}
	if result.Message == "" {
		if result.State == "PENDING" && provider.ID == "bybit" && result.RemoteID != "" {
			result.Message = "Bybit acknowledged or recorded this original request. Its exact completion is still being checked; no replacement was created."
		} else {
			result.Message = "No complete exact exchange result is established. Reconcile this original operation; no replacement was created."
		}
	}
	return result, nil
}
func sameExchangeAmount(a, b string) bool {
	x, e := exchangeAtomic(a)
	y, f := exchangeAtomic(b)
	return e == nil && f == nil && x.Cmp(y) == 0
}
func verifiedExchangeExecutions(ctx context.Context, client exchangeAPI, request bybit.SpotOrder, order bybit.Order, venue ...*exchange.VenueLedger) (string, string, map[string]string, error) {
	base, quote := new(big.Int), new(big.Int)
	fees := map[string]*big.Int{}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	cursor := ""
	baseCoin, feeCoin, validPair := bybit.SpotPair(request.Symbol)
	if len(venue) == 1 && venue[0] != nil {
		identity := venue[0]
		validPair = identity.Valid("swap") && identity.Symbol == request.Symbol
		baseCoin, feeCoin = identity.BaseCoin, identity.QuoteCoin
	}
	provider, _ := exchange.ProviderForEndpoint(client.Endpoint())
	invalid := func(field string) error {
		if provider.ID == "bybit" {
			return bybit.NewSpotResponseError(field)
		}
		return errExchange
	}
	if !validPair {
		return "", "", nil, invalid("IDENTITY")
	}
	if request.Side == "Buy" && provider.ID != "kucoin" {
		feeCoin = baseCoin
	}
	for pageIndex := 0; pageIndex < 32; pageIndex++ {
		page, err := client.Executions(ctx, request.Symbol, request.OrderLinkID, cursor)
		if err != nil {
			return "", "", nil, err
		}
		if page.Category != "spot" {
			return "", "", nil, invalid("CATEGORY")
		}
		for _, fill := range page.List {
			if fill.OrderID != order.OrderID || fill.OrderLinkID != request.OrderLinkID || fill.Symbol != request.Symbol || seen[fill.ExecID] || fill.ExecID == "" {
				return "", "", nil, invalid("IDENTITY")
			}
			if fill.Side != request.Side {
				return "", "", nil, invalid("SIDE")
			}
			if fill.OrderType != request.OrderType {
				return "", "", nil, invalid("ORDER_TYPE")
			}
			seen[fill.ExecID] = true
			qty, e := exchangeAtomic(fill.ExecQty)
			value, f := exchangeAtomic(fill.ExecValue)
			fee, g := exchangeAtomic(fill.ExecFee)
			price, h := exchangeAtomic(fill.ExecPrice)
			if e != nil || qty.Sign() <= 0 {
				return "", "", nil, invalid("EXEC_QTY")
			}
			if f != nil || value.Sign() <= 0 {
				return "", "", nil, invalid("EXEC_VALUE")
			}
			if g != nil {
				return "", "", nil, invalid("EXEC_FEE")
			}
			if h != nil || price.Sign() <= 0 {
				return "", "", nil, invalid("EXEC_PRICE")
			}
			if fill.FeeCurrency != feeCoin {
				return "", "", nil, invalid("FEE_CURRENCY")
			}
			if request.LimitPrice != "" {
				limit, err := exchangeAtomic(request.LimitPrice)
				if err != nil || request.Side == "Buy" && price.Cmp(limit) > 0 || request.Side == "Sell" && price.Cmp(limit) < 0 {
					return "", "", nil, invalid("EXEC_PRICE")
				}
				if fill.OrderQty != "" && !sameExchangeAmount(fill.OrderQty, request.BaseQty) {
					return "", "", nil, invalid("ORDER_QTY")
				}
			}
			base.Add(base, qty)
			quote.Add(quote, value)
			if fees[fill.FeeCurrency] == nil {
				fees[fill.FeeCurrency] = new(big.Int)
			}
			fees[fill.FeeCurrency].Add(fees[fill.FeeCurrency], fee)
			extraFees, err := bybit.ExecutionExtraFees(fill.ExtraFees)
			if err != nil {
				if provider.ID == "bybit" {
					return "", "", nil, invalid("EXTRA_FEES")
				}
				return "", "", nil, err
			}
			for _, extra := range extraFees {
				if extra.FeeCoin != feeCoin {
					return "", "", nil, invalid("FEE_CURRENCY")
				}
				tax, err := exchangeAtomic(extra.Fee)
				if err != nil {
					if provider.ID == "bybit" {
						return "", "", nil, invalid("EXTRA_FEES")
					}
					return "", "", nil, err
				}
				fees[feeCoin].Add(fees[feeCoin], tax)
			}
		}
		if page.NextPageCursor == "" {
			baseText, err := exchangeDecimal(base)
			if err != nil {
				return "", "", nil, err
			}
			quoteText, err := exchangeDecimal(quote)
			if err != nil {
				return "", "", nil, err
			}
			if !sameExchangeAmount(baseText, order.CumExecQty) {
				return "", "", nil, invalid("CUM_EXEC_QTY")
			}
			if !sameExchangeAmount(quoteText, order.CumExecValue) {
				return "", "", nil, invalid("CUM_EXEC_VALUE")
			}
			out := map[string]string{}
			for coin, fee := range fees {
				formatted, err := exchangeDecimal(fee)
				if err != nil {
					return "", "", nil, err
				}
				out[coin] = formatted
			}
			spend, _ := exchangeAtomic(request.Qty)
			if request.LimitPrice != "" {
				maximum, err := exchangeAtomic(request.BaseQty)
				if err != nil || base.Cmp(maximum) > 0 || order.OrderStatus == "Filled" && base.Cmp(maximum) != 0 {
					return "", "", nil, errExchange
				}
			}
			received := quote
			if request.Side == "Buy" && feeCoin == baseCoin {
				received = base
			}
			if charged := fees[feeCoin]; charged != nil && charged.Cmp(received) > 0 {
				return "", "", nil, invalid("EXEC_FEE")
			}
			if request.Side == "Sell" {
				if base.Cmp(spend) > 0 || order.OrderStatus == "Filled" && base.Cmp(spend) != 0 {
					return "", "", nil, errExchange
				}
			} else {
				charged := new(big.Int).Set(quote)
				if provider.ID == "kucoin" && fees[feeCoin] != nil {
					charged.Add(charged, fees[feeCoin])
				}
				if charged.Cmp(spend) > 0 {
					return "", "", nil, errExchange
				}
			}
			return baseText, quoteText, out, nil
		}
		if cursors[page.NextPageCursor] || len(page.List) == 0 {
			if len(page.List) == 0 {
				return "", "", nil, invalid("PAGE")
			}
			return "", "", nil, invalid("CURSOR")
		}
		cursors[page.NextPageCursor] = true
		cursor = page.NextPageCursor
	}
	return "", "", nil, invalid("CURSOR")
}

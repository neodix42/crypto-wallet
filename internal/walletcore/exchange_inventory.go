package walletcore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"sort"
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
)

type exchangeInventoryAPI interface {
	FundingInventory(context.Context) (bybit.InventoryAccount, error)
	UnifiedInventory(context.Context) (bybit.InventoryAccount, error)
	UnifiedTransferBalances(context.Context, []string) (bybit.InventoryAccount, error)
}

// The ledger is immutable for ten minutes. Per-page route and transferable
// observations are separate reads; opaque cursors resolve only in this cache.
type exchangeInventoryCache struct {
	provider, endpoint, credential, uid, fingerprint string
	epoch                                            uint64
	created                                          time.Time
	rows                                             []exchangeInventoryRow
	cursors                                          map[string]exchangeInventoryPosition
	fundingError, unifiedError                       string
}

type exchangeInventoryPosition struct {
	offset      int
	fingerprint string
}

// The caller holds mu. Reuse one opaque capability per immutable position,
// keeping repeated Previous/Next reads bounded and on the original snapshot.
func inventoryCursor(cache *exchangeInventoryCache, offset int) (string, error) {
	for token, position := range cache.cursors {
		if position.offset == offset && position.fingerprint == cache.fingerprint {
			return token, nil
		}
	}
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return "", err
	}
	cursor := hex.EncodeToString(token)
	cache.cursors[cursor] = exchangeInventoryPosition{offset: offset, fingerprint: cache.fingerprint}
	return cursor, nil
}

// Called with mu held, including during session teardown.
func (c *core) clearExchangeInventory() { c.inventory, c.transferOptions = nil, nil }

func inventoryCoin(value string) bool {
	if len(value) == 0 || len(value) > 24 {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

type exchangeInventoryPool struct {
	State         string `json:"state"`
	WalletBalance string `json:"walletBalance,omitempty"`
	Available     string `json:"available,omitempty"`
	AvailableKind string `json:"availableKind,omitempty"`
	Equity        string `json:"equity,omitempty"`
	BorrowAmount  string `json:"borrowAmount,omitempty"`
	SpotBorrow    string `json:"spotBorrow,omitempty"`
	Error         string `json:"error,omitempty"`
}
type exchangeInventoryOwnedRoute struct {
	AccountID string `json:"accountId"`
	AssetID   string `json:"assetId"`
	Network   string `json:"network"`
}
type exchangeInventoryNetwork struct {
	Chain                 string                        `json:"chain"`
	ChainType             string                        `json:"chainType"`
	ContractAddress       string                        `json:"contractAddress"`
	State                 string                        `json:"state"`
	Error                 string                        `json:"error,omitempty"`
	DepositEnabled        bool                          `json:"depositEnabled"`
	WithdrawEnabled       bool                          `json:"withdrawEnabled"`
	MinDeposit            string                        `json:"minDeposit,omitempty"`
	MinWithdraw           string                        `json:"minWithdraw,omitempty"`
	WithdrawFee           string                        `json:"withdrawFee,omitempty"`
	WithdrawPercentageFee string                        `json:"withdrawPercentageFee,omitempty"`
	WithdrawMax           string                        `json:"withdrawMax,omitempty"`
	MinAccuracy           string                        `json:"minAccuracy,omitempty"`
	OwnedRoutes           []exchangeInventoryOwnedRoute `json:"ownedRoutes"`
	OwnedRoutesLimited    bool                          `json:"ownedRoutesLimited,omitempty"`
}
type exchangeInventoryRow struct {
	Coin         string                     `json:"coin"`
	Funding      exchangeInventoryPool      `json:"funding"`
	Unified      exchangeInventoryPool      `json:"unified"`
	NetworkState string                     `json:"networkState"`
	NetworkError string                     `json:"networkError,omitempty"`
	Networks     []exchangeInventoryNetwork `json:"networks"`
}
type exchangeInventoryPage struct {
	Provider         string                 `json:"provider"`
	State            string                 `json:"state"`
	Coverage         string                 `json:"coverage"`
	ObservedAt       string                 `json:"observedAt"`
	LedgerObservedAt string                 `json:"ledgerObservedAt"`
	FundingState     string                 `json:"fundingState"`
	FundingError     string                 `json:"fundingError,omitempty"`
	UnifiedState     string                 `json:"unifiedState"`
	UnifiedError     string                 `json:"unifiedError,omitempty"`
	Rows             []exchangeInventoryRow `json:"rows"`
	Total            int                    `json:"total"`
	NextCursor       string                 `json:"nextCursor"`
	Cursor           string                 `json:"cursor"`
	Limited          bool                   `json:"limited"`
}

func inventoryReadCode(stage string, err error) string {
	if err == nil {
		return ""
	}
	return publicRequestErrorCode(exchangeReadFailure(stage, err))
}

func inventoryPool(value bybit.InventoryBalance) exchangeInventoryPool {
	pool := exchangeInventoryPool{State: "observed", WalletBalance: value.WalletBalance, Equity: value.Equity, BorrowAmount: value.BorrowAmount, SpotBorrow: value.SpotBorrow}
	if value.TransferKnown {
		wallet, e1 := amount.Parse(value.WalletBalance, 36)
		transfer, e2 := amount.Parse(value.TransferBalance, 36)
		if e1 == nil && e2 == nil {
			w, _ := new(big.Int).SetString(wallet, 10)
			t, _ := new(big.Int).SetString(transfer, 10)
			if w.Cmp(t) < 0 {
				t = w
			}
			pool.Available, _ = amount.Format(t.String(), 36)
			pool.Available = strings.TrimSuffix(strings.TrimRight(pool.Available, "0"), ".")
			pool.AvailableKind = "transferable"
		}
	}
	return pool
}

func inventoryAbsent(code string) exchangeInventoryPool {
	if code != "" {
		return exchangeInventoryPool{State: "unknown", Error: code}
	}
	return exchangeInventoryPool{State: "not-reported"}
}

func inventoryAccountValid(value bybit.InventoryAccount, kind, uid string) bool {
	if value.AccountType != kind || len(value.Rows) > 4096 || (kind == "FUND" || value.MemberID != "") && value.MemberID != uid {
		return false
	}
	seen := map[string]bool{}
	for _, row := range value.Rows {
		if !inventoryCoin(row.Coin) || seen[row.Coin] {
			return false
		}
		seen[row.Coin] = true
	}
	return true
}

func (c *core) exchangeInventoryScopeAt(ctx context.Context, epoch uint64, original exchangePrivateStatus) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var current exchangePrivateStatus
	if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &current); err != nil {
		return err
	}
	if current.Provider == "" {
		current.Provider = "bybit"
	}
	if !current.Connected {
		return ipc.NewRequestError("EXCHANGE_CONNECTION_REQUIRED")
	}
	if current.Provider != original.Provider || current.Endpoint != original.Endpoint || current.CredentialID != original.CredentialID {
		return ipc.NewRequestError("EXCHANGE_WIZARD_STALE")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch {
		return ipc.NewRequestError("WALLET_LOCKED")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func (c *core) enumerateExchangeInventory(ctx context.Context, epoch uint64, client exchangeInventoryAPI, status exchangePrivateStatus, uid string) (*exchangeInventoryCache, error) {
	cache := &exchangeInventoryCache{provider: status.Provider, endpoint: status.Endpoint, credential: status.CredentialID, uid: uid, epoch: epoch, created: time.Now(), cursors: map[string]exchangeInventoryPosition{}}
	funding, fe := client.FundingInventory(ctx)
	if fe == nil && !inventoryAccountValid(funding, "FUND", uid) {
		fe = bybit.ErrInvalidResponse
	}
	unified, ue := client.UnifiedInventory(ctx)
	if ue == nil && !inventoryAccountValid(unified, "UNIFIED", uid) {
		ue = bybit.ErrInvalidResponse
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	cache.fundingError, cache.unifiedError = inventoryReadCode("BALANCE", fe), inventoryReadCode("BALANCE", ue)
	rows := map[string]*exchangeInventoryRow{}
	add := func(value bybit.InventoryBalance, fund bool) {
		row := rows[value.Coin]
		if row == nil {
			row = &exchangeInventoryRow{Coin: value.Coin, Funding: inventoryAbsent(cache.fundingError), Unified: inventoryAbsent(cache.unifiedError)}
			rows[value.Coin] = row
		}
		if fund {
			row.Funding = inventoryPool(value)
		} else {
			row.Unified = inventoryPool(value)
		}
	}
	if fe == nil {
		for _, row := range funding.Rows {
			add(row, true)
		}
	}
	if ue == nil {
		for _, row := range unified.Rows {
			add(row, false)
		}
	}
	for _, row := range rows {
		cache.rows = append(cache.rows, *row)
	}
	sort.Slice(cache.rows, func(i, j int) bool { return cache.rows[i].Coin < cache.rows[j].Coin })
	encoded, _ := json.Marshal(cache.rows)
	digest := sha256.Sum256(encoded)
	cache.fingerprint = hex.EncodeToString(digest[:])
	return cache, nil
}

func (c *core) exchangeInventoryAt(epoch uint64, body []byte) (exchangeInventoryPage, error) {
	var request struct {
		Cursor     strictjson.Text    `json:"cursor,omitempty"`
		LedgerOnly exchangeActionFlag `json:"ledgerOnly,omitempty"`
	}
	if !exactExchangeModeField(body, "cursor") || !exactExchangeModeField(body, "ledgerOnly") || strictjson.Decode(body, &request) != nil || len(request.Cursor) > 64 {
		return exchangeInventoryPage{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	ctx, cancel := c.exchangeReadContextAt(90*time.Second, epoch, "exchangeInventory")
	defer cancel()
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return exchangeInventoryPage{}, err
	}
	defer client.Close()
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	api, ok := client.(exchangeInventoryAPI)
	if !ok || status.Provider != "bybit" || status.CredentialID == "" {
		return exchangeInventoryPage{}, errExchange
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return exchangeInventoryPage{}, exchangeReadFailure("KEY", err)
	}
	if info.UserID <= 0 {
		return exchangeInventoryPage{}, errExchange
	}
	uid := strconv.FormatInt(info.UserID, 10)
	var cache *exchangeInventoryCache
	offset := 0
	if request.Cursor == "" {
		// Invalidate prior cursors before starting a replacement observation.
		reservation := &exchangeInventoryCache{}
		c.mu.Lock()
		c.inventory = reservation
		c.mu.Unlock()
		cache, err = c.enumerateExchangeInventory(ctx, epoch, api, status, uid)
		if err != nil {
			return exchangeInventoryPage{}, err
		}
		if err = c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
			return exchangeInventoryPage{}, err
		}
		c.mu.Lock()
		if c.epoch != epoch || !c.active || c.inventory != reservation {
			c.mu.Unlock()
			return exchangeInventoryPage{}, errExchange
		}
		c.inventory = cache
		c.mu.Unlock()
	} else {
		c.mu.Lock()
		cache = c.inventory
		valid := cache != nil && cache.provider == status.Provider && cache.endpoint == status.Endpoint && cache.credential == status.CredentialID && cache.uid == uid && cache.epoch == epoch && time.Since(cache.created) < 10*time.Minute
		if valid {
			var position exchangeInventoryPosition
			position, valid = cache.cursors[string(request.Cursor)]
			offset = position.offset
			valid = valid && position.fingerprint == cache.fingerprint
		}
		if valid {
			valid = offset >= 0 && (offset < len(cache.rows) || offset == 0 && len(cache.rows) == 0)
		}
		c.mu.Unlock()
		if !valid {
			return exchangeInventoryPage{}, errExchange
		}
	}
	return c.exchangeInventoryPageAt(ctx, epoch, client, api, status, cache, offset, bool(request.LedgerOnly))
}

func (c *core) exchangeInventoryPageAt(ctx context.Context, epoch uint64, client exchangeAPI, api exchangeInventoryAPI, status exchangePrivateStatus, cache *exchangeInventoryCache, offset int, ledgerOnly bool) (exchangeInventoryPage, error) {
	page := exchangeInventoryPage{Provider: status.Provider, State: "observed", Coverage: "all explicitly reported Funding assets and Unified holdings/liabilities (Unified enumeration normally omits zero assets); absent amounts remain unknown; network catalogue is not deposit origin or execution authority", LedgerObservedAt: cache.created.UTC().Format(time.RFC3339Nano), FundingState: "observed", UnifiedState: "observed", FundingError: cache.fundingError, UnifiedError: cache.unifiedError, Total: len(cache.rows), Rows: []exchangeInventoryRow{}}
	if ledgerOnly {
		page.Coverage = "Funding and Unified balances only; network metadata was not requested; absent amounts remain unknown; no execution authority"
	}
	if cache.fundingError != "" {
		page.FundingState, page.State = "unknown", "partial"
	}
	if cache.unifiedError != "" {
		page.UnifiedState, page.State = "unknown", "partial"
	}
	end := offset + 32
	if end > len(cache.rows) {
		end = len(cache.rows)
	}
	rows := append([]exchangeInventoryRow(nil), cache.rows[offset:end]...)
	// Transferable availability is read in documented batches, independently
	// of the immutable ledger enumeration. It never authorizes a write.
	for start := 0; start < len(rows); start += 10 {
		stop := start + 10
		if stop > len(rows) {
			stop = len(rows)
		}
		coins := []string{}
		for _, row := range rows[start:stop] {
			coins = append(coins, row.Coin)
		}
		values, readErr := api.UnifiedTransferBalances(ctx, coins)
		if readErr == nil && (!inventoryAccountValid(values, "UNIFIED", cache.uid) || values.MemberID != cache.uid) {
			readErr = bybit.ErrInvalidResponse
		}
		if readErr == nil {
			requested := map[string]bool{}
			for _, coin := range coins {
				requested[coin] = true
			}
			for _, value := range values.Rows {
				if !requested[value.Coin] {
					readErr = bybit.ErrInvalidResponse
					break
				}
			}
		}
		byCoin := map[string]bybit.InventoryBalance{}
		if readErr == nil {
			for _, value := range values.Rows {
				byCoin[value.Coin] = value
			}
		}
		for i := start; i < stop; i++ {
			if readErr != nil {
				rows[i].Unified.Available, rows[i].Unified.AvailableKind, rows[i].Unified.Error = "", "", inventoryReadCode("BALANCE", readErr)
				page.State = "partial"
			} else if value, found := byCoin[rows[i].Coin]; found {
				observation := inventoryPool(value)
				rows[i].Unified.Available, rows[i].Unified.AvailableKind = observation.Available, observation.AvailableKind
				if rows[i].Unified.State == "not-reported" {
					rows[i].Unified = observation
				}
			}
		}
	}
	snapshot, err := c.current()
	if err != nil {
		return exchangeInventoryPage{}, err
	}
	networkCount, linkBudget := 0, 256
	for _, row := range rows {
		if ledgerOnly {
			row.Networks = []exchangeInventoryNetwork{}
			row.NetworkState = "not-loaded"
			page.Rows = append(page.Rows, row)
			continue
		}
		coin, readErr := client.CoinInfo(ctx, row.Coin)
		row.Networks = []exchangeInventoryNetwork{}
		row.NetworkState = "observed"
		if readErr != nil || coin.Coin != row.Coin {
			if readErr == nil {
				readErr = bybit.ErrInvalidResponse
			}
			row.NetworkState, row.NetworkError, page.State = "unknown", inventoryReadCode("COIN", readErr), "partial"
		} else {
			if len(coin.Chains)+len(coin.UnidentifiedChains) > 128 {
				return exchangeInventoryPage{}, exchangeReadFailure("COIN", bybit.ErrInvalidResponse)
			}
			row.Networks = c.exchangeInventoryNetworks(snapshot.Accounts, coin, &linkBudget)
			for _, network := range row.Networks {
				if network.State != "observed" {
					row.NetworkState, page.State = "partial", "partial"
				}
				if network.OwnedRoutesLimited {
					page.Limited = true
				}
			}
		}
		if networkCount+len(row.Networks) > 512 {
			break
		}
		networkCount += len(row.Networks)
		page.Rows = append(page.Rows, row)
	}
	if ctx.Err() != nil {
		return exchangeInventoryPage{}, ctx.Err()
	}
	if snapshot.AccountsCursor != "" {
		page.Limited = true
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
		return exchangeInventoryPage{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inventory != cache || c.epoch != epoch || !c.active || time.Since(cache.created) >= 10*time.Minute {
		return exchangeInventoryPage{}, errExchange
	}
	page.Cursor, err = inventoryCursor(cache, offset)
	if err != nil {
		return exchangeInventoryPage{}, err
	}
	if offset+len(page.Rows) < len(cache.rows) {
		page.NextCursor, err = inventoryCursor(cache, offset+len(page.Rows))
		if err != nil {
			return exchangeInventoryPage{}, err
		}
	}
	page.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	encoded, err := json.Marshal(page)
	if err != nil || len(encoded) > ipc.MaxFrame-4096 {
		return exchangeInventoryPage{}, exchangeReadFailure("COIN", bybit.ErrInvalidResponse)
	}
	return page, nil
}

func (c *core) exchangeInventoryNetworks(accounts []model.Account, coin bybit.Coin, linkBudget *int) []exchangeInventoryNetwork {
	result := []exchangeInventoryNetwork{}
	for _, chain := range coin.Chains {
		network := exchangeInventoryNetwork{Chain: chain.Chain, ChainType: chain.ChainType, ContractAddress: chain.ContractAddress, State: "observed", DepositEnabled: chain.ChainDeposit == "1", WithdrawEnabled: chain.ChainWithdraw == "1", MinDeposit: chain.DepositMin, MinWithdraw: chain.WithdrawMin, WithdrawFee: chain.WithdrawFee, WithdrawPercentageFee: chain.WithdrawPercentageFee, WithdrawMax: chain.WithdrawMax, MinAccuracy: chain.MinAccuracy, OwnedRoutes: []exchangeInventoryOwnedRoute{}}
		if coin.InvalidChains[chain.Chain] != "" {
			network.State, network.Error, network.DepositEnabled, network.WithdrawEnabled = "unknown", "METADATA_"+coin.InvalidChains[chain.Chain], false, false
			network.MinDeposit, network.MinWithdraw, network.WithdrawFee, network.WithdrawPercentageFee, network.WithdrawMax, network.MinAccuracy = "", "", "", "", "", ""
		} else {
			for _, account := range accounts {
				if account.Hidden {
					continue
				}
				adapter, err := c.adapter(account.Network)
				if err != nil {
					continue
				}
				for _, definition := range adapter.Networks() {
					if definition.ID != account.Network || definition.Testnet {
						continue
					}
					for _, asset := range definition.Assets {
						asset = exchange.LedgerAsset(asset)
						if asset.Symbol != coin.Coin {
							continue
						}
						if _, evmAdapter := adapter.(*evm.Adapter); evmAdapter && !exchange.IsEVMExchangeAsset(account.Network, asset.ID) {
							continue
						}
						if account.Family == "near" && asset.ID != account.Network+":native" {
							continue
						}
						matched, err := exchange.MatchProviderRoute("bybit", account, asset, coin)
						if err != nil || matched.Chain != chain.Chain {
							continue
						}
						if *linkBudget <= 0 {
							network.OwnedRoutesLimited = true
							continue
						}
						*linkBudget--
						network.OwnedRoutes = append(network.OwnedRoutes, exchangeInventoryOwnedRoute{AccountID: account.ID, AssetID: asset.ID, Network: account.Network})
					}
				}
			}
		}
		result = append(result, network)
	}
	for _, unknown := range coin.UnidentifiedChains {
		result = append(result, exchangeInventoryNetwork{ChainType: unknown.ChainType, ContractAddress: unknown.ContractAddress, State: "unknown", Error: "METADATA_IDENTITY", OwnedRoutes: []exchangeInventoryOwnedRoute{}})
	}
	return result
}

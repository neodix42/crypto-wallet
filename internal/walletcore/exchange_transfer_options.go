package walletcore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/strictjson"
)

type exchangeTransferOptionsCache struct {
	epoch                                                  uint64
	provider, endpoint, credential, uid, from, fingerprint string
	created                                                time.Time
	coins                                                  []string
	wallets                                                map[string]string
	cursors                                                map[string]exchangeInventoryPosition
}
type exchangeTransferOption struct {
	Coin       string `json:"coin"`
	Available  string `json:"available"`
	ObservedAt string `json:"observedAt"`
}
type exchangeTransferOptionUnknown struct {
	Coin  string `json:"coin"`
	Error string `json:"error"`
}
type exchangeTransferOptionsPage struct {
	Provider        string                          `json:"provider"`
	FromAccountType string                          `json:"fromAccountType"`
	ObservedAt      string                          `json:"observedAt"`
	Coins           []exchangeTransferOption        `json:"coins"`
	Unknown         []exchangeTransferOptionUnknown `json:"unknown"`
	CheckedCoins    []string                        `json:"checkedCoins"`
	Cursor          string                          `json:"cursor"`
	NextCursor      string                          `json:"nextCursor"`
	Total           int                             `json:"total"`
	Inspected       int                             `json:"inspected"`
	Complete        bool                            `json:"complete"`
}

func transferOptionsCursor(cache *exchangeTransferOptionsCache, offset int) (string, error) {
	for token, position := range cache.cursors {
		if position.offset == offset && position.fingerprint == cache.fingerprint {
			return token, nil
		}
	}
	bytes := make([]byte, 24)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	token := hex.EncodeToString(bytes)
	cache.cursors[token] = exchangeInventoryPosition{offset: offset, fingerprint: cache.fingerprint}
	return token, nil
}

// This read lists only freshly observed safe positive source funds. It grants
// no transfer permission: the explicit action rereads both own-account pools.
func (c *core) exchangeTransferOptionsAt(epoch uint64, body []byte) (exchangeTransferOptionsPage, error) {
	var request struct {
		From   strictjson.Text `json:"fromAccountType"`
		Cursor strictjson.Text `json:"cursor,omitempty"`
		Coin   strictjson.Text `json:"coin,omitempty"`
	}
	if !exactExchangeModeField(body, "fromAccountType") || !exactExchangeModeField(body, "cursor") || !exactExchangeModeField(body, "coin") || strictjson.Decode(body, &request) != nil || (request.From != "FUND" && request.From != "UNIFIED") || len(request.Cursor) > 64 || request.Coin != "" && (!bybit.ValidCoin(string(request.Coin)) || request.Cursor != "") {
		return exchangeTransferOptionsPage{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	from := string(request.From)
	ctx, cancel := c.exchangeReadContextAt(90*time.Second, epoch, "exchangeTransferOptions")
	defer cancel()
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return exchangeTransferOptionsPage{}, err
	}
	defer client.Close()
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	api, ok := client.(exchangeInventoryAPI)
	if !ok || status.Provider != "bybit" || status.CredentialID == "" {
		return exchangeTransferOptionsPage{}, errExchange
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return exchangeTransferOptionsPage{}, exchangeReadFailure("KEY", err)
	}
	if info.UserID <= 0 {
		return exchangeTransferOptionsPage{}, exchangeReadFailure("KEY", bybit.ErrInvalidResponse)
	}
	uid := strconv.FormatInt(info.UserID, 10)
	var cache *exchangeTransferOptionsCache
	offset := 0
	if request.Cursor == "" {
		reservation := &exchangeTransferOptionsCache{}
		c.mu.Lock()
		if c.transferOptions == nil {
			c.transferOptions = map[string]*exchangeTransferOptionsCache{}
		}
		c.transferOptions[from] = reservation
		c.mu.Unlock()
		var enumeration bybit.InventoryAccount
		if from == "FUND" {
			enumeration, err = api.FundingInventory(ctx)
		} else {
			enumeration, err = api.UnifiedInventory(ctx)
		}
		if err != nil {
			return exchangeTransferOptionsPage{}, exchangeReadFailure("BALANCE", err)
		}
		if !inventoryAccountValid(enumeration, from, uid) {
			return exchangeTransferOptionsPage{}, exchangeReadFailure("BALANCE", bybit.ErrInvalidResponse)
		}
		cache = &exchangeTransferOptionsCache{epoch: epoch, provider: status.Provider, endpoint: status.Endpoint, credential: status.CredentialID, uid: uid, from: from, created: time.Now(), cursors: map[string]exchangeInventoryPosition{}, wallets: map[string]string{}}
		for _, row := range enumeration.Rows {
			cache.coins = append(cache.coins, row.Coin)
			cache.wallets[row.Coin] = row.WalletBalance
		}
		sort.Strings(cache.coins)
		if request.Coin != "" {
			index := sort.SearchStrings(cache.coins, string(request.Coin))
			if index >= len(cache.coins) || cache.coins[index] != string(request.Coin) {
				return exchangeTransferOptionsPage{}, ipc.NewRequestError("EXCHANGE_TRANSFER_ASSET_UNAVAILABLE")
			}
			selected := cache.coins[index]
			copy(cache.coins[1:index+1], cache.coins[:index])
			cache.coins[0] = selected
		}
		encoded, _ := json.Marshal(struct {
			Wallets map[string]string
			Coins   []string
		}{cache.wallets, cache.coins})
		digest := sha256.Sum256(encoded)
		cache.fingerprint = hex.EncodeToString(digest[:])
		if err = c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
			return exchangeTransferOptionsPage{}, err
		}
		c.mu.Lock()
		if !c.active || c.epoch != epoch || c.transferOptions[from] != reservation {
			c.mu.Unlock()
			return exchangeTransferOptionsPage{}, errExchange
		}
		c.transferOptions[from] = cache
		c.mu.Unlock()
	} else {
		c.mu.Lock()
		cache = c.transferOptions[from]
		valid := cache != nil && cache.epoch == epoch && cache.provider == status.Provider && cache.endpoint == status.Endpoint && cache.credential == status.CredentialID && cache.uid == uid && cache.from == from && time.Since(cache.created) < 10*time.Minute
		if valid {
			position, found := cache.cursors[string(request.Cursor)]
			offset = position.offset
			valid = found && position.fingerprint == cache.fingerprint && offset >= 0 && (offset < len(cache.coins) || offset == 0 && len(cache.coins) == 0)
		}
		c.mu.Unlock()
		if !valid {
			return exchangeTransferOptionsPage{}, errExchange
		}
	}
	page := exchangeTransferOptionsPage{Provider: "bybit", FromAccountType: from, Coins: []exchangeTransferOption{}, Unknown: []exchangeTransferOptionUnknown{}, CheckedCoins: []string{}, Total: len(cache.coins)}
	end := offset + 32
	if end > len(cache.coins) {
		end = len(cache.coins)
	}
	for _, coin := range cache.coins[offset:end] {
		page.CheckedCoins = append(page.CheckedCoins, coin)
		wallet, parseErr := exchangeAtomic(cache.wallets[coin])
		if parseErr != nil || wallet.Sign() <= 0 {
			continue
		}
		balance, readErr := client.AccountBalance(ctx, from, coin)
		if ctx.Err() != nil {
			return exchangeTransferOptionsPage{}, ctx.Err()
		}
		if readErr == nil && (balance.AccountType != from || balance.Balance.Coin != coin || balance.MemberID != uid || balance.AccountID == "") {
			readErr = bybit.ErrInvalidResponse
		}
		available := ""
		if readErr == nil {
			purpose := exchangeTransferToUnified
			if from == "UNIFIED" {
				purpose = exchangeTransferToFunding
			}
			available, readErr = exchangeCustodyAvailable(balance, purpose)
		}
		if readErr != nil {
			page.Unknown = append(page.Unknown, exchangeTransferOptionUnknown{Coin: coin, Error: inventoryReadCode("BALANCE", readErr)})
			continue
		}
		if value, parseErr := exchangeAtomic(available); parseErr == nil && value.Sign() > 0 {
			page.Coins = append(page.Coins, exchangeTransferOption{Coin: coin, Available: available, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)})
		}
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
		return exchangeTransferOptionsPage{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch || c.transferOptions[from] != cache || time.Since(cache.created) >= 10*time.Minute {
		return exchangeTransferOptionsPage{}, errExchange
	}
	page.Cursor, err = transferOptionsCursor(cache, offset)
	if err != nil {
		return exchangeTransferOptionsPage{}, err
	}
	page.Inspected, page.Complete = end, end == len(cache.coins)
	if !page.Complete {
		page.NextCursor, err = transferOptionsCursor(cache, end)
		if err != nil {
			return exchangeTransferOptionsPage{}, err
		}
	}
	page.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return page, nil
}

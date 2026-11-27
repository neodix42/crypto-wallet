package marketdata

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/model"
	"localwallet/internal/strictjson"
)

const MaxTokenQuoteAge = 15 * time.Minute
const usdRateURL = "https://api.coinbase.com/v2/exchange-rates?currency=USDT"
const tokenPriceURL = "https://coins.llama.fi/prices/current/"

var oracleDecimal = regexp.MustCompile(`^[0-9]{1,80}(?:\.[0-9]{1,80})?(?:[eE][+-]?[0-9]{1,3})?$`)
var oracleNearContract = regexp.MustCompile(`^[a-z0-9]+(?:[-_.][a-z0-9]+)*$`)

// TokenIdentity contains public asset metadata only, never a wallet address,
// balance, RPC credential or exchange credential. Exact network/contract IDs
// select prices; a token's display symbol is never used for this lookup.
type TokenIdentity struct {
	NetworkID string
	Family    string
	ChainID   string
	Asset     model.Asset
}

type usdPriceCache struct {
	key       string
	attempted time.Time
	rate      *Quote
	tokens    map[string]Quote
}

func TokenPriceKey(networkID, assetID string) string { return networkID + "\x00" + assetID }

func tokenCoin(identity TokenIdentity) (string, bool) {
	if identity.Asset.Decimals > 77 {
		return "", false
	}
	var chain string
	switch identity.NetworkID {
	case "ethereum-mainnet":
		if identity.Family != "evm" || identity.ChainID != "1" {
			return "", false
		}
		chain = "ethereum"
	case "base-mainnet":
		if identity.Family != "evm" || identity.ChainID != "8453" {
			return "", false
		}
		chain = "base"
	case "arbitrum-mainnet":
		if identity.Family != "evm" || identity.ChainID != "42161" {
			return "", false
		}
		chain = "arbitrum"
	case "hyperevm-mainnet":
		if identity.Family != "evm" || identity.ChainID != "999" {
			return "", false
		}
		chain = "hyperliquid"
	case "near-mainnet":
		if identity.Family != "near" || identity.ChainID != "mainnet" || identity.Asset.ID != identity.NetworkID+":nep141:"+identity.Asset.Contract {
			return "", false
		}
		contract := identity.Asset.Contract
		if len(contract) < 2 || len(contract) > 64 || !oracleNearContract.MatchString(contract) {
			return "", false
		}
		return "near:" + contract, true
	default:
		return "", false
	}
	contract := identity.Asset.Contract
	if len(contract) != 42 || !strings.HasPrefix(contract, "0x") || identity.Asset.ID != identity.NetworkID+":erc20:"+contract {
		return "", false
	}
	if _, err := hex.DecodeString(contract[2:]); err != nil {
		return "", false
	}
	return chain + ":" + strings.ToLower(contract), true
}

// PricesUSD retains the existing fixed public spot reads, adds a fixed
// USDT/USD conversion, and requests bounded public contract prices for tracked
// tokens. Contract requests reveal token identities, never holdings or owners.
func (c *Client) PricesUSD(ctx context.Context, identities []TokenIdentity) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	type baseResult struct {
		snapshot Snapshot
		err      error
	}
	base := make(chan baseResult, 1)
	go func() { s, err := c.Prices(ctx); base <- baseResult{s, err} }()
	rate, tokens := c.usdPrices(ctx, identities)
	result := <-base
	result.snapshot.USDTUSD, result.snapshot.TokenUSD = rate, tokens
	if ctx.Err() != nil {
		return Snapshot{}, ctx.Err()
	}
	if result.snapshot.FetchedAt == 0 {
		result.snapshot.FetchedAt = c.now().UnixMilli()
	}
	if len(result.snapshot.Quotes) == 0 && len(tokens) == 0 && rate == nil {
		return result.snapshot, result.err
	}
	return result.snapshot, nil
}

func (c *Client) usdPrices(ctx context.Context, identities []TokenIdentity) (*Quote, map[string]Quote) {
	selected := make(map[string]TokenIdentity)
	conflicts := make(map[string]bool)
	for _, identity := range identities {
		coin, known := tokenCoin(identity)
		key := TokenPriceKey(identity.NetworkID, identity.Asset.ID)
		if conflicts[key] {
			continue
		}
		if old, exists := selected[key]; exists {
			oldCoin, _ := tokenCoin(old)
			if !known || coin != oldCoin || old.Asset.Decimals != identity.Asset.Decimals {
				delete(selected, key)
				conflicts[key] = true
			}
			continue
		}
		if !known {
			continue
		}
		if len(selected) < 512 {
			selected[key] = identity
		}
	}
	keys := make([]string, 0, len(selected))
	for key := range selected {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var signature strings.Builder
	for _, key := range keys {
		signature.WriteString(key)
		signature.WriteByte(0)
		signature.WriteString(strconv.Itoa(int(selected[key].Asset.Decimals)))
		signature.WriteByte(0)
	}
	key := signature.String()
	for {
		if ctx.Err() != nil {
			return nil, nil
		}
		c.usdMu.Lock()
		if c.usdCache.key == key && !c.usdCache.attempted.IsZero() && c.now().Sub(c.usdCache.attempted) >= 0 && c.now().Sub(c.usdCache.attempted) < RefreshInterval {
			rate, tokens := cloneUSD(c.usdCache.rate, c.usdCache.tokens)
			c.usdMu.Unlock()
			return rate, tokens
		}
		if c.usdInFlight != nil {
			done := c.usdInFlight
			c.usdMu.Unlock()
			select {
			case <-ctx.Done():
				return nil, nil
			case <-done:
				continue
			}
		}
		c.usdInFlight = make(chan struct{})
		c.usdMu.Unlock()
		cache := c.fetchUSD(ctx, key, keys, selected)
		c.usdMu.Lock()
		if ctx.Err() == nil {
			cache.attempted = c.now()
			c.usdCache = cache
		}
		close(c.usdInFlight)
		c.usdInFlight = nil
		c.usdMu.Unlock()
		return cloneUSD(cache.rate, cache.tokens)
	}
}

func (c *Client) fetchUSD(ctx context.Context, key string, keys []string, selected map[string]TokenIdentity) usdPriceCache {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cache := usdPriceCache{key: key, tokens: map[string]Quote{}}
	rateResult := make(chan *Quote, 1)
	go func() {
		raw, observedAt, err := c.getUSDConversion(ctx)
		if err != nil {
			rateResult <- nil
			return
		}
		var response struct {
			Data struct {
				Currency string            `json:"currency"`
				Rates    map[string]string `json:"rates"`
			} `json:"data"`
		}
		if decodePublicOracle(raw, &response) != nil || response.Data.Currency != "USDT" || !validPrice(response.Data.Rates["USD"]) {
			rateResult <- nil
			return
		}
		rateResult <- &Quote{Pair: "USDTUSD", Price: response.Data.Rates["USD"], ObservedAt: observedAt, Source: "Coinbase public exchange rates"}
	}()
	for start := 0; start < len(keys) && ctx.Err() == nil; start += 64 {
		end := min(start+64, len(keys))
		coins := make([]string, 0, end-start)
		for _, key := range keys[start:end] {
			coin, _ := tokenCoin(selected[key])
			coins = append(coins, coin)
		}
		raw, err := c.get(ctx, tokenPriceURL+strings.Join(coins, ","))
		if err != nil {
			continue
		}
		var response struct {
			Coins map[string]struct {
				Decimals   *uint8      `json:"decimals"`
				Price      json.Number `json:"price"`
				Timestamp  int64       `json:"timestamp"`
				Confidence json.Number `json:"confidence"`
			} `json:"coins"`
		}
		if decodePublicOracle(raw, &response) != nil || len(response.Coins) > 64 {
			continue
		}
		for _, key := range keys[start:end] {
			identity := selected[key]
			coin, _ := tokenCoin(identity)
			observed, ok := response.Coins[coin]
			if !ok || observed.Decimals == nil || *observed.Decimals != identity.Asset.Decimals || observed.Timestamp <= 0 || observed.Timestamp > c.now().Add(30*time.Second).Unix() || observed.Timestamp < c.now().Add(-MaxTokenQuoteAge).Unix() {
				continue
			}
			confidenceText, ok := decimalOraclePrice(observed.Confidence.String())
			if !ok {
				continue
			}
			confidence, ok := new(big.Rat).SetString(confidenceText)
			if !ok || confidence.Cmp(big.NewRat(99, 100)) < 0 || confidence.Cmp(big.NewRat(1, 1)) > 0 {
				continue
			}
			price, ok := decimalOraclePrice(observed.Price.String())
			if !ok {
				continue
			}
			decimals := identity.Asset.Decimals
			cache.tokens[key] = Quote{Pair: key, Price: price, ObservedAt: observed.Timestamp * 1000, Source: "DefiLlama public contract prices", TokenDecimals: &decimals}
		}
	}
	cache.rate = <-rateResult
	return cache
}

// The exchange-rates payload has no timestamp. Preserve its HTTP generation
// time rather than making an old cached response appear freshly observed.
// This fixed request keeps the legacy ticker get/Prices behavior unchanged.
func (c *Client) getUSDConversion(ctx context.Context) ([]byte, int64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, usdRateURL, nil)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "CryptoWallet/public-market-data")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > maxResponse || len(response.Header.Values("Date")) != 1 {
		return nil, 0, ErrUnavailable
	}
	observed, err := http.ParseTime(response.Header.Get("Date"))
	if err != nil || !fresh(observed.UnixMilli(), c.now()) {
		return nil, 0, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return nil, 0, ErrUnavailable
	}
	return raw, observed.UnixMilli(), nil
}

// Accept additive public-provider metadata while rejecting duplicate keys,
// oversized nesting and trailing messages before projecting known fields.
func decodePublicOracle(raw []byte, out any) error {
	var envelope map[string]json.RawMessage
	if err := strictjson.Decode(raw, &envelope); err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func decimalOraclePrice(value string) (string, bool) {
	if len(value) == 0 || len(value) > 128 || !oracleDecimal.MatchString(value) {
		return "", false
	}
	price, ok := new(big.Rat).SetString(value)
	if !ok || price.Sign() <= 0 || price.Num().BitLen() > 512 || price.Denom().BitLen() > 512 {
		return "", false
	}
	decimal := strings.TrimRight(strings.TrimRight(price.FloatString(36), "0"), ".")
	roundtrip, exact := new(big.Rat).SetString(decimal)
	return decimal, exact && decimal != "0" && len(decimal) <= 128 && roundtrip.Cmp(price) == 0
}

func cloneUSD(rate *Quote, tokens map[string]Quote) (*Quote, map[string]Quote) {
	var copyRate *Quote
	if rate != nil {
		copy := cloneUSDQuote(*rate)
		copyRate = &copy
	}
	var copyTokens map[string]Quote
	if tokens != nil {
		copyTokens = make(map[string]Quote, len(tokens))
	}
	for key, value := range tokens {
		copyTokens[key] = cloneUSDQuote(value)
	}
	return copyRate, copyTokens
}

func cloneUSDQuote(quote Quote) Quote {
	if quote.TokenDecimals != nil {
		decimals := *quote.TokenDecimals
		quote.TokenDecimals = &decimals
	}
	return quote
}

func FreshUSDConversion(snapshot Snapshot, now time.Time) (Quote, bool) {
	quote := snapshot.USDTUSD
	if quote == nil || quote.Pair != "USDTUSD" || quote.Source != "Coinbase public exchange rates" || !validPrice(quote.Price) || !fresh(quote.ObservedAt, now) {
		return Quote{}, false
	}
	return *quote, true
}

func FreshTokenUSD(snapshot Snapshot, identity TokenIdentity, now time.Time) (Quote, bool) {
	if _, ok := tokenCoin(identity); !ok {
		return Quote{}, false
	}
	key := TokenPriceKey(identity.NetworkID, identity.Asset.ID)
	quote, ok := snapshot.TokenUSD[key]
	if !ok || quote.Pair != key || quote.Source != "DefiLlama public contract prices" || quote.TokenDecimals == nil || *quote.TokenDecimals != identity.Asset.Decimals || quote.ObservedAt <= 0 || quote.ObservedAt > now.Add(30*time.Second).UnixMilli() || quote.ObservedAt < now.Add(-MaxTokenQuoteAge).UnixMilli() {
		return Quote{}, false
	}
	if canonical, ok := decimalOraclePrice(quote.Price); !ok || canonical != quote.Price {
		return Quote{}, false
	}
	return cloneUSDQuote(quote), true
}

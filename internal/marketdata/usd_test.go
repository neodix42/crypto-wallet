package marketdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/model"
)

func usdIdentity(network, contract string, decimals uint8) TokenIdentity {
	chain := map[string]string{"ethereum-mainnet": "1", "base-mainnet": "8453", "arbitrum-mainnet": "42161", "hyperevm-mainnet": "999", "near-mainnet": "mainnet"}[network]
	family, kind := "evm", ":erc20:"
	if network == "near-mainnet" {
		family, kind = "near", ":nep141:"
	}
	return TokenIdentity{NetworkID: network, Family: family, ChainID: chain, Asset: model.Asset{ID: network + kind + contract, Contract: contract, Decimals: decimals, Symbol: "PUBLIC_PRIVATE_OWNER_OR_RPC_KEY_CANARY"}}
}

func usdCoinFixture(decimals uint8, price string, now time.Time) map[string]any {
	return map[string]any{"decimals": decimals, "price": json.Number(price), "timestamp": now.Unix(), "confidence": json.Number("0.999"), "symbol": "IGNORED_TICKER", "futureMetadata": true}
}

func usdCoinsResponse(coins map[string]any) *http.Response {
	raw, _ := json.Marshal(map[string]any{"coins": coins, "futureMetadata": true})
	return response(string(raw))
}

func usdRateResponse(now time.Time, raw string) *http.Response {
	result := response(raw)
	result.Header.Set("Date", now.UTC().Format(http.TimeFormat))
	return result
}

func TestUSDPricesUseExactContractsExplicitConversionAndPrivateFreeRequests(t *testing.T) {
	now := time.Unix(1795700000, 0)
	contract := "0x0000000000000000000000000000000000000123"
	identities := []TokenIdentity{usdIdentity("ethereum-mainnet", contract, 6), usdIdentity("base-mainnet", contract, 18), usdIdentity("near-mainnet", "wrap.near", 24)}
	client := NewClient()
	client.now = func() time.Time { return now }
	var requests atomic.Int32
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Method != "GET" || r.Body != nil || r.URL.User != nil || strings.Contains(r.URL.String(), "CANARY") {
			t.Error("public price request included private or non-read data", r.URL)
		}
		for header := range r.Header {
			if header != "Accept" && header != "User-Agent" {
				t.Error("credential or non-public header reached an oracle", header)
			}
		}
		switch r.URL.String() {
		case bybitURL:
			return response(completeFixture(now)), nil
		case usdRateURL:
			return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"0.97","EUR":"0.91"},"futureMetadata":true}}`), nil
		default:
			if !strings.HasPrefix(r.URL.String(), tokenPriceURL) || r.URL.RawQuery != "" || r.URL.Fragment != "" {
				t.Error("unreviewed token pricing endpoint", r.URL)
			}
			return usdCoinsResponse(map[string]any{"ethereum:" + contract: usdCoinFixture(6, "2.50e-4", now), "base:" + contract: usdCoinFixture(18, "3.75", now), "near:wrap.near": usdCoinFixture(24, "4.25", now)}), nil
		}
	})
	result, err := client.PricesUSD(context.Background(), identities)
	if err != nil || requests.Load() != 3 {
		t.Fatal("public USD reads were not bounded/coalesced", requests.Load(), err)
	}
	rate, ok := FreshUSDConversion(result, now)
	if !ok || rate.Price != "0.97" {
		t.Fatal("USDT was silently treated as one USD", rate)
	}
	for index, price := range []string{"0.00025", "3.75", "4.25"} {
		quote, ok := FreshTokenUSD(result, identities[index], now)
		if !ok || quote.Price != price || quote.TokenDecimals == nil || *quote.TokenDecimals != identities[index].Asset.Decimals {
			t.Fatal("token price followed a ticker/another network or lost verified decimals", quote)
		}
	}
	changed := identities[0]
	changed.Asset.Decimals = 18
	if _, ok := FreshTokenUSD(result, changed, now); ok {
		t.Fatal("cached quote accepted a different local decimal scale")
	}
	unknown := usdIdentity("ethereum-mainnet", "0x0000000000000000000000000000000000000999", 6)
	unknown.Asset.Symbol = "USDT"
	if _, ok := FreshTokenUSD(result, unknown, now); ok {
		t.Fatal("unknown token inherited a familiar ticker's price")
	}
	key := TokenPriceKey(identities[0].NetworkID, identities[0].Asset.ID)
	result.USDTUSD.Price = "999"
	*result.TokenUSD[key].TokenDecimals = 77
	delete(result.TokenUSD, key)
	cached, err := client.PricesUSD(context.Background(), identities)
	if err != nil || requests.Load() != 3 || cached.USDTUSD.Price != "0.97" {
		t.Fatal("USD cache was aliased or refetched without expiry", err)
	}
	quote, ok := FreshTokenUSD(cached, identities[0], now)
	if !ok {
		t.Fatal("caller mutated cached token decimal metadata")
	}
	*quote.TokenDecimals = 77
	if _, ok := FreshTokenUSD(cached, identities[0], now); !ok {
		t.Fatal("fresh-quote getter exposed mutable decimal metadata")
	}
}

func TestTokenUSDRejectsConflictingMetadataWithoutDependingOnInputOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprint(reverse), func(t *testing.T) {
			now := time.Now()
			first := usdIdentity("ethereum-mainnet", "0x0000000000000000000000000000000000000123", 6)
			second := first
			second.Asset.Decimals = 18
			identities := []TokenIdentity{first, second}
			if reverse {
				identities[0], identities[1] = identities[1], identities[0]
			}
			client := NewClient()
			client.now = func() time.Time { return now }
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == bybitURL {
					return response(completeFixture(now)), nil
				}
				if r.URL.String() == usdRateURL {
					return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"1"}}}`), nil
				}
				t.Error("conflicting identity reached token pricing", r.URL)
				return usdCoinsResponse(map[string]any{"ethereum:" + first.Asset.Contract: usdCoinFixture(18, "100", now)}), nil
			})
			result, err := client.PricesUSD(context.Background(), identities)
			if err != nil || len(result.TokenUSD) != 0 {
				t.Fatal("ambiguous decimals were resolved by input order", result.TokenUSD, err)
			}
		})
	}
}

func TestUSDTokenDecimalChangeInvalidatesTheCachedIdentitySet(t *testing.T) {
	now := time.Now()
	identity := usdIdentity("base-mainnet", "0x0000000000000000000000000000000000000123", 6)
	client := NewClient()
	client.now = func() time.Time { return now }
	var tokenCalls atomic.Int32
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == bybitURL {
			return response(completeFixture(now)), nil
		}
		if r.URL.String() == usdRateURL {
			return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"1"}}}`), nil
		}
		tokenCalls.Add(1)
		coin, _ := tokenCoin(identity)
		return usdCoinsResponse(map[string]any{coin: usdCoinFixture(6, "5", now)}), nil
	})
	initial, err := client.PricesUSD(context.Background(), []TokenIdentity{identity})
	if err != nil || len(initial.TokenUSD) != 1 {
		t.Fatal("initial decimal binding not observed", err)
	}
	changed := identity
	changed.Asset.Decimals = 18
	result, err := client.PricesUSD(context.Background(), []TokenIdentity{changed})
	if err != nil || tokenCalls.Load() != 2 || len(result.TokenUSD) != 0 {
		t.Fatal("changed decimal policy reused a previously checked token identity", result.TokenUSD, tokenCalls.Load(), err)
	}
}

func TestTokenUSDRejectsHostileOracleDataAndNeverReusesOldSuccess(t *testing.T) {
	for _, mode := range []string{"wrong-decimals", "stale", "future", "low-confidence", "high-confidence", "missing-confidence", "wrong-chain", "duplicate", "negative", "overflow-exponent", "rounded-price", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Unix(1795700000, 0)
			identity := usdIdentity("ethereum-mainnet", "0x0000000000000000000000000000000000000123", 6)
			coin, _ := tokenCoin(identity)
			client := NewClient()
			client.now = func() time.Time { return now }
			bad := false
			var calls atomic.Int32
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				if r.URL.String() == bybitURL {
					return response(completeFixture(now)), nil
				}
				if r.URL.String() == usdRateURL {
					return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"0.99"}}}`), nil
				}
				entry := usdCoinFixture(6, "2.125", now)
				name := coin
				if bad {
					switch mode {
					case "wrong-decimals":
						entry["decimals"] = 18
					case "stale":
						entry["timestamp"] = now.Add(-MaxTokenQuoteAge - time.Second).Unix()
					case "future":
						entry["timestamp"] = now.Add(time.Minute).Unix()
					case "low-confidence":
						entry["confidence"] = json.Number("0.989")
					case "high-confidence":
						entry["confidence"] = json.Number("1.001")
					case "missing-confidence":
						delete(entry, "confidence")
					case "wrong-chain":
						name = "base:" + identity.Asset.Contract
					case "negative":
						entry["price"] = json.Number("-1")
					case "overflow-exponent":
						entry["price"] = json.Number("1e999")
					case "rounded-price":
						entry["price"] = json.Number("0.123456789012345678901234567890123456789")
					case "duplicate":
						return response(fmt.Sprintf(`{"coins":{%q:{"decimals":6,"price":1,"price":2,"timestamp":%d,"confidence":1}}}`, coin, now.Unix())), nil
					case "unavailable":
						return nil, errors.New("PUBLIC_PRIVATE_PROVIDER_DIAGNOSTIC_CANARY")
					}
				}
				return usdCoinsResponse(map[string]any{name: entry}), nil
			})
			result, err := client.PricesUSD(context.Background(), []TokenIdentity{identity})
			if err != nil || len(result.TokenUSD) != 1 {
				t.Fatal("valid initial token quote was not observed", err)
			}
			now = now.Add(RefreshInterval)
			bad = true
			result, err = client.PricesUSD(context.Background(), []TokenIdentity{identity})
			if err != nil || len(result.TokenUSD) != 0 {
				t.Fatal("hostile/unavailable oracle reused an old successful token quote", result, err)
			}
			before := calls.Load()
			_, _ = client.PricesUSD(context.Background(), []TokenIdentity{identity})
			if calls.Load() != before {
				t.Fatal("failed token-price attempt was not cached")
			}
		})
	}
}

func TestUSDConversionIsExplicitAndConversionOnlySnapshotRemainsUsable(t *testing.T) {
	now := time.Now()
	client := NewClient()
	client.now = func() time.Time { return now }
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == usdRateURL {
			return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"0.93"}}}`), nil
		}
		return nil, errors.New("public spot feed unavailable")
	})
	result, err := client.PricesUSD(context.Background(), nil)
	if err != nil {
		t.Fatal("available USD conversion was discarded with unavailable spot feeds", err)
	}
	quote, ok := FreshUSDConversion(result, now)
	if !ok || quote.Price != "0.93" || result.FetchedAt == 0 {
		t.Fatal("conversion-only result was treated as a peg or an empty observation")
	}
	if _, ok := FreshUSDConversion(Snapshot{}, now); ok {
		t.Fatal("missing conversion silently became one USD per USDT")
	}
	result.USDTUSD.ObservedAt = now.Add(-MaxQuoteAge - time.Second).UnixMilli()
	if _, ok := FreshUSDConversion(result, now); ok {
		t.Fatal("stale conversion remained eligible")
	}
}

func TestUSDConversionRequiresFreshHTTPDateAndPreservesItsObservationTime(t *testing.T) {
	for _, mode := range []string{"fresh", "missing", "malformed", "stale", "future", "duplicate-date", "oversized", "duplicate-payload", "wrong-currency"} {
		t.Run(mode, func(t *testing.T) {
			now := time.Unix(1795700000, 0)
			observed := now.Add(-time.Minute)
			client := NewClient()
			client.now = func() time.Time { return now }
			client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == bybitURL {
					return response(completeFixture(now)), nil
				}
				if r.URL.String() != usdRateURL {
					t.Error("unexpected price endpoint", r.URL)
					return nil, ErrUnavailable
				}
				result := usdRateResponse(observed, `{"data":{"currency":"USDT","rates":{"USD":"0.97"}}}`)
				switch mode {
				case "missing":
					result.Header.Del("Date")
				case "malformed":
					result.Header.Set("Date", "unverified-generation-time")
				case "stale":
					result.Header.Set("Date", now.Add(-MaxQuoteAge-time.Second).UTC().Format(http.TimeFormat))
				case "future":
					result.Header.Set("Date", now.Add(31*time.Second).UTC().Format(http.TimeFormat))
				case "duplicate-date":
					result.Header.Add("Date", now.UTC().Format(http.TimeFormat))
				case "oversized":
					result.ContentLength = maxResponse + 1
				case "duplicate-payload":
					result = usdRateResponse(observed, `{"data":{"currency":"USDT","rates":{"USD":"0.97","USD":"1"}}}`)
				case "wrong-currency":
					result = usdRateResponse(observed, `{"data":{"currency":"USD","rates":{"USD":"0.97"}}}`)
				}
				return result, nil
			})
			result, err := client.PricesUSD(context.Background(), nil)
			if err != nil || len(result.Quotes) != len(pairs) {
				t.Fatal("conversion failure changed legacy ticker observations", err)
			}
			quote, ok := FreshUSDConversion(result, now)
			if mode == "fresh" {
				if !ok || quote.ObservedAt != observed.UnixMilli() {
					t.Fatal("HTTP Date was replaced by local retrieval time", quote)
				}
				now = now.Add(RefreshInterval + time.Second)
				refreshed, err := client.PricesUSD(context.Background(), nil)
				if err != nil || refreshed.USDTUSD != nil {
					t.Fatal("an unchanged cached HTTP response was rejuvenated after its Date expired", refreshed.USDTUSD, err)
				}
			} else if ok || result.USDTUSD != nil {
				t.Fatal("missing, stale or malformed HTTP/payload evidence became a fresh USD rate", mode, result.USDTUSD)
			}
		})
	}
}

// Explicitly opted in: two fixed public contract identities, no wallet/profile,
// balance, RPC credential, exchange credential, or transaction operation.
func TestLivePublicUSDContractPrices(t *testing.T) {
	if os.Getenv("CRYPTOWALLET_LIVE_USD_MARKETDATA") != "1" {
		t.Skip("set CRYPTOWALLET_LIVE_USD_MARKETDATA=1 for bounded public USD reads")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	identities := []TokenIdentity{
		usdIdentity("base-mainnet", "0xf43eb8de897fbc7f2502483b2bef7bb9ea179229", 18),
		usdIdentity("base-mainnet", "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913", 6),
	}
	result, err := NewClient().PricesUSD(ctx, identities)
	if err != nil {
		t.Fatal("bounded public USD request failed", err)
	}
	now := time.Now()
	conversion, ok := FreshUSDConversion(result, now)
	t.Logf("USDT/USD fresh=%t HTTP observation=%d", ok, conversion.ObservedAt)
	if !ok {
		t.Error("fixed Coinbase conversion is unavailable without fresh HTTP generation evidence")
	}
	for index, identity := range identities {
		quote, ok := FreshTokenUSD(result, identity, now)
		t.Logf("Base public token %d fresh=%t observation=%d decimals=%d", index+1, ok, quote.ObservedAt, identity.Asset.Decimals)
		if !ok {
			t.Error("public contract USD observation did not satisfy exact identity, decimals, confidence and freshness", index+1)
		}
	}
}

func TestUSDConcurrentReadsCoalesceAndCancelledWaiterReturnsPromptly(t *testing.T) {
	now := time.Now()
	identity := usdIdentity("ethereum-mainnet", "0x0000000000000000000000000000000000000123", 6)
	client := NewClient()
	client.now = func() time.Time { return now }
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var once sync.Once
	defer once.Do(func() { close(release) })
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == bybitURL {
			return response(completeFixture(now)), nil
		}
		if r.URL.String() == usdRateURL {
			return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"0.99"}}}`), nil
		}
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		coin, _ := tokenCoin(identity)
		return usdCoinsResponse(map[string]any{coin: usdCoinFixture(6, "1", now)}), nil
	})
	first := make(chan error, 1)
	go func() { _, err := client.PricesUSD(context.Background(), []TokenIdentity{identity}); first <- err }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan error, 1)
	go func() { _, err := client.PricesUSD(ctx, []TokenIdentity{identity}); waiter <- err }()
	cancel()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.Canceled) {
			t.Error("cancelled waiter did not return context cancellation", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("cancelled waiter remained blocked behind another request's HTTP I/O")
	}
	var group sync.WaitGroup
	for index := 0; index < 8; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := client.PricesUSD(context.Background(), []TokenIdentity{identity}); err != nil {
				t.Error(err)
			}
		}()
	}
	once.Do(func() { close(release) })
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent identical token requests were not coalesced", calls.Load())
	}
}

func TestUSDTokenRequestsBoundIdentitiesAndBatchSize(t *testing.T) {
	now := time.Now()
	identities := make([]TokenIdentity, 0, 520)
	for index := 0; index < 520; index++ {
		identities = append(identities, usdIdentity("base-mainnet", fmt.Sprintf("0x%040x", index), 18))
	}
	client := NewClient()
	client.now = func() time.Time { return now }
	var batches atomic.Int32
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == bybitURL {
			return response(completeFixture(now)), nil
		}
		if r.URL.String() == usdRateURL {
			return usdRateResponse(now, `{"data":{"currency":"USDT","rates":{"USD":"1"}}}`), nil
		}
		if !strings.HasPrefix(r.URL.String(), tokenPriceURL) {
			t.Error("unsupported endpoint", r.URL)
		}
		coins := strings.Split(strings.TrimPrefix(r.URL.String(), tokenPriceURL), ",")
		if len(coins) > 64 || len(r.URL.String()) > 8192 {
			t.Error("token oracle request exceeded its batch/URL bound")
		}
		batches.Add(1)
		data := map[string]any{}
		for _, coin := range coins {
			data[coin] = usdCoinFixture(18, "1", now)
		}
		return usdCoinsResponse(data), nil
	})
	result, err := client.PricesUSD(context.Background(), identities)
	if err != nil || len(result.TokenUSD) != 512 || batches.Load() != 8 {
		t.Fatal("token price collection exceeded its bounded universe", len(result.TokenUSD), batches.Load(), err)
	}
}

func TestUSDDecimalNormalizationIsBoundedAndExact(t *testing.T) {
	for _, input := range []string{"1", "0.000000000000000000000000000000000001", "2.50e-4", "1.234567890123456789012345678901234567e2", "123000.000"} {
		output, ok := decimalOraclePrice(input)
		expected, _ := new(big.Rat).SetString(input)
		actual, valid := new(big.Rat).SetString(output)
		if !ok || !valid || actual.Cmp(expected) != 0 {
			t.Fatal("normalization rounded a valid decimal observation", input, output)
		}
	}
	for _, input := range []string{"0", "-1", "1e999", "1e-999", "1e9999", "NaN", "Infinity", "1/3", "0.123456789012345678901234567890123456789", strings.Repeat("9", 129)} {
		if output, ok := decimalOraclePrice(input); ok {
			t.Fatal("unbounded, rounded or invalid price was accepted", input, output)
		}
	}
	for _, contract := range []string{"../private", ".invalid", "invalid.", "invalid..near", "UPPER.near", "with space.near", "bad?private", "bad#private"} {
		if _, ok := tokenCoin(usdIdentity("near-mainnet", contract, 24)); ok {
			t.Fatal("invalid NEAR contract entered a public URL", contract)
		}
	}
}

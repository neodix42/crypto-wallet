package vault

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
)

func venueVaultFixture() *Data {
	d := exchangeVaultFixture()
	o := &d.Exchange.Operations[0]
	o.AccountID, o.AssetID = "", ""
	o.CurrentFunds = true
	o.Venue = &exchange.VenueLedger{UID: "123", AccountType: "UNIFIED", Symbol: "DOGEBTC", BaseCoin: "DOGE", QuoteCoin: "BTC"}
	order := bybit.SpotOrder{Category: "spot", Symbol: "DOGEBTC", Side: "Sell", OrderType: "Market", Qty: "1", MarketUnit: "baseCoin", SlippageToleranceType: "Percent", SlippageTolerance: "0.5", OrderLinkID: o.ID}
	raw, _ := json.Marshal(order)
	o.Payload = string(raw)
	o.LastPrice, o.Fee, o.FeeCoin = "0.0001", "0.0000001", "BTC"
	o.Digest = ExchangeDigest(*o)
	return d
}

func TestVenueLedgerEncryptedRoundtripAndLegacyDigestCompatibility(t *testing.T) {
	legacy := exchangeVaultFixture().Exchange.Operations[0]
	raw, _ := json.Marshal(legacy)
	if bytes.Contains(raw, []byte(`"venue"`)) {
		t.Fatal("legacy immutable serialization changed")
	}
	// This vector predates the optional venue field; new typed records must not
	// relabel or redigest existing authorized operations.
	if legacy.Digest != "e0beeba1ed491060d5644d6300374c13aa3f14355f8937fc7ca002e6303d861a" {
		t.Fatal("legacy digest changed")
	}
	d := venueVaultFixture()
	plain, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := Seal(plain, testPassword, testParams)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cipher, []byte(`"uid":"123"`)) {
		t.Fatal("UID persisted outside encrypted vault")
	}
	opened, err := Open(cipher, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(opened)
	restored, err := Decode(opened)
	if err != nil || !reflect.DeepEqual(restored.Exchange, d.Exchange) {
		t.Fatal("venue identity roundtrip", err)
	}
	for name, mutate := range map[string]func(*ExchangeOperation){
		"fake wallet": func(o *ExchangeOperation) { o.AccountID = "a" }, "fake asset": func(o *ExchangeOperation) { o.AssetID = "near-mainnet:native" }, "chain": func(o *ExchangeOperation) { o.ChainType = "BTC" }, "untyped policy": func(o *ExchangeOperation) { o.CurrentFunds = false }, "wrong uid": func(o *ExchangeOperation) { o.Venue.UID = "0" }, "wrong symbol": func(o *ExchangeOperation) { o.Venue.QuoteCoin = "USDT" }, "wrong provider": func(o *ExchangeOperation) { o.Endpoint = "https://api.binance.com" }, "withdraw scope": func(o *ExchangeOperation) { o.Kind = "withdraw" },
	} {
		t.Run(name, func(t *testing.T) {
			d := venueVaultFixture()
			o := &d.Exchange.Operations[0]
			mutate(o)
			o.Digest = ExchangeDigest(*o)
			if _, err := d.Encode(); err == nil {
				t.Fatal("invalid typed ledger accepted")
			}
		})
	}
}

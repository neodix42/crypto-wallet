package bybit

import (
	"net/url"
	"strings"
	"testing"
)

func TestInventoryAuthorizationIsOwnAccountReadOnlyAndBounded(t *testing.T) {
	for _, request := range []AuthRequest{
		readRequest("/v5/asset/transfer/query-account-coins-balance", "accountType=FUND"),
		readRequest("/v5/asset/transfer/query-account-coins-balance", "accountType=UNIFIED&coin=BTC%2CETH%2CUSDT"),
		readRequest("/v5/account/wallet-balance", "accountType=UNIFIED"),
	} {
		if ValidateAuthRequest(request) != nil {
			t.Fatal("reviewed own-account inventory request rejected", request.Path)
		}
		if _, err := HMAC(fixtureKey, []byte(fixtureSecret), request); err != nil {
			t.Fatal("read-only inventory could not be authenticated", err)
		}
		for _, parameter := range []string{"memberId", "toMemberId", "address", "cursor", "withBonus", "toAccountType"} {
			bad := request
			query, _ := url.ParseQuery(bad.Payload)
			query.Set(parameter, "1")
			bad.Payload = query.Encode()
			if ValidateAuthRequest(bad) == nil {
				t.Fatal("inventory request acquired unrelated parameter", parameter)
			}
		}
		bad := request
		bad.Method = "POST"
		if ValidateAuthRequest(bad) == nil {
			t.Fatal("inventory endpoint acquired write authority")
		}
	}
	for _, request := range []AuthRequest{
		readRequest("/v5/asset/transfer/query-account-coins-balance", "accountType=UNIFIED"),
		readRequest("/v5/asset/transfer/query-account-coins-balance", "accountType=FUND&coin=USDT"),
		readRequest("/v5/account/wallet-balance", "accountType=FUND"),
		readRequest("/v5/account/wallet-balance", "accountType=UNIFIED&coin=USDT"),
	} {
		if ValidateAuthRequest(request) == nil {
			t.Fatal("unreviewed inventory shape accepted", request.Path)
		}
	}
	for _, coins := range []string{"", "BTC,BTC", "ETH,BTC", "btc", "BTC,", ",BTC", "BTC,,ETH", "BTC/ETH", "BTC\n", strings.Join([]string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K"}, ",")} {
		query := url.Values{"accountType": {"UNIFIED"}, "coin": {coins}}
		if ValidateAuthRequest(readRequest("/v5/asset/transfer/query-account-coins-balance", query.Encode())) == nil {
			t.Fatal("ambiguous or excessive inventory coin filter accepted")
		}
	}
}

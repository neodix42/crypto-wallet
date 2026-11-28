package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ownProofClient(t *testing.T, member any, omitted bool, uid int64, keyFor func(AuthRequest) string) *Client {
	t.Helper()
	client, err := NewWithTransport("https://api.bybit.com", func(_ context.Context, request AuthRequest) (Auth, error) {
		key := fixtureKey
		if keyFor != nil {
			key = keyFor(request)
		}
		return HMAC(key, []byte(fixtureSecret), request)
	}, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v5/user/query-api":
			return resultResponse(`{"userID":` + strconv.FormatInt(uid, 10) + `,"readOnly":0,"isMaster":true,"uta":1,"permissions":{"Spot":["SpotTrade"],"Wallet":["AccountTransfer","Withdraw"]}}`), nil
		case "/v5/asset/transfer/query-account-coin-balance":
			query := request.URL.Query()
			if query.Has("memberId") || query.Has("toMemberId") {
				t.Error("implicit own-account response gained foreign UID selectors", query)
			}
			result := singleCoinResult(query.Get("accountType"))
			result["balance"].(map[string]any)["coin"] = query.Get("coin")
			if omitted {
				delete(result, "memberId")
			} else {
				result["memberId"] = member
			}
			raw, _ := json.Marshal(result)
			return resultResponse(string(raw)), nil
		default:
			return nil, errors.New("unexpected own-query route")
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func ownProofPair(t *testing.T, client *Client) (APIKeyInformation, Balance) {
	t.Helper()
	info, err := client.APIKeyInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	balance, err := client.AccountBalanceForPurpose(context.Background(), "UNIFIED", "USDT", BalancePurposeSpot)
	if err != nil {
		t.Fatal(err)
	}
	return info, balance
}

func TestSingleCoinImplicitUIDRequiresActualSameKeyOwnReadProvenance(t *testing.T) {
	for _, test := range []struct {
		name    string
		member  any
		omitted bool
	}{
		{"omitted", nil, true}, {"empty", "", false}, {"null", nil, false}, {"numeric-zero", 0, false}, {"string-zero", "0", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := ownProofClient(t, test.member, test.omitted, 123, nil)
			info, balance := ownProofPair(t, client)
			if balance.MemberID != "" || !balance.OwnQueryMatches(info, client.Endpoint(), "UNIFIED", "USDT") {
				t.Fatal("implicit own response fabricated UID or lost authenticated scope", balance.MemberID)
			}
			// Serializing the public observations must not persist implicit authority.
			rawInfo, _ := json.Marshal(info)
			rawBalance, _ := json.Marshal(balance)
			var restoredInfo APIKeyInformation
			var restoredBalance Balance
			_ = json.Unmarshal(rawInfo, &restoredInfo)
			_ = json.Unmarshal(rawBalance, &restoredBalance)
			if restoredBalance.OwnQueryMatches(info, client.Endpoint(), "UNIFIED", "USDT") || balance.OwnQueryMatches(restoredInfo, client.Endpoint(), "UNIFIED", "USDT") || strings.Contains(string(rawInfo)+string(rawBalance), "Fingerprint") || strings.Contains(string(rawBalance), "ownQuery") {
				t.Fatal("public JSON could restore or reveal own-query provenance")
			}
		})
	}
}

func TestSingleCoinUIDRepresentationPreservesExactPositiveIntegersAndRejectsMalformedValues(t *testing.T) {
	const largeUID int64 = 9007199254740993 // Cannot round-trip through float64.
	for _, member := range []any{strconv.FormatInt(largeUID, 10), json.RawMessage(strconv.FormatInt(largeUID, 10))} {
		client := ownProofClient(t, member, false, largeUID, nil)
		info, balance := ownProofPair(t, client)
		if balance.MemberID != strconv.FormatInt(largeUID, 10) || !balance.OwnQueryMatches(info, client.Endpoint(), "UNIFIED", "USDT") {
			t.Fatal("integer UID lost exact digits", balance.MemberID)
		}
	}
	for _, member := range []any{true, []any{}, map[string]any{}, "0123", " 123", "123.0", "1e3", json.RawMessage(`123.0`), json.RawMessage(`1e3`), json.RawMessage(`-123`)} {
		client := ownProofClient(t, member, false, 123, nil)
		_, err := client.AccountBalanceForPurpose(context.Background(), "UNIFIED", "USDT", BalancePurposeSpot)
		var bad *BalanceResponseError
		if !errors.As(err, &bad) || bad.Field != BalanceResponseMemberIDType || !errors.Is(err, ErrInvalidResponse) {
			t.Fatal("malformed UID acquired own-query identity", member, err)
		}
	}
	for _, raw := range []string{`{"memberId":null,"MemberId":"123"}`, `{"MemberId":"123"}`} {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal([]byte(raw), &fields)
		if _, field := singleCoinMemberID(fields, true); field != BalanceResponseMemberIDType {
			t.Fatal("ambiguous UID spelling acquired own-query identity", raw)
		}
	}
	for _, member := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`""`), json.RawMessage(`0`), json.RawMessage(`"0"`)} {
		fields := map[string]json.RawMessage{}
		if member != nil {
			fields["memberId"] = member
		}
		if _, field := singleCoinMemberID(fields, false); field != BalanceResponseMemberIDMissing {
			t.Fatal("absent/sentinel UID was accepted without own-request evidence", field)
		}
	}
}

func TestSingleCoinOwnReadProofCannotBeReboundMutatedOrFabricated(t *testing.T) {
	client := ownProofClient(t, "", false, 123, nil)
	info, balance := ownProofPair(t, client)
	for _, change := range []string{"key-uid", "type", "coin", "member", "wallet", "transfer", "safe", "ltv", "expired-key", "expired-balance", "fabricated-key", "fabricated-balance"} {
		t.Run(change, func(t *testing.T) {
			key, observed := info, balance
			switch change {
			case "key-uid":
				key.UserID = 456
			case "type":
				observed.AccountType = "FUND"
			case "coin":
				observed.Balance.Coin = "VVV"
			case "member":
				observed.MemberID = "456"
			case "wallet":
				observed.Balance.WalletBalance = "999999"
			case "transfer":
				observed.Balance.TransferBalance = "999999"
			case "safe":
				observed.Balance.TransferSafeAmount = "999999"
			case "ltv":
				observed.Balance.LtvTransferSafeAmount = "999999"
			case "expired-key":
				key.readProof.read.at = time.Now().Add(-2 * time.Minute)
			case "expired-balance":
				observed.ownQuery.read.at = time.Now().Add(-2 * time.Minute)
			case "fabricated-key":
				key.readProof = apiKeyReadProof{}
			case "fabricated-balance":
				observed.ownQuery = balanceReadProof{}
			}
			if observed.OwnQueryMatches(key, client.Endpoint(), "UNIFIED", "USDT") {
				t.Fatal("changed public fields revived implicit identity", change)
			}
		})
	}
	for _, scope := range [][3]string{{"https://api.bybit.ae", "UNIFIED", "USDT"}, {client.Endpoint(), "FUND", "USDT"}, {client.Endpoint(), "UNIFIED", "VVV"}} {
		if balance.OwnQueryMatches(info, scope[0], scope[1], scope[2]) {
			t.Fatal("own-query proof was rebound to another endpoint/pool/coin", scope)
		}
	}
	otherKey := ownProofClient(t, nil, true, 123, func(request AuthRequest) string {
		if request.Path == "/v5/asset/transfer/query-account-coin-balance" {
			return fixtureKey + "Changed"
		}
		return fixtureKey
	})
	otherInfo, otherBalance := ownProofPair(t, otherKey)
	if otherBalance.OwnQueryMatches(otherInfo, otherKey.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("same endpoint/UID hid a changed authenticated API key")
	}
	foreign := ownProofClient(t, "456", false, 123, nil)
	foreignInfo, foreignBalance := ownProofPair(t, foreign)
	if foreignBalance.OwnQueryMatches(foreignInfo, foreign.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("explicit foreign UID was ignored despite own query")
	}
	foreignBalance.MemberID = ""
	if foreignBalance.OwnQueryMatches(foreignInfo, foreign.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("zeroing an explicit UID converted foreign identity to implicit proof")
	}
}

func TestSignedExplicitUIDCannotDowngradeChangedKeyOrMutatedInfoToLegacyEquality(t *testing.T) {
	client := ownProofClient(t, "123", false, 123, nil)
	info, balance := ownProofPair(t, client)
	if !balance.RequiresOwnQueryProof(info) || !balance.OwnQueryMatches(info, client.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("signed explicit UID lost its paired authentication requirement")
	}
	changedKey := ownProofClient(t, "123", false, 123, func(request AuthRequest) string {
		if request.Path == "/v5/asset/transfer/query-account-coin-balance" {
			return fixtureKey + "Changed"
		}
		return fixtureKey
	})
	changedInfo, changedBalance := ownProofPair(t, changedKey)
	if !changedBalance.RequiresOwnQueryProof(changedInfo) || changedBalance.OwnQueryMatches(changedInfo, changedKey.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("equal explicit UID bypassed a changed actual signing key")
	}
	mutatedInfo, mutatedBalance := info, balance
	mutatedInfo.UserID, mutatedBalance.MemberID = 456, "456"
	if !mutatedBalance.RequiresOwnQueryProof(mutatedInfo) || mutatedBalance.OwnQueryMatches(mutatedInfo, client.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("mutating public UID fields revived explicit identity authority")
	}
	plainInfo, plainBalance := info, balance
	plainInfo.readProof = apiKeyReadProof{}
	plainBalance.ownQuery = balanceReadProof{}
	if !balance.RequiresOwnQueryProof(plainInfo) || !plainBalance.RequiresOwnQueryProof(info) || plainBalance.RequiresOwnQueryProof(plainInfo) {
		t.Fatal("partial signed provenance was downgraded or a plain fixture invented it")
	}
	expired := balance
	expired.ownQuery.read.at = time.Now().Add(-2 * time.Minute)
	if !expired.RequiresOwnQueryProof(info) || expired.OwnQueryMatches(info, client.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("expired signed response fell back to plain explicit UID equality")
	}
}

func TestConcurrentSignedReadsKeepTheirOwnAPIKeyProofThroughReorderedResponses(t *testing.T) {
	type identityKey struct{}
	type identity struct {
		key string
		uid int64
	}
	ctxA := context.WithValue(context.Background(), identityKey{}, identity{fixtureKey + "A", 123})
	ctxB := context.WithValue(context.Background(), identityKey{}, identity{fixtureKey + "B", 456})
	startedA, releaseA := make(chan struct{}), make(chan struct{})
	client, err := NewWithTransport("https://api.bybit.com", func(ctx context.Context, request AuthRequest) (Auth, error) {
		return HMAC(ctx.Value(identityKey{}).(identity).key, []byte(fixtureSecret), request)
	}, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		who := request.Context().Value(identityKey{}).(identity)
		if request.URL.Path == "/v5/user/query-api" {
			return resultResponse(`{"userID":` + strconv.FormatInt(who.uid, 10) + `,"readOnly":0,"isMaster":true,"uta":1,"permissions":{"Spot":["SpotTrade"],"Wallet":["AccountTransfer","Withdraw"]}}`), nil
		}
		if who.uid == 123 {
			close(startedA)
			<-releaseA
		}
		result := singleCoinResult("UNIFIED")
		delete(result, "memberId")
		raw, _ := json.Marshal(result)
		return resultResponse(string(raw)), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	infoA, err := client.APIKeyInfo(ctxA)
	if err != nil {
		t.Fatal(err)
	}
	infoB, err := client.APIKeyInfo(ctxB)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		balance Balance
		err     error
	}
	resultA := make(chan outcome, 1)
	go func() {
		value, err := client.AccountBalanceForPurpose(ctxA, "UNIFIED", "USDT", BalancePurposeSpot)
		resultA <- outcome{value, err}
	}()
	select {
	case <-startedA:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not reach its response barrier")
	}
	balanceB, err := client.AccountBalanceForPurpose(ctxB, "UNIFIED", "USDT", BalancePurposeSpot)
	close(releaseA)
	valueA := <-resultA
	if err != nil || valueA.err != nil || !valueA.balance.OwnQueryMatches(infoA, client.Endpoint(), "UNIFIED", "USDT") || !balanceB.OwnQueryMatches(infoB, client.Endpoint(), "UNIFIED", "USDT") || valueA.balance.OwnQueryMatches(infoB, client.Endpoint(), "UNIFIED", "USDT") || balanceB.OwnQueryMatches(infoA, client.Endpoint(), "UNIFIED", "USDT") {
		t.Fatal("concurrent actual authorizations were replaced by another read's key", err, valueA.err)
	}
}

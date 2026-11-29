package signer

import (
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

func TestBybitAdjustedClockRetainsLocalFreshnessAndOneUseExactApproval(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	request := bybit.AuthRequest{Endpoint: "https://api.bybit.com", Method: "GET", Path: "/v5/user/query-api", LocalTimestampMS: time.Now().UnixMilli(), ReceiveWindowMS: 5000}
	for _, offset := range []int64{-12_000, 12_000} {
		request.TimestampMS = request.LocalTimestampMS + offset
		if _, err := e.ExchangeAuth(request); err != nil {
			t.Fatalf("bounded Bybit clock adjustment refused: %v", err)
		}
	}
	for _, mutate := range []func(*bybit.AuthRequest){
		func(r *bybit.AuthRequest) { r.LocalTimestampMS -= 6000; r.TimestampMS = r.LocalTimestampMS },
		func(r *bybit.AuthRequest) { r.LocalTimestampMS += 60_000; r.TimestampMS = r.LocalTimestampMS },
		func(r *bybit.AuthRequest) { r.TimestampMS = r.LocalTimestampMS + 30_001 },
		func(r *bybit.AuthRequest) { r.TimestampMS = r.LocalTimestampMS - 30_001 },
		func(r *bybit.AuthRequest) { r.LocalTimestampMS = -1 },
	} {
		bad := request
		mutate(&bad)
		if _, err := e.ExchangeAuth(bad); err == nil {
			t.Fatal("stale local request or excessive server skew accepted")
		}
	}
	operation, err := e.PrepareExchange(exchangeSwap(account))
	if err != nil {
		t.Fatal(err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	post := exchangeRequest(operation)
	post.LocalTimestampMS, post.TimestampMS = post.TimestampMS, post.TimestampMS+12_000
	tampered := post
	tampered.Payload += " "
	if _, err := e.ExchangeAuth(tampered); err == nil {
		t.Fatal("clock adjustment bypassed exact payload approval")
	}
	auth, err := e.ExchangeAuth(post)
	if err != nil {
		t.Fatal(err)
	}
	assertExchangeHMAC(t, post, auth)
	if _, err := e.ExchangeAuth(post); err == nil {
		t.Fatal("clock-adjusted POST replay accepted")
	}
}

func TestBybitAdjustedClockCannotReviveExpiredApproval(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	operation, err := e.PrepareExchange(exchangeSwap(account))
	if err != nil {
		t.Fatal(err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	x, err := e.exchangeData()
	if err != nil {
		t.Fatal(err)
	}
	for i := range x.Operations {
		if x.Operations[i].ID == operation.ID {
			x.Operations[i].ExpiresAt = time.Now().Unix() - 1
			x.Operations[i].Digest = vault.ExchangeDigest(x.Operations[i])
			e.exchangeAuthorizations[operation.ID] = x.Operations[i].Digest
		}
	}
	post := exchangeRequest(operation)
	post.LocalTimestampMS, post.TimestampMS = post.TimestampMS, post.TimestampMS-12_000
	if _, err := e.ExchangeAuth(post); err == nil {
		t.Fatal("clock-adjusted local freshness revived expired authority")
	}
}

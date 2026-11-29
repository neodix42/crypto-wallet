package bybit

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func clockResult(ms int64) *http.Response {
	return resultResponse(`{"timeSecond":"` + strconv.FormatInt(ms/1000, 10) + `","timeNano":"` + strconv.FormatInt(ms*1_000_000, 10) + `"}`)
}

func TestTimestampRejectionSynchronizesOnlySelectedAuthorityAndRetriesReadOnce(t *testing.T) {
	for _, offset := range []int64{-12_000, 12_000} {
		t.Run(strconv.FormatInt(offset, 10), func(t *testing.T) {
			c := testClient(t, `{}`)
			local := c.now().UnixMilli()
			var signed []AuthRequest
			c.authorize = func(_ context.Context, r AuthRequest) (Auth, error) {
				signed = append(signed, r)
				return HMAC(fixtureKey, []byte(fixtureSecret), r)
			}
			reads, timeReads, posts := 0, 0, 0
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" || r.URL.Host != "api.bybit.com" {
					t.Fatal("clock crossed selected authority")
				}
				if r.URL.Path == "/v5/market/time" {
					timeReads++
					if r.Method != "GET" || r.URL.RawQuery != "" || r.Header.Get("X-BAPI-API-KEY") != "" || r.Header.Get("X-BAPI-SIGN") != "" {
						t.Fatal("clock request leaked credentials or payload")
					}
					return clockResult(local + offset), nil
				}
				if r.Method == "POST" {
					posts++
					if r.GetBody != nil {
						t.Fatal("POST became replayable")
					}
					return resultResponse(`{"transferId":"` + fixtureUUID + `","status":"PENDING"}`), nil
				}
				reads++
				if reads == 1 {
					return response(`{"retCode":10002,"retMsg":"UNTRUSTED_CANARY","result":{}}`), nil
				}
				if r.Header.Get("X-BAPI-TIMESTAMP") != strconv.FormatInt(local+offset-250, 10) || r.Header.Get("X-BAPI-RECV-WINDOW") != "5000" {
					t.Fatal("corrected wire timestamp/window mismatch")
				}
				return resultResponse(`{}`), nil
			})
			var result struct{}
			var proof signedReadProof
			if err := c.doWithReadProof(context.Background(), "GET", "/v5/user/query-api", nil, nil, true, &result, &proof); err != nil || !proof.fresh() {
				t.Fatalf("read/proof recovery failed: %v", err)
			}
			if _, err := c.Transfer(context.Background(), fixtureTransfer()); err != nil {
				t.Fatal(err)
			}
			if reads != 2 || timeReads != 1 || posts != 1 || len(signed) != 3 || signed[0].LocalTimestampMS != 0 || signed[1].LocalTimestampMS != local || signed[2].TimestampMS != local+offset-250 {
				t.Fatal("unexpected retry, signing, or clock-cache behavior")
			}
		})
	}
}

func TestTimestampRecoveryIsBoundedAndNeverReplaysPOST(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		t.Run(method, func(t *testing.T) {
			c := testClient(t, `{}`)
			requests, signs, timeReads := 0, 0, 0
			c.authorize = func(_ context.Context, r AuthRequest) (Auth, error) {
				signs++
				return HMAC(fixtureKey, []byte(fixtureSecret), r)
			}
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.Path == "/v5/market/time" {
					timeReads++
					return clockResult(c.now().UnixMilli()), nil
				}
				return response(`{"retCode":10002,"result":{}}`), nil
			})
			var err error
			if method == "POST" {
				_, err = c.Transfer(context.Background(), fixtureTransfer())
			} else {
				err = c.get(context.Background(), "/v5/user/query-api", nil, true, &struct{}{})
			}
			var api *APIError
			if !errors.As(err, &api) || api.Code != 10002 || method == "POST" && (requests != 1 || signs != 1 || timeReads != 0) || method == "GET" && (requests != 3 || signs != 2 || timeReads != 1) {
				t.Fatalf("unbounded recovery or mutation replay: %v, %d/%d/%d", err, requests, signs, timeReads)
			}
		})
	}
}

func TestClockRejectsMalformedExcessiveOrDelayedObservations(t *testing.T) {
	for _, name := range []string{"missing", "mismatch", "excessive", "slow", "backwards", "redirect", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, `{}`)
			local := c.now()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			requests, signs := 0, 0
			c.authorize = func(_ context.Context, r AuthRequest) (Auth, error) {
				signs++
				return HMAC(fixtureKey, []byte(fixtureSecret), r)
			}
			c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.Path != "/v5/market/time" {
					return response(`{"retCode":10002,"result":{}}`), nil
				}
				switch name {
				case "missing":
					return resultResponse(`{}`), nil
				case "mismatch":
					return resultResponse(`{"timeSecond":"1","timeNano":"1700000000000000000"}`), nil
				case "excessive":
					return clockResult(local.Add(time.Hour).UnixMilli()), nil
				case "slow":
					c.now = func() time.Time { return local.Add(3 * time.Second) }
				case "backwards":
					c.now = func() time.Time { return local.Add(-time.Second) }
				case "redirect":
					resp := response("CANARY")
					resp.StatusCode = 307
					return resp, nil
				case "cancelled":
					cancel()
					return nil, context.Canceled
				}
				return clockResult(local.UnixMilli()), nil
			})
			err := c.get(ctx, "/v5/user/query-api", nil, true, &struct{}{})
			var api *APIError
			if !errors.As(err, &api) || api.Code != 10002 || signs != 1 || requests != 2 || !c.clockAt.IsZero() {
				t.Fatalf("unsafe observation accepted: %v %d/%d", err, signs, requests)
			}
		})
	}
}

func TestClockRefreshesExpiredObservationBeforeSigningMutation(t *testing.T) {
	c := testClient(t, `{}`)
	local := c.now()
	c.clockOffsetMS, c.clockAt = 10_000, local.Add(-2*time.Minute)
	steps := ""
	c.authorize = func(_ context.Context, r AuthRequest) (Auth, error) {
		steps += "S"
		if r.TimestampMS != local.UnixMilli()+19_750 || r.LocalTimestampMS != local.UnixMilli() {
			t.Fatal("stale offset used by mutation")
		}
		return HMAC(fixtureKey, []byte(fixtureSecret), r)
	}
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v5/market/time" {
			steps += "T"
			return clockResult(local.Add(20 * time.Second).UnixMilli()), nil
		}
		steps += "P"
		return resultResponse(`{"transferId":"` + fixtureUUID + `","status":"PENDING"}`), nil
	})
	if _, err := c.Transfer(context.Background(), fixtureTransfer()); err != nil || steps != "TSP" {
		t.Fatalf("mutation signed before fresh time observation: %s %v", steps, err)
	}
}

func TestPrivateClockSampleAndCorrectionShareObservationLock(t *testing.T) {
	c := testClient(t, `{}`)
	local := c.now()
	c.clockAt, c.clockOffsetMS = local.Add(-time.Second), 12_000
	c.now = func() time.Time {
		if c.clockMu.TryLock() {
			c.clockMu.Unlock()
			t.Error("private timestamp sampled before locking clock observation")
		}
		return local
	}
	c.authorize = func(_ context.Context, r AuthRequest) (Auth, error) {
		if r.TimestampMS != local.UnixMilli()+12_000 || r.LocalTimestampMS != local.UnixMilli() {
			t.Fatal("private request omitted the current correction")
		}
		return HMAC(fixtureKey, []byte(fixtureSecret), r)
	}
	if err := c.get(context.Background(), "/v5/user/query-api", nil, true, &struct{}{}); err != nil {
		t.Fatal(err)
	}
}

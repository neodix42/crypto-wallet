package bybit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"localwallet/internal/ipc"
)

func TestAuthorizerFailurePreservesTypedCauseWithoutHTTPOrPrivateText(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		for _, scenario := range []struct {
			name, code string
			cause      error
		}{
			{"request", "REQUEST_DENIED", fmt.Errorf("PRIVATE_AUTH_CANARY: %w", ipc.NewRequestError("REQUEST_DENIED"))},
			{"cancelled", "REQUEST_CANCELLED", fmt.Errorf("PRIVATE_AUTH_CANARY: %w", context.Canceled)},
			{"timeout", "NETWORK_TIMEOUT", fmt.Errorf("PRIVATE_AUTH_CANARY: %w", context.DeadlineExceeded)},
			{"raw", "REQUEST_FAILED_STATE_UNKNOWN", errors.New("PRIVATE_AUTH_CANARY local credentials or native provider context")},
			// Unwrapping this synthetic authorizer cause must not newly trigger
			// the server-time recovery reserved for an actual HTTP rejection.
			{"clock-code", "REQUEST_FAILED_STATE_UNKNOWN", &APIError{Code: 10002}},
		} {
			t.Run(method+"/"+scenario.name, func(t *testing.T) {
				client := testClient(t, `{}`)
				authorizations, requests := 0, 0
				client.authorize = func(_ context.Context, request AuthRequest) (Auth, error) {
					authorizations++
					if request.Method != method {
						t.Error("authorization changed request method", request.Method)
					}
					return Auth{}, scenario.cause
				}
				client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
					requests++
					return resultResponse(`{}`), nil
				})
				var err error
				if method == "GET" {
					_, err = client.APIKeyInfo(context.Background())
				} else {
					_, err = client.CreateOrder(context.Background(), fixtureOrder())
				}
				if err == nil || !errors.Is(err, ErrAuthorization) || !errors.Is(err, scenario.cause) || ipc.ClassifyErrorCode(err) != scenario.code {
					t.Fatal("authorization failure lost its structural cause or local classification", err)
				}
				if err.Error() != ErrAuthorization.Error() || strings.Contains(fmt.Sprintf("%+v", err), "CANARY") || authorizations != 1 || requests != 0 {
					t.Fatal("authorization failure exposed private text, retried or reached HTTP", err, authorizations, requests)
				}
			})
		}
	}
}

func TestAuthorizerFailureAfterClockReadRetryRetainsCauseAndStops(t *testing.T) {
	client := testClient(t, `{}`)
	authorizations, requests, clockReads := 0, 0, 0
	cause := fmt.Errorf("PRIVATE_AUTH_CANARY: %w", ipc.NewRequestError("WALLET_LOCKED"))
	client.authorize = func(_ context.Context, request AuthRequest) (Auth, error) {
		authorizations++
		if authorizations == 1 {
			return HMAC(fixtureKey, []byte(fixtureSecret), request)
		}
		return Auth{}, cause
	}
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests++
		if request.Method != "GET" {
			t.Fatal("clock recovery emitted a mutation")
		}
		if request.URL.Path == "/v5/market/time" {
			clockReads++
			return clockResult(client.now().UnixMilli()), nil
		}
		return response(`{"retCode":10002,"result":{}}`), nil
	})
	_, err := client.APIKeyInfo(context.Background())
	if !errors.Is(err, ErrAuthorization) || !errors.Is(err, cause) || ipc.PublicErrorCode(err) != "WALLET_LOCKED" || err.Error() != ErrAuthorization.Error() || authorizations != 2 || requests != 2 || clockReads != 1 {
		t.Fatal("read recovery lost the signer failure or retried beyond its single allowance", err, authorizations, requests, clockReads)
	}
}

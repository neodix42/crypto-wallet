package near

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"localwallet/internal/chains/chainutil"
)

func TestNEARTokenErrorCategoriesUseIdentitiesWithoutProviderText(t *testing.T) {
	const private = "PRIVATE-CANARY-token-provider-body-and-path"
	for _, test := range []struct {
		err  error
		code string
	}{
		{ErrTokenSenderUnregistered, "NEAR_TOKEN_SENDER_UNREGISTERED"},
		{ErrTokenRecipientUnregistered, "NEAR_TOKEN_RECIPIENT_UNREGISTERED"},
		{ErrTokenBalanceInsufficient, "NEAR_TOKEN_BALANCE_INSUFFICIENT"},
		{ErrTokenNativeFundsInsufficient, "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT"},
		{ErrTokenPolicyChanged, "NEAR_TOKEN_POLICY_CHANGED"},
		{ErrTokenStorageUnsupported, "NEAR_TOKEN_STORAGE_UNSUPPORTED"},
		{ErrTokenRegistrationChanged, "NEAR_TOKEN_REGISTRATION_CHANGED"},
		{ErrTokenObservationUnavailable, "NEAR_TOKEN_OBSERVATION_UNAVAILABLE"},
	} {
		wrapped := fmt.Errorf("%s: %w", private, test.err)
		if got := PublicTokenErrorCode(wrapped); got != test.code || strings.Contains(got, private) {
			t.Fatal("typed NEAR token cause lost or private context disclosed", got)
		}
		for _, untrusted := range []string{test.code, test.err.Error(), test.code + " " + private} {
			if PublicTokenErrorCode(errors.New(untrusted)) != "" {
				t.Fatal("provider message forged a token failure category")
			}
		}
	}
	if PublicTokenErrorCode(nil) != "" {
		t.Fatal("nil token error classified as a failure")
	}
}

func TestNEARTokenActualReadAndStorageFailuresHaveSpecificCausesWithoutBroadcast(t *testing.T) {
	for _, test := range []struct {
		name, scope string
		change      func(map[string]any)
		cause       error
	}{
		{"contract-rpc", "contract", nil, ErrTokenObservationUnavailable},
		{"contract-code", "contract", func(r map[string]any) { r["code_hash"] = "invalid" }, ErrTokenObservationUnavailable},
		{"contract-block", "contract", func(r map[string]any) { r["block_height"] = 124 }, ErrTokenObservationUnavailable},
		{"metadata-rpc", "ft_metadata", nil, ErrTokenObservationUnavailable},
		{"metadata-schema", "ft_metadata", func(r map[string]any) { changeView(r, func(string) string { return `{"spec":"ft-1.0.0"}` }) }, ErrTokenObservationUnavailable},
		{"metadata-bound", "ft_metadata", func(r map[string]any) {
			changeView(r, func(s string) string {
				return strings.Replace(s, `"icon":null`, `"icon":"`+strings.Repeat("x", 8193)+`"`, 1)
			})
		}, ErrTokenObservationUnavailable},
		{"metadata-policy", "ft_metadata", func(r map[string]any) {
			changeView(r, func(s string) string { return strings.Replace(s, `"decimals":6`, `"decimals":78`, 1) })
		}, ErrTokenObservationUnavailable},
		{"token-balance-rpc", "ft_balance_of", nil, ErrTokenObservationUnavailable},
		{"storage-bounds-rpc", "storage_balance_bounds", nil, ErrTokenObservationUnavailable},
		{"storage-balance-rpc", "storage_balance_of", nil, ErrTokenObservationUnavailable},
		{"storage-view-block", "storage_balance_bounds", func(r map[string]any) { r["block_height"] = 124 }, ErrTokenObservationUnavailable},
		{"storage-view-encoding", "storage_balance_bounds", func(r map[string]any) { r["result"] = "PRIVATE-CANARY-malformed-view" }, ErrTokenObservationUnavailable},
		{"storage-bounds-missing", "storage_balance_bounds", func(r map[string]any) { changeView(r, func(string) string { return `{"min":"1"}` }) }, ErrTokenStorageUnsupported},
		{"storage-bounds-negative", "storage_balance_bounds", func(r map[string]any) { changeView(r, func(string) string { return `{"min":"-1","max":null}` }) }, ErrTokenStorageUnsupported},
		{"storage-bounds-bad-max", "storage_balance_bounds", func(r map[string]any) { changeView(r, func(string) string { return `{"min":"1","max":2}` }) }, ErrTokenStorageUnsupported},
		{"storage-bounds-reversed", "storage_balance_bounds", func(r map[string]any) { changeView(r, func(string) string { return `{"min":"2","max":"1"}` }) }, ErrTokenStorageUnsupported},
		{"storage-balance-missing", "storage_balance_of", func(r map[string]any) { changeView(r, func(string) string { return `{"total":"1"}` }) }, ErrTokenStorageUnsupported},
		{"storage-balance-underfunded", "storage_balance_of", func(r map[string]any) { changeView(r, func(string) string { return `{"total":"1","available":"0"}` }) }, ErrTokenStorageUnsupported},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newTokenRPC(t)
			hit := false
			f.hook = func(method string, params map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
				if method != "query" {
					return result, failure
				}
				scope := stringParam(params, "method_name")
				if stringParam(params, "request_type") == "view_account" && stringParam(params, "account_id") != f.account.Address {
					scope = "contract"
				}
				if scope != test.scope {
					return result, failure
				}
				hit = true
				if test.change == nil {
					return nil, &rpcError{Code: -1, Message: "PRIVATE-CANARY-provider-response"}
				}
				test.change(result.(map[string]any))
				return result, failure
			}
			plan, err := f.adapter.Prepare(context.Background(), f.account, f.transfer())
			if !hit || !errors.Is(err, test.cause) || PublicTokenErrorCode(err) == "" || plan.ID != "" || f.sends != 0 {
				t.Fatal("real token preparation lost its classified read/storage cause or sent", err, hit, f.sends)
			}
			if strings.Contains(err.Error(), "PRIVATE-CANARY") || strings.Contains(PublicTokenErrorCode(err), "PRIVATE-CANARY") {
				t.Fatal("untrusted provider data escaped token error classification")
			}
		})
	}
}

func TestNEARTokenViewRetainsActualCancellationAndHTTPQuotaCause(t *testing.T) {
	f := newTokenRPC(t)
	policy := f.policies[0]
	block := tokenBlock{Hash: "11111111111111111111111111111111", Height: "123"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.adapter.tokenView(ctx, policy.Network, policy.Asset.Contract, "ft_balance_of", "{}", block, 128); !errors.Is(err, ErrTokenObservationUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatal("token view hid cancellation under the observation category", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("PRIVATE-CANARY-quota-response"))
	}))
	defer server.Close()
	if err := f.adapter.SetEndpoint(policy.Network, server.URL); err != nil {
		t.Fatal(err)
	}
	_, err := f.adapter.tokenView(context.Background(), policy.Network, policy.Asset.Contract, "ft_balance_of", "{}", block, 128)
	var status *chainutil.HTTPError
	if !errors.Is(err, ErrTokenObservationUnavailable) || !errors.As(err, &status) || status.Status != http.StatusTooManyRequests || strings.Contains(err.Error(), "PRIVATE-CANARY") {
		t.Fatal("token view hid the actual provider quota or disclosed its body", err)
	}
}

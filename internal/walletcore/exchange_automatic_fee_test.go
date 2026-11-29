package walletcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/ipc"
)

func TestAutomaticSwapWalletFeeFailuresKeepSafeActionableReasonAndNoAuthority(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure error
		code    string
	}{
		{"evm-gas", &evm.InsufficientFeeBalanceError{FeeAsset: "PRIVATE_CANARY", MaxFee: "PRIVATE_CANARY"}, "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT"},
		{"ton-gas", &ton.InsufficientNativeFeeBalanceError{MaxFee: "PRIVATE_CANARY", StorageReserve: "PRIVATE_CANARY"}, "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT"},
		{"bitcoin-inputs", &bitcoin.InsufficientFeeBalanceError{FeeAsset: "PRIVATE_CANARY", MaxFee: "PRIVATE_CANARY"}, "PAYMENT_QUOTE_INSUFFICIENT_FUNDS"},
		{"pending-evm-funds", evm.ErrInsufficientPendingFunds, "PAYMENT_QUOTE_INSUFFICIENT_FUNDS"},
		{"ton-tokens", ton.ErrInsufficientTokenBalance, "PAYMENT_QUOTE_TOKEN_INSUFFICIENT"},
		{"evm-tokens", evm.ErrInsufficientTokenBalance, "PAYMENT_QUOTE_TOKEN_INSUFFICIENT"},
		{"evm-pending-tokens", evm.ErrInsufficientPendingTokenBalance, "PAYMENT_QUOTE_TOKEN_INSUFFICIENT"},
		{"rate-limit", ton.ErrRateLimited, "TON_RPC_RATE_LIMITED"},
		{"timeout", context.DeadlineExceeded, "NETWORK_TIMEOUT"},
		{"cancelled", context.Canceled, "REQUEST_CANCELLED"},
		{"classified", ipc.NewRequestError("CHAIN_DATA_INVALID"), "CHAIN_DATA_INVALID"},
		{"provider-text", errors.New("PRIVATE_CANARY PAYMENT_QUOTE_INSUFFICIENT_FUNDS"), "PAYMENT_QUOTE_UNAVAILABLE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			original := automaticQuote(t, c)
			c.adapters[0] = depositFeeFailure{Adapter: adapter, failure: fmt.Errorf("PRIVATE_CANARY: %w", tc.failure)}
			_, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5"}))
			want := "EXCHANGE_READ_WALLET_FEE__" + tc.code
			if tc.code == "REQUEST_CANCELLED" {
				want = tc.code
			}
			if err == nil || publicRequestErrorCode(err) != want || strings.Contains(err.Error(), "PRIVATE_CANARY") {
				t.Fatal("automatic estimate lost its fixed failure category or exposed provider text", err, want)
			}
			if c.automaticSwap.view.ID != original.ID || c.automaticSwap.active.Load() || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("failed read changed the previous quote or created signing/spending authority")
			}
		})
	}
}

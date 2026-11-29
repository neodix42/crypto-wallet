package walletcore

import (
	"context"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

type cancellableExchangeReadAPI struct {
	*fixtureExchangeAPI
	started chan context.Context
}

func (a *cancellableExchangeReadAPI) block(ctx context.Context) error {
	a.started <- ctx
	<-ctx.Done()
	return ctx.Err()
}
func (a *cancellableExchangeReadAPI) APIKeyInfo(ctx context.Context) (bybit.APIKeyInformation, error) {
	return bybit.APIKeyInformation{}, a.block(ctx)
}
func (a *cancellableExchangeReadAPI) AccountBalance(ctx context.Context, _, _ string) (bybit.Balance, error) {
	return bybit.Balance{}, a.block(ctx)
}
func (*cancellableExchangeReadAPI) FundingInventory(context.Context) (bybit.InventoryAccount, error) {
	return bybit.InventoryAccount{}, nil
}
func (*cancellableExchangeReadAPI) UnifiedInventory(context.Context) (bybit.InventoryAccount, error) {
	return bybit.InventoryAccount{}, nil
}
func (*cancellableExchangeReadAPI) UnifiedTransferBalances(context.Context, []string) (bybit.InventoryAccount, error) {
	return bybit.InventoryAccount{}, nil
}

func (a *cancellableExchangeReadAPI) SpotCatalogue(ctx context.Context) ([]bybit.SpotMarket, error) {
	return nil, a.block(ctx)
}
func (a *cancellableExchangeReadAPI) RecentSpotOrders(ctx context.Context, _ string) (bybit.SpotHistoryPage, error) {
	return bybit.SpotHistoryPage{}, a.block(ctx)
}
func (a *cancellableExchangeReadAPI) VenueSpotInstrument(ctx context.Context, _ string) (bybit.Instrument, error) {
	return bybit.Instrument{}, a.block(ctx)
}
func (a *cancellableExchangeReadAPI) VenueSpotTicker(ctx context.Context, symbol string) (bybit.Ticker, error) {
	return a.SpotTicker(ctx, symbol)
}
func (a *cancellableExchangeReadAPI) VenueSpotFeeRate(ctx context.Context, symbol string) (bybit.FeeRate, error) {
	return a.SpotFeeRate(ctx, symbol)
}
func (a *cancellableExchangeReadAPI) CreateVenueSpotOrder(context.Context, bybit.SpotOrder, string, string) (bybit.OrderAcknowledgement, error) {
	panic("read cannot trade")
}
func (a *cancellableExchangeReadAPI) VenueFindOrder(context.Context, string, string) (*bybit.Order, error) {
	panic("catalogue read cannot reconcile")
}
func (a *cancellableExchangeReadAPI) VenueExecutions(context.Context, string, string, string) (bybit.ExecutionPage, error) {
	panic("catalogue read cannot read executions")
}

func TestExchangeObservationCancellationStopsOnlyBoundReadWithoutEconomicEffects(t *testing.T) {
	for _, method := range []string{"exchangeInventory", "exchangeDepositPreview", "exchangeFundingBalances", "exchangeWithdrawOptions", "exchangeTransferOptions", "exchangeSpotCatalogue", "exchangeSpotQuote", "exchangeRecentSwaps"} {
		for _, queued := range []bool{false, true} {
			name := method + "/active"
			if queued {
				name = method + "/queued"
			}
			t.Run(name, func(t *testing.T) {
				c, original, adapter, path := fixtureExchangeCoordinator(t)
				api := &cancellableExchangeReadAPI{fixtureExchangeAPI: original, started: make(chan context.Context, 1)}
				c.newExchange = func(string, bybit.Authorizer) (exchangeAPI, error) { return api, nil }
				request := exchangeMessage(method, nil)
				if method == "exchangeInventory" || method == "exchangeSpotCatalogue" || method == "exchangeRecentSwaps" {
					request = message(method, struct{}{})
				} else if method == "exchangeSpotQuote" {
					request = message(method, map[string]string{"symbol": "DOGEBTC", "side": "Buy"})
				} else if method == "exchangeTransferOptions" {
					request = message(method, map[string]string{"fromAccountType": "FUND"})
				} else if method == "exchangeWithdrawOptions" {
					request = message(method, map[string]any{"coin": "ETH", "existingFunds": true, "sourceAccountId": "exchange-account"})
				}
				if queued {
					if err := c.registerHistoryControl(request, c.epoch); err != nil {
						t.Fatal(err)
					}
					if err := c.cancelHistory(historyControlMessage(request)); err != nil {
						t.Fatal(err)
					}
				}
				other, stop := c.networkContext(time.Minute)
				defer stop()
				generation, last := c.child.Generation(), c.last
				result := make(chan error, 1)
				go func() { _, err := c.handle(request); result <- err }()
				var active context.Context
				select {
				case active = <-api.started:
				case err := <-result:
					t.Fatal("observation returned before reaching its read context", err)
				case <-time.After(5 * time.Second):
					t.Fatal("exchange read did not reach its provider context")
				}
				if queued {
					if active.Err() != context.Canceled {
						t.Fatal("queued cancellation started an uncancelled venue read")
					}
				} else {
					foreign := historyControlMessage(request)
					foreign.ID += "-foreign"
					if c.cancelHistory(foreign) == nil || active.Err() != nil {
						t.Fatal("foreign request cancelled an exchange observation")
					}
					if err := c.cancelHistory(historyControlMessage(request)); err != nil {
						t.Fatal(err)
					}
				}
				select {
				case err := <-result:
					if ipc.PublicErrorCode(err) != "REQUEST_CANCELLED" {
						t.Fatal("cancelled observation surfaced as a venue failure", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("exchange read cancellation blocked the coordinator")
				}
				if other.Err() != nil || !c.active || c.last != last || c.child.Generation() != generation || c.cancelHistory(historyControlMessage(request)) == nil || adapter.prepares != 0 || adapter.submits != 0 || original.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("observation cancellation affected signer session, other authority or funds")
				}
				if _, err := c.handle(message("accounts", struct{}{})); err != nil {
					t.Fatal("unlocked session unusable after cancelling a venue read", err)
				}
			})
		}
	}
}

func TestExchangeObservationControlsCannotCancelEconomicOrUnapprovedMethods(t *testing.T) {
	c, _ := fakeCoordinator(t, &publicAdapter{}, nil)
	for _, method := range []string{"exchangeDeposit", "exchangeSwap", "exchangeWithdraw", "exchangeFundingMove", "exchangeUnifiedMove", "exchangeFundingTransfer", "exchangeDepositCheck", "exchangeReconcile", "exchangeAuthorize", "exchangeQuote", "exchangeStatus", "exchangeSpotOrder", "exchangeVenueTransfer", "prepare", "send", "sign"} {
		request := message(method, struct{}{})
		if c.registerHistoryControl(request, c.epoch) == nil || exchangeReadMethod(method) || cancellableReadMethod(method) {
			t.Fatal("economic/unapproved method acquired observation cancellation", method)
		}
	}
	request := message("exchangeDepositPreview", struct{}{})
	if err := c.registerHistoryControl(request, c.epoch); err != nil {
		t.Fatal(err)
	}
	if err := c.cancelHistory(historyControlMessage(request)); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.requestID, c.requestSession, c.requestEpoch = request.ID, request.Session, c.epoch
	c.mu.Unlock()
	read, stopRead := c.exchangeReadContextAt(time.Minute, c.epoch, request.Method)
	if read.Err() != context.Canceled {
		t.Fatal("control fixture did not bind the cancelled original read")
	}
	stopRead()
	for _, method := range []string{"exchangeDeposit", "exchangeSwap", "exchangeWithdraw", "exchangeFundingTransfer", "exchangeDepositCheck"} {
		ctx, cancel := c.exchangeReadContextAt(time.Minute, c.epoch, method)
		if ctx.Err() != nil {
			t.Fatal("an economic request inherited a cancelled observation context", method)
		}
		cancel()
	}
}

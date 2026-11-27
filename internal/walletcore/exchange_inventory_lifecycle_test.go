package walletcore

import (
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
)

func TestExchangeConfigurationAcknowledgementInvalidatesSameCredentialInventory(t *testing.T) {
	for _, method := range []string{"exchangeDisconnect", "exchangeSelect", "exchangeConnect"} {
		t.Run(method, func(t *testing.T) {
			c, api, _, _ := fixtureExchangeCoordinator(t)
			cache := &exchangeInventoryCache{provider: "bybit", endpoint: "https://api.bybit.com", credential: "fixture-credential", epoch: c.epoch, created: time.Now(), cursors: map[string]exchangeInventoryPosition{"old-public-cursor": {offset: 32, fingerprint: "public-fixture"}}}
			c.mu.Lock()
			c.inventory = cache
			c.mu.Unlock()
			body := map[string]string{}
			if method == "exchangeSelect" || method == "exchangeConnect" {
				body["provider"] = "bybit"
			}
			if method == "exchangeConnect" {
				body["endpoint"] = "https://api.bybit.com"
				// The local connection can succeed before remote verification
				// fails. Its old cursors must already have been invalidated.
				api.fail["key"] = &bybit.APIError{Code: 10010}
			}
			_, err := c.handle(message(method, body))
			if method == "exchangeConnect" {
				if publicRequestErrorCode(err) != "EXCHANGE_READ_KEY__BYBIT_10010" {
					t.Fatal("fixture did not acknowledge local connection before remote refusal", err)
				}
			} else if err != nil {
				t.Fatal("local configuration acknowledgement failed", err)
			}
			c.mu.Lock()
			retained := c.inventory != nil
			c.mu.Unlock()
			if retained || api.posts != 0 {
				t.Fatal("same-credential configuration retained old ledger cursors or moved funds")
			}
		})
	}
}

func TestRejectedExchangeSelectionDoesNotDiscardCurrentInventory(t *testing.T) {
	c, _, _, _ := fixtureExchangeCoordinator(t)
	cache := &exchangeInventoryCache{created: time.Now()}
	c.mu.Lock()
	c.inventory = cache
	c.mu.Unlock()
	if _, err := c.handle(message("exchangeSelect", map[string]string{"provider": "unreviewed"})); publicRequestErrorCode(err) != "INVALID_ARGUMENT" {
		t.Fatal("unreviewed selection was not rejected", err)
	}
	c.mu.Lock()
	retained := c.inventory == cache
	c.mu.Unlock()
	if !retained {
		t.Fatal("failed selection discarded the current observation before acknowledgement")
	}
}

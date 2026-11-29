package signer

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

// Only public synthetic credentials, roots and beneficiary fields are used.
// Reopen an older, smaller adapter set with the current application defaults:
// adding supported wallets must retain every unrelated encrypted field.
func TestApplicationUpdatePreservesCredentialsSettingsAndOriginalRecords(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	importFixtureWallet(t, e, ui)
	e.data.Exchange.Credentials.Endpoint = "https://api.bybit.ae"
	e.data.Exchange.SetCredential("binance", &vault.ExchangeCredentials{Provider: "binance", Endpoint: "https://api.binance.com", APIKey: []byte("PUBLIC_UPDATE_BINANCE_KEY_48162"), Secret: []byte("PUBLIC_UPDATE_BINANCE_SECRET_48162")})
	e.data.Exchange.SetCredential("kucoin", &vault.ExchangeCredentials{Provider: "kucoin", Endpoint: "https://api.kucoin.com", APIKey: []byte("PUBLIC_UPDATE_KUCOIN_KEY_48162"), Secret: []byte("PUBLIC_UPDATE_KUCOIN_SECRET_48162"), Passphrase: []byte("PUBLIC_UPDATE_KUCOIN_PASSPHRASE_48162"), KeyVersion: 3})
	e.data.Endpoints[account.Network] = vault.Endpoint{URL: "https://rpc.example.invalid", User: "PUBLIC_UPDATE_RPC_USER", Password: "PUBLIC_UPDATE_RPC_PASSWORD", APIKey: "PUBLIC_UPDATE_RPC_KEY"}
	e.data.AccountPresentation = model.AccountPresentation{WalletLabels: map[string]string{account.ID: "Savings Ethereum"}, GroupLabels: map[string]string{"0": "Long term"}}
	e.data.AddressBook = []model.AddressBookEntry{{ID: "1234567890abcdef1234567890abcdef", AccountID: account.ID, Network: account.Network, Name: "Public fixture address", Address: account.Address}}
	e.data.ERC20Tokens = []model.ERC20Token{historicalPromotedPolicy()}
	ui.inputs = append(ui.inputs, input(publicUAEFields1...), input(publicUAEFields2...))
	op, err := e.PrepareExchange(ExchangeIntent{Kind: "withdraw", AccountID: account.ID, AssetID: account.Network + ":native", ChainType: "Ethereum", Withdrawal: &bybit.WithdrawalRequest{Coin: "ETH", Chain: "ETH", Address: account.Address, Amount: "0.2", ForceChain: 1, AccountType: "FUND", FeeType: 1}})
	if err != nil {
		t.Fatal(err)
	}
	op = authorizeExchange(t, e, ui, op)
	if _, err = e.ExchangeAuth(exchangeRequest(op)); err != nil {
		t.Fatal(err)
	}
	if err = e.UpdateExchange(op.ID, "UNKNOWN", ""); err != nil {
		t.Fatal(err)
	}
	encoded, err := e.data.Encode()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(encoded)
	expected, err := vault.Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	defer expected.Destroy()
	before, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	e.Lock()
	fresh := New(e.Files, ui, chains.All())
	fresh.parameters = e.parameters
	t.Cleanup(fresh.Lock)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err = fresh.Unlock(); err != nil {
		t.Fatal("updated application could not reopen its existing encrypted profile", err)
	}
	if len(fresh.data.Accounts) <= len(expected.Accounts) || fresh.data.Generation != expected.Generation+1 {
		t.Fatal("fixture did not exercise the supported-network update")
	}
	for _, original := range expected.Accounts {
		found := false
		for _, current := range fresh.data.Accounts {
			if current.ID == original.ID {
				found = reflect.DeepEqual(current, original)
				break
			}
		}
		if !found {
			t.Fatal("application update changed an original owned account")
		}
	}
	// Normalize only the explicitly tested additive account migration and
	// generation counter, then compare the complete authenticated document.
	comparison := *fresh.data
	comparison.Accounts, comparison.Generation = expected.Accounts, expected.Generation
	afterState, err := json.Marshal(&comparison)
	if err != nil || !bytes.Equal(encoded, afterState) {
		t.Fatal("application update lost an encrypted credential, setting, root, token, contact, beneficiary or original operation")
	}
	previous, err := e.Files.Read("vault.previous.lwv")
	if err != nil || !bytes.Equal(previous, before) {
		t.Fatal("application update did not retain the original encrypted recovery generation")
	}
	updated, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	fresh.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err = fresh.Unlock(); err != nil {
		t.Fatal(err)
	}
	reopened, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(reopened, updated) {
		t.Fatal("second startup rewrote the settled updated vault")
	}
}

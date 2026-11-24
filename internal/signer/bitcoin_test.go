package signer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/chains/evm"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func TestBitcoinUpgradePreservesMainImportedAndArchivedGroups(t *testing.T) {
	for _, environment := range []string{"mainnet", "testnet"} {
		t.Run(environment, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
			createImported(t, e, ui, environment)
			if err := e.AddAccount(1); err != nil {
				t.Fatal(err)
			}
			importFixtureWallet(t, e, ui)
			if err := e.RenameGroup(1, "Archived savings"); err != nil {
				t.Fatal(err)
			}
			if err := e.DeleteGroup(1); err != nil {
				t.Fatal(err)
			}
			original := append([]model.Account(nil), e.data.Accounts...)
			plan := model.Plan{ID: "public-original-payment", Account: original[0], Asset: original[0].Network + ":native", FeeAsset: original[0].Network + ":native", Recipient: original[0].Address, Amount: "1", MaxFee: "1", Nonce: "1", Payload: json.RawMessage(`{}`)}
			operation := journal.Operation{Plan: plan, Digest: journal.Digest(plan), State: "UNKNOWN", Signed: &model.Signed{Identity: "public-original-transaction", Bytes: []byte("public original signed bytes")}}
			e.data.Operations = []journal.Operation{operation}
			if err := e.persist(); err != nil {
				t.Fatal(err)
			}
			presentation, _ := json.Marshal(e.data.AccountPresentation)
			e.Adapters = append(e.Adapters, bitcoin.New())
			e.Lock()
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err := e.Unlock(); err != nil {
				t.Fatal(err)
			}
			if len(e.data.Accounts) != len(original)+3 || !reflect.DeepEqual(original, e.data.Accounts[:len(original)]) {
				t.Fatal("upgrade replaced an existing descriptor or omitted a stored root/index")
			}
			if len(e.data.Operations) != 1 || !reflect.DeepEqual(operation, e.data.Operations[0]) {
				t.Fatal("Bitcoin upgrade changed an original uncertain payment or its signed bytes")
			}
			after, _ := json.Marshal(e.data.AccountPresentation)
			if string(after) != string(presentation) {
				t.Fatal("network upgrade changed archived-group names/visibility metadata")
			}
			groups := map[uint32]bool{}
			for _, account := range e.data.Accounts[len(original):] {
				if account.Family != "bitcoin" || account.Network != "bitcoin-"+environment || account.Hidden != (account.GroupIndex() == 1) {
					t.Fatal("wrong Bitcoin domain or visibility", account)
				}
				seed, err := e.data.SeedForAccount(account)
				if err != nil {
					t.Fatal(err)
				}
				want, err := bitcoin.New().Derive(seed, account.Index, account.Network)
				clear(seed)
				want = model.WithImportedGroup(want, account.ImportedGroup)
				want.Hidden = account.Hidden
				if err != nil || !reflect.DeepEqual(account, want) {
					t.Fatal("Bitcoin account used another root or derivation index", err)
				}
				groups[account.GroupIndex()] = true
			}
			if !groups[0] || !groups[1] || !groups[model.ImportedGroupStart] {
				t.Fatal("Bitcoin missing from a main, archived or imported account")
			}
			before, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			e.Lock()
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err := e.Unlock(); err != nil {
				t.Fatal(err)
			}
			after, err = e.Files.Read("vault.lwv")
			if err != nil || string(before) != string(after) {
				t.Fatal("repeated unlock rewrote a completed Bitcoin upgrade")
			}
		})
	}
}

func TestBitcoinUnlockChecksOwnedChangeMetadata(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{bitcoin.New()})
	createImported(t, e, ui, "mainnet")
	account := e.data.Accounts[0]
	var params map[string]any
	if json.Unmarshal(account.Parameters, &params) != nil {
		t.Fatal("Bitcoin derivation omitted change recovery metadata")
	}
	params["changeAddress"] = "bc1q" + strings.Repeat("a", 38)
	e.data.Accounts[0].Parameters, _ = json.Marshal(params)
	if e.validateAccounts(e.data) == nil {
		t.Fatal("foreign Bitcoin change descriptor accepted")
	}
}

func TestBitcoinEndpointConfigurationRetainsOnlySupportedEsploraShape(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{bitcoin.New()})
	createImported(t, e, ui, "mainnet")
	ui.inputs = append(ui.inputs, input("https://bitcoin.example/api", "", "", ""))
	if err := e.Configure("bitcoin-mainnet"); err != nil || e.Settings()["bitcoin-mainnet"].URL != "https://bitcoin.example/api" {
		t.Fatal("custom Esplora endpoint was not encrypted with wallet settings", err)
	}
	for _, values := range [][]string{
		{"http://untrusted.example/api", "", "", ""},
		{"https://bitcoin.example/api", "username", "password", ""},
		{"https://bitcoin.example/api", "", "", "api-key"},
	} {
		ui.inputs = append(ui.inputs, input(values...))
		if e.Configure("bitcoin-mainnet") == nil {
			t.Fatal("unsupported Bitcoin endpoint configuration accepted")
		}
	}
}

package walletcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/derivation"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
)

const importedPublicPhrase = "legal winner thank year wave sausage worth useful legal winner thank yellow"

// Exercise the real private prompt frames and encrypted signer, rather than a
// public request carrying a seed. All words and credentials are test fixtures.
func TestImportWalletThroughActualCoordinatorAndSigner(t *testing.T) {
	dir, original, operation := tonProfileEncryptedFixture(t)
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
	c := &core{child: child, adapters: chains.All(), last: time.Now()}
	t.Cleanup(c.lock)
	var wire bytes.Buffer
	c.publicChannel = &ipc.Channel{W: &wire}
	inputCalls := 0
	backupDisplays := 0
	importPassword := tonProfileTestPassword
	child.OnPrompt = func(body json.RawMessage) error {
		if err := c.relayPrompt(body); err != nil {
			return err
		}
		forwarded, err := (&ipc.Channel{R: &wire}).Read()
		if err != nil || forwarded.Method != "prompt" {
			return fmt.Errorf("import prompt lost framing: %v", err)
		}
		prompt, err := uiprompt.DecodePrompt(forwarded.Body)
		if err != nil {
			return err
		}
		reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
		switch prompt.Kind {
		case "input":
			inputCalls++
			switch len(prompt.Labels) {
			case 1:
				reply.Values = []string{tonProfileTestPassword}
			case 3:
				reply.Values = []string{importPassword, importedPublicPhrase, "PUBLIC-import-passphrase"}
			default:
				return fmt.Errorf("unexpected import input count: %d", len(prompt.Labels))
			}
		case "confirm":
			if strings.Contains(prompt.Summary, importedPublicPhrase) || strings.Contains(prompt.Summary, "PUBLIC-import-passphrase") {
				return fmt.Errorf("confirmation exposed recovery material")
			}
		case "recoveryBackup":
			backupDisplays++
			if prompt.Phrase != importedPublicPhrase {
				return fmt.Errorf("backup displayed another root")
			}
		default:
			return fmt.Errorf("unexpected import prompt kind: %s", prompt.Kind)
		}
		raw, _ := json.Marshal(reply)
		return c.replyPrompt(ipc.Message{Version: 1, ID: forwarded.ID, Session: forwarded.Session, Method: "promptReply", Body: raw})
	}
	call := func(method string, body any) (snapshot, error) {
		request := message(method, body)
		request.Session = "actual-import-wallet-session"
		out, err := c.handle(request)
		if err != nil {
			return snapshot{}, err
		}
		state, ok := out.(snapshot)
		if !ok {
			return snapshot{}, fmt.Errorf("import response was not an account snapshot")
		}
		return state, nil
	}
	if _, err := call("unlock", struct{}{}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `[]`, `{"phrase":"` + importedPublicPhrase + `"}`, `{"password":"PUBLIC-password"}`, `{"entropy":"AAAAAAAAAAAAAAAAAAAAAA=="}`, `{"seed":"PUBLIC-seed"}`, `{"passphrase":"PUBLIC-import-passphrase"}`} {
		if _, err := c.handle(ipc.Message{Version: 1, ID: "malformed-import", Session: "actual-import-wallet-session", Method: "importWallet", Body: json.RawMessage(raw)}); err == nil {
			t.Fatal("import accepted recovery material on the public request channel")
		}
	}
	if inputCalls != 1 {
		t.Fatal("malformed public import opened a private prompt")
	}
	state, err := call("importWallet", struct{}{})
	if err != nil || len(state.Accounts) != len(original)*2 || !reflect.DeepEqual(state.Accounts[:len(original)], original) {
		t.Fatal("import did not preserve main wallets and add every supported network", err)
	}
	entropy, err := derivation.Import([]byte(importedPublicPhrase))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(entropy)
	seed, err := derivation.Seed(entropy, []byte("PUBLIC-import-passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(seed)
	for _, actual := range state.Accounts[len(original):] {
		if actual.ImportedGroup != 1<<31 || actual.GroupIndex() != 1<<31 || actual.Index != 0 {
			t.Fatal("imported root shared a main derivation group", actual.ID)
		}
		adapter, err := c.adapter(actual.Network)
		if err != nil {
			t.Fatal(err)
		}
		expected, err := adapter.Derive(seed, 0, actual.Network)
		if err != nil || actual.Address != expected.Address || actual.PublicKey != expected.PublicKey {
			t.Fatal("imported network used another seed or derivation index", actual.Network, err)
		}
	}
	raw, _ := json.Marshal(state)
	for _, forbidden := range []string{importedPublicPhrase, "PUBLIC-import-passphrase", tonProfileTestPassword, `"entropy"`, `"passphrase"`, `"importedSeeds"`} {
		if bytes.Contains(raw, []byte(forbidden)) {
			t.Fatal("public import result exposed private recovery data")
		}
	}
	backedUp, err := call("backupImportedPhrase", map[string]uint32{"index": 1 << 31})
	if err != nil || backupDisplays != 1 || !reflect.DeepEqual(backedUp.Accounts, state.Accounts) || backedUp.Revision != state.Revision {
		t.Fatal("private imported backup changed the wallet or exposed the wrong root", err)
	}
	if _, err := call("importWallet", struct{}{}); ipc.PublicErrorCode(err) != "WALLET_ALREADY_IMPORTED" {
		t.Fatal("duplicate import lost its fixed public reason", err)
	}
	importPassword = "PUBLIC-wrong-app-password"
	if _, err := call("importWallet", struct{}{}); ipc.PublicErrorCode(err) != "AUTHENTICATION_FAILED" {
		t.Fatal("wrong import password lost its fixed public reason", err)
	}
	importPassword = tonProfileTestPassword
	var actualOperation journal.Operation
	if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": operation.Plan.ID}, &actualOperation); err != nil || !reflect.DeepEqual(actualOperation, operation) {
		t.Fatal("import changed the existing signed operation or reservation", err)
	}
	c.lock()
	reopened, err := call("unlock", struct{}{})
	if err != nil || !reflect.DeepEqual(reopened.Accounts, state.Accounts) {
		t.Fatal("imported wallets did not reopen under the same app password", err)
	}
}

func TestImportedExchangeWithdrawalChoicesStayWithinTheirSeedGroup(t *testing.T) {
	c, _, path := stablecoinPoolsCoordinator(t)
	state := readPublicState(t, path)
	state["accounts"] = append(state["accounts"].([]any),
		model.Account{ID: "imported-eth", ImportedGroup: 1 << 31, Index: 0, Family: "evm", Network: "ethereum-mainnet", Address: "0x5555555555555555555555555555555555555555"},
		model.Account{ID: "imported-ton", ImportedGroup: 1 << 31, Index: 0, Family: "ton", Network: "ton-mainnet", Address: "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ"},
		model.Account{ID: "other-imported", ImportedGroup: (1 << 31) + 1, Index: 0, Family: "evm", Network: "ethereum-mainnet", Address: "0x6666666666666666666666666666666666666666"})
	writePublicState(t, path, state)
	for _, source := range []string{"gram-source", "imported-ton"} {
		out, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": "USDC", "existingFunds": true, "sourceAccountId": source}))
		if err != nil {
			t.Fatal(err)
		}
		choices := out.([]exchangeWithdrawalChoice)
		if source == "imported-ton" {
			if len(choices) != 1 || choices[0].AccountID != "imported-eth" || choices[0].Index != 1<<31 || choices[0].AssetID != evm.USDCAsset {
				t.Fatal("imported withdrawal offered an address from another seed group", choices)
			}
		} else {
			if len(choices) != 2 {
				t.Fatal("main group gained imported withdrawal destinations", choices)
			}
			for _, choice := range choices {
				if choice.Index != 0 || strings.HasPrefix(choice.AccountID, "imported-") || choice.AccountID == "other-imported" {
					t.Fatal("main withdrawal included an imported address", choice)
				}
			}
		}
	}
}

func TestImportedExchangeSpotCandidatesStayWithinTheirSeedGroup(t *testing.T) {
	c, api, adapter, path := spotCandidateCoordinator(t)
	adapter.networks = append(adapter.networks,
		model.Network{ID: "ton-mainnet", Family: "ton", Assets: []model.Asset{{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}}},
		model.Network{ID: "near-mainnet", Family: "near", Assets: []model.Asset{{ID: "near-mainnet:native", Symbol: "NEAR", Decimals: 24}}})
	state := readPublicState(t, path)
	state["accounts"] = append(state["accounts"].([]any),
		model.Account{ID: "imported-eth", ImportedGroup: 1 << 31, Index: 0, Family: "evm", Network: "ethereum-mainnet"},
		model.Account{ID: "imported-ton", ImportedGroup: 1 << 31, Index: 0, Family: "ton", Network: "ton-mainnet"},
		model.Account{ID: "other-imported-near", ImportedGroup: (1 << 31) + 1, Index: 0, Family: "near", Network: "near-mainnet"})
	writePublicState(t, path, state)
	api.listed = map[string]bool{"ETHUSDT": true, "GRAMUSDT": true, "NEARUSDT": true}
	for _, source := range []string{"exchange-account", "imported-eth"} {
		out, err := c.handle(exchangeMessage("exchangeSwapOptions", map[string]any{"accountId": source, "spotOnly": true}))
		if err != nil {
			t.Fatal(err)
		}
		options := out.([]exchangeSwapChoice)
		want := 2
		if source == "imported-eth" {
			want = 4
		}
		if len(options) != want {
			t.Fatal("spot options omitted owned imported networks or included another seed group", source, options)
		}
		for _, option := range options {
			if source == "exchange-account" && option.AccountID != source || source == "imported-eth" && option.AccountID != source && option.AccountID != "imported-ton" {
				t.Fatal("spot candidate came from another seed group", source, option)
			}
		}
	}
	if api.posts != 0 || api.coinReads != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("spot candidate read created a payment or consulted unrelated routes")
	}
}

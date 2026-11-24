package nativewallet

import (
	"bytes"
	"encoding/json"
	"errors"
	"localwallet/internal/chains/ton"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHeaderOffersPrivateImportWithoutAnEmptyImportedTab(t *testing.T) {
	a, _, _ := fixture(t)
	original := append([]model.Account(nil), a.state.Accounts...)
	v := a.view()
	button, ok := findNode(v.HeaderActions, "importWallet")
	if !ok || button.Disabled || button.Text != "Import" {
		t.Fatal("global Import action missing", button)
	}
	for _, page := range v.Pages {
		if page.ID == "root/2147483648" || page.ID == "group/2147483648" {
			t.Fatal("empty imported wallet tab remained")
		}
		if _, found := findNode(page.Nodes, "importWallet"); found {
			t.Fatal("Import remained in a wallet/account page")
		}
	}
	if !reflect.DeepEqual(a.state.Accounts, original) {
		t.Fatal("rendering header changed account identities")
	}
	a.state.RecoveryConfirmed = false
	button, _ = findNode(a.view().HeaderActions, "importWallet")
	if !button.Disabled {
		t.Fatal("import enabled before recovery setup")
	}
}
func TestImportRefreshSelectsImportedGroupAndPreservesFullWalletControls(t *testing.T) {
	a, ui, core := fixture(t)
	main := ethAccount(t, a)
	all := append([]model.Account(nil), a.state.Accounts...)
	for _, account := range a.state.Accounts {
		all = append(all, model.WithImportedGroup(account, importedGroupBase))
	}
	next := uint32(1)
	state := snapshot{NextAccountIndex: &next, Environment: "mainnet", RecoveryConfirmed: true, WalletExists: true, VaultState: "present", Accounts: all, TotalAccounts: len(all), Revision: "imported"}
	methods := []string{}
	core.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		switch method {
		case "importWallet":
			raw, _ := json.Marshal(body)
			if string(raw) != "{}" {
				t.Fatal("public import request included input", string(raw))
			}
			return answer(out, struct{}{})
		case "accounts":
			return answer(out, state)
		case "networks":
			return answer(out, a.networks)
		}
		return errors.New("unexpected backend work")
	}
	a.event(webui.Event{ID: "importWallet"})
	ui.apply(t)
	if a.active != "group/2147483648" || a.view().AccountGroupID != a.active {
		t.Fatal("import did not select imported account", a.active)
	}
	if !reflect.DeepEqual(methods, []string{"importWallet", "accounts", "networks"}) {
		t.Fatal("unexpected import work", methods)
	}
	count, _ := findNode(a.groupPage(importedGroupBase).Nodes, "networkCount")
	if count.Text != "9 networks" {
		t.Fatal("import lost networks", count.Text)
	}
	imported := model.WithImportedGroup(main, importedGroupBase)
	page := a.walletPage(imported)
	if page.ParentID != "group/2147483648" {
		t.Fatal("imported wallet attached to main account", page.ParentID)
	}
	for _, action := range []string{"sendForm/", "receive/", "trackToken/"} {
		if _, ok := findNode(page.Nodes, action+imported.ID); !ok {
			t.Fatal("imported wallet lost action", action)
		}
	}
	if next, ok := a.nextAccountIndex(); !ok || next != 1 {
		t.Fatal("import changed next main derivation index", next, ok)
	}
	a.tabs = []string{main.ID, imported.ID}
	a.active = "wallet/" + imported.ID
	a.event(webui.Event{ID: "closeTab", Value: a.active})
	if a.active != "group/2147483648" || len(a.tabs) != 1 || a.tabs[0] != main.ID {
		t.Fatal("closing import wallet lost ownership or main tab", a.active, a.tabs)
	}
}

func TestImportedGroupPresentationAndValuationStaySeparate(t *testing.T) {
	now := time.Now()
	a := valuationFixture(now)
	a.fields = map[string]string{}
	main := a.state.Accounts[0]
	imported := model.WithImportedGroup(main, importedGroupBase)
	a.state.Accounts = append(a.state.Accounts, imported)
	a.balances[imported.ID] = append([]model.Balance(nil), a.balances[main.ID]...)
	if got := a.portfolioValuation(0, now); got.USDT != "5,526.13" {
		t.Fatal("imported balance leaked into main aggregate", got)
	}
	if got := a.portfolioValuation(importedGroupBase, now); got.USDT != "3,015.53" || got.State != "ready" {
		t.Fatal("imported balance did not use separate aggregate", got)
	}
	a.state.Presentation.GroupLabels = map[string]string{"2147483648": "Imported savings"}
	if a.groupTitle(importedGroupBase) != "Imported savings" || a.groupTitle(0) != "Account 0" {
		t.Fatal("imported presentation crossed main root")
	}
	if main.GroupIndex() == imported.GroupIndex() || imported.Index != main.Index {
		t.Fatal("derivation index changed or groups overlap")
	}
	if !a.state.Presentation.ValidFor(a.state.Accounts) {
		t.Fatal("imported group presentation rejected")
	}
}

func TestImportedPhraseBackupUsesPrivateActionWithoutRefreshingWalletState(t *testing.T) {
	a, ui, core := fixture(t)
	imported := model.WithImportedGroup(a.state.Accounts[0], importedGroupBase)
	a.state.Accounts = append(a.state.Accounts, imported)
	button, ok := findNode(a.rootPage(importedGroupBase).Nodes, "backupImportedPhrase/2147483648")
	if !ok || button.Disabled {
		t.Fatal("imported phrase backup unavailable")
	}
	calls := 0
	core.handler = func(_ uint64, method string, body, out any) error {
		calls++
		raw, _ := json.Marshal(body)
		if method != "backupImportedPhrase" || string(raw) != `{"index":2147483648}` {
			t.Error("unexpected imported backup action", method, string(raw))
		}
		return answer(out, struct{}{})
	}
	a.event(webui.Event{ID: "backupImportedPhrase/2147483648"})
	ui.apply(t)
	if calls != 1 {
		t.Fatal("phrase backup refreshed or mutated public state", calls)
	}
	a.event(webui.Event{ID: "backupImportedPhrase/0"})
	a.event(webui.Event{ID: "backupImportedPhrase/2147483649"})
	if calls != 1 {
		t.Fatal("foreign or main group accepted by imported backup action")
	}
}

func TestImportedTONRecoveryOpensItsOwnProfileWithoutChangingMainWallet(t *testing.T) {
	for _, index := range []uint32{0, 2} {
		t.Run(rootKey(index), func(t *testing.T) {
			a, ui, core := fixture(t)
			adapter := ton.New()
			seed := bytes.Repeat([]byte{0x74}, 64)
			current, _ := adapter.DeriveProfile(seed, index, "ton-mainnet", ton.ProfileSubwallet42)
			legacy, _ := adapter.DeriveProfile(seed, index, "ton-mainnet", ton.Profile)
			current = model.WithImportedGroup(current, importedGroupBase)
			legacy = model.WithImportedGroup(legacy, importedGroupBase)
			main := append([]model.Account(nil), a.state.Accounts...)
			a.state.Accounts = append(a.state.Accounts, current)
			a.state.Environment = "mainnet"
			a.state.TotalAccounts = len(a.state.Accounts)
			state := a.state
			state.Accounts = append(append([]model.Account(nil), a.state.Accounts...), legacy)
			state.TotalAccounts = len(state.Accounts)
			core.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "addTonAccount":
					if !reflect.DeepEqual(body, map[string]any{"index": current.GroupIndex(), "profile": ton.Profile}) {
						t.Error("imported TON recovery selected wrong root", body)
					}
					return answer(out, struct{}{})
				case "accounts":
					return answer(out, state)
				case "networks":
					return answer(out, a.networks)
				case "tonWalletState":
					return answer(out, model.TONWalletState{AccountID: legacy.ID, Network: legacy.Network, Address: legacy.Address, Status: "uninit", Balance: "0"})
				}
				return errors.New("unexpected recovery work")
			}
			button, ok := findNode(a.groupPage(current.GroupIndex()).Nodes, "recoverImportedTON/"+rootKey(current.GroupIndex()))
			if !ok || button.Disabled || button.Text != "Recover TON wallet ID 0" {
				t.Fatal("imported TON recovery missing", button)
			}
			a.event(webui.Event{ID: button.ID})
			ui.apply(t)
			if a.active != "wallet/"+legacy.ID || a.view().AccountGroupID != "group/"+rootKey(current.GroupIndex()) || !reflect.DeepEqual(main, a.state.Accounts[:len(main)]) {
				t.Fatal("imported recovery changed main wallets or opened wrong group", a.active)
			}
			if !strings.Contains(a.status, "Imported 1") || strings.Contains(a.status, "2147483648") {
				t.Fatal("recovery feedback exposed internal group identity", a.status)
			}
		})
	}
}

func TestDuplicateImportHasExplicitSafeReason(t *testing.T) {
	got := safeError(ipc.NewRequestError("WALLET_ALREADY_IMPORTED"))
	if got != "This seed phrase and BIP39 passphrase are already stored. Open the existing account; no duplicate wallet was created." {
		t.Fatal("duplicate import lacks actionable safe error", got)
	}
}

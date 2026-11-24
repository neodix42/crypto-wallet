package signer

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"

	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/model"
)

func TestWalletRootRecoveryDerivesEachSeedIndependentlyAndRetainsOriginalRecords(t *testing.T) {
	e, ui, _ := newEngine(t, chains.All())
	createImported(t, e, ui, "testnet")
	if err := e.AddAccount(1); err != nil {
		t.Fatal(err)
	}
	importFixtureWallet(t, e, ui)
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, "second-public-root-passphrase"))
	if err := e.ImportWallet(); err != nil {
		t.Fatal(err)
	}
	first, second := model.ImportedGroupStart, model.ImportedGroupStart+1
	original := append([]model.Account(nil), e.data.Accounts...)
	mainPlan := evmPlan(findAccount(t, e, "ethereum-sepolia"))
	if err := e.Prepare(mainPlan); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	mainSigned, err := e.Sign(mainPlan.ID)
	if err != nil || e.Update(mainPlan.ID, "SUBMITTING", nil) != nil || e.Update(mainPlan.ID, "UNKNOWN", &model.Receipt{Identity: mainSigned.Identity, State: "UNKNOWN"}) != nil {
		t.Fatal("original signed operation fixture", err)
	}
	originalOperation := recoveryJSON(t, e.data.Operations[0])
	if err := e.DiscoverAccountsForRoot(first, 0, 2); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.data.Accounts[:len(original)], original) {
		t.Fatal("imported recovery rewrote existing wallet descriptors")
	}
	groups := map[uint32]bool{}
	var importedETH model.Account
	for _, account := range e.data.Accounts[len(original):] {
		if account.ImportedGroup != first || account.Index < 1 || account.Index > 2 {
			t.Fatal("recovery crossed its selected root or range")
		}
		seed, err := e.data.SeedForAccount(account)
		if err != nil {
			t.Fatal(err)
		}
		adapter, _ := e.adapter(account.Network)
		want, err := adapter.Derive(seed, account.Index, account.Network)
		clear(seed)
		if err != nil || !reflect.DeepEqual(account, model.WithImportedGroup(want, first)) {
			t.Fatal("imported account used another root or derivation index", err)
		}
		groups[account.GroupIndex()] = true
		if account.Network == "ethereum-sepolia" && account.Index == 1 {
			importedETH = account
		}
	}
	if len(groups) != 2 || importedETH.ID == "" {
		t.Fatal("imported deterministic account slots missing")
	}
	if err := e.AddNextAccountForRoot(second); err != nil {
		t.Fatal(err)
	}
	next := e.Snapshot().NextAccountIndices
	if next["0"] != 2 || next[strconv.FormatUint(uint64(first), 10)] != 3 || next[strconv.FormatUint(uint64(second), 10)] != 2 {
		t.Fatal("wallet roots shared a next-account counter", next)
	}
	group := model.AccountGroupIndex(first, 1)
	if e.RenameGroup(group, "Imported savings") != nil || e.DeleteGroup(group) != nil {
		t.Fatal("derived imported account presentation could not be saved")
	}
	if err := e.DiscoverAccountsForRoot(second, 0, 1); err != nil {
		t.Fatal(err)
	}
	if !e.data.AccountPresentation.DeletedGroups[model.AccountGroupKey(group)] {
		t.Fatal("other root recovery restored an imported account")
	}
	if err := e.DiscoverAccountsForRoot(first, 1, 1); err != nil || e.data.AccountPresentation.GroupLabels[model.AccountGroupKey(group)] != "Imported savings" || e.data.AccountPresentation.DeletedGroups[model.AccountGroupKey(group)] {
		t.Fatal("own-root recovery lost labels or retained archive state", err)
	}
	before, _ := e.Files.Read("vault.lwv")
	if err := e.DiscoverAccountsForRoot(first, 0, 2); err != nil {
		t.Fatal(err)
	}
	after, _ := e.Files.Read("vault.lwv")
	if !bytes.Equal(before, after) {
		t.Fatal("repeating an imported recovery range rewrote ciphertext")
	}
	importedPlan := evmPlan(importedETH)
	if err := e.Prepare(importedPlan); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	importedSigned, err := e.Sign(importedPlan.ID)
	if err != nil {
		t.Fatal("imported deterministic account could not sign", err)
	}
	seed, err := e.data.SeedForAccount(importedETH)
	if err != nil {
		t.Fatal(err)
	}
	want, err := evm.New().Sign(seed, importedPlan)
	clear(seed)
	if err != nil || !bytes.Equal(importedSigned.Bytes, want.Bytes) {
		t.Fatal("signer selected another root for an imported child", err)
	}
	if !bytes.Equal(recoveryJSON(t, e.data.Operations[0]), originalOperation) {
		t.Fatal("root recovery changed an original uncertain transaction")
	}
	beforeAccounts := recoveryJSON(t, e.data.Accounts)
	e.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.Unlock(); err != nil || !bytes.Equal(beforeAccounts, recoveryJSON(t, e.data.Accounts)) || !bytes.Equal(originalOperation, recoveryJSON(t, e.data.Operations[0])) {
		t.Fatal("encrypted restart lost imported account indices or original bytes", err)
	}
}

func TestWalletRootRecoveryRejectsForeignStaleCancelledAndUnavailableRequests(t *testing.T) {
	for _, mode := range []string{"foreign", "invalid", "cancel", "stale", "lock", "storage"} {
		t.Run(mode, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
			createImported(t, e, ui, "testnet")
			importFixtureWallet(t, e, ui)
			root := model.ImportedGroupStart
			before, _ := e.Files.Read("vault.lwv")
			switch mode {
			case "foreign":
				root++
			case "invalid":
				root += model.MaxImportedRoots
			case "cancel":
				ui.approve = false
			case "stale":
				e.UI = &presentationHookUI{testUI: ui, hook: func() { e.data.Generation++ }}
			case "lock":
				e.UI = &presentationHookUI{testUI: ui, hook: e.Lock}
			case "storage":
				e.Files.Close()
			}
			if err := e.DiscoverAccountsForRoot(root, 1, 2); err == nil {
				t.Fatal("invalid recovery was accepted")
			}
			if mode != "storage" {
				after, _ := e.Files.Read("vault.lwv")
				if !bytes.Equal(before, after) {
					t.Fatal("rejected root recovery changed encrypted storage")
				}
			} else if e.data != nil || !e.persistFailed {
				t.Fatal("failed root persistence left an unlocked signer")
			}
		})
	}
}

func TestImportedDerivedTONProfilesUseTheirOwnSeedAndAccountIndex(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{ton.New()})
	createImported(t, e, ui, "mainnet")
	importFixtureWallet(t, e, ui)
	root := model.ImportedGroupStart
	if err := e.DiscoverAccountsForRoot(root, 1, 1); err != nil {
		t.Fatal(err)
	}
	group := model.AccountGroupIndex(root, 1)
	if err := e.AddTONAccount(group, ton.Profile); err != nil {
		t.Fatal(err)
	}
	var legacy model.Account
	for _, account := range e.data.Accounts {
		if account.GroupIndex() == group && account.Profile == ton.Profile {
			legacy = account
		}
	}
	seed, err := e.data.SeedForAccount(legacy)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(seed)
	want, err := ton.New().DeriveProfile(seed, 1, "ton-mainnet", ton.Profile)
	if err != nil || legacy.Index != 1 || legacy.ImportedGroup != root || !reflect.DeepEqual(legacy, model.WithImportedGroup(want, root)) {
		t.Fatal("TON profile recovery confused a root ID and derivation index", err)
	}
	if e.AddNextAccountForRoot(root+1) == nil {
		t.Fatal("unknown root acquired new account authority")
	}
	if !errors.Is(e.DiscoverAccountsForRoot(root, 0, 20), ErrAccountRecoveryInvalidRange) {
		t.Fatal("root recovery bypassed the bounded range")
	}
	encoded, _ := json.Marshal(e.Snapshot())
	if bytes.Contains(encoded, []byte(importedFixturePhrase)) || bytes.Contains(encoded, []byte(importedFixturePassphrase)) {
		t.Fatal("root metadata exposed imported recovery secrets")
	}
}

func TestWalletRootNetworkUpgradeKeepsDerivedImportedGroupsAndVisibility(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
	createImported(t, e, ui, "testnet")
	if err := e.AddAccount(1); err != nil {
		t.Fatal(err)
	}
	importFixtureWallet(t, e, ui)
	root := model.ImportedGroupStart
	if err := e.DiscoverAccountsForRoot(root, 1, 1); err != nil {
		t.Fatal(err)
	}
	if e.DeleteGroup(1) != nil || e.DeleteGroup(model.AccountGroupIndex(root, 0)) != nil {
		t.Fatal("upgrade visibility fixture")
	}
	original := append([]model.Account(nil), e.data.Accounts...)
	e.Adapters = chains.All()
	changed, err := e.addSupportedNetworks(e.data)
	if err != nil || !changed || !reflect.DeepEqual(e.data.Accounts[:len(original)], original) {
		t.Fatal("network upgrade replaced original root identities", err)
	}
	bitcoinGroups := map[uint32]bool{}
	for _, account := range e.data.Accounts[len(original):] {
		if account.Network != "bitcoin-testnet" {
			t.Fatal("unexpected upgraded network", account.Network)
		}
		if account.Hidden != (account.ImportedGroup == 0 && account.Index == 1 || account.ImportedGroup == root && account.Index == 0) {
			t.Fatal("network upgrade inherited another deterministic group's visibility")
		}
		seed, err := e.data.SeedForAccount(account)
		if err != nil {
			t.Fatal(err)
		}
		adapter, _ := e.adapter(account.Network)
		want, err := adapter.Derive(seed, account.Index, account.Network)
		clear(seed)
		want = model.WithImportedGroup(want, account.ImportedGroup)
		want.Hidden = account.Hidden
		if err != nil || !reflect.DeepEqual(account, want) {
			t.Fatal("network upgrade selected another root or index", err)
		}
		bitcoinGroups[account.GroupIndex()] = true
	}
	if len(bitcoinGroups) != 4 {
		t.Fatal("network upgrade omitted a main or imported deterministic group")
	}
	if changed, err := e.addSupportedNetworks(e.data); err != nil || changed {
		t.Fatal("network upgrade duplicated a deterministic group", err)
	}
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	before := recoveryJSON(t, e.data.Accounts)
	e.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.Unlock(); err != nil || !bytes.Equal(before, recoveryJSON(t, e.data.Accounts)) {
		t.Fatal("upgraded deterministic groups did not reopen unchanged", err)
	}
}

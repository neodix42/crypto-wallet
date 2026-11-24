package signer

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/derivation"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

const importedFixturePhrase = "legal winner thank year wave sausage worth useful legal winner thank yellow"
const importedFixturePassphrase = "CANARY-public-import-passphrase-83419"

func TestImportedWalletMultipleRootsAndEquivalentPassphrases(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
	createImported(t, e, ui, "testnet")
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, "caf\u00e9"))
	if err := e.ImportWallet(); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, "cafe\u0301"))
	if !errors.Is(e.ImportWallet(), ErrDuplicateImportedWallet) {
		t.Fatal("equivalent BIP39 passphrases duplicated the same root")
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, "another original passphrase"))
	if err := e.ImportWallet(); err != nil || len(e.data.ImportedSeeds) != 2 {
		t.Fatal("distinct passphrase did not import a separate root", err)
	}
	addresses := map[uint32]string{}
	for _, account := range e.data.Accounts {
		if account.Network == "ethereum-sepolia" {
			addresses[account.GroupIndex()] = account.Address
		}
	}
	if len(addresses) != 3 || addresses[model.ImportedGroupStart] == addresses[model.ImportedGroupStart+1] {
		t.Fatal("imported roots lost their separate addresses")
	}
	e.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.Unlock(); err != nil || len(e.data.ImportedSeeds) != 2 {
		t.Fatal("unlock did not validate each imported root", err)
	}
	for _, account := range e.data.Accounts {
		if account.Network == "ethereum-sepolia" && addresses[account.GroupIndex()] != account.Address {
			t.Fatal("restart changed an imported address")
		}
	}
}

func importFixtureWallet(t *testing.T, e *Engine, ui *testUI) {
	t.Helper()
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, importedFixturePassphrase))
	if err := e.ImportWallet(); err != nil {
		t.Fatal(err)
	}
}

func TestImportedWalletPreservesMainAndAllNetworksAcrossPasswordRotation(t *testing.T) {
	for _, environment := range []string{"mainnet", "testnet"} {
		t.Run(environment, func(t *testing.T) {
			e, ui, dir := newEngine(t, chains.All())
			createImported(t, e, ui, environment)
			main := append([]model.Account(nil), e.Snapshot().Accounts...)
			importFixtureWallet(t, e, ui)
			accounts := e.Snapshot().Accounts
			if len(accounts) != 2*len(main) || !reflect.DeepEqual(main, accounts[:len(main)]) || len(e.data.ImportedSeeds) != 1 {
				t.Fatal("import replaced main wallets or omitted networks")
			}
			entropy, _ := derivation.Import([]byte(importedFixturePhrase))
			seed, _ := derivation.Seed(entropy, []byte(importedFixturePassphrase))
			defer clear(entropy)
			defer clear(seed)
			for _, account := range accounts[len(main):] {
				adapter, err := e.adapter(account.Network)
				if err != nil || account.ImportedGroup != model.ImportedGroupStart || account.GroupIndex() != model.ImportedGroupStart || account.Index != 0 {
					t.Fatal("imported root identity was lost")
				}
				want, err := adapter.Derive(seed, 0, account.Network)
				if err != nil || !reflect.DeepEqual(account, model.WithImportedGroup(want, model.ImportedGroupStart)) {
					t.Fatal("import changed standard seed phrase derivation")
				}
			}
			if next, _ := e.nextAccountIndex(); next != 1 {
				t.Fatal("imported group consumed a main derivation index")
			}
			public, _ := json.Marshal(e.Snapshot())
			for _, secret := range []string{syntheticPassword, importedFixturePhrase, importedFixturePassphrase, `"entropy"`, `"importedSeeds"`} {
				if bytes.Contains(public, []byte(secret)) || strings.Contains(strings.Join(ui.summaries, "\n"), secret) {
					t.Fatal("import secret entered public snapshot or confirmation")
				}
			}
			if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				for _, secret := range []string{syntheticPassword, importedFixturePhrase, importedFixturePassphrase} {
					if bytes.Contains(data, []byte(secret)) {
						return errors.New("secret outside encrypted storage")
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			const rotated = "public-synthetic-rotated-app-password-4913"
			ui.inputs = append(ui.inputs, input(syntheticPassword, rotated, rotated))
			if err := e.ChangePassword(); err != nil {
				t.Fatal(err)
			}
			rootEntropy := e.data.ImportedSeeds[0].Entropy
			rootPass := e.data.ImportedSeeds[0].Passphrase
			e.Lock()
			if !bytes.Equal(rootEntropy, make([]byte, len(rootEntropy))) || !bytes.Equal(rootPass, make([]byte, len(rootPass))) {
				t.Fatal("lock retained imported secrets")
			}
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if e.Unlock() == nil {
				t.Fatal("old app password still unlocks imports")
			}
			ui.inputs = append(ui.inputs, input(rotated))
			if err := e.Unlock(); err != nil || !reflect.DeepEqual(accounts, e.Snapshot().Accounts) || len(e.data.ImportedSeeds) != 1 {
				t.Fatal("imports lost on restart/password rotation", err)
			}
		})
	}
}

func TestImportedWalletSignsWithItsOwnSeedAndKeepsOriginalBytes(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{evm.New(), ton.New()})
	createImported(t, e, ui, "testnet")
	importFixtureWallet(t, e, ui)
	var account model.Account
	for _, candidate := range e.data.Accounts {
		if candidate.ImportedGroup != 0 && candidate.Network == "ethereum-sepolia" {
			account = candidate
		}
	}
	plan := evmPlan(account)
	if err := e.Prepare(plan); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	signed, err := e.Sign(plan.ID)
	if err != nil {
		t.Fatal("imported EVM signing failed", err)
	}
	var transaction types.Transaction
	if err := transaction.UnmarshalBinary(signed.Bytes); err != nil {
		t.Fatal(err)
	}
	from, err := types.Sender(types.NewLondonSigner(transaction.ChainId()), &transaction)
	if err != nil || from != common.HexToAddress(account.Address) {
		t.Fatal("signed with main wallet seed")
	}
	if err := e.Update(plan.ID, "SUBMITTING", nil); err != nil {
		t.Fatal(err)
	}
	e.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.Unlock(); err != nil {
		t.Fatal(err)
	}
	operation, err := e.Operation(plan.ID)
	if err != nil || operation.State != "UNKNOWN" || operation.Signed == nil || !bytes.Equal(operation.Signed.Bytes, signed.Bytes) {
		t.Fatal("imported signed identity lost at restart")
	}
	if err := e.AddTONAccount(model.ImportedGroupStart, ton.Profile); err != nil {
		t.Fatal("imported TON recovery profile", err)
	}
	var tonAccount model.Account
	for _, candidate := range e.data.Accounts {
		if candidate.ImportedGroup != 0 && candidate.Profile == ton.Profile {
			tonAccount = candidate
		}
	}
	deployment := tonDeploymentSignerPlan(tonAccount)
	if err := e.Prepare(deployment); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if _, err := e.Sign(deployment.ID); err != nil {
		t.Fatal("imported TON signing failed", err)
	}
}

func TestImportedWalletRejectsInvalidStaleAndCancelledInputsAtomically(t *testing.T) {
	for _, mode := range []string{"cancel", "password", "invalid-phrase", "invalid-passphrase", "generation-input", "generation-confirm", "lock-input", "lock-confirm", "persist"} {
		t.Run(mode, func(t *testing.T) {
			e, base, _ := newEngine(t, []model.Adapter{evm.New()})
			createImported(t, e, base, "testnet")
			before, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			ui := &tokenLifecycleUI{testUI: base}
			e.UI = ui
			values := input(syntheticPassword, importedFixturePhrase, importedFixturePassphrase)
			switch mode {
			case "cancel":
				base.approve = false
			case "password":
				values[0] = []byte("incorrect app password")
			case "invalid-phrase":
				values[1] = []byte("bad words")
			case "invalid-passphrase":
				values[2] = []byte{0xff}
			case "generation-input":
				ui.inputHook = func() { e.data.Generation++ }
			case "generation-confirm":
				ui.confirmHook = func() { e.data.Generation++ }
			case "lock-input":
				ui.inputHook = e.Lock
			case "lock-confirm":
				ui.confirmHook = e.Lock
			case "persist":
				e.Files.Close()
			}
			base.inputs = append(base.inputs, values)
			if e.ImportWallet() == nil || e.data != nil && len(e.data.ImportedSeeds) != 0 {
				t.Fatal("rejected import changed root set")
			}
			if mode != "persist" {
				after, err := e.Files.Read("vault.lwv")
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("rejected import changed encrypted storage")
				}
			} else if e.data != nil || !e.persistFailed {
				t.Fatal("failed persistence left unlocked import")
			}
		})
	}
}

func TestImportedWalletRejectsDuplicateRootsAndPreservesGroupVisibility(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
	createImported(t, e, ui, "testnet")
	ui.inputs = append(ui.inputs, input(syntheticPassword, syntheticPhrase, ""))
	if !errors.Is(e.ImportWallet(), ErrDuplicateImportedWallet) {
		t.Fatal("main root duplicated")
	}
	importFixtureWallet(t, e, ui)
	ui.inputs = append(ui.inputs, input(syntheticPassword, importedFixturePhrase, importedFixturePassphrase))
	if !errors.Is(e.ImportWallet(), ErrDuplicateImportedWallet) {
		t.Fatal("imported root duplicated")
	}
	if err := e.DeleteGroup(model.ImportedGroupStart); err != nil {
		t.Fatal(err)
	}
	for _, account := range e.data.Accounts {
		if account.Hidden != (account.ImportedGroup != 0) {
			t.Fatal("imported delete hid main wallets")
		}
	}
	if err := e.DiscoverAccounts(0, 0); err != nil {
		t.Fatal(err)
	}
	for _, account := range e.data.Accounts {
		if account.ImportedGroup != 0 && !account.Hidden {
			t.Fatal("main account recovery exposed imported root")
		}
	}
	for _, account := range e.data.Accounts {
		if account.ImportedGroup != 0 {
			if err := e.HideAccount(account.ID, false); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if e.data.AccountPresentation.DeletedGroups[model.AccountGroupKey(model.ImportedGroupStart)] {
		t.Fatal("imported restore retained deleted group")
	}
}

func TestImportedWalletPhraseBackupAndPortableRecovery(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
	createImported(t, e, ui, "testnet")
	importFixtureWallet(t, e, ui)
	backup := &backupUI{testUI: ui, acceptPhrase: true}
	e.UI = backup
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.BackupImportedPhrase(model.ImportedGroupStart); err != nil || !bytes.Equal(backup.shown, []byte(importedFixturePhrase)) {
		t.Fatal("wrong imported recovery phrase", err)
	}
	assertBackupBuffersCleared(t, backup)
	clear(backup.shown)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.BackupPhrase(); err != nil || !bytes.Equal(backup.shown, []byte(syntheticPhrase)) {
		t.Fatal("import changed main recovery phrase", err)
	}
	clear(backup.shown)
	e.UI = ui
	ui.path = filepath.Join(t.TempDir(), "backup.lwv")
	if err := os.Chmod(filepath.Dir(ui.path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := e.Backup(); err != nil {
		t.Fatal(err)
	}
	files, err := vault.NewFiles(filepath.Join(t.TempDir(), "restored"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	restored := New(files, &testUI{approve: true, path: ui.path, inputs: [][][]byte{input(syntheticPassword)}}, []model.Adapter{evm.New()})
	defer restored.Lock()
	if err := restored.Restore(); err != nil || len(restored.data.ImportedSeeds) != 1 || !reflect.DeepEqual(e.Snapshot().Accounts, restored.Snapshot().Accounts) {
		t.Fatal("portable recovery lost imported root", err)
	}
}

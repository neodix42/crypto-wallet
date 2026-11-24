package signer

import (
	"fmt"
	"localwallet/internal/derivation"
	"localwallet/internal/model"
	"localwallet/internal/uiprompt"
	"strconv"
)

// Authorization for local presentation changes never authorizes a payment.
// Recheck the exact vault/generation after the confirmation.
// Reversible display metadata does not require another storage password.
func (e *Engine) approvePresentation(title, summary string) error {
	if !e.canAuthorize() {
		return ErrDenied
	}
	data, generation := e.data, e.data.Generation
	approved := e.UI.Confirm(title, summary)
	if e.data != data || !e.canAuthorize() || e.data.Generation != generation {
		return ErrDenied
	}
	if !approved {
		return uiprompt.ErrCancelled
	}
	return nil
}
func (e *Engine) AddNextAccount() error {
	return e.AddNextAccountForRoot(0)
}

func (e *Engine) AddNextAccountForRoot(root uint32) error {
	if !e.canAuthorize() || !e.rootExists(root) {
		return ErrDenied
	}
	next, ok := e.nextAccountIndexForRoot(root)
	if !ok {
		return ErrDenied
	}
	if err := e.approvePresentation("Add deterministic account", fmt.Sprintf("Wallet: %s\nCreate canonical account index %d (after the latest stored index). Existing hidden and archived indices are not reused. This derives wallets locally and sends no transaction.", walletRootDescription(root), next)); err != nil {
		return err
	}
	return e.addAccountsForRoot(root, next, next)
}
func (e *Engine) RenameWallet(id, name string) error {
	account, err := e.account(id)
	if err != nil || !model.AddressBookText(name, 80, false) {
		return ErrDenied
	}
	if err := e.approvePresentation("Rename wallet", fmt.Sprintf("Network: %s\nReceiving address: %s\nNew local name: %s\nKeys, addresses and transactions remain unchanged.", account.Network, account.Address, name)); err != nil {
		return err
	}
	if e.data.AccountPresentation.WalletLabels == nil {
		e.data.AccountPresentation.WalletLabels = map[string]string{}
	}
	e.data.AccountPresentation.WalletLabels[id] = name
	return e.persist()
}
func (e *Engine) groupExists(index uint32) bool {
	if e.data == nil {
		return false
	}
	for _, account := range e.data.Accounts {
		if account.GroupIndex() == index {
			return true
		}
	}
	return false
}

func accountGroupDescription(index uint32) string {
	root, derivationIndex, ok := model.ParseAccountGroup(index)
	if !ok {
		return "Unknown account"
	}
	if root == 0 {
		return fmt.Sprintf("Account index: %d", index)
	}
	return fmt.Sprintf("Wallet: %s\nAccount index: %d", walletRootDescription(root), derivationIndex)
}

func walletRootDescription(root uint32) string {
	if root == 0 {
		return "Main wallet"
	}
	return fmt.Sprintf("Imported %d", uint64(root-model.ImportedGroupStart)+1)
}

func (e *Engine) RenameGroup(index uint32, name string) error {
	if !e.groupExists(index) || !model.AddressBookText(name, 80, false) {
		return ErrDenied
	}
	if err := e.approvePresentation("Rename account group", fmt.Sprintf("%s\nNew local name: %s\nAll network wallet identities and saved operations remain unchanged.", accountGroupDescription(index), name)); err != nil {
		return err
	}
	if e.data.AccountPresentation.GroupLabels == nil {
		e.data.AccountPresentation.GroupLabels = map[string]string{}
	}
	e.data.AccountPresentation.GroupLabels[model.AccountGroupKey(index)] = name
	return e.persist()
}
func (e *Engine) DeleteWallet(id string) error {
	account, err := e.account(id)
	if err != nil {
		return ErrDenied
	}
	if err := e.approvePresentation("Delete wallet from visible account", fmt.Sprintf("Network: %s\nReceiving address: %s\nRemove this wallet from the visible account list. Keys, recovery identity, funds and all pending/signed operation records are retained. No transaction is sent. Use Show hidden wallets to restore it.", account.Network, account.Address)); err != nil {
		return err
	}
	return e.HideAccount(id, true)
}
func (e *Engine) DeleteGroup(index uint32) error {
	if !e.groupExists(index) {
		return ErrDenied
	}
	if err := e.approvePresentation("Delete account group from visible list", fmt.Sprintf("%s\nHide all network wallets in this group. Keys, recovery indices, funds and pending/signed operations are retained. No transaction is sent. Show hidden wallets can restore the group.", accountGroupDescription(index))); err != nil {
		return err
	}
	for i := range e.data.Accounts {
		if e.data.Accounts[i].GroupIndex() == index {
			e.data.Accounts[i].Hidden = true
		}
	}
	if e.data.AccountPresentation.DeletedGroups == nil {
		e.data.AccountPresentation.DeletedGroups = map[string]bool{}
	}
	e.data.AccountPresentation.DeletedGroups[model.AccountGroupKey(index)] = true
	return e.persist()
}

func (e *Engine) nextAccountIndex() (uint32, bool) {
	return e.nextAccountIndexForRoot(0)
}

func (e *Engine) rootExists(root uint32) bool {
	if e.data == nil || !model.ValidRootID(root) {
		return false
	}
	if root == 0 {
		return true
	}
	for _, seed := range e.data.ImportedSeeds {
		if seed.Group == root {
			return true
		}
	}
	return false
}

func (e *Engine) nextAccountIndices() map[string]uint32 {
	if e.data == nil {
		return nil
	}
	out := map[string]uint32{}
	if next, ok := e.nextAccountIndexForRoot(0); ok {
		out["0"] = next
	}
	for _, seed := range e.data.ImportedSeeds {
		if next, ok := e.nextAccountIndexForRoot(seed.Group); ok {
			out[strconv.FormatUint(uint64(seed.Group), 10)] = next
		}
	}
	return out
}

func (e *Engine) nextAccountIndexForRoot(root uint32) (uint32, bool) {
	if !e.rootExists(root) {
		return 0, false
	}
	next := uint32(0)
	for _, account := range e.data.Accounts {
		if account.ImportedGroup != root {
			continue
		}
		if account.Index >= derivation.MaxIndex-1 {
			return 0, false
		}
		if account.Index >= next {
			next = account.Index + 1
		}
	}
	return next, true
}

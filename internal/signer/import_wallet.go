package signer

import (
	"crypto/hmac"
	"errors"
	"fmt"

	"localwallet/internal/chains"
	"localwallet/internal/derivation"
	"localwallet/internal/model"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

var ErrDuplicateImportedWallet = errors.New("this recovery phrase and BIP39 passphrase are already stored")

// ImportWallet adds a distinct root to the existing encrypted vault. Recovery
// words and the optional BIP39 passphrase enter through private input only.
func (e *Engine) ImportWallet() error {
	if !e.canAuthorize() || len(e.data.ImportedSeeds) >= vault.MaxImportedSeeds {
		return ErrDenied
	}
	d, generation := e.data, e.data.Generation
	current := func() bool { return e.data == d && e.canAuthorize() && d.Generation == generation }
	in, err := e.UI.Input("Import wallet by seed phrase", "App password", "English BIP39 seed phrase (12 or 24 words)", "Optional original BIP39 passphrase (distinct from app password)")
	defer wipeInputs(in)
	if !current() {
		return ErrDenied
	}
	if err != nil {
		return err
	}
	if len(in) != 3 {
		return ErrDenied
	}
	if !hmac.Equal(in[0], e.password) {
		return vault.ErrUnlock
	}
	entropy, err := derivation.Import(in[1])
	if err != nil {
		return ErrInvalidPhrase
	}
	defer clear(entropy)
	seed, err := derivation.Seed(entropy, in[2])
	if err != nil {
		return ErrInvalidPhrase
	}
	defer clear(seed)
	// Compare derived seeds, so equivalent NFKD passphrases cannot create two
	// local descriptors for the same spending identity.
	for i := -1; i < len(d.ImportedSeeds); i++ {
		account := model.Account{}
		if i >= 0 {
			account.ImportedGroup = d.ImportedSeeds[i].Group
		}
		stored, err := d.SeedForAccount(account)
		if err != nil {
			return ErrDenied
		}
		duplicate := hmac.Equal(seed, stored)
		clear(stored)
		if duplicate {
			return ErrDuplicateImportedWallet
		}
	}
	group := model.ImportedGroupStart
	for _, root := range d.ImportedSeeds {
		if root.Group >= group {
			if root.Group == ^uint32(0) {
				return ErrDenied
			}
			group = root.Group + 1
		}
	}
	if !model.ValidRootID(group) {
		return ErrDenied
	}
	var accounts []model.Account
	for _, adapter := range e.Adapters {
		for _, network := range adapter.Networks() {
			if chains.IsRetiredNetwork(network.ID) || network.Testnet != (d.Environment == "testnet") {
				continue
			}
			account, err := adapter.Derive(seed, 0, network.ID)
			if err != nil || account.ID == "" || account.Index != 0 || account.Network != network.ID {
				return ErrDenied
			}
			accounts = append(accounts, model.WithImportedGroup(account, group))
		}
	}
	if len(accounts) == 0 || len(d.Accounts)+len(accounts) > 10000 {
		return ErrDenied
	}
	approved := e.UI.Confirm("Import wallet as "+walletRootDescription(group), fmt.Sprintf("Import account index 0 on %d supported networks. The seed phrase and original BIP39 passphrase will be encrypted locally with your existing app password. Keep both offline: your Main wallet recovery phrase does not restore imported wallets. Check the resulting receiving addresses. A different BIP39 passphrase produces a different valid wallet. Unknown NEAR names, rotated Aptos associations and historical TON profiles require separate recovery. No payment or deployment is performed.", len(accounts)))
	if !current() {
		return ErrDenied
	}
	if !approved {
		return uiprompt.ErrCancelled
	}
	d.ImportedSeeds = append(d.ImportedSeeds, vault.ImportedSeed{Group: group, Entropy: append([]byte(nil), entropy...), Passphrase: append([]byte(nil), in[2]...)})
	d.Accounts = append(d.Accounts, accounts...)
	return e.persist()
}

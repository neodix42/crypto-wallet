package vault

import (
	"localwallet/internal/derivation"
	"localwallet/internal/model"
	"strings"
	"unicode/utf8"
)

const MaxImportedSeeds = int(model.MaxImportedRoots)

// ImportedSeed stays inside the encrypted vault and never enters public IPC.
// Group identifies a separately imported root independently of account index.
type ImportedSeed struct {
	Group      uint32 `json:"group"`
	Entropy    []byte `json:"entropy"`
	Passphrase []byte `json:"passphrase"`
}

func (d *Data) validateImportedSeeds() error {
	if len(d.ImportedSeeds) > MaxImportedSeeds {
		return ErrFormat
	}
	groups := map[uint32]bool{}
	for _, root := range d.ImportedSeeds {
		if root.Group == 0 || !model.ValidRootID(root.Group) || groups[root.Group] || len(root.Passphrase) > 4096 || !utf8.Valid(root.Passphrase) {
			return ErrFormat
		}
		switch len(root.Entropy) {
		case 16, 20, 24, 28, 32:
		default:
			return ErrFormat
		}
		groups[root.Group] = true
	}
	used := map[uint32]bool{}
	for _, account := range d.Accounts {
		if account.ImportedGroup == 0 {
			if strings.HasPrefix(account.ID, "imported:") {
				return ErrFormat
			}
			continue
		}
		if !groups[account.ImportedGroup] || !model.ValidAccountSource(account) || !strings.HasPrefix(account.ID, model.WithImportedGroup(model.Account{}, account.ImportedGroup).ID) {
			return ErrFormat
		}
		used[account.ImportedGroup] = true
	}
	if len(used) != len(groups) {
		return ErrFormat
	}
	return nil
}

// SeedForAccount selects the exact persisted root, never a caller-provided seed.
// The signer first checks account equality against its authenticated descriptor.
func (d *Data) SeedForAccount(account model.Account) ([]byte, error) {
	if account.ImportedGroup == 0 {
		return derivation.Seed(d.Entropy, d.Passphrase)
	}
	for _, root := range d.ImportedSeeds {
		if root.Group == account.ImportedGroup {
			return derivation.Seed(root.Entropy, root.Passphrase)
		}
	}
	return nil, ErrFormat
}

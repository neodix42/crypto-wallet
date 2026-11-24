package signer

import (
	"localwallet/internal/model"
	"localwallet/internal/vault"
	"sort"
)

// addSupportedNetworks adds newly supported domains to existing account groups.
// It never changes an existing descriptor, imported root or retired record.
// The caller persists this once with other authenticated unlock transitions.
func (e *Engine) addSupportedNetworks(d *vault.Data) (bool, error) {
	networks := []string{"arbitrum-mainnet", "bitcoin-mainnet"}
	if d.Environment == "testnet" {
		networks = []string{"arbitrum-sepolia", "bitcoin-testnet"}
	}
	changed := false
	for _, network := range networks {
		added, err := e.addSupportedNetwork(d, network)
		if err != nil {
			return false, err
		}
		changed = changed || added
	}
	return changed, nil
}

func (e *Engine) addSupportedNetwork(d *vault.Data, network string) (bool, error) {
	adapter, err := e.adapter(network)
	if err != nil {
		return false, nil
	}
	indices, present, visible := map[uint32]model.Account{}, map[uint32]bool{}, map[uint32]bool{}
	for _, account := range d.Accounts {
		indices[account.GroupIndex()] = account
		if !account.Hidden {
			visible[account.GroupIndex()] = true
		}
		if account.Network == network {
			present[account.GroupIndex()] = true
		}
	}
	var missing []uint32
	for index := range indices {
		if !present[index] {
			missing = append(missing, index)
		}
	}
	if len(missing) == 0 {
		return false, nil
	}
	if len(d.Accounts)+len(missing) > 10000 {
		return false, ErrDenied
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	seeds := map[uint32][]byte{}
	defer func() {
		for _, seed := range seeds {
			clear(seed)
		}
	}()
	for _, index := range missing {
		original := indices[index]
		seed := seeds[original.ImportedGroup]
		if seed == nil {
			var err error
			seed, err = d.SeedForAccount(original)
			if err != nil {
				return false, err
			}
			seeds[original.ImportedGroup] = seed
		}
		account, err := adapter.Derive(seed, original.Index, network)
		if err != nil {
			return false, err
		}
		account = model.WithImportedGroup(account, original.ImportedGroup)
		account.Hidden = !visible[index]
		d.Accounts = append(d.Accounts, account)
	}
	return true, nil
}

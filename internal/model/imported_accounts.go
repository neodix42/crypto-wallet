package model

import "strconv"

// ImportedGroupStart separates imported roots from main-root derivation indices.
// Index always remains the original on-chain key derivation index.
const ImportedGroupStart uint32 = 1 << 31

func (a Account) GroupIndex() uint32 {
	if a.ImportedGroup != 0 {
		return a.ImportedGroup
	}
	return a.Index
}

// WithImportedGroup namespaces a freshly derived descriptor without changing
// its derivation path, public key, address or contract parameters. The input
// must be the canonical descriptor returned by an adapter's Derive method.
func WithImportedGroup(a Account, group uint32) Account {
	if group != 0 {
		a.ImportedGroup = group
		a.ID = "imported:" + strconv.FormatUint(uint64(group), 10) + ":" + a.ID
	}
	return a
}

// ValidAccountSource bounds the supported imported derivation policy. Root
// ownership and membership in the encrypted vault are verified by the signer.
func ValidAccountSource(a Account) bool {
	return a.ImportedGroup == 0 || a.ImportedGroup >= ImportedGroupStart && a.Index == 0
}

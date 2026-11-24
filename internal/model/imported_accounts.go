package model

import "strconv"

// ImportedGroupStart separates imported roots from main-root derivation indices.
// Index always remains the original on-chain key derivation index.
const ImportedGroupStart uint32 = 1 << 31

const MaxImportedRoots uint32 = 20
const AccountIndexLimit uint32 = 1_000_000

func ValidRootID(root uint32) bool {
	return root == 0 || root >= ImportedGroupStart && root-ImportedGroupStart < MaxImportedRoots
}

func (a Account) RootID() uint32 { return a.ImportedGroup }

// AccountGroupIndex keeps every existing index-zero group key unchanged while
// reserving distinct public group keys for later accounts of each imported root.
// Callers must validate the root and derivation index before storing descriptors.
func AccountGroupIndex(root, index uint32) uint32 {
	if root == 0 {
		return index
	}
	if index == 0 {
		return root
	}
	return ImportedGroupStart + MaxImportedRoots + (root-ImportedGroupStart)*(AccountIndexLimit-1) + index - 1
}

func ParseAccountGroup(group uint32) (root, index uint32, ok bool) {
	if group < ImportedGroupStart {
		return 0, group, group < AccountIndexLimit
	}
	if group-ImportedGroupStart < MaxImportedRoots {
		return group, 0, true
	}
	offset := group - ImportedGroupStart - MaxImportedRoots
	ordinal := offset / (AccountIndexLimit - 1)
	if ordinal >= MaxImportedRoots {
		return 0, 0, false
	}
	return ImportedGroupStart + ordinal, offset%(AccountIndexLimit-1) + 1, true
}

func (a Account) GroupIndex() uint32 {
	return AccountGroupIndex(a.ImportedGroup, a.Index)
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
// Main-root index bounds remain the responsibility of each chain adapter.
func ValidAccountSource(a Account) bool {
	return a.ImportedGroup == 0 || ValidRootID(a.ImportedGroup) && a.Index < AccountIndexLimit
}

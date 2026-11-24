package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestImportedAccountGroupingPreservesDerivationIdentity(t *testing.T) {
	main := Account{ID: "ethereum-mainnet:0", Index: 0, Address: "original", PublicKey: "public"}
	imported := WithImportedGroup(main, ImportedGroupStart)
	if imported.ID == main.ID || imported.Index != 0 || imported.GroupIndex() != ImportedGroupStart || imported.Address != main.Address || imported.PublicKey != main.PublicKey || !ValidAccountSource(imported) {
		t.Fatal("imported grouping changed key derivation or lost identity")
	}
	mainJSON, _ := json.Marshal(main)
	if strings.Contains(string(mainJSON), "importedGroup") || !reflect.DeepEqual(WithImportedGroup(main, 0), main) {
		t.Fatal("legacy descriptors changed")
	}
	presentation := AccountPresentation{GroupLabels: map[string]string{"0": "Main account", "2147483648": "Imported account"}}
	if !presentation.ValidFor([]Account{main, imported}) || presentation.ForAccounts([]Account{imported}).GroupLabels["0"] != "" {
		t.Fatal("main and imported display metadata overlap")
	}
	for _, bad := range []Account{{ImportedGroup: 1}, {ImportedGroup: ImportedGroupStart, Index: AccountIndexLimit}, {ImportedGroup: ImportedGroupStart + MaxImportedRoots}} {
		if ValidAccountSource(bad) {
			t.Fatal("unsupported imported derivation policy accepted")
		}
	}
}

func TestWalletRootAccountGroupsAreUniqueAndRoundTripWithoutChangingLegacyKeys(t *testing.T) {
	seen := map[uint32]bool{}
	roots := []uint32{0}
	for ordinal := uint32(0); ordinal < MaxImportedRoots; ordinal++ {
		roots = append(roots, ImportedGroupStart+ordinal)
	}
	for _, root := range roots {
		for _, index := range []uint32{0, 1, 2, 127, AccountIndexLimit - 1} {
			group := AccountGroupIndex(root, index)
			if seen[group] {
				t.Fatal("two wallet roots or derivation indices share a group")
			}
			seen[group] = true
			roundRoot, roundIndex, ok := ParseAccountGroup(group)
			if !ok || roundRoot != root || roundIndex != index {
				t.Fatal("group lost its root or derivation index", root, index, group)
			}
			account := WithImportedGroup(Account{ID: "public", Index: index}, root)
			if !ValidAccountSource(account) || account.RootID() != root || account.GroupIndex() != group {
				t.Fatal("descriptor source does not match its group")
			}
			if index == 0 && root != 0 && group != root || root == 0 && group != index {
				t.Fatal("existing group presentation key changed")
			}
		}
	}
	for _, group := range []uint32{AccountIndexLimit, ImportedGroupStart - 1, ImportedGroupStart + MaxImportedRoots + MaxImportedRoots*(AccountIndexLimit-1), ^uint32(0)} {
		if _, _, ok := ParseAccountGroup(group); ok {
			t.Fatal("unassigned group accepted", group)
		}
	}
}

func TestAccountSourcePreservesAdapterSpecificMainRootIndexBounds(t *testing.T) {
	const chainIndex = uint32(20261025)
	main := Account{Index: chainIndex}
	if !ValidAccountSource(main) {
		t.Fatal("source namespace validation imposed an imported index bound on a main-root adapter")
	}
	if ValidAccountSource(WithImportedGroup(main, ImportedGroupStart)) {
		t.Fatal("imported source exceeded its deterministic group encoding bound")
	}
	if _, _, ok := ParseAccountGroup(chainIndex); ok {
		t.Fatal("a chain-specific index became an allowed deterministic wallet group")
	}
}

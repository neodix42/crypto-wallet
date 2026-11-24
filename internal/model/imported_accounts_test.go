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
	for _, bad := range []Account{{ImportedGroup: 1}, {ImportedGroup: ImportedGroupStart, Index: 1}} {
		if ValidAccountSource(bad) {
			t.Fatal("unsupported imported derivation policy accepted")
		}
	}
}

package bitcoin

import (
	"encoding/json"
	"testing"

	"localwallet/internal/derivation"
	"localwallet/internal/model"
)

func signingSeed(t testing.TB) []byte {
	t.Helper()
	entropy, err := derivation.Import([]byte("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(entropy)
	seed, err := derivation.Seed(entropy, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(seed) })
	return seed
}

// Public reference vectors from bitcoin/bips bip-0084.mediawiki, account zero.
func TestBIP84IndependentReceiveAndChangeVectors(t *testing.T) {
	account, err := New().Derive(signingSeed(t), 0, "bitcoin-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if account.Address != "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu" || account.PublicKey != "0330d54fd0dd420a6e5f8d3624f5f3482cae350f79d5f0753bf5beef9c2d91af3c" {
		t.Fatal("BIP84 receiving vector mismatch")
	}
	var parameters Parameters
	if json.Unmarshal(account.Parameters, &parameters) != nil || parameters.ChangeAddress != "bc1q8c6fshw2dlwun7ekn9qwf37cu2rn755upcp6el" || parameters.ChangePublicKey != "03025324888e429ab8e3dbaf1f7802648b9cd01e9b418485c5fa4c1b9b5700e1a6" {
		t.Fatal("BIP84 change vector mismatch")
	}
	if ValidateAccount(account) != nil {
		t.Fatal("valid BIP84 account denied")
	}
	imported := model.WithImportedGroup(account, model.ImportedGroupStart)
	if ValidateRecovery(account, imported) != nil || imported.Address != account.Address || imported.Index != 0 {
		t.Fatal("imported root namespace changed recovery identity")
	}
	other, err := New().Derive(signingSeed(t), 0, "bitcoin-testnet")
	if err != nil || other.Address[:3] != "tb1" || other.PublicKey == account.PublicKey || New().ValidateAddress("bitcoin-mainnet", other.Address) == nil || New().ValidateAddress("bitcoin-testnet", account.Address) == nil {
		t.Fatal("BIP84 network or coin-type boundary failed")
	}
	for _, mutate := range []func(*model.Account){
		func(a *model.Account) { a.ID = "foreign" },
		func(a *model.Account) { a.Profile = "bitcoin-bip44" },
		func(a *model.Account) { a.Index++ },
		func(a *model.Account) { a.ImportedGroup = 1 },
		func(a *model.Account) { a.Parameters = []byte(`{"changeAddress":"invalid","changePublicKey":""}`) },
		func(a *model.Account) { a.Parameters = []byte(`{"changeAddress":"invalid","changeAddress":"other"}`) },
	} {
		changed := account
		mutate(&changed)
		if ValidateRecovery(account, changed) == nil {
			t.Fatal("altered recovery descriptor accepted")
		}
	}
}

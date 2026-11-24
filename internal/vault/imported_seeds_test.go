package vault

import (
	"bytes"
	"localwallet/internal/model"
	"testing"
)

func importedData() *Data {
	d := synthetic()
	d.ImportedSeeds = []ImportedSeed{{Group: model.ImportedGroupStart, Entropy: bytes.Repeat([]byte{1}, 16), Passphrase: []byte("public synthetic imported passphrase")}}
	d.Accounts = append(d.Accounts, model.WithImportedGroup(d.Accounts[0], model.ImportedGroupStart))
	return d
}

func TestImportedSeedEncryptedRecoveryValidationAndDestruction(t *testing.T) {
	d := importedData()
	plain, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	sealed, err := Seal(plain, testPassword, testParams)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, d.ImportedSeeds[0].Passphrase) {
		t.Fatal("plaintext imported seed")
	}
	opened, err := Open(sealed, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(opened)
	restored, err := Decode(opened)
	if err != nil {
		t.Fatal(err)
	}
	if VerifyRecovery(d, restored) != nil {
		t.Fatal("imported root recovery mismatch")
	}
	restored.ImportedSeeds[0].Entropy[0]++
	if VerifyRecovery(d, restored) == nil {
		t.Fatal("backup verification ignored imported entropy")
	}
	entropy, pass := restored.ImportedSeeds[0].Entropy, restored.ImportedSeeds[0].Passphrase
	restored.Destroy()
	if !bytes.Equal(entropy, make([]byte, len(entropy))) || !bytes.Equal(pass, make([]byte, len(pass))) || restored.ImportedSeeds != nil {
		t.Fatal("destroy retained imported seed")
	}
	d.Destroy()
}

func TestImportedSeedRejectsMalformedRootReferences(t *testing.T) {
	for _, mutate := range []func(*Data){
		func(d *Data) { d.ImportedSeeds = make([]ImportedSeed, MaxImportedSeeds+1) },
		func(d *Data) { d.ImportedSeeds[0].Group = 1 },
		func(d *Data) { d.ImportedSeeds[0].Entropy = []byte{1} },
		func(d *Data) { d.ImportedSeeds[0].Passphrase = []byte{0xff} },
		func(d *Data) { d.ImportedSeeds = append(d.ImportedSeeds, d.ImportedSeeds[0]) },
		func(d *Data) { d.ImportedSeeds = nil },
		func(d *Data) { d.Accounts = d.Accounts[:1] },
		func(d *Data) { d.Accounts[1].Index = model.AccountIndexLimit },
		func(d *Data) { d.Accounts[1].ImportedGroup++ },
		func(d *Data) { d.Accounts[1].ID = "foreign" },
		func(d *Data) { d.Accounts[1].ImportedGroup = 0 },
	} {
		d := importedData()
		mutate(d)
		if d.Validate() == nil {
			t.Fatal("malformed imported root accepted")
		}
		d.Destroy()
	}
}

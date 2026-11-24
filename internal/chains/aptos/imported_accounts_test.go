package aptos

import (
	"bytes"
	"localwallet/internal/model"
	"testing"
)

func TestImportedAccountUsesOriginalDerivationAndSigning(t *testing.T) {
	a := New()
	p := fixturePlan(t, a)
	seed := seed()
	original, err := a.Sign(seed, p)
	if err != nil {
		t.Fatal(err)
	}
	canonical := p.Account
	p.Account = model.WithImportedGroup(canonical, model.ImportedGroupStart)
	signed, err := a.Sign(seed, p)
	if err != nil || signed.Identity != original.Identity || !bytes.Equal(signed.Bytes, original.Bytes) {
		t.Fatalf("imported namespace changed signed blockchain bytes: %v", err)
	}
	wrongSeed := append([]byte(nil), seed...)
	wrongSeed[0] ^= 1
	if _, err = a.Sign(wrongSeed, p); err == nil {
		t.Fatal("foreign root signed imported account")
	}
	for _, group := range []uint32{1, model.ImportedGroupStart + 1} {
		p.Account.ImportedGroup = group
		if _, err = a.Sign(seed, p); err == nil {
			t.Fatal("mismatched imported identity accepted")
		}
	}
}

package hypercore

import (
	"bytes"
	"localwallet/internal/model"
	"testing"
)

func TestImportedAccountUsesOriginalDerivationAndSigning(t *testing.T) {
	a := New()
	p := fixturePlan(t, a, "hypercore-testnet")
	seed := syntheticSeed()
	original, err := a.Sign(seed, p)
	if err != nil {
		t.Fatal(err)
	}
	canonical := p.Account
	p.Account = model.WithImportedGroup(canonical, model.ImportedGroupStart)
	p.ID = planID(p)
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
		p.ID = planID(p)
		if _, err = a.Sign(seed, p); err == nil {
			t.Fatal("mismatched imported identity accepted")
		}
	}
}

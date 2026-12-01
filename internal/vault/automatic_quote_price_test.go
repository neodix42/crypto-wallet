package vault

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAutomaticQuotePricePersistsWithoutChangingLegacyPolicyEncoding(t *testing.T) {
	d := automaticVaultFixture()
	legacy, err := json.Marshal(d.Exchange.AutomaticSwaps[0].Policy)
	if err != nil || bytes.Contains(legacy, []byte("quotePrice")) {
		t.Fatal("legacy policy gained a price field", err)
	}
	d.Exchange.AutomaticSwaps[0].Policy.QuotePrice = "2500.123456789123456789"
	encoded, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Destroy()
	if restored.Exchange.AutomaticSwaps[0].Policy.QuotePrice != d.Exchange.AutomaticSwaps[0].Policy.QuotePrice || VerifyRecovery(d, restored) != nil {
		t.Fatal("encrypted restart/recovery changed the approved quote reference")
	}
	restored.Exchange.AutomaticSwaps[0].Policy.QuotePrice = ""
	back, err := json.Marshal(restored.Exchange.AutomaticSwaps[0].Policy)
	if err != nil || !bytes.Equal(back, legacy) {
		t.Fatal("absent price changed the old policy's exact encoding", err)
	}
}

func TestAutomaticQuotePriceRejectsMalformedCheckpointMetadata(t *testing.T) {
	for _, price := range []string{"0", "-1", "NaN", "1e3", "01", strings.Repeat("9", 81), "1." + strings.Repeat("1", 37)} {
		d := automaticVaultFixture()
		d.Exchange.AutomaticSwaps[0].Policy.QuotePrice = price
		if _, err := d.Encode(); err == nil {
			t.Fatal("malformed quote price entered encrypted policy", price)
		}
	}
}

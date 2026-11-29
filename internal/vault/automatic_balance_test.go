package vault

import (
	"encoding/json"
	"testing"
)

func TestAutomaticBalanceSnapshotsAreOptionalBoundedMetadata(t *testing.T) {
	d := automaticVaultFixture()
	r := d.Exchange.AutomaticSwaps[0]
	check := AutomaticBalanceCheck{Stage: 1, OperationID: r.Policy.DepositID, Coin: "ETH", BeforeFunding: "1535.606", BeforeUnified: "0", State: "BEFORE", ObservedAt: 1}
	r.BalanceChecks = []AutomaticBalanceCheck{check}
	encoded, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	defer decoded.Destroy()
	if decoded.Exchange.AutomaticSwaps[0].BalanceChecks[0] != check {
		t.Fatal("snapshot changed on encoded round trip")
	}
	for _, mutate := range []func(*AutomaticBalanceCheck){
		func(c *AutomaticBalanceCheck) { c.BeforeFunding = "-1" },
		func(c *AutomaticBalanceCheck) { c.AfterFunding = "NaN" },
		func(c *AutomaticBalanceCheck) { c.State = "AUTHORIZE" },
		func(c *AutomaticBalanceCheck) { c.Stage = 3 },
		func(c *AutomaticBalanceCheck) { c.Coin = "USDT" },
		func(c *AutomaticBalanceCheck) { c.OperationID = "foreign" },
		func(c *AutomaticBalanceCheck) { c.ObservedAt = 0 },
	} {
		changed := check
		mutate(&changed)
		r.BalanceChecks = []AutomaticBalanceCheck{changed}
		if d.Validate() == nil {
			t.Fatal("malformed snapshot accepted")
		}
	}
	r.BalanceChecks = []AutomaticBalanceCheck{check, check}
	if d.Validate() == nil {
		t.Fatal("duplicate stage snapshots accepted")
	}
	r.BalanceChecks = nil
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Decode(raw); err != nil {
		t.Fatal("vault without balance metadata no longer decodes", err)
	}
}

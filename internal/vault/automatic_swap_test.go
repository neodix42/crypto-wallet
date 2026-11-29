package vault

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func automaticVaultFixture() *Data {
	d := exchangeVaultFixture()
	d.Environment = "mainnet"
	a := d.Accounts[0]
	a.Network = "ethereum-mainnet"
	d.Accounts[0] = a
	p := model.Plan{ID: "original-public-deposit", Account: a, Asset: "ethereum-mainnet:native", Amount: "1000000000000000", Recipient: "public-exchange-deposit", MaxFee: "1000", FeeAsset: "ethereum-mainnet:native", Nonce: "1", Expires: 1000, Payload: json.RawMessage(`{}`)}
	d.Operations = []journal.Operation{{Plan: p, Digest: journal.Digest(p), State: "PREPARED"}}
	r := &AutomaticSwapRecord{ID: strings.Repeat("b", 32), Policy: AutomaticSwapPolicy{DepositID: p.ID, TargetAccountID: a.ID, TargetAssetID: "ethereum-mainnet:usdt", Symbol: "ETHUSDT", Side: "Sell", Slippage: "1", MinimumReceive: "2", MaxWithdrawalFee: "1"}, DepositPlan: p, SourceAccount: a, TargetAccount: a, SourceAsset: model.Asset{ID: p.Asset, Symbol: "ETH", Decimals: 18}, TargetAsset: model.Asset{ID: "ethereum-mainnet:usdt", Symbol: "USDT", Decimals: 6}, Endpoint: d.Exchange.Credentials.Endpoint, CredentialID: ExchangeCredentialID(d.Exchange.Credentials), DepositDigest: journal.Digest(p), NextStage: 1, Budget: "0.001"}
	r.StageIDs[0] = p.ID
	d.Exchange.AutomaticSwaps = []*AutomaticSwapRecord{r}
	return d
}

func TestAutomaticSwapEncryptedMetadataExtensionRetainsLegacyDecode(t *testing.T) {
	old := exchangeVaultFixture()
	raw, err := old.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "automaticSwaps") {
		t.Fatal("old data gained mandatory workflow metadata")
	}
	if _, err = Decode(raw); err != nil {
		t.Fatal("pre-checkpoint vault cannot be opened", err)
	}
	d := automaticVaultFixture()
	raw, err = d.Encode()
	if err != nil {
		t.Fatal("valid automatic checkpoint rejected", err)
	}
	restored, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Destroy()
	if err = VerifyRecovery(d, restored); err != nil {
		t.Fatal("recovery omitted automatic metadata", err)
	}
	// Ordinary visibility edits must preserve readable original descriptors.
	restored.Accounts[0].Hidden = true
	if err = restored.Validate(); err != nil {
		t.Fatal("hiding a wallet invalidated encrypted recovery metadata", err)
	}
}

func TestAutomaticSwapMalformedCheckpointFailsBeforeUse(t *testing.T) {
	for _, mutate := range []func(*AutomaticSwapRecord){
		func(r *AutomaticSwapRecord) { r.Budget = "NaN" },
		func(r *AutomaticSwapRecord) { r.Budget = "0" },
		func(r *AutomaticSwapRecord) { r.Budget = "0.002" },
		func(r *AutomaticSwapRecord) { r.Policy.Slippage = "1.01" },
		func(r *AutomaticSwapRecord) { r.Policy.MinimumReceive = "-1" },
		func(r *AutomaticSwapRecord) { r.Policy.MaxWithdrawalFee = "NaN" },
		func(r *AutomaticSwapRecord) { r.Policy.Side = "Borrow" },
		func(r *AutomaticSwapRecord) { r.Policy.Symbol = "BTCUSDT" },
		func(r *AutomaticSwapRecord) { r.SourceAccount.Address = "changed" },
		func(r *AutomaticSwapRecord) { r.TargetAccount.Address = "changed" },
		func(r *AutomaticSwapRecord) {
			r.TargetAsset.ID = r.SourceAsset.ID
			r.Policy.TargetAssetID = r.SourceAsset.ID
		},
		func(r *AutomaticSwapRecord) { r.StageAmounts[0] = "0.001" },
		func(r *AutomaticSwapRecord) { r.NextStage = 2 },
		func(r *AutomaticSwapRecord) { r.PendingStage = 1; r.PendingID = "foreign"; r.PendingAmount = "0.001" },
		func(r *AutomaticSwapRecord) { r.StageIDs[1] = strings.Repeat("c", 32) },
	} {
		d := automaticVaultFixture()
		mutate(d.Exchange.AutomaticSwaps[0])
		if err := d.Validate(); err == nil {
			t.Fatal("malformed automatic checkpoint accepted")
		}
	}
	raw, err := automaticVaultFixture().Encode()
	if err != nil {
		t.Fatal(err)
	}
	unknown := strings.Replace(string(raw), `"nextStage":1`, `"skipConfirmation":true,"nextStage":1`, 1)
	if _, err = Decode([]byte(unknown)); err == nil {
		t.Fatal("unknown persistent authority field accepted")
	}
}

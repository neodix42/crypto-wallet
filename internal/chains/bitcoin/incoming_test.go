package bitcoin

import (
	"context"
	"strings"
	"testing"

	"localwallet/internal/intents"
	"localwallet/internal/model"
)

func TestBitcoinIncomingExactGoSignedFundingWireAndOwnedReceivedOutput(t *testing.T) {
	f := newEsploraFixture(t)
	plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("30000"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := f.a.Sign(f.seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.a.Submit(context.Background(), plan, signed); err != nil {
		t.Fatal(err)
	}
	if r, err := f.a.Reconcile(context.Background(), plan, signed); err != nil || r.State != "CONFIRMED" {
		t.Fatal("original local signed payment", r, err)
	}
	asset := model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}
	for _, hash := range []string{signed.Identity, strings.ToUpper(signed.Identity)} {
		r, err := f.a.VerifyIncoming(context.Background(), f.recipient, asset, hash)
		if err != nil || r.Identity != signed.Identity || r.State != "CONFIRMED" || len(r.Transfers) != 1 || r.Transfers[0].Atomic != "30000" || r.Transfers[0].Destination != f.recipient.Address || !intents.ReceiptMatches(r, hash, f.recipient, asset, "30000", r.Timestamp-1) || intents.ReceiptMatches(r, hash, f.recipient, asset, "30001", r.Timestamp-1) {
			t.Fatal("signed raw Bitcoin output was not checked as exact owned incoming credit", r, err)
		}
	}
	if f.posts != 1 || f.signed.Identity != signed.Identity {
		t.Fatal("incoming read repeated or replaced the signed funding transaction")
	}
}

func TestBitcoinIncomingRefusesWrongNetworkPrecisionHashAndUnfinalOutput(t *testing.T) {
	for _, scenario := range []string{"wrong-network", "wrong-precision", "foreign-contract", "invalid-hash", "hash-mismatch", "not-final", "foreign-owner", "invalid-owned-address"} {
		t.Run(scenario, func(t *testing.T) {
			f := newEsploraFixture(t)
			asset := model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}
			hash := f.funding.TxHash().String()
			account := f.account
			switch scenario {
			case "wrong-network":
				f.genesis = strings.Repeat("0", 64)
			case "wrong-precision":
				asset.Decimals = 6
			case "foreign-contract":
				asset.Contract = "invented-btc-token"
			case "invalid-hash":
				hash = "message-hash"
			case "hash-mismatch":
				f.fundingRaw = "01000000"
			case "not-final":
				f.tip = f.confirmedHeight
			case "foreign-owner":
				account = f.recipient
			case "invalid-owned-address":
				account.Address = "invalid-owned-bitcoin-address"
			}
			r, err := f.a.VerifyIncoming(context.Background(), account, asset, hash)
			if err == nil && intents.ReceiptMatches(r, hash, account, asset, "1", r.Timestamp-1) {
				t.Fatal("unrelated, unfinal or invalid raw output established credit", r)
			}
			if f.posts != 0 {
				t.Fatal("incoming read submitted a payment")
			}
		})
	}
}

package bitcoin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/derivation"
	"localwallet/internal/model"
)

func TestBitcoinAmbiguousBroadcastReconcilesExactOriginalWitnessBytesWithoutReplay(t *testing.T) {
	f := newEsploraFixture(t)
	plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("10000"))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := f.a.Sign(f.seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
		if r.Method == "POST" && r.URL.Path == "/tx" {
			body, err := ioReadBitcoin(r)
			if err != nil {
				t.Fatal(err)
			}
			if body != hex.EncodeToString(signed.Bytes) {
				t.Fatal("broadcast replaced original signed bytes")
			}
			f.posts++
			copy := signed
			copy.Bytes = bytes.Clone(signed.Bytes)
			f.signed = &copy
			return 503, "acknowledgement lost after acceptance", true
		}
		return 0, "", false
	})
	r, err := f.a.Submit(context.Background(), plan, signed)
	if err == nil || r.State != "UNKNOWN" || r.Identity != signed.Identity || f.posts != 1 {
		t.Fatal("ambiguous submit invented a definitive result or replayed", r, err)
	}
	for i := 0; i < 2; i++ {
		r, err = f.a.Reconcile(context.Background(), plan, signed)
		if err != nil || r.State != "CONFIRMED" || r.Identity != signed.Identity || f.posts != 1 {
			t.Fatal("original reconciliation replaced/reposted an uncertain transaction", r, err)
		}
	}
}

func ioReadBitcoin(r *http.Request) (string, error) {
	var b bytes.Buffer
	_, err := b.ReadFrom(r.Body)
	return b.String(), err
}

func TestBitcoinSubmitRevalidatesEveryOriginalInputBeforeFirstPOST(t *testing.T) {
	for _, mode := range []string{"invalid-signed", "wrong-chain", "head-regressed", "outspend-http", "outspend-unknown", "previous-witness-changed", "previous-unconfirmed", "immature-coinbase"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("10000"))
			if err != nil {
				t.Fatal(err)
			}
			signed, err := f.a.Sign(f.seed, plan)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "invalid-signed":
				signed.Auxiliary = []byte(`{}`)
			case "wrong-chain":
				f.genesis = strings.Repeat("0", 64)
			case "head-regressed":
				f.tip--
			case "previous-witness-changed":
				f.funding.TxIn[0].Witness = wire.TxWitness{[]byte{1}}
				var b bytes.Buffer
				_ = f.funding.Serialize(&b)
				f.fundingRaw = hex.EncodeToString(b.Bytes())
			case "immature-coinbase":
				f.confirmedHeight = f.tip
			}
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if strings.Contains(r.URL.Path, "/outspend/") {
					if mode == "outspend-http" {
						return 503, "", true
					}
					if mode == "outspend-unknown" {
						return 200, `{"spent":null}`, true
					}
				}
				if strings.HasSuffix(r.URL.Path, "/status") && mode == "previous-unconfirmed" {
					return 200, `{"confirmed":false}`, true
				}
				return 0, "", false
			})
			r, err := f.a.Submit(context.Background(), plan, signed)
			if err == nil || r.State != "UNKNOWN" || r.Identity != signed.Identity || f.posts != 0 {
				t.Fatal("changed or unknown original input authorized a POST", r, err)
			}
		})
	}
}

func TestBitcoinOriginalReconciliationRefusesMissingChangedOrUnfinalData(t *testing.T) {
	for _, mode := range []string{"invalid-signed", "wrong-chain", "raw-unavailable", "witness-changed", "status-unavailable", "mempool"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("10000"))
			if err != nil {
				t.Fatal(err)
			}
			signed, err := f.a.Sign(f.seed, plan)
			if err != nil {
				t.Fatal(err)
			}
			f.signed = &signed
			if mode == "invalid-signed" {
				signed.Identity = strings.Repeat("0", 64)
			}
			if mode == "wrong-chain" {
				f.genesis = strings.Repeat("0", 64)
			}
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if strings.HasSuffix(r.URL.Path, "/hex") {
					if mode == "raw-unavailable" {
						return 404, "", true
					}
					if mode == "witness-changed" {
						tx, _ := DecodeTransaction(f.signed.Bytes)
						tx.TxIn[0].Witness[0][5] ^= 1
						var b bytes.Buffer
						_ = tx.Serialize(&b)
						return 200, hex.EncodeToString(b.Bytes()), true
					}
				}
				if strings.HasSuffix(r.URL.Path, "/status") {
					if mode == "status-unavailable" {
						return 503, "", true
					}
					if mode == "mempool" {
						return 200, `{"confirmed":false}`, true
					}
				}
				return 0, "", false
			})
			r, err := f.a.Reconcile(context.Background(), plan, signed)
			if mode == "mempool" {
				if err != nil || r.State != "SUBMITTED" || r.Identity != signed.Identity {
					t.Fatal("known original pending transaction was lost", r, err)
				}
			} else if err == nil || r.State != "UNKNOWN" || r.Identity != signed.Identity {
				t.Fatal("unverified original result granted completion/replacement", r, err)
			}
			if f.posts != 0 {
				t.Fatal("read-only reconciliation submitted a transaction")
			}
		})
	}
}

func TestBitcoinApprovalEffectsRetainExactOwnedChangeAndArchiveSemantics(t *testing.T) {
	for _, change := range []bool{false, true} {
		a, seed, plan := signingPlan(t, 5, change)
		text := Effects(plan)
		var payload Payload
		_ = json.Unmarshal(plan.Payload, &payload)
		for _, part := range []string{plan.Recipient, plan.Amount, plan.MaxFee, "Replace-by-fee: disabled", "Owned input:", "branch 0", "branch 1"} {
			if !strings.Contains(text, part) {
				t.Fatal("approval hid an exact economic effect", part, text)
			}
		}
		if change && !strings.Contains(text, payload.ChangeAddress) {
			t.Fatal("approval hid owned change address")
		}
		if !change && !strings.Contains(text, "Change output: none") {
			t.Fatal("no-change approval invented an output")
		}
		payload.Prepared = time.Now().Unix() - planLifetime - 1
		plan.Payload, _ = json.Marshal(payload)
		plan.Expires = payload.Prepared + planLifetime
		plan.ID = PlanID(plan)
		if a.ValidatePlan(plan) != nil || strings.HasPrefix(Effects(plan), "Invalid") {
			t.Fatal("expired archived effect became unreadable")
		}
		if signed, err := a.Sign(seed, plan); err == nil || len(signed.Bytes) != 0 {
			t.Fatal("archive rendering granted new expired signature")
		}
		plan.Memo = "hidden"
		plan.ID = PlanID(plan)
		if !strings.HasPrefix(Effects(plan), "Invalid Bitcoin effects") {
			t.Fatal("invalid plan acquired approval description")
		}
	}
}

func TestBitcoinDescriptorAndRecipientScriptBoundaries(t *testing.T) {
	a := New()
	seed := signingSeed(t)
	account, err := a.Derive(seed, 0, "bitcoin-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		seed    []byte
		index   uint32
		network string
	}{{nil, 0, "bitcoin-mainnet"}, {make([]byte, 63), 0, "bitcoin-mainnet"}, {seed, derivation.MaxIndex, "bitcoin-mainnet"}, {seed, 0, "foreign"}} {
		if _, err := a.Derive(tc.seed, tc.index, tc.network); err == nil {
			t.Fatal("invalid root/index/network derived a wallet")
		}
	}
	if _, err := deriveKey(seed, 0, account.Network, 2); err == nil {
		t.Fatal("unowned BIP84 branch acquired a private key")
	}
	for _, mode := range []string{"noncanonical-json", "upper-pubkey", "invalid-pubkey", "wrong-address", "receive-equals-change"} {
		changed := account
		var p Parameters
		_ = json.Unmarshal(account.Parameters, &p)
		switch mode {
		case "noncanonical-json":
			changed.Parameters = []byte(" " + string(changed.Parameters))
		case "upper-pubkey":
			changed.PublicKey = strings.ToUpper(changed.PublicKey)
		case "invalid-pubkey":
			changed.PublicKey = "04" + strings.Repeat("00", 32)
		case "wrong-address":
			changed.Address = p.ChangeAddress
		case "receive-equals-change":
			p.ChangeAddress = account.Address
			p.ChangePublicKey = account.PublicKey
			changed.Parameters, _ = json.Marshal(p)
		}
		if ValidateAccount(changed) == nil {
			t.Fatal("altered descriptor became owned", mode)
		}
		if _, err := OwnedScripts(changed); err == nil {
			t.Fatal("altered descriptor acquired signing scripts", mode)
		}
	}
	pub, _ := hex.DecodeString(account.PublicKey)
	rawPubAddress, err := btcutil.NewAddressPubKey(pub, &chaincfg.MainNetParams)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := recipientScript(account.Network, rawPubAddress.String()); err == nil {
		t.Fatal("unsupported raw-pubkey recipient script enabled")
	}
	for _, recipient := range []string{"short", strings.Repeat("x", 91)} {
		if _, err := recipientScript(account.Network, recipient); err == nil {
			t.Fatal("unbounded recipient accepted")
		}
	}
}

func TestBitcoinFeePlanAndSignatureBoundariesNeverProducePartialSignatures(t *testing.T) {
	a, seed, original := signingPlan(t, 5, true)
	var payload Payload
	_ = json.Unmarshal(original.Payload, &payload)
	for _, tc := range []struct {
		inputs    []Input
		rate      int64
		recipient string
		account   model.Account
	}{{nil, 1, original.Recipient, original.Account}, {make([]Input, MaxInputs+1), 1, original.Recipient, original.Account}, {payload.Inputs, 0, original.Recipient, original.Account}, {payload.Inputs, MaxFeeRate + 1, original.Recipient, original.Account}, {payload.Inputs, 1, "invalid", original.Account}, {payload.Inputs, 1, original.Recipient, model.Account{}}, {make([]Input, MaxInputs), MaxFeeRate, original.Recipient, original.Account}} {
		if _, err := EstimateFee(tc.account, tc.recipient, tc.inputs, true, tc.rate); err == nil {
			t.Fatal("unbounded or invalid fee policy became a spend budget")
		}
	}
	for _, mode := range []string{"default-version", "zero-input-value", "supply-overflow", "below-dust", "change-exceeds-input", "invalid-recipient", "future-prepared", "invalid-sign-plan"} {
		t.Run(mode, func(t *testing.T) {
			var p Payload
			_ = json.Unmarshal(original.Payload, &p)
			value, _ := strconv.ParseInt(original.Amount, 10, 64)
			recipient := original.Recipient
			switch mode {
			case "default-version":
				p.Version = 0
			case "zero-input-value":
				p.Inputs[0].Value = 0
			case "supply-overflow":
				p.Inputs[0].Value = MaxMoney
				p.Inputs[1].Value = 1
			case "below-dust":
				value = Dust - 1
			case "change-exceeds-input":
				p.Change = MaxMoney
			case "invalid-recipient":
				recipient = "not-an-address"
			case "future-prepared":
				p.Prepared = time.Now().Unix() + 31
			}
			plan, err := NewPlan(original.Account, recipient, value, p)
			if mode == "default-version" {
				if err != nil || a.ValidatePlan(plan) != nil {
					t.Fatal("default canonical plan version lost", err)
				}
				return
			}
			if mode == "future-prepared" {
				if err != nil {
					t.Fatal("archived policy structure", err)
				}
				if signed, err := a.Sign(seed, plan); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("future-dated plan acquired signature")
				}
				return
			}
			if mode == "invalid-sign-plan" {
				plan = original
				plan.Payload = []byte(`{"version":2}`)
				if signed, err := a.Sign(seed, plan); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("invalid plan created a partial signature")
				}
				return
			}
			if err == nil || plan.ID != "" {
				t.Fatal("invalid budget created partial plan", mode, plan, err)
			}
		})
	}
	signed, err := a.Sign(seed, original)
	if err != nil {
		t.Fatal(err)
	}
	signed.Auxiliary = []byte(`{}`)
	if ValidateSigned(original, signed) == nil {
		t.Fatal("unsigned auxiliary request extended signed authority")
	}
	signed.Auxiliary = nil
	signed.Bytes = []byte{0}
	if ValidateSigned(original, signed) == nil {
		t.Fatal("malformed signed wire became an owned transaction")
	}
}

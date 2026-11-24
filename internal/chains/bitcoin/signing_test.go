package bitcoin

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/model"
)

func signingInput(t testing.TB, account model.Account, branch uint32, value int64) Input {
	t.Helper()
	scripts, err := OwnedScripts(account)
	if err != nil {
		t.Fatal(err)
	}
	previous := wire.NewMsgTx(2)
	hash := chainhash.Hash{byte(branch + 1)}
	previous.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&hash, 0), nil, nil))
	previous.AddTxOut(wire.NewTxOut(value, scripts[branch]))
	var raw bytes.Buffer
	if previous.Serialize(&raw) != nil {
		t.Fatal("funding fixture serialization failed")
	}
	return Input{TxID: previous.TxHash().String(), Vout: 0, Value: value, Branch: branch, PreviousTx: hex.EncodeToString(raw.Bytes())}
}

func signingPlan(t testing.TB, rate int64, change bool) (*Adapter, []byte, model.Plan) {
	t.Helper()
	a, seed := New(), signingSeed(t)
	account, err := a.Derive(seed, 0, "bitcoin-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := a.Derive(seed, 1, account.Network)
	if err != nil {
		t.Fatal(err)
	}
	inputs := []Input{signingInput(t, account, 0, 400_000), signingInput(t, account, 1, 600_000)}
	fee, err := EstimateFee(account, recipient.Address, inputs, change, rate)
	if err != nil {
		t.Fatal(err)
	}
	value, remainder := int64(100_000), int64(0)
	if change {
		remainder = 1_000_000 - value - fee
	} else {
		value = 1_000_000 - fee
	}
	parameters, _ := validateAccount(account)
	plan, err := NewPlan(account, recipient.Address, value, Payload{Version: 1, Inputs: inputs, FeeRate: rate, Change: remainder, ChangeAddress: parameters.ChangeAddress, Height: 850_000, Prepared: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return a, seed, plan
}

func TestBitcoinSignsBothOwnedBranchesAndValidatesEveryWitness(t *testing.T) {
	for _, rate := range []int64{1, 20, 100} {
		for _, change := range []bool{false, true} {
			a, seed, plan := signingPlan(t, rate, change)
			signed, err := a.Sign(seed, plan)
			if err != nil || ValidateSigned(plan, signed) != nil {
				t.Fatal("Bitcoin signing or witness execution failed", err)
			}
			tx, err := DecodeTransaction(signed.Bytes)
			if err != nil || len(tx.TxIn) != 2 || len(tx.TxOut) != map[bool]int{false: 1, true: 2}[change] || signed.Identity != tx.TxHash().String() || tx.LockTime != 850_000 {
				t.Fatal("signed transaction changed the immutable plan")
			}
			for _, input := range tx.TxIn {
				if input.Sequence != inputSequence || len(input.Witness) != 2 || input.Witness[0][len(input.Witness[0])-1] != byte(txscript.SigHashAll) {
					t.Fatal("Bitcoin signing enabled replacement or an unsafe sighash")
				}
			}
			imported := plan
			imported.Account = model.WithImportedGroup(plan.Account, model.ImportedGroupStart)
			imported.ID = PlanID(imported)
			importedSigned, err := a.Sign(seed, imported)
			if err != nil || !bytes.Equal(importedSigned.Bytes, signed.Bytes) || importedSigned.Identity != signed.Identity {
				t.Fatal("imported namespace changed Bitcoin address or blockchain bytes", err)
			}
			wrongSeed := append([]byte(nil), seed...)
			wrongSeed[0] ^= 1
			if _, err := a.Sign(wrongSeed, plan); err == nil {
				t.Fatal("wrong root signed Bitcoin inputs")
			}
			clear(wrongSeed)
		}
	}
}

func TestBitcoinStrictPlansRejectReauthoredHostileEffects(t *testing.T) {
	a, _, original := signingPlan(t, 5, true)
	for _, mutate := range []func(*model.Plan, *Payload){
		func(p *model.Plan, _ *Payload) { p.Memo = "hidden data" },
		func(p *model.Plan, _ *Payload) { p.Amount = "01" },
		func(p *model.Plan, _ *Payload) { p.MaxFee = "1000001" },
		func(p *model.Plan, _ *Payload) { p.Expires++ },
		func(p *model.Plan, _ *Payload) { p.FeeAsset = "bitcoin-testnet:BTC" },
		func(_ *model.Plan, x *Payload) { x.ChangeAddress = original.Recipient },
		func(_ *model.Plan, x *Payload) { x.Change = Dust - 1 },
		func(_ *model.Plan, x *Payload) { x.FeeRate = MaxFeeRate + 1 },
		func(_ *model.Plan, x *Payload) { x.Height = 500_000_000 },
		func(_ *model.Plan, x *Payload) { x.Version = 2 },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].Value++ },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].TxID = strings.Repeat("a", 64) },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].Vout = 100 },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].Branch = 2 },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].Branch = 1 },
		func(_ *model.Plan, x *Payload) { x.Inputs[1] = x.Inputs[0] },
		func(_ *model.Plan, x *Payload) { x.Inputs[0].PreviousTx += "00" },
	} {
		plan := original
		var payload Payload
		if json.Unmarshal(plan.Payload, &payload) != nil {
			t.Fatal("fixture decode failed")
		}
		mutate(&plan, &payload)
		plan.Payload, _ = json.Marshal(payload)
		plan.Nonce, plan.ID = InputNonce(payload.Inputs), ""
		plan.ID = PlanID(plan)
		if a.ValidatePlan(plan) == nil {
			t.Fatal("reauthored hostile plan passed offline validation")
		}
	}
}

func TestBitcoinSignedBytesRejectWitnessAndOutputChanges(t *testing.T) {
	a, seed, plan := signingPlan(t, 5, true)
	signed, err := a.Sign(seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*wire.MsgTx){
		func(tx *wire.MsgTx) { tx.TxIn[0].Witness[0][5] ^= 1 },
		func(tx *wire.MsgTx) { tx.TxIn[0].Witness[0][len(tx.TxIn[0].Witness[0])-1] = byte(txscript.SigHashNone) },
		func(tx *wire.MsgTx) { tx.TxIn[0].Witness = tx.TxIn[1].Witness },
		func(tx *wire.MsgTx) { tx.TxIn[0].Sequence-- },
		func(tx *wire.MsgTx) { tx.TxOut[1].Value++ },
		func(tx *wire.MsgTx) { tx.TxOut[1].PkScript = tx.TxOut[0].PkScript },
		func(tx *wire.MsgTx) { tx.LockTime++ },
	} {
		tx, _ := DecodeTransaction(signed.Bytes)
		mutate(tx)
		var encoded bytes.Buffer
		_ = tx.Serialize(&encoded)
		changed := model.Signed{Identity: tx.TxHash().String(), Bytes: encoded.Bytes()}
		if ValidateSigned(plan, changed) == nil {
			t.Fatal("altered transaction or witness accepted")
		}
	}
	if _, err := DecodeTransaction(append(append([]byte(nil), signed.Bytes...), 0)); err == nil {
		t.Fatal("trailing transaction bytes accepted")
	}
}

func TestBitcoinIndependentBIP143SignedTransactionOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var oracle struct {
		Vectors []struct {
			WithChange bool   `json:"withChange"`
			Rate       int64  `json:"rate"`
			Fee        int64  `json:"fee"`
			Amount     int64  `json:"amount"`
			Change     int64  `json:"change"`
			TxID       string `json:"txid"`
			Signed     string `json:"signed"`
		} `json:"vectors"`
	}
	if json.Unmarshal(raw, &oracle) != nil || len(oracle.Vectors) != 2 {
		t.Fatal("invalid independent Bitcoin vectors")
	}
	for _, vector := range oracle.Vectors {
		a, seed, plan := signingPlan(t, vector.Rate, vector.WithChange)
		signed, err := a.Sign(seed, plan)
		if err != nil || signed.Identity != vector.TxID || hex.EncodeToString(signed.Bytes) != vector.Signed {
			t.Fatal("Bitcoin signature or transaction differs from independent Node/BIP143 codec", err)
		}
	}
}

func TestBitcoinRawTransactionsRejectInvalidMoneyAndDuplicateOutpoints(t *testing.T) {
	_, _, plan := signingPlan(t, 5, true)
	var payload Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	raw, _ := hex.DecodeString(payload.Inputs[0].PreviousTx)
	for _, mutate := range []func(*wire.MsgTx){
		func(tx *wire.MsgTx) { tx.TxOut[0].Value = -1 },
		func(tx *wire.MsgTx) { tx.TxOut[0].Value = MaxMoney + 1 },
		func(tx *wire.MsgTx) {
			tx.TxOut[0].Value = MaxMoney
			tx.AddTxOut(wire.NewTxOut(1, tx.TxOut[0].PkScript))
		},
		func(tx *wire.MsgTx) { tx.AddTxIn(wire.NewTxIn(&tx.TxIn[0].PreviousOutPoint, nil, nil)) },
	} {
		tx, _ := DecodeTransaction(raw)
		mutate(tx)
		var encoded bytes.Buffer
		_ = tx.Serialize(&encoded)
		if _, err := DecodeTransaction(encoded.Bytes()); err == nil {
			t.Fatal("invalid Bitcoin funding transaction accepted")
		}
	}
}

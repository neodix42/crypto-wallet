package signer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/model"
)

func TestBitcoinLargeFundingMetadataRemainsAccessibleInRecoveryPages(t *testing.T) {
	adapter := bitcoin.New()
	e, ui, _ := newEngine(t, []model.Adapter{adapter})
	createImported(t, e, ui, "mainnet")
	account := e.data.Accounts[0]
	scripts, err := bitcoin.OwnedScripts(account)
	if err != nil {
		t.Fatal(err)
	}
	funding := wire.NewMsgTx(2)
	point := wire.OutPoint{}
	point.Hash[0] = 1
	funding.AddTxIn(wire.NewTxIn(&point, nil, nil))
	funding.AddTxOut(wire.NewTxOut(1_000_000, scripts[0]))
	// Large public funding metadata must fit the same recovery route as an
	// ordinary payment; it must never strand a durable account reservation.
	funding.AddTxOut(wire.NewTxOut(0, append([]byte{txscript.OP_RETURN}, bytes.Repeat([]byte{0}, 80_000)...)))
	var raw bytes.Buffer
	if err := funding.Serialize(&raw); err != nil {
		t.Fatal(err)
	}
	inputs := []bitcoin.Input{{TxID: funding.TxHash().String(), Value: 1_000_000, PreviousTx: hex.EncodeToString(raw.Bytes())}}
	fee, err := bitcoin.EstimateFee(account, account.Address, inputs, true, 3)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := bitcoin.OwnedAddresses(account)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := bitcoin.NewPlan(account, account.Address, 10_000, bitcoin.Payload{Inputs: inputs, FeeRate: 3, Change: 990_000 - fee, ChangeAddress: addresses[1], Height: 100, Prepared: time.Now().Unix()})
	if err != nil || len(plan.Payload) < 150_000 {
		t.Fatal("large bounded Bitcoin plan could not be constructed", err)
	}
	if err := e.Prepare(plan); err != nil {
		t.Fatal(err)
	}
	page, err := e.JournalPage(account.ID, plan.Asset, "")
	encoded, encodeErr := json.Marshal(page)
	if err != nil || encodeErr != nil || !page.Complete || len(page.Operations) != 1 || page.Operations[0].Plan.ID != plan.ID || len(encoded) > PublicPageBytes {
		t.Fatal("large Bitcoin funding proof orphaned its original recovery record", err, encodeErr)
	}
}

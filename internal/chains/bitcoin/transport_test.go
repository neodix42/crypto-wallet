package bitcoin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/model"
)

type esploraFixture struct {
	a               *Adapter
	account         model.Account
	recipient       model.Account
	seed            []byte
	funding         *wire.MsgTx
	fundingRaw      string
	value           int64
	tip             uint32
	confirmedHeight uint32
	genesis         string
	feeRate         string
	wrongValue      bool
	spent           bool
	signed          *model.Signed
	posts           int
	historyRows     int
	wrongAck        bool
	historyIDs      []string
	historyRaw      map[string]string
	utxoBody        string
}

func fixtureHash(height uint32) string { return fmt.Sprintf("%064x", height) }

func newEsploraFixture(t *testing.T) *esploraFixture {
	t.Helper()
	f := &esploraFixture{seed: bytes.Repeat([]byte{1}, 64), value: 100000, tip: 200, confirmedHeight: 100, feeRate: "2.1", historyRows: 1}
	base := New()
	var err error
	f.account, err = base.Derive(f.seed, 0, "bitcoin-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.recipient, err = base.Derive(f.seed, 1, "bitcoin-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	params, _ := networkParams(f.account.Network)
	f.genesis = params.GenesisHash.String()
	address, err := btcutil.DecodeAddress(f.account.Address, params)
	if err != nil {
		t.Fatal(err)
	}
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		t.Fatal(err)
	}
	f.funding = wire.NewMsgTx(2)
	f.funding.AddTxIn(&wire.TxIn{PreviousOutPoint: wire.OutPoint{Index: ^uint32(0)}, SignatureScript: []byte{1, 1}, Sequence: ^uint32(0)})
	f.funding.AddTxOut(wire.NewTxOut(f.value, script))
	var serialized bytes.Buffer
	if err = f.funding.Serialize(&serialized); err != nil {
		t.Fatal(err)
	}
	f.fundingRaw = hex.EncodeToString(serialized.Bytes())
	server := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(server.Close)
	f.a, err = NewWithEndpoints(map[string]string{f.account.Network: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *esploraFixture) status() map[string]any {
	return map[string]any{"confirmed": true, "block_height": f.confirmedHeight, "block_hash": fixtureHash(f.confirmedHeight), "block_time": time.Now().Add(-time.Hour).Unix()}
}

func (f *esploraFixture) serve(w http.ResponseWriter, r *http.Request) {
	fundingID := f.funding.TxHash().String()
	write := func(value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
	for id, raw := range f.historyRaw {
		if r.URL.Path == "/tx/"+id+"/hex" {
			_, _ = io.WriteString(w, raw)
			return
		}
		if r.URL.Path == "/tx/"+id+"/status" {
			write(f.status())
			return
		}
	}
	switch {
	case r.URL.Path == "/block-height/0":
		_, _ = io.WriteString(w, f.genesis)
	case r.URL.Path == "/blocks/tip/height":
		_, _ = io.WriteString(w, strconv.FormatUint(uint64(f.tip), 10))
	case strings.HasPrefix(r.URL.Path, "/block-height/"):
		height, _ := strconv.ParseUint(strings.TrimPrefix(r.URL.Path, "/block-height/"), 10, 32)
		_, _ = io.WriteString(w, fixtureHash(uint32(height)))
	case r.URL.Path == "/fee-estimates":
		_, _ = io.WriteString(w, `{"6":`+f.feeRate+`}`)
	case r.URL.Path == "/address/"+f.account.Address+"/utxo":
		if f.utxoBody != "" {
			_, _ = io.WriteString(w, f.utxoBody)
			return
		}
		value := f.value
		if f.wrongValue {
			value++
		}
		write([]any{map[string]any{"txid": fundingID, "vout": 0, "value": value, "status": f.status()}})
	case strings.HasPrefix(r.URL.Path, "/address/") && strings.HasSuffix(r.URL.Path, "/utxo"):
		write([]any{})
	case r.URL.Path == "/tx/"+fundingID+"/hex":
		_, _ = io.WriteString(w, f.fundingRaw)
	case r.URL.Path == "/tx/"+fundingID+"/status":
		write(f.status())
	case r.URL.Path == "/tx/"+fundingID+"/outspend/0":
		write(map[string]any{"spent": f.spent})
	case r.Method == http.MethodPost && r.URL.Path == "/tx":
		f.posts++
		body, _ := io.ReadAll(r.Body)
		raw, err := hex.DecodeString(string(body))
		if err != nil {
			http.Error(w, "invalid", 400)
			return
		}
		tx, err := DecodeTransaction(raw)
		if err != nil {
			http.Error(w, "invalid", 400)
			return
		}
		f.signed = &model.Signed{Identity: tx.TxHash().String(), Bytes: raw}
		if f.wrongAck {
			_, _ = io.WriteString(w, strings.Repeat("0", 64))
			return
		}
		_, _ = io.WriteString(w, f.signed.Identity)
	case f.signed != nil && r.URL.Path == "/tx/"+f.signed.Identity+"/hex":
		_, _ = io.WriteString(w, hex.EncodeToString(f.signed.Bytes))
	case f.signed != nil && r.URL.Path == "/tx/"+f.signed.Identity+"/status":
		write(f.status())
	case r.URL.Path == "/address/"+f.account.Address+"/txs/chain":
		rows := []any{}
		if f.historyIDs != nil {
			for _, id := range f.historyIDs {
				rows = append(rows, map[string]any{"txid": id})
			}
			write(rows)
			return
		}
		for i := 0; i < f.historyRows; i++ {
			rows = append(rows, map[string]any{"txid": fundingID, "fee": 999999, "vout": []any{map[string]any{"value": 999999999}}})
		}
		write(rows)
	case strings.HasPrefix(r.URL.Path, "/address/") && (strings.Contains(r.URL.Path, "/txs/chain") || strings.HasSuffix(r.URL.Path, "/txs/mempool")):
		write([]any{})
	default:
		http.NotFound(w, r)
	}
}

func (f *esploraFixture) transfer(amount string) model.Transfer {
	return model.Transfer{AccountID: f.account.ID, Asset: asset(f.account.Network), Recipient: f.recipient.Address, Amount: amount}
}

func TestEsploraBalancePrepareBroadcastAndOriginalReconciliation(t *testing.T) {
	f := newEsploraFixture(t)
	balances, err := f.a.Balance(context.Background(), f.account)
	if err != nil || len(balances) != 1 || balances[0].Atomic != "100000" || balances[0].State != "known" {
		t.Fatal("checked Bitcoin balance unavailable", err, balances)
	}
	plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("10000"))
	if err != nil {
		t.Fatal(err)
	}
	var payload Payload
	if json.Unmarshal(plan.Payload, &payload) != nil || payload.FeeRate != 3 || payload.Change <= 0 || len(payload.Inputs) != 1 {
		t.Fatal("invalid exact fee/change plan")
	}
	signed, err := f.a.Sign(f.seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := f.a.Submit(context.Background(), plan, signed)
	if err != nil || receipt.State != "SUBMITTED" || f.posts != 1 {
		t.Fatal("original broadcast failed", err, receipt)
	}
	f.confirmedHeight = 199
	receipt, err = f.a.Reconcile(context.Background(), plan, signed)
	if err != nil || receipt.State != "SUBMITTED" {
		t.Fatal("early confirmation misreported", err, receipt)
	}
	f.confirmedHeight = 190
	receipt, err = f.a.Reconcile(context.Background(), plan, signed)
	if err != nil || receipt.State != "CONFIRMED" || receipt.Identity != signed.Identity || f.posts != 1 {
		t.Fatal("original reconciliation resent or replaced transaction", err, receipt)
	}
}

func TestEsploraFailsClosedForWrongNetworkUTXOStateAndFees(t *testing.T) {
	for _, mode := range []string{"network", "amount", "coinbase", "fee", "spent", "ack"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			switch mode {
			case "network":
				f.genesis = strings.Repeat("0", 64)
			case "amount":
				f.wrongValue = true
			case "coinbase":
				f.confirmedHeight = 199
			case "fee":
				f.feeRate = "1001"
			}
			plan, err := f.a.Prepare(context.Background(), f.account, f.transfer("10000"))
			if mode != "spent" && mode != "ack" {
				if err == nil {
					t.Fatal("hostile/unspendable observation prepared a payment")
				}
				if f.posts != 0 {
					t.Fatal("read-only prepare broadcast")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			signed, err := f.a.Sign(f.seed, plan)
			if err != nil {
				t.Fatal(err)
			}
			f.spent = mode == "spent"
			f.wrongAck = mode == "ack"
			receipt, err := f.a.Submit(context.Background(), plan, signed)
			if err == nil || receipt.State != "UNKNOWN" {
				t.Fatal("uncertain submit granted successful state")
			}
			if mode == "spent" && f.posts != 0 {
				t.Fatal("spent input was broadcast")
			}
		})
	}
}

func TestEsploraHistoryUsesRawTransactionsNotCandidateAmounts(t *testing.T) {
	f := newEsploraFixture(t)
	page, err := f.a.HistoryPage(context.Background(), f.account, "")
	if err != nil || !page.Complete || len(page.Entries) != 1 || len(page.Entries[0].Transfers) != 1 {
		t.Fatal("owned Bitcoin history missing", err, page)
	}
	effect := page.Entries[0].Transfers[0]
	if effect.Atomic != "100000" || effect.Destination != f.account.Address || effect.Source != "" || effect.Comment != "" {
		t.Fatal("candidate metadata overrode raw transaction effects", effect)
	}
	f.historyRows = 2
	if _, err = f.a.HistoryPage(context.Background(), f.account, ""); err == nil {
		t.Fatal("duplicate candidate identities accepted")
	}
}

func TestEsploraHighFeeNoChangePlanPreservesExactBudget(t *testing.T) {
	f := newEsploraFixture(t)
	f.feeRate = "20"
	probe, err := f.a.Prepare(context.Background(), f.account, f.transfer("546"))
	if err != nil {
		t.Fatal(err)
	}
	fee, err := strconv.ParseInt(probe.MaxFee, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.a.Prepare(context.Background(), f.account, f.transfer(strconv.FormatInt(f.value-fee, 10)))
	if err != nil {
		t.Fatal("no-change maximum failed at high sat/vbyte rate", err)
	}
	if plan.MaxFee != probe.MaxFee {
		t.Fatal("maximum changed exact fee")
	}
	if _, err = f.a.Sign(f.seed, plan); err != nil {
		t.Fatal("exact no-change maximum could not be signed", err)
	}
}

func TestEsploraHistoryContinuationIsBoundedAndAccountScoped(t *testing.T) {
	f := newEsploraFixture(t)
	f.historyIDs = []string{}
	f.historyRaw = map[string]string{}
	for i := 0; i < historyPageSize; i++ {
		tx := f.funding.Copy()
		tx.TxIn[0].SignatureScript = []byte{1, byte(i + 2)}
		var raw bytes.Buffer
		if err := tx.Serialize(&raw); err != nil {
			t.Fatal(err)
		}
		id := tx.TxHash().String()
		f.historyIDs = append(f.historyIDs, id)
		f.historyRaw[id] = hex.EncodeToString(raw.Bytes())
	}
	page, err := f.a.HistoryPage(context.Background(), f.account, "")
	if err != nil || page.Complete || page.NextCursor == "" || len(page.Entries) != historyPageSize {
		t.Fatal("full indexed page lost continuation", err, page)
	}
	if _, err = f.a.HistoryPage(context.Background(), f.recipient, page.NextCursor); err == nil {
		t.Fatal("history continuation escaped account scope")
	}
	next, err := f.a.HistoryPage(context.Background(), f.account, page.NextCursor)
	if err != nil || !next.Complete || next.NextCursor != "" || len(next.Entries) != 0 {
		t.Fatal("older continuation did not complete", err, next)
	}
}

func TestEsploraRejectsDuplicateJSONAndNeverFollowsRedirects(t *testing.T) {
	f := newEsploraFixture(t)
	f.utxoBody = `[{"txid":"` + f.funding.TxHash().String() + `","vout":0,"vout":0,"value":100000,"status":{"confirmed":true}}]`
	if _, err := f.a.Balance(context.Background(), f.account); err == nil {
		t.Fatal("duplicate UTXO JSON accepted")
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Location", "/redirect-target")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	if err := f.a.SetEndpoint(f.account.Network, server.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Balance(context.Background(), f.account); err == nil || requests != 1 {
		t.Fatal("provider redirect followed or accepted", err, requests)
	}
}

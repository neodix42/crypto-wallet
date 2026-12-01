package ton

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

// These malformed TEP-74 bodies are independently encoded as bounded cells.
// They must not produce even a partial owner-notification identity. Ordinary
// transfer histories and the separate full graph checks remain unaffected.
func TestIncomingNotificationRejectsTruncatedCanonicalBodies(t *testing.T) {
	graph := jettonReceiptFixture(t)
	body := graph.recipient.IO.In.AsInternal().Body
	credit, matched, err := parseJettonCredit(body)
	if err != nil || !matched {
		t.Fatal("canonical fixture credit", err)
	}
	amount, _ := new(big.Int).SetString(credit.Amount, 10)
	prefix := func() *cell.Builder {
		return cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(credit.Query, 64)
	}
	for _, tc := range []struct {
		name          string
		body          *cell.Cell
		invalidAmount bool
	}{
		{"missing-opcode", cell.BeginCell().EndCell(), false},
		{"truncated-query", cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(0, 16).EndCell(), false},
		{"missing-amount", prefix().EndCell(), false},
		{"oversized-amount-prefix", prefix().MustStoreUInt(15, 4).EndCell(), false},
		{"missing-source-owner", prefix().MustStoreBigCoins(amount).EndCell(), false},
		{"missing-response-owner", prefix().MustStoreBigCoins(amount).MustStoreAddr(credit.From).EndCell(), false},
		{"missing-forward-budget", prefix().MustStoreBigCoins(amount).MustStoreAddr(credit.From).MustStoreAddr(credit.Response).EndCell(), false},
		{"corrupted-parsed-amount", body, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := credit
			if tc.invalidAmount {
				candidate.Amount = "not-an-atomic-integer"
			}
			if notification, err := incomingNotificationBody(tc.body, candidate); err == nil || notification != nil {
				t.Fatal("truncated/corrupt token credit produced a notification", err)
			}
		})
	}
	notification, err := incomingNotificationBody(body, credit)
	if err != nil || !sameCell(notification, outgoing(t, graph.recipient).Body) {
		t.Fatal("canonical complete credit did not retain exact query/amount/owner/payload", err)
	}
	if graph.rpc.send != 0 {
		t.Fatal("notification parsing submitted a transaction")
	}
}

func TestIncomingJettonCommandRejectsEveryTruncatedAddressAndPayloadBoundary(t *testing.T) {
	graph := jettonReceiptFixture(t)
	command := outgoing(t, graph.owner)
	owner, _ := parseAddress(graph.p.Account.Network, graph.p.Account.Address)
	destination, _ := parseAddress(graph.p.Account.Network, graph.p.Recipient)
	wallet, _ := parseAddress(graph.p.Account.Network, graph.sourceWallet)
	credit, matched, err := parseJettonCredit(graph.recipient.IO.In.AsInternal().Body)
	if err != nil || !matched {
		t.Fatal(err)
	}
	amount, _ := new(big.Int).SetString(credit.Amount, 10)
	prefix := func() *cell.Builder {
		return cell.BeginCell().MustStoreUInt(0x0f8a7ea5, 32).MustStoreUInt(credit.Query, 64)
	}
	for _, tc := range []struct {
		name string
		body *cell.Cell
	}{
		{"missing-opcode", cell.BeginCell().EndCell()},
		{"wrong-opcode", cell.BeginCell().MustStoreUInt(0x178d4519, 32).EndCell()},
		{"missing-query", cell.BeginCell().MustStoreUInt(0x0f8a7ea5, 32).EndCell()},
		{"missing-amount", prefix().EndCell()},
		{"zero-amount", prefix().MustStoreCoins(0).EndCell()},
		{"missing-destination", prefix().MustStoreBigCoins(amount).EndCell()},
		{"missing-response", prefix().MustStoreBigCoins(amount).MustStoreAddr(destination).EndCell()},
		{"missing-custom-flag", prefix().MustStoreBigCoins(amount).MustStoreAddr(destination).MustStoreAddr(owner).EndCell()},
		{"custom-flag-without-reference", prefix().MustStoreBigCoins(amount).MustStoreAddr(destination).MustStoreAddr(owner).MustStoreBoolBit(true).EndCell()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := *command
			m.Body = tc.body
			encoded, err := tlb.ToCell(&m)
			if err != nil {
				t.Fatal("bounded outer message serialization", err)
			}
			slice, err := encoded.BeginParse()
			if err != nil {
				t.Fatal(err)
			}
			var decoded tlb.Message
			if err := decoded.LoadFromCell(slice); err != nil {
				t.Fatal("outer message decode", err)
			}
			if incomingJettonCommand(&decoded, owner, destination, wallet, graph.recipient.IO.In.AsInternal().Body) {
				t.Fatal("truncated request became exact source/recipient transfer proof")
			}
		})
	}
	// Optional custom data is not the forwarded payload. Retain the exact
	// standard forward body while independently consuming that optional cell.
	comment := cell.BeginCell().MustStoreUInt(0, 32).MustStoreSlice([]byte(graph.p.Memo), uint(len(graph.p.Memo)*8)).EndCell()
	m := *command
	m.Body = prefix().MustStoreBigCoins(amount).MustStoreAddr(destination).MustStoreAddr(owner).MustStoreBoolBit(true).MustStoreRef(cell.BeginCell().MustStoreUInt(7, 3).EndCell()).MustStoreCoins(1).MustStoreBoolBit(true).MustStoreRef(comment).EndCell()
	if !incomingJettonCommand(&tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: &m}, owner, destination, wallet, graph.recipient.IO.In.AsInternal().Body) {
		t.Fatal("well-formed optional custom cell displaced the actual forwarded credit payload")
	}
	for _, message := range []*tlb.Message{nil, {MsgType: tlb.MsgTypeExternalIn, Msg: graph.owner.IO.In.AsExternalIn()}} {
		if incomingJettonCommand(message, owner, destination, wallet, graph.recipient.IO.In.AsInternal().Body) {
			t.Fatal("noninternal message became canonical jetton transfer proof")
		}
	}
}

func TestIncomingProducerRejectsMalformedBOCOutputsBeforeConfirmingCredit(t *testing.T) {
	for _, mode := range []string{"invalid-source-boc", "wrong-output-count", "missing-output-ref", "source-no-action-phase", "source-hash-wrong-output-count"} {
		t.Run(mode, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			switch mode {
			case "wrong-output-count", "source-hash-wrong-output-count":
				graph.source.OutMsgCount = 2
			case "missing-output-ref":
				setOutValue(t, graph.source, cell.BeginCell().MustStoreUInt(0, 1).EndCell())
			case "source-no-action-phase":
				ordinary(t, graph.source, func(d *tlb.TransactionDescriptionOrdinary) { d.ActionPhase = nil })
			}
			graph.store(t)
			if mode == "invalid-source-boc" {
				graph.rpc.transactions[graph.sourceWallet] = []map[string]string{{"data": "malformed-boc"}}
			}
			hash := jettonDepositTransactionHash(t, graph.recipient)
			if mode == "source-hash-wrong-output-count" {
				hash = jettonDepositTransactionHash(t, graph.source)
			}
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash)
			if r.State == "CONFIRMED" || graph.rpc.send != 0 {
				t.Fatal("malformed or incomplete producer graph established owned credit", r, err)
			}
			if mode != "source-no-action-phase" && err == nil {
				t.Fatal("malformed archival producer was silently accepted", r)
			}
		})
	}
}

func TestIncomingMessageLookupsRejectInvalidInputBudgetAndCancelledReads(t *testing.T) {
	graph := jettonReceiptFixture(t)
	badMessage := &tlb.Message{}
	if tx, err := graph.a.incomingProducer(context.Background(), graph.p.Account.Network, graph.sourceWallet, badMessage); err == nil || tx != nil {
		t.Fatal("invalid message obtained a source producer", tx, err)
	}
	if matched, err := incomingExactOutput(graph.source, badMessage); err == nil || matched {
		t.Fatal("invalid message became an exact outgoing edge", err)
	}
	search := newIncomingSourceSearch(context.Background(), graph.a, graph.p.Account.Network)
	if tx, err := search.messageReceiver(graph.sourceWallet, badMessage); err == nil || tx != nil {
		t.Fatal("invalid message obtained a receiver", tx, err)
	}
	for _, method := range []string{"receiver", "producer"} {
		search := newIncomingSourceSearch(context.Background(), graph.a, graph.p.Account.Network)
		for i := 0; i < incomingSourceAccounts; i++ {
			search.sources[fmt.Sprintf("bounded-other-account-%d", i)] = true
		}
		var err error
		if method == "receiver" {
			_, err = search.messageReceiver(graph.sourceWallet, graph.source.IO.In)
		} else {
			_, err = search.messageProducer(graph.p.Account.Address, graph.source.IO.In)
		}
		if !errors.Is(err, errIncomingSourceBudget) || search.reads != 0 {
			t.Fatal("message graph lookup bypassed the shared unique-source bound", method, err, search.reads)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	search = newIncomingSourceSearch(ctx, graph.a, graph.p.Account.Network)
	if tx, err := search.messageProducer(graph.p.Account.Address, graph.source.IO.In); !errors.Is(err, context.Canceled) || tx != nil || search.reads != 0 {
		t.Fatal("cancelled graph observation issued an archival read", tx, err, search.reads)
	}
	graph.rpc.fail = "getTransactions"
	search = newIncomingSourceSearch(context.Background(), graph.a, graph.p.Account.Network)
	if tx, err := search.messageReceiver(graph.sourceWallet, graph.source.IO.In); err == nil || tx != nil || search.reads != 1 {
		t.Fatal("unavailable archive produced a message receiver or retried", tx, err, search.reads)
	}
	if graph.rpc.send != 0 {
		t.Fatal("message lookup failure submitted a payment")
	}
}

func TestIncomingExactMessageSearchSkipsUnrelatedUnsupportedEarlierTransactions(t *testing.T) {
	for _, mode := range []string{"source-token-noninternal-prelude", "source-owner-no-action-prelude", "source-owner-failed"} {
		t.Run(mode, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			graph.store(t)
			hash := jettonDepositTransactionHash(t, graph.owner)
			if mode == "source-token-noninternal-prelude" {
				newer := cloneHistory(t, graph.source)
				newer.LT, newer.PrevTxLT = graph.source.LT+1, graph.source.LT
				newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, graph.source))
				newer.IO.In = graph.owner.IO.In
				newer.IO.Out = nil
				newer.OutMsgCount = 0
				graph.rpc.transactions[graph.sourceWallet] = []map[string]string{{"data": txBOC(t, newer)}, {"data": txBOC(t, graph.source)}}
			} else {
				hash = jettonDepositTransactionHash(t, graph.source)
				owner, _ := parseAddress(graph.p.Account.Network, graph.p.Account.Address)
				if mode == "source-owner-failed" {
					ordinary(t, graph.owner, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
					graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, graph.owner)}}
				} else {
					newer := cloneHistory(t, graph.owner)
					newer.LT, newer.PrevTxLT = graph.owner.LT+1, graph.owner.LT
					newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, graph.owner))
					newer.IO.Out = nil
					newer.OutMsgCount = 0
					ordinary(t, newer, func(d *tlb.TransactionDescriptionOrdinary) { d.ActionPhase = nil })
					graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, newer)}, {"data": txBOC(t, graph.owner)}}
				}
			}
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash)
			if mode == "source-owner-failed" {
				if r.State == "CONFIRMED" {
					t.Fatal("failed original source owner became transfer proof", r, err)
				}
			} else if err != nil || r.State != "CONFIRMED" || r.Identity != hash {
				t.Fatal("unrelated unsupported transaction hid the exact successful producer graph", r, err)
			}
			if graph.rpc.send != 0 {
				t.Fatal("archival graph search submitted a payment")
			}
		})
	}
}

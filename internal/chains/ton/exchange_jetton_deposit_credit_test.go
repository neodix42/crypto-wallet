package ton

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
)

// This fourth execution is independent from the destination jetton wallet's
// token-credit transaction. A deposit index can reference this owner notification
// transaction; equal amounts or notification bodies do not prove its linkage.
func jettonDepositNotificationFixture(t *testing.T, graph *jettonReceiptGraph) *tlb.Transaction {
	t.Helper()
	owner, err := parseAddress(graph.p.Account.Network, graph.p.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	transaction := cloneHistory(t, graph.recipient)
	transaction.AccountAddr = owner.Data()
	transaction.LT, transaction.PrevTxLT, transaction.PrevTxHash = 400, 0, make([]byte, 32)
	transaction.IO.In = &tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: outgoing(t, graph.recipient)}
	transaction.IO.Out, transaction.OutMsgCount = nil, 0
	return transaction
}

func jettonDepositTransactionHash(t *testing.T, transaction *tlb.Transaction) string {
	t.Helper()
	encoded, err := tlb.ToCell(transaction)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(encoded.Hash())
}

func TestUSDTDepositReceiptExposesOnlyExactLinkedTokenAndOwnerTransactions(t *testing.T) {
	for _, scenario := range []string{"exact-four-legs", "owner-notification-missing", "wrong-notification-body", "wrong-notification-source", "wrong-notification-destination", "wrong-owner-account", "owner-execution-failed", "owner-execution-unknown"} {
		t.Run(scenario, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			notification := jettonDepositNotificationFixture(t, graph)
			message := notification.IO.In.AsInternal()
			switch scenario {
			case "wrong-notification-body":
				// Retain the TEP-74 opcode but alter the query/amount/sender data.
				message.Body = cell.BeginCell().MustStoreUInt(0x7362d09c, 32).MustStoreUInt(0, 64).MustStoreCoins(1).EndCell()
			case "wrong-notification-source":
				message.SrcAddr, _ = parseAddress(graph.p.Account.Network, graph.sourceWallet)
			case "wrong-notification-destination":
				message.DstAddr, _ = parseAddress(graph.p.Account.Network, graph.p.Account.Address)
			case "wrong-owner-account":
				owner, _ := parseAddress(graph.p.Account.Network, graph.p.Account.Address)
				notification.AccountAddr = owner.Data()
			case "owner-execution-failed":
				ordinary(t, notification, func(description *tlb.TransactionDescriptionOrdinary) { description.Aborted = true })
			case "owner-execution-unknown":
				notification.Description = tlb.TransactionDescriptionStorage{StoragePhase: tlb.StoragePhase{StatusChange: tlb.AccStatusChange{Type: tlb.AccStatusChangeUnchanged}}}
			}
			graph.store(t)
			owner, _ := parseAddress(graph.p.Account.Network, graph.p.Recipient)
			if scenario != "owner-notification-missing" {
				graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, notification)}}
			}
			receipt, err := graph.a.Reconcile(context.Background(), graph.p, graph.s)
			if err != nil || receipt.State != "CONFIRMED" || receipt.Identity != graph.s.Identity || graph.rpc.send != 0 {
				t.Fatalf("optional notification lookup changed exact token delivery or resent: %+v, %v", receipt, err)
			}
			if receipt.SourceTransaction != jettonDepositTransactionHash(t, graph.owner) || receipt.SourceTokenTransaction != jettonDepositTransactionHash(t, graph.source) || receipt.Block != jettonDepositTransactionHash(t, graph.recipient) {
				t.Fatal("verified sender-owner/source-token/recipient-token transaction legs were lost", receipt)
			}
			if scenario == "exact-four-legs" {
				if receipt.NotificationTransaction != jettonDepositTransactionHash(t, notification) {
					t.Fatal("exact linked destination owner transaction was not exposed for deposit attribution", receipt)
				}
			} else if receipt.NotificationTransaction != "" {
				t.Fatal("unverified owner notification was admitted as deposit transaction evidence", receipt)
			}
			// Message hashes identify edges of the graph, never account
			// transactions. No edge may become a Bybit transaction candidate.
			identities := []string{receipt.SourceTransaction, receipt.SourceTokenTransaction, receipt.Block, receipt.NotificationTransaction}
			seen := map[string]bool{}
			for _, identity := range identities {
				if identity == "" {
					continue
				}
				if len(identity) != 64 || seen[identity] || identity == graph.s.Identity || strings.ToLower(identity) != identity {
					t.Fatal("transaction candidates were ambiguous or replaced by the external-message hash", identities)
				}
				seen[identity] = true
			}
			for _, transaction := range []*tlb.Transaction{graph.owner, graph.source, graph.recipient, notification} {
				edge, err := transaction.IO.In.ToCell()
				if err != nil || seen[hex.EncodeToString(edge.Hash())] {
					t.Fatal("a transfer message hash became transaction evidence", err)
				}
			}
		})
	}
}

func TestUSDTDepositOptionalNotificationLookupRetainsArchivalPageBound(t *testing.T) {
	graph := jettonReceiptFixture(t)
	notification := jettonDepositNotificationFixture(t, graph)
	chain := []*tlb.Transaction{notification}
	// The exact notification is older than 32 one-transaction pages. Every
	// intervening account transaction has a valid previous hash link, but a
	// distinct inbound message, so only the bounded search policy may stop it.
	for index := 0; index < 32; index++ {
		previous := chain[len(chain)-1]
		newer := cloneHistory(t, notification)
		newer.LT, newer.PrevTxLT = previous.LT+1, previous.LT
		newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, previous))
		newer.IO.In.AsInternal().Body = cell.BeginCell().MustStoreUInt(0x7362d09c, 32).MustStoreUInt(uint64(index+1), 64).EndCell()
		chain = append(chain, newer)
	}
	rows := make([]map[string]string, 0, len(chain))
	for index := len(chain) - 1; index >= 0; index-- {
		rows = append(rows, map[string]string{"data": txBOC(t, chain[index])})
	}
	graph.store(t)
	owner, _ := parseAddress(graph.p.Account.Network, graph.p.Recipient)
	graph.rpc.perPage = 1
	graph.rpc.transactions[owner.StringRaw()] = rows
	receipt, err := graph.a.Reconcile(context.Background(), graph.p, graph.s)
	if err != nil || receipt.State != "CONFIRMED" || receipt.SourceTokenTransaction != jettonDepositTransactionHash(t, graph.source) || receipt.NotificationTransaction != "" || graph.rpc.send != 0 {
		t.Fatal("optional owner lookup escaped its archival budget or invalidated token delivery", receipt, err)
	}
	// A new read can observe a newly available exact head without changing or
	// submitting any payment. This is an observation, not a retry of the send.
	graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, notification)}}
	receipt, err = graph.a.Reconcile(context.Background(), graph.p, graph.s)
	if err != nil || receipt.NotificationTransaction != jettonDepositTransactionHash(t, notification) || graph.rpc.send != 0 {
		t.Fatal("later exact notification observation lost the original transaction identity", receipt, err)
	}
}

func TestUSDTDepositNotificationCreditOnlyExecutionKeepsTokenProofMandatory(t *testing.T) {
	for _, scenario := range []string{"no-state-credit", "no-gas-credit", "aborted-skip-credit", "aborted-without-credit", "no-credit-phase", "zero-credit", "excess-credit", "extra-currency-credit", "bad-state", "suspended", "destroyed", "action-phase", "bounce-phase", "outgoing-message", "unreported-output-dictionary", "bounce-requested", "unexpected-state-init", "skipped-source-token", "skipped-recipient-token"} {
		t.Run(scenario, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			notification := jettonDepositNotificationFixture(t, graph)
			notification.OrigStatus, notification.EndStatus = tlb.AccountStatusUninit, tlb.AccountStatusUninit
			notification.Description = tlb.TransactionDescriptionOrdinary{
				CreditFirst:  true,
				CreditPhase:  &tlb.CreditPhase{Credit: tlb.CurrencyCollection{Coins: tlb.FromNanoTONU(1)}},
				ComputePhase: tlb.ComputePhase{Phase: tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonNoState}}},
			}
			ordinary(t, notification, func(description *tlb.TransactionDescriptionOrdinary) {
				switch scenario {
				case "no-gas-credit":
					description.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonNoGas}}
				case "no-credit-phase":
					description.CreditPhase = nil
				case "zero-credit":
					description.CreditPhase.Credit.Coins = tlb.FromNanoTONU(0)
				case "excess-credit":
					description.CreditPhase.Credit.Coins = tlb.FromNanoTONU(2)
				case "extra-currency-credit":
					description.CreditPhase.Credit.ExtraCurrencies = cell.NewDict(32)
					if err := description.CreditPhase.Credit.ExtraCurrencies.SetIntKey(big.NewInt(1), cell.BeginCell().MustStoreUInt(0, 5).EndCell()); err != nil {
						t.Fatal(err)
					}
				case "bad-state":
					description.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonBadState}}
				case "suspended":
					description.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonSuspended}}
				case "aborted-skip-credit", "aborted-without-credit":
					description.Aborted = true
					if scenario == "aborted-without-credit" {
						description.CreditPhase = nil
					}
				case "destroyed":
					description.Destroyed = true
				case "action-phase":
					description.ActionPhase = graph.recipient.Description.(tlb.TransactionDescriptionOrdinary).ActionPhase
				case "bounce-phase":
					description.BouncePhase = &tlb.BouncePhase{Phase: tlb.BouncePhaseNegFunds{}}
				}
			})
			switch scenario {
			case "outgoing-message", "unreported-output-dictionary":
				setOutgoing(t, notification, outgoing(t, graph.recipient))
				if scenario == "outgoing-message" {
					notification.OutMsgCount = 1
				}
			case "bounce-requested", "unexpected-state-init":
				message := outgoing(t, graph.recipient)
				if scenario == "bounce-requested" {
					message.Bounce = true
				} else {
					message.StateInit = graph.owner.IO.In.AsExternalIn().StateInit
					if message.StateInit == nil {
						t.Fatal("fixture must have a recorded StateInit for the hostile notification")
					}
				}
				setOutgoing(t, graph.recipient, message)
				notification.IO.In = &tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: message}
			case "skipped-source-token", "skipped-recipient-token":
				transaction := graph.source
				if scenario == "skipped-recipient-token" {
					transaction = graph.recipient
				}
				ordinary(t, transaction, func(description *tlb.TransactionDescriptionOrdinary) {
					description.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonNoGas}}
				})
			}
			graph.store(t)
			owner, _ := parseAddress(graph.p.Account.Network, graph.p.Recipient)
			graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, notification)}}
			receipt, err := graph.a.Reconcile(context.Background(), graph.p, graph.s)
			if err != nil || graph.rpc.send != 0 {
				t.Fatal("credit-only reconciliation returned an error or submitted a payment", receipt, err)
			}
			if scenario == "skipped-source-token" || scenario == "skipped-recipient-token" {
				if receipt.State != "UNKNOWN" || receipt.SourceTokenTransaction != "" || receipt.NotificationTransaction != "" {
					t.Fatal("owner native credit substituted for mandatory successful token executions", receipt)
				}
				return
			}
			if receipt.State != "CONFIRMED" || receipt.SourceTokenTransaction != jettonDepositTransactionHash(t, graph.source) {
				t.Fatal("optional owner execution changed verified token delivery", receipt)
			}
			if scenario == "no-state-credit" || scenario == "no-gas-credit" || scenario == "aborted-skip-credit" {
				if receipt.NotificationTransaction != jettonDepositTransactionHash(t, notification) {
					t.Fatal("exact linked one-nano owner credit was lost because no VM execution was needed", receipt)
				}
			} else if receipt.NotificationTransaction != "" {
				t.Fatal("invalid credit-only execution supplied a deposit transaction candidate", receipt)
			}
		})
	}
}

func TestUSDTDepositNotificationFromIndependentTVM(t *testing.T) {
	if os.Getenv("WALLET_TON_EMULATOR") != "1" {
		t.Skip("NOT_RUN: WALLET_TON_EMULATOR=1 with pinned SDK/TVM dependencies required")
	}
	adapter, seed, transfer, account, rpc := jettonFixture(t, ProfileSubwallet42)
	plan, err := adapter.Prepare(context.Background(), account, transfer)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := adapter.Sign(seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := payload(plan)
	metadata, _, _ := descriptor(account)
	artifacts, _ := filepath.Abs("testdata/usdt-contracts.json")
	request, err := json.Marshal(map[string]any{"artifacts": artifacts, "address": account.Address, "index": account.Index, "subwallet": metadata.Subwallet, "expires": plan.Expires, "boc": base64.StdEncoding.EncodeToString(signed.Bytes), "master": USDTMaster, "walletLibrary": usdtWalletLibraryBOC, "recipient": transfer.Recipient, "sourceJetton": x.Jetton.Wallet, "recipientJetton": x.Jetton.RecipientWallet, "amount": plan.Amount, "memo": plan.Memo, "queryId": x.Jetton.QueryID})
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	input, output := filepath.Join(directory, "request.json"), filepath.Join(directory, "report.json")
	if err := os.WriteFile(input, request, 0600); err != nil {
		t.Fatal(err)
	}
	log, err := exec.Command("node", "../../../tests/oracles/ton/jetton.cjs", input, output).CombinedOutput()
	if err != nil {
		t.Fatalf("independent TVM owner notification: %v\n%s", err, log)
	}
	var report struct {
		Status       string
		States       map[string]accountState
		Transactions map[string][]map[string]string
	}
	raw, err := os.ReadFile(output)
	if err != nil || json.Unmarshal(raw, &report) != nil || report.Status != "PASS" {
		t.Fatal("invalid independent USDT execution report", err)
	}
	for address, state := range report.States {
		rpc.states[address] = state
	}
	rpc.transactions = report.Transactions
	receipt, err := adapter.Reconcile(context.Background(), plan, signed)
	if err != nil || receipt.State != "CONFIRMED" || rpc.send != 0 {
		t.Fatal("independent token delivery was lost or broadcast", receipt, err)
	}
	owner, _ := parseAddress(account.Network, transfer.Recipient)
	var notifications []*tlb.Transaction
	for _, row := range report.Transactions[owner.StringRaw()] {
		encoded, err := decodeBOC(row["data"])
		if err != nil {
			t.Fatal(err)
		}
		slice, err := encoded.BeginParse()
		if err != nil {
			t.Fatal(err)
		}
		transaction := new(tlb.Transaction)
		if err := tlb.LoadFromCell(transaction, slice); err != nil {
			t.Fatal(err)
		}
		transaction.Hash = encoded.Hash()
		notifications = append(notifications, transaction)
	}
	if len(notifications) != 1 || receipt.NotificationTransaction != hex.EncodeToString(notifications[0].Hash) {
		var phase any
		if len(notifications) == 1 {
			phase = notifications[0].Description
		}
		t.Fatalf("actual TVM owner notification was not retained: receipt=%+v, owner transactions=%d, phase=%+v", receipt, len(notifications), phase)
	}
	if receipt.SourceTokenTransaction == "" || receipt.SourceTokenTransaction == receipt.NotificationTransaction || receipt.NotificationTransaction == signed.Identity {
		t.Fatal("independent transaction legs lost their distinct identities", receipt)
	}
}

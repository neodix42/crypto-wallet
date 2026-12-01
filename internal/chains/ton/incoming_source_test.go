package ton

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"localwallet/internal/intents"
	"localwallet/internal/model"
)

func TestTONIncomingNativeAcceptsOnlyExactLinkedSourceTransaction(t *testing.T) {
	a, account, asset, source, target := nativeIncomingFixture(t, nil, false, false)
	hash := jettonDepositTransactionHash(t, source)
	r, err := a.VerifyIncoming(context.Background(), account, asset, hash)
	if err != nil || r.State != "CONFIRMED" || r.Identity != hash || r.Block != jettonDepositTransactionHash(t, target) || r.Timestamp != int64(target.Now) || len(r.Transfers) != 1 || r.Transfers[0].Atomic != "123456789" {
		t.Fatal("exact source transaction and matching owned recipient credit were not linked", r, err)
	}
}

func TestTONIncomingUSDTAcceptsExactSourceOwnerAndSourceTokenTransactions(t *testing.T) {
	for _, leg := range []string{"source-owner", "source-token"} {
		t.Run(leg, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			graph.store(t)
			transaction := graph.owner
			if leg == "source-token" {
				transaction = graph.source
			}
			hash := jettonDepositTransactionHash(t, transaction)
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash)
			if err != nil || r.State != "CONFIRMED" || r.Identity != hash || r.Block != jettonDepositTransactionHash(t, graph.recipient) || r.Timestamp != int64(graph.recipient.Now) || len(r.Transfers) != 1 || r.Transfers[0].Asset != (model.Asset{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: USDTMaster}) || r.Transfers[0].Atomic != graph.p.Amount || graph.rpc.send != 0 {
				t.Fatal("source transaction identity was not linked to exact canonical owned USDT credit", r, err)
			}
			if !intents.ReceiptMatches(r, hash, account, usdtAsset(), graph.p.Amount, int64(graph.recipient.Now)-1) || intents.ReceiptMatches(r, jettonDepositTransactionHash(t, graph.recipient), account, usdtAsset(), graph.p.Amount, int64(graph.recipient.Now)-1) {
				t.Fatal("checked source identity did not satisfy the common receipt gate or enabled a generic block-hash alias", r)
			}
		})
	}
}

func TestTONIncomingNativeSourceHashStillRequiresExactNetOwnedCredit(t *testing.T) {
	for _, scenario := range []string{"net-fee-and-credit-time", "failed-source", "different-full-message", "bounced-credit", "credit-exhausted", "external-message-hash"} {
		t.Run(scenario, func(t *testing.T) {
			a, account, asset, source, target := nativeIncomingFixture(t, func(source, target *tlb.Transaction) {
				switch scenario {
				case "net-fee-and-credit-time":
					target.Now += 60
					target.TotalFees.Coins = tlb.FromNanoTONU(789)
				case "failed-source":
					ordinary(t, source, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
				case "different-full-message":
					m := outgoing(t, source)
					m.Body = cell.BeginCell().MustStoreUInt(0, 32).MustStoreSlice([]byte("other"), 40).EndCell()
					setOutgoing(t, source, m)
				case "bounced-credit":
					target.IO.In.AsInternal().Bounced = true
				case "credit-exhausted":
					target.TotalFees.Coins = tlb.FromNanoTONU(123456789)
				}
			}, false, false)
			hash := jettonDepositTransactionHash(t, source)
			if scenario == "external-message-hash" {
				message, err := source.IO.In.ToCell()
				if err != nil {
					t.Fatal(err)
				}
				hash = hex.EncodeToString(message.Hash())
			}
			r, err := a.VerifyIncoming(context.Background(), account, asset, hash)
			if scenario == "net-fee-and-credit-time" {
				if err != nil || r.State != "CONFIRMED" || r.Identity != hash || r.Block != jettonDepositTransactionHash(t, target) || r.Timestamp != int64(target.Now) || r.Transfers[0].Atomic != "123456000" {
					t.Fatal("source identity changed net native receipt or destination credit time", r, err)
				}
			} else if r.State == "CONFIRMED" {
				t.Fatal("unrelated/failed/message-only source proof established owned funds", r, err)
			}
		})
	}
}

func TestTONIncomingUSDTSourceGraphRejectsCoherentWrongOrMissingLegs(t *testing.T) {
	for _, scenario := range []string{"owner-failed", "token-failed", "recipient-failed", "owner-command-body", "owner-command-amount", "owner-command-query", "owner-command-comment", "owner-command-destination", "owner-command-peer", "token-forward-body", "wrong-recipient", "source-code-changed", "recipient-code-changed", "source-missing", "external-message-hash", "forward-message-hash"} {
		t.Run(scenario, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			switch scenario {
			case "owner-failed":
				ordinary(t, graph.owner, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
			case "token-failed":
				ordinary(t, graph.source, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
			case "recipient-failed":
				ordinary(t, graph.recipient, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
			case "owner-command-body":
				m := outgoing(t, graph.owner)
				m.Body = cell.BeginCell().MustStoreUInt(0x0f8a7ea5, 32).MustStoreUInt(0, 64).EndCell()
				setOutgoing(t, graph.owner, m)
				graph.source.IO.In = &tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: m}
			case "owner-command-amount", "owner-command-query", "owner-command-comment", "owner-command-destination":
				p := graph.p
				x, _ := payload(p)
				if scenario == "owner-command-amount" {
					n, _ := new(big.Int).SetString(p.Amount, 10)
					p.Amount = n.Add(n, big.NewInt(1)).String()
				}
				if scenario == "owner-command-query" {
					if x.Jetton.QueryID != "0" {
						x.Jetton.QueryID = "0"
					} else {
						x.Jetton.QueryID = "1"
					}
				}
				if scenario == "owner-command-comment" {
					p.Memo = "different full forward payload"
				}
				if scenario == "owner-command-destination" {
					p.Recipient = p.Account.Address
				}
				body, err := jettonBody(p, x)
				if err != nil {
					t.Fatal(err)
				}
				m := outgoing(t, graph.owner)
				m.Body = body
				setOutgoing(t, graph.owner, m)
				graph.source.IO.In = &tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: m}
			case "owner-command-peer":
				m := outgoing(t, graph.owner)
				m.DstAddr = m.SrcAddr
				setOutgoing(t, graph.owner, m)
				graph.source.IO.In = &tlb.Message{MsgType: tlb.MsgTypeInternal, Msg: m}
			case "token-forward-body":
				m := outgoing(t, graph.source)
				m.Body = cell.BeginCell().MustStoreUInt(0x178d4519, 32).EndCell()
				setOutgoing(t, graph.source, m)
			case "wrong-recipient":
				graph.recipient.IO.In.AsInternal().DstAddr, _ = parseAddress(account.Network, graph.p.Account.Address)
			case "source-code-changed":
				st := graph.rpc.states[graph.sourceWallet]
				st.Code = graph.rpc.states[USDTMaster].Code
				graph.rpc.states[graph.sourceWallet] = st
			case "recipient-code-changed":
				st := graph.rpc.states[graph.recipientWallet]
				st.Code = graph.rpc.states[USDTMaster].Code
				graph.rpc.states[graph.recipientWallet] = st
			}
			graph.store(t)
			hash := jettonDepositTransactionHash(t, graph.owner)
			if scenario == "source-missing" {
				own, _ := parseAddress(account.Network, graph.p.Account.Address)
				delete(graph.rpc.transactions, own.StringRaw())
			}
			if scenario == "external-message-hash" {
				hash = graph.s.Identity
			}
			if scenario == "forward-message-hash" {
				m, err := graph.recipient.IO.In.ToCell()
				if err != nil {
					t.Fatal(err)
				}
				hash = hex.EncodeToString(m.Hash())
			}
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash)
			if r.State == "CONFIRMED" || graph.rpc.send != 0 {
				t.Fatal("unrelated, failed or message-only graph established canonical credit or sent a payment", r, err)
			}
		})
	}
}

func TestTONIncomingSourceLookupHasAccountPageAndTotalReadBudgets(t *testing.T) {
	for _, count := range []int{7, 8} {
		t.Run(fmt.Sprintf("source-participants-%d", count), func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			chain := []*tlb.Transaction{graph.recipient}
			for i := 0; i < count; i++ {
				previous := chain[len(chain)-1]
				newer := cloneHistory(t, graph.recipient)
				newer.LT, newer.PrevTxLT = previous.LT+1, previous.LT
				newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, previous))
				ownerHash := sha256.Sum256([]byte(fmt.Sprintf("PUBLIC-DECOY-OWNER-%d", i)))
				owner := address.NewAddress(0, 0, ownerHash[:])
				wallet, _ := jettonAddress(owner)
				im := newer.IO.In.AsInternal()
				im.SrcAddr = wallet
				im.Body = cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(uint64(i), 64).MustStoreCoins(1).MustStoreAddr(owner).MustStoreAddr(owner).MustStoreCoins(0).MustStoreBoolBit(true).MustStoreRef(cell.BeginCell().EndCell()).EndCell()
				chain = append(chain, newer)
			}
			rows := []map[string]string{}
			for i := len(chain) - 1; i >= 0; i-- {
				rows = append(rows, map[string]string{"data": txBOC(t, chain[i])})
			}
			graph.store(t)
			graph.rpc.transactions[graph.recipientWallet] = rows
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), jettonDepositTransactionHash(t, graph.owner))
			if count == 7 {
				if err != nil || r.State != "CONFIRMED" {
					t.Fatal("valid graph inside the unique-source budget was lost", r, err)
				}
			} else if r.State == "CONFIRMED" || !errors.Is(err, errIncomingSourceBudget) {
				t.Fatal("source participant budget was bypassed or reported as delivery", r, err)
			}
			if graph.rpc.send != 0 {
				t.Fatal("bounded incoming search submitted a payment")
			}
		})
	}
	for _, extraPages := range []int{incomingSourcePages - 1, incomingSourcePages} {
		t.Run(fmt.Sprintf("target-pages-%d", extraPages+1), func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			chain := []*tlb.Transaction{graph.recipient}
			for i := 0; i < extraPages; i++ {
				previous := chain[len(chain)-1]
				newer := cloneHistory(t, graph.recipient)
				newer.LT, newer.PrevTxLT = previous.LT+1, previous.LT
				newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, previous))
				newer.IO.In.AsInternal().Body = cell.BeginCell().MustStoreUInt(0x12345678, 32).EndCell()
				chain = append(chain, newer)
			}
			rows := []map[string]string{}
			for i := len(chain) - 1; i >= 0; i-- {
				rows = append(rows, map[string]string{"data": txBOC(t, chain[i])})
			}
			graph.store(t)
			graph.rpc.perPage = 1
			graph.rpc.transactions[graph.recipientWallet] = rows
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), jettonDepositTransactionHash(t, graph.owner))
			if extraPages < incomingSourcePages {
				if err != nil || r.State != "CONFIRMED" {
					t.Fatal("valid final bounded target page was skipped", r, err)
				}
			} else if err != nil || r.State != "UNKNOWN" {
				t.Fatal("target-page bound was bypassed or absence treated as failure", r, err)
			}
		})
	}
	graph := jettonReceiptFixture(t)
	search := newIncomingSourceSearch(context.Background(), graph.a, graph.p.Account.Network)
	search.reads = incomingSourceReads
	if _, err := search.byHash(graph.p.Account.Address, make([]byte, 32)); !errors.Is(err, errIncomingSourceBudget) || search.reads != incomingSourceReads {
		t.Fatal("shared source-graph read ceiling was bypassed", err, search.reads)
	}
	if len(search.hashes) != 0 || graph.rpc.send != 0 {
		t.Fatal("budget exhaustion invented a result or payment")
	}
	if _, err := incomingTransactionHash(strings.Repeat("g", 64)); err == nil {
		t.Fatal("nontransaction source identity parsed")
	}
}

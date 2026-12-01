package ton

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"localwallet/internal/model"
)

// Real retained emulator BOCs, re-decoded through the production archival RPC.
// Every test stays local and VerifyIncoming must never call sendBoc.
func nativeIncomingFixture(t *testing.T, edit func(*tlb.Transaction, *tlb.Transaction), missingSource, wrongNetwork bool) (*Adapter, model.Account, model.Asset, *tlb.Transaction, *tlb.Transaction) {
	t.Helper()
	a, p, _, source, target := receiptFixture(t)
	_, seed := fixtures(t)
	account, err := a.DeriveProfile(seed, 1, p.Account.Network, Profile)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(source, target)
	}
	owner, _ := parseAddress(account.Network, account.Address)
	peer, _ := parseAddress(account.Network, p.Account.Address)
	rows := map[string][]map[string]string{owner.StringRaw(): {{"data": txBOC(t, target)}}}
	if !missingSource {
		rows[peer.StringRaw()] = []map[string]string{{"data": txBOC(t, source)}}
	}
	info, _ := netInfo(account.Network)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var q struct {
			Method string `json:"method"`
			Params struct {
				Address string `json:"address"`
			} `json:"params"`
		}
		if err := json.NewDecoder(req.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		var result any
		switch q.Method {
		case "getMasterchainInfo":
			root := info.root
			if wrongNetwork {
				root = "wrong-zerostate"
			}
			result = map[string]any{"init": map[string]any{"root_hash": root, "file_hash": info.file, "workchain": -1}, "last": map[string]any{"seqno": 123}}
		case "getTransactions":
			address, err := parseAddress(account.Network, q.Params.Address)
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			result = rows[address.StringRaw()]
			if result == nil || rows[address.StringRaw()] == nil {
				result = []map[string]string{}
			}
		default:
			t.Errorf("incoming read unexpectedly called %s", q.Method)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "ok": true, "result": result})
	}))
	t.Cleanup(server.Close)
	if err := a.Configure(account.Network, Endpoint{URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	return a, account, model.Asset{ID: account.Network + ":TON", Symbol: "GRAM", Decimals: 9}, source, target
}

func TestTONIncomingNativeChecksSerializedRecipientCreditAndSourceAction(t *testing.T) {
	for _, scenario := range []string{"exact-emulator-credit", "equivalent-base64-hash", "nonbouncing-uninitialized-credit", "recipient-fee-reduces-credit", "recipient-fee-equals-credit", "recipient-fee-exceeds-credit", "recipient-fee-extra-currency", "old-holdings-do-not-pay-receipt-fee", "source-missing", "source-failed", "wrong-source-output", "recipient-failed", "recipient-bounced", "recipient-forwarded", "credit-missing", "credit-below-message", "zero-timestamp", "wrong-network", "message-hash-is-not-transaction"} {
		t.Run(scenario, func(t *testing.T) {
			a, account, asset, _, target := nativeIncomingFixture(t, func(source, target *tlb.Transaction) {
				switch scenario {
				case "nonbouncing-uninitialized-credit":
					target.IO.In.AsInternal().Bounce = false
					target.IO.In.AsInternal().StateInit = nil
					ordinary(t, target, func(d *tlb.TransactionDescriptionOrdinary) {
						d.Aborted, d.ActionPhase, d.BouncePhase = true, nil, nil
						d.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonNoState}}
					})
					setOutgoing(t, source, target.IO.In.AsInternal())
				case "source-failed":
					ordinary(t, source, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
				case "wrong-source-output":
					message := outgoing(t, source)
					message.Body = cell.BeginCell().MustStoreUInt(0, 32).MustStoreSlice([]byte("different"), 72).EndCell()
					setOutgoing(t, source, message)
				case "recipient-failed":
					ordinary(t, target, func(d *tlb.TransactionDescriptionOrdinary) {
						d.Aborted = true
						phase := source.Description.(tlb.TransactionDescriptionOrdinary).ComputePhase.Phase.(tlb.ComputePhaseVM)
						phase.Success, phase.Details.ExitCode = false, 37
						d.ComputePhase.Phase = phase
					})
				case "recipient-fee-reduces-credit", "recipient-fee-equals-credit", "recipient-fee-exceeds-credit", "recipient-fee-extra-currency", "old-holdings-do-not-pay-receipt-fee":
					ordinary(t, target, func(d *tlb.TransactionDescriptionOrdinary) {
						d.Aborted, d.Destroyed, d.ActionPhase, d.BouncePhase = false, false, nil, nil
						d.ComputePhase.Phase = source.Description.(tlb.TransactionDescriptionOrdinary).ComputePhase.Phase
						if scenario == "old-holdings-do-not-pay-receipt-fee" {
							d.CreditPhase.Credit.Coins = tlb.FromNanoTONU(1_000_000_000)
						}
					})
					fee := uint64(789)
					if scenario == "recipient-fee-equals-credit" || scenario == "old-holdings-do-not-pay-receipt-fee" {
						fee = 123456789
					}
					if scenario == "recipient-fee-exceeds-credit" {
						fee = 123456790
					}
					target.TotalFees.Coins = tlb.FromNanoTONU(fee)
					if scenario == "recipient-fee-extra-currency" {
						target.TotalFees.ExtraCurrencies = cell.NewDict(32)
						if err := target.TotalFees.ExtraCurrencies.SetIntKey(big.NewInt(1), cell.BeginCell().MustStoreUInt(0, 5).EndCell()); err != nil {
							t.Fatal(err)
						}
					}
				case "recipient-bounced":
					target.IO.In.AsInternal().Bounced = true
				case "recipient-forwarded":
					target.OutMsgCount = 1
					setOutgoing(t, target, outgoing(t, source))
				case "credit-missing":
					ordinary(t, target, func(d *tlb.TransactionDescriptionOrdinary) { d.CreditPhase = nil })
				case "credit-below-message":
					ordinary(t, target, func(d *tlb.TransactionDescriptionOrdinary) { d.CreditPhase.Credit.Coins = tlb.FromNanoTONU(123456788) })
				case "zero-timestamp":
					target.Now = 0
				}
			}, scenario == "source-missing", scenario == "wrong-network")
			hash := jettonDepositTransactionHash(t, target)
			if scenario == "equivalent-base64-hash" {
				decoded, _ := hex.DecodeString(hash)
				hash = base64.StdEncoding.EncodeToString(decoded)
			} else if scenario == "message-hash-is-not-transaction" {
				message, err := target.IO.In.ToCell()
				if err != nil {
					t.Fatal(err)
				}
				hash = hex.EncodeToString(message.Hash())
			}
			r, err := a.VerifyIncoming(context.Background(), account, asset, hash)
			positive := scenario == "exact-emulator-credit" || scenario == "equivalent-base64-hash" || scenario == "nonbouncing-uninitialized-credit" || scenario == "recipient-fee-reduces-credit"
			if positive {
				wantAmount := "123456789"
				if scenario == "recipient-fee-reduces-credit" {
					wantAmount = "123456000"
				}
				if err != nil || r.State != "CONFIRMED" || r.Identity != jettonDepositTransactionHash(t, target) || r.Timestamp != int64(target.Now) || len(r.Transfers) != 1 || r.Transfers[0].Atomic != wantAmount || r.Transfers[0].Asset != asset || r.Transfers[0].Destination == "" || r.SourceTransaction != "" {
					t.Fatal("exact serialized native credit was not established", r, err)
				}
			} else if r.State == "CONFIRMED" {
				t.Fatal("unrelated, failed, missing or message-only evidence confirmed incoming funds", r, err)
			}
		})
	}
}

func TestTONIncomingUSDTChecksSerializedCanonicalTokenAndOwnerIdentities(t *testing.T) {
	for _, scenario := range []string{"recipient-token-transaction", "owner-notification-transaction", "owner-skipped-nogas-notification", "source-token-missing", "source-token-failed", "recipient-token-failed", "wrong-peer", "source-code-changed", "recipient-code-changed", "master-code-changed", "owner-notification-body-changed", "owner-notification-unlinked", "owner-notification-bounced", "owner-notification-credit-missing", "external-message-is-not-transaction"} {
		t.Run(scenario, func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			_, seed := fixtures(t)
			account, err := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
			if err != nil || account.Address != graph.p.Recipient {
				t.Fatal("target descriptor", err)
			}
			notification := jettonDepositNotificationFixture(t, graph)
			switch scenario {
			case "owner-skipped-nogas-notification":
				ordinary(t, notification, func(d *tlb.TransactionDescriptionOrdinary) {
					d.Aborted, d.Destroyed, d.ActionPhase, d.BouncePhase = true, false, nil, nil
					d.CreditPhase = &tlb.CreditPhase{Credit: tlb.CurrencyCollection{Coins: tlb.FromNanoTONU(1)}}
					d.ComputePhase.Phase = tlb.ComputePhaseSkipped{Reason: tlb.ComputeSkipReason{Type: tlb.ComputeSkipReasonNoGas}}
				})
			case "source-token-failed":
				ordinary(t, graph.source, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
			case "recipient-token-failed":
				ordinary(t, graph.recipient, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true })
			case "wrong-peer":
				graph.recipient.IO.In.AsInternal().SrcAddr, _ = parseAddress(account.Network, graph.p.Account.Address)
			case "source-code-changed":
				state := graph.rpc.states[graph.sourceWallet]
				state.Code = graph.rpc.states[USDTMaster].Code
				graph.rpc.states[graph.sourceWallet] = state
			case "recipient-code-changed":
				state := graph.rpc.states[graph.recipientWallet]
				state.Code = graph.rpc.states[USDTMaster].Code
				graph.rpc.states[graph.recipientWallet] = state
			case "master-code-changed":
				state := graph.rpc.states[USDTMaster]
				state.Code = usdtWalletLibraryBOC
				graph.rpc.states[USDTMaster] = state
			case "owner-notification-body-changed":
				message := notification.IO.In.AsInternal()
				message.Body = cell.BeginCell().MustStoreUInt(0x7362d09c, 32).MustStoreUInt(0, 64).MustStoreCoins(1).EndCell()
				setOutgoing(t, graph.recipient, message)
			case "owner-notification-unlinked":
				notification.IO.In.AsInternal().Body = cell.BeginCell().MustStoreUInt(0, 32).EndCell()
			case "owner-notification-bounced":
				notification.IO.In.AsInternal().Bounced = true
			case "owner-notification-credit-missing":
				ordinary(t, notification, func(d *tlb.TransactionDescriptionOrdinary) { d.Aborted = true; d.CreditPhase = nil })
			}
			graph.store(t)
			owner, _ := parseAddress(account.Network, account.Address)
			graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, notification)}}
			if scenario == "source-token-missing" {
				delete(graph.rpc.transactions, graph.sourceWallet)
			}
			hash := jettonDepositTransactionHash(t, graph.recipient)
			if strings.HasPrefix(scenario, "owner-") {
				hash = jettonDepositTransactionHash(t, notification)
			}
			if scenario == "external-message-is-not-transaction" {
				hash = graph.s.Identity
			}
			r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash)
			positive := scenario == "recipient-token-transaction" || scenario == "owner-notification-transaction" || scenario == "owner-skipped-nogas-notification"
			if positive {
				if err != nil || r.State != "CONFIRMED" || r.Identity != hash || r.Block != jettonDepositTransactionHash(t, graph.recipient) || len(r.Transfers) != 1 || r.Transfers[0].Asset != usdtAsset() || r.Transfers[0].Atomic != graph.p.Amount || r.Timestamp <= 0 {
					t.Fatal("exact serialized canonical USDT credit was not established", r, err)
				}
			} else if r.State == "CONFIRMED" {
				t.Fatal("unverified token trace established incoming credit", r, err)
			}
			if graph.rpc.send != 0 {
				t.Fatal("read-only incoming verification submitted a payment")
			}
		})
	}
}

func TestTONIncomingRejectsDifferentAssetDescriptorAndMalformedHash(t *testing.T) {
	graph := jettonReceiptFixture(t)
	_, seed := fixtures(t)
	account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
	graph.store(t)
	for _, asset := range []model.Asset{{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 9, Contract: USDTMaster}, {ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: "foreign"}, {ID: "ton-testnet:USDT", Symbol: "USDT", Decimals: 6, Contract: USDTMaster}} {
		if r, err := graph.a.VerifyIncoming(context.Background(), account, asset, jettonDepositTransactionHash(t, graph.recipient)); err == nil || r.State == "CONFIRMED" {
			t.Fatal("foreign token descriptor accepted", r, err)
		}
	}
	for _, hash := range []string{"", "0x" + strings.Repeat("ab", 32), strings.Repeat("a", 1000), strings.Repeat("!", 44)} {
		if r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), hash); err == nil || r.State == "CONFIRMED" {
			t.Fatal("invalid transaction hash accepted", r, err)
		}
	}
	if graph.rpc.send != 0 {
		t.Fatal("invalid incoming read submitted a payment")
	}
}

func TestTONIncomingUSDTKeepsBoundedArchiveAndOriginalCreditTime(t *testing.T) {
	graph := jettonReceiptFixture(t)
	_, seed := fixtures(t)
	account, _ := graph.a.DeriveProfile(seed, 1, graph.p.Account.Network, ProfileSubwallet42)
	notification := jettonDepositNotificationFixture(t, graph)
	notification.Now = graph.recipient.Now + 600
	graph.store(t)
	owner, _ := parseAddress(account.Network, account.Address)
	graph.rpc.transactions[owner.StringRaw()] = []map[string]string{{"data": txBOC(t, notification)}}
	r, err := graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), jettonDepositTransactionHash(t, notification))
	if err != nil || r.State != "CONFIRMED" || r.Timestamp != int64(graph.recipient.Now) {
		t.Fatal("a delayed notification changed the original token-credit time", r, err)
	}
	chain := []*tlb.Transaction{graph.recipient}
	for i := 0; i < reconciliationPages; i++ {
		previous := chain[len(chain)-1]
		newer := cloneHistory(t, graph.recipient)
		newer.LT, newer.PrevTxLT = previous.LT+1, previous.LT
		newer.PrevTxHash, _ = hex.DecodeString(jettonDepositTransactionHash(t, previous))
		newer.Now += uint32(i + 1)
		chain = append(chain, newer)
	}
	rows := make([]map[string]string, 0, len(chain))
	for i := len(chain) - 1; i >= 0; i-- {
		rows = append(rows, map[string]string{"data": txBOC(t, chain[i])})
	}
	graph.rpc.transactions[graph.recipientWallet], graph.rpc.perPage = rows, 1
	delete(graph.rpc.transactions, owner.StringRaw())
	r, err = graph.a.VerifyIncoming(context.Background(), account, usdtAsset(), jettonDepositTransactionHash(t, graph.recipient))
	if err != nil || r.State != "UNKNOWN" || graph.rpc.send != 0 {
		t.Fatal("bounded archival absence was changed into success/failure or a payment", r, err)
	}
}

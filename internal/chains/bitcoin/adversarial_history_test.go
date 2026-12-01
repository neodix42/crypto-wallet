package bitcoin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/model"
)

func TestBitcoinHistoryCandidatesNeverOverrideCheckedChainAndCursorBindings(t *testing.T) {
	for _, mode := range []string{"wrapper", "invalid-account", "wrong-chain", "oversized-cursor", "invalid-cursor", "cursor-last-invalid", "cursor-last-empty", "cursor-checkpoint", "checkpoint-http", "mempool-http", "chain-http", "null-candidates", "overbound-candidates", "bad-candidate", "missing-mempool-transaction", "missing-chain-transaction", "overlap", "repeat-position"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			account := f.account
			cursor := ""
			id := f.funding.TxHash().String()
			reads := 0
			switch mode {
			case "invalid-account":
				account.PublicKey = "invalid"
			case "wrong-chain":
				f.genesis = strings.Repeat("0", 64)
			case "oversized-cursor":
				cursor = strings.Repeat("x", 2049)
			case "invalid-cursor":
				cursor = "not-base64!"
			}
			if strings.HasPrefix(mode, "cursor-") || mode == "checkpoint-http" || mode == "repeat-position" {
				state := historyCursor{Version: 1, Account: f.account.ID, Height: 199, Hash: fixtureHash(199), Last: [2]string{id, ""}, Done: [2]bool{false, true}}
				switch mode {
				case "cursor-last-invalid":
					state.Last[0] = "invalid"
				case "cursor-last-empty":
					state.Last[0] = ""
				case "cursor-checkpoint":
					state.Hash = fixtureHash(198)
				}
				raw, _ := json.Marshal(state)
				cursor = base64.RawURLEncoding.EncodeToString(raw)
			}
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				path := r.URL.Path
				if strings.HasSuffix(path, "/hex") {
					reads++
					if mode == "missing-mempool-transaction" || mode == "missing-chain-transaction" {
						return 404, "", true
					}
				}
				if mode == "checkpoint-http" && path == "/block-height/199" {
					return 503, "", true
				}
				if strings.HasSuffix(path, "/txs/mempool") {
					if mode == "mempool-http" {
						return 503, "", true
					}
					if mode == "missing-mempool-transaction" || mode == "overlap" {
						return 200, `[{"txid":"` + id + `"}]`, true
					}
				}
				if strings.Contains(path, "/txs/chain") {
					switch mode {
					case "chain-http":
						return 503, "", true
					case "null-candidates":
						return 200, `null`, true
					case "bad-candidate":
						return 200, `[{"txid":"invalid"}]`, true
					case "overbound-candidates":
						rows := make([]map[string]string, historyPageSize+1)
						for i := range rows {
							rows[i] = map[string]string{"txid": id}
						}
						raw, _ := json.Marshal(rows)
						return 200, string(raw), true
					case "repeat-position":
						return 200, `[{"txid":"` + id + `"}]`, true
					}
				}
				return 0, "", false
			})
			if mode == "wrapper" {
				rows, err := f.a.History(context.Background(), account)
				if err != nil || len(rows) != 1 || rows[0].Transfers[0].Atomic != "100000" {
					t.Fatal("history wrapper lost checked native effects", rows, err)
				}
				return
			}
			page, err := f.a.HistoryPage(context.Background(), account, cursor)
			if mode == "overlap" {
				if err != nil || len(page.Entries) != 1 || reads != 1 {
					t.Fatal("same transaction across candidate indexes was counted twice", page, err, reads)
				}
			} else if err == nil {
				t.Fatal("unbound or nonadvancing candidate/cursor data became complete history", mode, page)
			}
			if f.posts != 0 {
				t.Fatal("history lookup submitted a payment")
			}
		})
	}
}

func storeHistoryWire(t *testing.T, f *esploraFixture, tx *wire.MsgTx) string {
	t.Helper()
	var encoded bytes.Buffer
	if err := tx.Serialize(&encoded); err != nil {
		t.Fatal(err)
	}
	id := tx.TxHash().String()
	f.historyRaw[id] = hex.EncodeToString(encoded.Bytes())
	return id
}

func TestBitcoinHistoryAttributesOnlyCheckedExternalEffectsWithoutInventingPeers(t *testing.T) {
	for _, mode := range []string{"cached-multiple-prevouts", "same-foreign-peer", "unknown-peer-script", "mixed-owned-foreign", "owned-only-change", "zero-external-output", "unknown-destination-script", "missing-prevout", "out-of-range-prevout", "input-supply-overflow", "overspend", "unrelated", "too-many-inputs", "too-many-outputs"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			f.historyRaw = map[string]string{}
			owned, _ := OwnedScripts(f.account)
			peer, _ := OwnedScripts(f.recipient)
			otherAccount, _ := f.a.Derive(f.seed, 2, f.account.Network)
			other, _ := OwnedScripts(otherAccount)
			previous := func(tag byte, script []byte, value int64) *wire.MsgTx {
				tx := f.funding.Copy()
				tx.TxIn[0].SignatureScript = []byte{1, tag}
				tx.TxOut = []*wire.TxOut{wire.NewTxOut(value, script)}
				return tx
			}
			prev := previous(3, peer[0], 10000)
			if mode == "unknown-peer-script" {
				prev.TxOut[0].PkScript = []byte{txscript.OP_RETURN}
			}
			if mode == "mixed-owned-foreign" || mode == "owned-only-change" || mode == "zero-external-output" || mode == "unknown-destination-script" {
				prev.TxOut[0].PkScript = owned[0]
			}
			if mode == "overspend" {
				prev.TxOut[0].Value = 1000
			}
			if mode == "input-supply-overflow" {
				prev.TxOut[0].Value = MaxMoney
			}
			if mode == "cached-multiple-prevouts" || mode == "too-many-inputs" {
				prev.TxOut = append(prev.TxOut, wire.NewTxOut(10000, other[0]))
				if mode == "too-many-inputs" {
					for len(prev.TxOut) < 65 {
						prev.AddTxOut(wire.NewTxOut(1, peer[0]))
					}
				}
			}
			prevID := storeHistoryWire(t, f, prev)
			tx := wire.NewMsgTx(2)
			hash := prev.TxHash()
			tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&hash, 0), nil, nil))
			tx.AddTxOut(wire.NewTxOut(1000, owned[0]))
			switch mode {
			case "cached-multiple-prevouts":
				tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&hash, 1), nil, nil))
			case "same-foreign-peer", "mixed-owned-foreign", "input-supply-overflow":
				value := int64(10000)
				if mode == "input-supply-overflow" {
					value = 1
				}
				p := previous(4, peer[0], value)
				storeHistoryWire(t, f, p)
				h := p.TxHash()
				tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&h, 0), nil, nil))
			case "owned-only-change":
				tx.TxOut[0].PkScript = owned[1]
			case "zero-external-output":
				tx.TxOut[0].PkScript = peer[0]
				tx.TxOut[0].Value = 0
				tx.AddTxOut(wire.NewTxOut(1000, owned[1]))
			case "unknown-destination-script":
				tx.TxOut[0].PkScript = []byte{txscript.OP_RETURN}
			case "out-of-range-prevout":
				tx.TxIn[0].PreviousOutPoint.Index = 77
			case "overspend":
				tx.TxOut[0].Value = 1001
			case "unrelated":
				tx.TxOut[0].PkScript = peer[0]
			case "too-many-inputs":
				for i := uint32(1); i < 65; i++ {
					tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&hash, i), nil, nil))
				}
			case "too-many-outputs":
				tx = f.funding.Copy()
				tx.TxOut = nil
				for i := 0; i < 1001; i++ {
					tx.AddTxOut(wire.NewTxOut(1, owned[0]))
				}
			}
			id := storeHistoryWire(t, f, tx)
			f.historyIDs = []string{id}
			if mode == "missing-prevout" {
				bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
					if r.URL.Path == "/tx/"+prevID+"/hex" {
						return 404, "", true
					}
					return 0, "", false
				})
			}
			page, err := f.a.HistoryPage(context.Background(), f.account, "")
			invalid := mode == "missing-prevout" || mode == "out-of-range-prevout" || mode == "input-supply-overflow" || mode == "overspend" || mode == "unrelated" || mode == "too-many-inputs" || mode == "too-many-outputs"
			if invalid {
				if err == nil {
					t.Fatal("unbounded, missing, unrelated or overspending raw history became accepted", mode, page)
				}
				return
			}
			if err != nil || len(page.Entries) != 1 {
				t.Fatal("bounded checked history effect was lost", mode, page, err)
			}
			row := page.Entries[0]
			if mode == "mixed-owned-foreign" || mode == "owned-only-change" || mode == "zero-external-output" || mode == "unknown-destination-script" {
				if len(row.Transfers) != 0 {
					t.Fatal("existing owned funds, mixed funding or unknown scripts became incoming credit", mode, row)
				}
			} else {
				if len(row.Transfers) != 1 || row.Transfers[0].Destination != f.account.Address || row.Transfers[0].Atomic != "1000" || row.Transfers[0].Asset != (model.Asset{ID: asset(f.account.Network), Symbol: "BTC", Decimals: 8}) {
					t.Fatal("checked incoming output changed amount/identity", row)
				}
				if mode == "same-foreign-peer" && row.Transfers[0].Source != f.recipient.Address {
					t.Fatal("same exact funding peer was lost", row)
				}
				if (mode == "cached-multiple-prevouts" || mode == "unknown-peer-script") && row.Transfers[0].Source != "" {
					t.Fatal("unknown or multiple peers were guessed", row)
				}
			}
			if f.posts != 0 {
				t.Fatal("history attribution submitted a transaction")
			}
		})
	}
}

func TestBitcoinWirePreflightRejectsEveryTruncationAndCanonicalHugeVarints(t *testing.T) {
	a, seed, plan := signingPlan(t, 5, true)
	signed, err := a.Sign(seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	for cut := 1; cut < len(signed.Bytes); cut++ {
		if preflightRawTransaction(signed.Bytes[:cut]) == nil {
			t.Fatal("truncated witness transaction passed byte-bound preflight", cut)
		}
	}
	for _, prefix := range []byte{0xfd, 0xfe, 0xff} {
		raw := []byte{2, 0, 0, 0, prefix}
		if preflightRawTransaction(raw) == nil {
			t.Fatal("truncated varint acquired an allocation count", prefix)
		}
	}
	var count bytes.Buffer
	_ = wire.WriteVarInt(&count, 0, 1<<32)
	if preflightRawTransaction(append([]byte{2, 0, 0, 0}, count.Bytes()...)) == nil {
		t.Fatal("canonical huge uint64 count passed a tiny byte budget")
	}
	// Canonical 16/32-bit script-length encodings exercise the same byte budget
	// without asserting script consensus validity or authorizing a spend.
	for _, size := range []int{253, 65536} {
		tx := wire.NewMsgTx(2)
		tx.AddTxIn(wire.NewTxIn(&wire.OutPoint{Index: 0}, bytes.Repeat([]byte{1}, size), nil))
		tx.AddTxOut(wire.NewTxOut(1, []byte{txscript.OP_RETURN}))
		var raw bytes.Buffer
		if err := tx.Serialize(&raw); err != nil {
			t.Fatal(err)
		}
		if preflightRawTransaction(raw.Bytes()) != nil {
			t.Fatal("canonical bounded variable-length wire layout refused", size)
		}
		if preflightRawTransaction(raw.Bytes()[:raw.Len()-5]) == nil {
			t.Fatal("truncated output/locktime layout accepted", size)
		}
	}
}

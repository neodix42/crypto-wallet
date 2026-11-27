package evm

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"testing"
)

// The live explorer can observe these fully included transactions after the
// history request froze block 4096, while API fallback requests were in flight.
func historyFutureCandidates(h *indexedHistoryFixture, ids ...string) {
	future := map[string]bool{}
	for _, id := range ids {
		future[id] = true
	}
	originalTx, originalBlock, originalReceipt := h.tx, h.block, h.receipt
	h.tx = func(id string) any {
		tx := originalTx(id).(map[string]any)
		if future[id] {
			tx["blockNumber"], tx["blockHash"] = "0x1001", indexedID(700)
		}
		return tx
	}
	h.block = func(tag string) any {
		if tag == "0x1001" {
			return map[string]any{"number": tag, "hash": indexedID(700), "timestamp": "0x6553f100", "transactions": ids}
		}
		return originalBlock(tag)
	}
	h.receipt = func(id string) any {
		receipt := originalReceipt(id).(map[string]any)
		if future[id] {
			receipt["blockNumber"], receipt["blockHash"] = "0x1001", indexedID(700)
			for _, entry := range receipt["logs"].([]any) {
				log := entry.(map[string]any)
				log["blockNumber"], log["blockHash"] = "0x1001", indexedID(700)
			}
		}
		return receipt
	}
}

func historyPublicSnapshotIndex(h *indexedHistoryFixture, ids []string) {
	h.f.rpcError = "alchemy_getAssetTransfers"
	h.index = func(request *http.Request) (string, int) {
		switch request.URL.Host {
		case "basescan.org":
			if strings.HasPrefix(request.URL.Path, "/address/") {
				return baseSummaryHTML(h.account.Address, ids), http.StatusOK
			}
			return publicIndexHTML(h.account.Address, nil), http.StatusOK
		case "arbiscan.io":
			return publicIndexHTML(h.account.Address, ids), http.StatusOK
		}
		return "", http.StatusForbidden
	}
}

func TestPublicHistoryExcludesOnlyFullyCheckedCandidatesNewerThanFrozenHead(t *testing.T) {
	for _, network := range []string{"base-mainnet", "arbitrum-mainnet"} {
		t.Run(network, func(t *testing.T) {
			h := newIndexedHistory(t, network)
			historyFutureCandidates(h, indexedID(1))
			historyPublicSnapshotIndex(h, []string{indexedID(1), indexedID(2)})
			page, err := h.f.a.HistoryPage(context.Background(), h.account, "")
			if err != nil || len(page.Entries) != 1 || page.Entries[0].Identity != indexedID(2) || page.Complete || !strings.Contains(page.Scope, "1 verified candidate(s) newer than the frozen snapshot were excluded") {
				t.Fatal("live public table invalidated frozen history or displayed a newer transaction", page, err)
			}
			if h.f.calls["eth_getTransactionByHash"] != 2 || h.f.calls["eth_getTransactionReceipt"] != 2 || h.f.sent != "" {
				t.Fatal("newer candidate was skipped before full receipt validation or caused a write", h.f.calls)
			}
		})
	}
}

func TestPublicHistoryNewerCandidatesStillPropagateMalformedChainData(t *testing.T) {
	for _, fault := range []string{"transaction hash", "block number", "block hash", "block membership", "receipt", "status", "source", "destination", "value", "owned log"} {
		t.Run(fault, func(t *testing.T) {
			h := newIndexedHistory(t, "base-mainnet")
			historyFutureCandidates(h, indexedID(1))
			historyPublicSnapshotIndex(h, []string{indexedID(1)})
			originalTx, originalBlock, originalReceipt := h.tx, h.block, h.receipt
			h.tx = func(id string) any {
				tx := originalTx(id).(map[string]any)
				switch fault {
				case "transaction hash":
					tx["hash"] = indexedID(2)
				case "block number":
					tx["blockNumber"] = "0x01001"
				case "source":
					tx["from"] = "invalid-source"
				case "destination":
					tx["to"] = "invalid-destination"
				case "value":
					tx["value"] = "0x01"
				}
				return tx
			}
			h.block = func(tag string) any {
				b := originalBlock(tag).(map[string]any)
				if tag == "0x1001" {
					if fault == "block hash" {
						b["hash"] = indexedID(701)
					} else if fault == "block membership" {
						b["transactions"] = []string{indexedID(2)}
					}
				}
				return b
			}
			h.receipt = func(id string) any {
				r := originalReceipt(id).(map[string]any)
				switch fault {
				case "receipt":
					r["transactionHash"] = indexedID(2)
				case "status":
					r["status"] = "0x2"
				case "owned log":
					r["logs"].([]any)[0].(map[string]any)["blockHash"] = indexedID(701)
				}
				return r
			}
			if _, err := h.f.a.HistoryPage(context.Background(), h.account, ""); err == nil || errors.Is(err, errHistoryAfterSnapshot) {
				t.Fatal("malformed newer data was hidden as an excluded public candidate", err)
			}
		})
	}
}

func TestExplicitEndblockHistoryStillRejectsFullyCheckedNewerCandidate(t *testing.T) {
	h := newIndexedHistory(t, "base-mainnet")
	historyFutureCandidates(h, indexedID(1))
	page, err := h.f.a.HistoryPage(context.Background(), h.account, "")
	if !errors.Is(err, errHistoryAfterSnapshot) || len(page.Entries) != 0 || strings.Contains(page.Scope, "were excluded") || h.indexRequests != 2 {
		t.Fatal("explicit-endblock API violation was silently filtered or routed to another source", page, err)
	}
}

func TestBasePublicContinuationKeepsFrozenHeadWhileExcludingNewerCandidates(t *testing.T) {
	h := newIndexedHistory(t, "base-mainnet")
	historyFutureCandidates(h, indexedID(1), indexedID(27))
	h.f.rpcError = "alchemy_getAssetTransfers"
	firstIDs := make([]string, publicHistoryPageSize)
	for i := range firstIDs {
		firstIDs[i] = indexedID(i + 1)
	}
	summaries, latest := 0, 0
	originalBlock := h.block
	h.block = func(tag string) any {
		if tag == "latest" {
			latest++
		}
		return originalBlock(tag)
	}
	h.index = func(request *http.Request) (string, int) {
		if request.URL.Host != "basescan.org" {
			return "", http.StatusForbidden
		}
		if strings.HasPrefix(request.URL.Path, "/address/") {
			summaries++
			return baseSummaryHTML(h.account.Address, []string{indexedID(1)}), http.StatusOK
		}
		ids := firstIDs
		if request.URL.Query().Get("p") == "2" {
			ids = []string{indexedID(27), indexedID(26)}
		}
		return publicIndexHTML(h.account.Address, ids), http.StatusOK
	}
	first, err := h.f.a.HistoryPage(context.Background(), h.account, "")
	if err != nil || len(first.Entries) != 24 || first.NextCursor == "" || first.Complete {
		t.Fatal("first dynamic page lost checked rows or its frozen continuation", first, err)
	}
	var position indexedHistoryCursor
	if err := json.Unmarshal([]byte(first.NextCursor), &position); err != nil || position.Head != "0x1000" || position.Hash != indexedID(600) {
		t.Fatal("new public candidates changed the snapshot commitment", position, err)
	}
	last, err := h.f.a.HistoryPage(context.Background(), h.account, first.NextCursor)
	if err != nil || len(last.Entries) != 1 || last.Entries[0].Identity != indexedID(26) || last.NextCursor != "" || last.Complete || summaries != 1 || latest != 1 || !strings.Contains(last.Scope, "were excluded") {
		t.Fatal("continuation advanced its head, rescanned native history or lost older checked effects", last, err, summaries, latest)
	}
	// The checked receipt API itself still reports the future category, so only
	// the explicitly reviewed dynamic-source caller can decide to exclude it.
	n, _ := h.f.a.network(h.account.Network)
	if _, err := h.f.a.checkedIndexedReceipt(context.Background(), n, h.account, indexedID(1), big.NewInt(4096), big.NewInt(4096), nil); !errors.Is(err, errHistoryAfterSnapshot) {
		t.Fatal("future candidate category escaped its caller's source guard", err)
	}
}

package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func baseSummaryHTML(owner string, ids []string) string {
	return `<html><body><table><thead><tr><th>Internal transfers</th></tr></thead><tbody><tr><td><a href="/tx/` + indexedID(999) + `">ignored</a></td></tr></tbody></table>` + strings.Replace(publicIndexHTML(owner, ids), "<thead>", `<thead id="ContentPlaceHolder1_theadTxnTable">`, 1) + `</body></html>`
}

func TestBaseSummaryParserSelectsOnlyExactNormalTransactionTable(t *testing.T) {
	owner := "0x1111111111111111111111111111111111111111"
	valid := baseSummaryHTML(owner, []string{indexedID(1), indexedID(2)})
	ids, err := baseSummaryHistoryIdentities([]byte(valid), owner)
	if err != nil || strings.Join(ids, ",") != indexedID(1)+","+indexedID(2) {
		t.Fatal("normal address summary table missing or another table was interpreted", ids, err)
	}
	if ids, err := baseSummaryHistoryIdentities([]byte(baseSummaryHTML(owner, nil)), owner); err != nil || len(ids) != 0 {
		t.Fatal("explicit empty normal table rejected", ids, err)
	}
	for fault, body := range map[string]string{
		"challenge":        `<html>Just a moment...</html>`,
		"missing marker":   strings.ReplaceAll(valid, "ContentPlaceHolder1_theadTxnTable", "another-table"),
		"multiple markers": valid + valid,
		"duplicate marker": strings.Replace(valid, `id="ContentPlaceHolder1_theadTxnTable"`, `id="ContentPlaceHolder1_theadTxnTable" id="ContentPlaceHolder1_theadTxnTable"`, 1),
		"unbound owner":    strings.ReplaceAll(valid, owner, "0x2222222222222222222222222222222222222222"),
		"changed header":   strings.ReplaceAll(valid, "Transaction Hash", "Advertised transfers"),
		"unclosed table":   strings.ReplaceAll(valid, "</table>", ""),
		"nested table":     strings.Replace(valid, `<thead id=`, `<table><thead id=`, 1),
		"oversized":        strings.Repeat("x", (2<<20)+1),
	} {
		t.Run(fault, func(t *testing.T) {
			if _, err := baseSummaryHistoryIdentities([]byte(body), owner); err == nil {
				t.Fatal("malformed summary became an empty or successful history")
			}
		})
	}
}

func TestBaseSummaryFallbackChecksIncomingNativeAndPinnedTokenEffects(t *testing.T) {
	h := newIndexedHistory(t, "base-mainnet")
	h.f.rpcError = "alchemy_getAssetTransfers"
	n, _ := h.f.a.network(h.account.Network)
	peer := "0x2222222222222222222222222222222222222222"
	ownerTopic := common.BytesToHash(common.HexToAddress(h.account.Address).Bytes()).Hex()
	h.tx = func(id string) any {
		to, value := h.account.Address, "0x75bcd15"
		if id == indexedID(2) {
			to, value = n.Assets[1].Contract, "0x0"
		}
		return map[string]any{"hash": id, "from": peer, "to": to, "value": value, "input": "0x", "blockHash": indexedID(500), "blockNumber": "0x1"}
	}
	h.receipt = func(id string) any {
		logs := []any{}
		if id == indexedID(2) {
			for index, asset := range n.Assets[1:] {
				logs = append(logs, map[string]any{"address": asset.Contract, "topics": []string{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")).Hex(), common.BytesToHash(common.HexToAddress(peer).Bytes()).Hex(), ownerTopic}, "data": "0x" + hex.EncodeToString(word(big.NewInt(int64(index+1)*123456))), "transactionHash": id, "blockHash": indexedID(500), "blockNumber": "0x1", "logIndex": fmt.Sprintf("0x%x", index), "removed": false})
			}
		}
		return map[string]any{"transactionHash": id, "blockHash": indexedID(500), "blockNumber": "0x1", "status": "0x1", "logs": logs}
	}
	h.index = func(request *http.Request) (string, int) {
		if request.URL.Host != "basescan.org" {
			return "", http.StatusForbidden
		}
		if request.URL.Path == "/address/"+strings.ToLower(h.account.Address) {
			return baseSummaryHTML(h.account.Address, []string{indexedID(1)}), 200
		}
		if request.URL.Path == "/tokentxns" && request.URL.Query().Get("a") == strings.ToLower(h.account.Address) && request.URL.Query().Get("ps") == "25" {
			return publicIndexHTML(h.account.Address, []string{indexedID(2)}), 200
		}
		t.Error("unreviewed Base explorer route", request.URL)
		return "", 404
	}
	page, err := h.f.a.HistoryPage(context.Background(), h.account, "")
	if err != nil || len(page.Entries) != 2 || page.Complete || page.NextCursor != "" || !strings.Contains(page.Scope, "25 most recent") || !strings.Contains(page.Scope, "partial history") {
		t.Fatal("Base summary fallback lost bounded checked history", page, err)
	}
	assets := map[string]string{}
	for _, row := range page.Entries {
		for _, effect := range row.Transfers {
			if effect.Destination != h.account.Address || effect.Source != common.HexToAddress(peer).Hex() {
				t.Fatal("incoming ownership was inferred from displayed explorer metadata", effect)
			}
			assets[effect.Asset.ID] = effect.Atomic
		}
	}
	if len(assets) != 4 || assets[n.Assets[0].ID] != "123456789" || assets[n.Assets[1].ID] != "123456" || assets[BaseUSDTAsset] != "246912" || assets[BaseUSDCAsset] != "370368" || h.f.calls["eth_getTransactionReceipt"] != 2 || h.f.sent != "" {
		t.Fatal("Base explorer values replaced canonical native/token receipts", assets, h.f.calls)
	}
}

func TestBaseSummaryContinuationPagesOnlyTokensAndRejectsSourceChanges(t *testing.T) {
	h := newIndexedHistory(t, "base-mainnet")
	h.f.rpcError = "alchemy_getAssetTransfers"
	ids := make([]string, publicHistoryPageSize)
	for index := range ids {
		ids[index] = indexedID(index + 1)
	}
	summaries, apis := 0, 0
	repeat := false
	h.index = func(request *http.Request) (string, int) {
		if request.URL.Host != "basescan.org" {
			apis++
			return "", 403
		}
		if strings.HasPrefix(request.URL.Path, "/address/") {
			summaries++
			return baseSummaryHTML(h.account.Address, []string{indexedID(1)}), 200
		}
		if request.URL.Query().Get("p") == "1" || repeat {
			return publicIndexHTML(h.account.Address, ids), 200
		}
		return publicIndexHTML(h.account.Address, nil), 200
	}
	first, err := h.f.a.HistoryPage(context.Background(), h.account, "")
	if err != nil || len(first.Entries) != 25 || first.NextCursor == "" {
		t.Fatal(first, err)
	}
	apiCount := apis
	last, err := h.f.a.HistoryPage(context.Background(), h.account, first.NextCursor)
	if err != nil || len(last.Entries) != 0 || last.NextCursor != "" || last.Complete || summaries != 1 || apis != apiCount {
		t.Fatal("Base continuation rescanned native summary or changed its index", last, err, summaries, apis)
	}
	repeat = true
	if _, err := h.f.a.HistoryPage(context.Background(), h.account, first.NextCursor); err == nil {
		t.Fatal("repeated public token page manufactured advancement")
	}
	for _, mutate := range []func(*indexedHistoryCursor){
		func(position *indexedHistoryCursor) { position.Source = publicHistorySource },
		func(position *indexedHistoryCursor) { position.NativePage = 2 },
		func(position *indexedHistoryCursor) { position.NativeDone = false },
		func(position *indexedHistoryCursor) { position.TokenPage = 401 },
		func(position *indexedHistoryCursor) { position.NativeAnchor = "bad" },
		func(position *indexedHistoryCursor) { position.FromKey = "foreign-rpc-key" },
	} {
		var position indexedHistoryCursor
		_ = json.Unmarshal([]byte(first.NextCursor), &position)
		mutate(&position)
		raw, _ := json.Marshal(position)
		if _, err := h.f.a.HistoryPage(context.Background(), h.account, string(raw)); err == nil {
			t.Fatal("Base continuation accepted another stream or lost its snapshot")
		}
	}
}

func TestBaseSummaryOutagesRemainExplicitPartialAndNeverComplete(t *testing.T) {
	for _, denied := range []string{"native", "tokens", "both", "malformed native"} {
		t.Run(denied, func(t *testing.T) {
			h := newIndexedHistory(t, "base-mainnet")
			h.f.rpcError = "alchemy_getAssetTransfers"
			h.index = func(request *http.Request) (string, int) {
				if request.URL.Host != "basescan.org" || denied == "both" {
					return "", 403
				}
				if strings.HasPrefix(request.URL.Path, "/address/") {
					if denied == "native" {
						return "", 403
					}
					if denied == "malformed native" {
						return "<html>Just a moment...</html>", 200
					}
					return baseSummaryHTML(h.account.Address, []string{indexedID(1)}), 200
				}
				if denied == "tokens" {
					return "", 403
				}
				return publicIndexHTML(h.account.Address, []string{indexedID(2)}), 200
			}
			page, err := h.f.a.HistoryPage(context.Background(), h.account, "")
			if denied == "both" || denied == "malformed native" {
				if err == nil || page.Complete {
					t.Fatal("unusable indexes became successful complete history", page, err)
				}
			} else if err != nil || len(page.Entries) != 1 || page.Complete || !strings.Contains(page.Scope, "unavailable") || !strings.Contains(page.Scope, "partial history") {
				t.Fatal("available checked stream was lost or missing stream was certified", page, err)
			}
		})
	}
}

func TestBaseSummaryPublicReadsStripRPCSessionAndHonorCancellation(t *testing.T) {
	h := newIndexedHistory(t, "base-mainnet")
	jar, _ := cookiejar.New(nil)
	origin, _ := url.Parse("https://basescan.org")
	jar.SetCookies(origin, []*http.Cookie{{Name: "RPC_SESSION", Value: "PRIVATE", Path: "/"}})
	h.f.a.HTTPClient.Jar = jar
	h.index = func(request *http.Request) (string, int) {
		if request.Method != "GET" || request.Body != nil || request.Header.Get("Cookie") != "" || request.Header.Get("Authorization") != "" || request.Header.Get("Referer") != "" || request.URL.RawQuery != "" || request.URL.Host != "basescan.org" {
			t.Error("Base summary inherited private RPC authority", request.URL, request.Header)
		}
		return baseSummaryHTML(h.account.Address, nil), 200
	}
	if _, err := h.f.a.historyBaseSummaryCandidates(context.Background(), h.account); err != nil {
		t.Fatal(err)
	}
	invalid := h.account
	invalid.Address = "0x" + strings.Repeat("x", 40)
	requests := h.indexRequests
	if _, err := h.f.a.historyBaseSummaryCandidates(context.Background(), invalid); err == nil || h.indexRequests != requests {
		t.Fatal("invalid address reached the pinned public explorer")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.f.a.historyBaseSummaryCandidates(ctx, h.account); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled public read became a successful empty summary", err)
	}
}

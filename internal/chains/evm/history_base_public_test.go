package evm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"localwallet/internal/model"
)

func TestPublicBaseSummaryHistoryReadOnly(t *testing.T) {
	if os.Getenv("CRYPTOWALLET_PUBLIC_BASE_HISTORY") != "1" {
		t.Skip("explicit read-only public Base provider acceptance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	a := New()
	n, _ := a.network("base-mainnet")
	// The public Wrapped Ether predeploy is not a wallet profile or a recovery
	// descriptor. Probe production candidate/receipt functions directly, after
	// the stage where the application normally validates an owned descriptor.
	account := model.Account{Network: n.ID, Address: "0x4200000000000000000000000000000000000006"}
	// Match production ordering: freeze the chain snapshot before requesting
	// dynamic explorer tables that may already contain newer transactions.
	head, err := a.current(ctx, n)
	if err != nil {
		t.Fatal("chain-checked Base RPC unavailable", err)
	}
	end, _ := hexInteger(head.Number)
	var finalized *block
	if err := a.rpc(ctx, n, "eth_getBlockByNumber", []any{"finalized", false}, &finalized); err != nil || finalized == nil {
		t.Fatal("Base finality observation unavailable", err)
	}
	final, err := hexInteger(finalized.Number)
	if err != nil {
		t.Fatal(err)
	}
	native, err := a.historyBaseSummaryCandidates(ctx, account)
	if err != nil || len(native) == 0 {
		t.Fatal("public Base address-summary candidates unavailable", err)
	}
	token, _, _, err := a.historyPublicCandidates(ctx, account, 1, true, "")
	if err != nil || len(token) == 0 {
		t.Fatal("public Base token-transfer candidates unavailable", err)
	}
	policies := map[string]model.Asset{}
	for _, asset := range n.Assets {
		if asset.Contract != "" && a.tokenIdentity(ctx, n, asset, head.Number) == nil {
			policies[strings.ToLower(asset.Contract)] = asset
		}
	}
	rows := []model.Receipt{}
	seen := map[string]bool{}
	newer := 0
	// Check each stream's newest and oldest displayed candidate, still at most
	// four receipts, so the sample covers both sides of a moving snapshot.
	for _, id := range []string{native[0], native[len(native)-1], token[0], token[len(token)-1]} {
		if seen[id] {
			continue
		}
		seen[id] = true
		row, err := a.checkedIndexedReceipt(ctx, n, account, id, end, final, policies)
		if errors.Is(err, errHistoryAfterSnapshot) {
			newer++
			continue
		}
		if err != nil {
			t.Fatal("public candidate did not match the configured Base chain", err)
		}
		if row != nil {
			rows = append(rows, *row)
		}
	}
	if len(rows) == 0 {
		t.Fatal("public candidates produced no checked owned effects")
	}
	if target := os.Getenv("CRYPTOWALLET_PUBLIC_BASE_HISTORY_REPORT"); target != "" {
		raw, _ := json.MarshalIndent(map[string]any{"scope": "Read-only public Base Wrapped Ether predeploy; chain snapshot frozen before recent native/token candidate parsing and up to four independently RPC-checked receipts, with verified post-snapshot candidates excluded; no wallet profile/signing/funds; not complete history or a claim that every default token occurs in this sample", "address": account.Address, "head": head.Number, "nativeCandidates": len(native), "tokenCandidates": len(token), "excludedNewerCandidates": newer, "checkedEntries": rows}, "", "  ")
		if err := os.WriteFile(target, append(raw, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("PASS Base public summary/token candidates %d/%d, %d RPC-checked transaction rows, %d newer checked candidates excluded", len(native), len(token), len(rows), newer)
}

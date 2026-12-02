package nativewallet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/walletcore"
	"localwallet/internal/webui"
)

type submittedSwapAdapter struct {
	*composedIntentsAdapter
	nonce      *atomic.Uint64
	original   model.Plan
	originalTx model.Signed
	checks     int
}

func (a *submittedSwapAdapter) Submit(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.submits++
	var tx types.Transaction
	if err := tx.UnmarshalBinary(signed.Bytes); err != nil {
		return model.Receipt{}, err
	}
	from, err := types.Sender(types.NewLondonSigner(big.NewInt(1)), &tx)
	if err != nil || a.submits != 1 || from.Hex() != a.source.Address || tx.Nonce() != 7 || tx.To() == nil || tx.To().Hex() != "0x3333333333333333333333333333333333333333" || tx.Value().String() != "2000000000000000" || tx.Hash().Hex() != signed.Identity {
		return model.Receipt{}, fmt.Errorf("unexpected payment or original-byte rebroadcast")
	}
	a.original, a.originalTx = p, signed
	a.originalTx.Bytes = bytes.Clone(signed.Bytes)
	a.nonce.Store(8)
	return model.Receipt{Identity: signed.Identity, State: "SUBMITTED"}, nil
}

func (a *submittedSwapAdapter) Reconcile(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.checks++
	if p.ID != a.original.ID || signed.Identity != a.originalTx.Identity || !bytes.Equal(signed.Bytes, a.originalTx.Bytes) {
		return model.Receipt{}, fmt.Errorf("read changed the original signed payment")
	}
	return model.Receipt{Identity: signed.Identity, State: "CONFIRMED", Timestamp: time.Now().Unix()}, nil
}

func TestSubmittedOriginalIsCheckedInsideNewSwapWithoutLeavingPageOrReapprovingIt(t *testing.T) {
	folder, source, target := composedIntentsProfileData(t)
	var nonce atomic.Uint64
	nonce.Store(7)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid loopback RPC")
			w.WriteHeader(400)
			return
		}
		var result any
		switch request.Method {
		case "eth_chainId":
			result = "0x1"
		case "eth_getBlockByNumber":
			result = map[string]string{"number": "0x10", "hash": "0x" + strings.Repeat("a", 64), "timestamp": fmt.Sprintf("0x%x", time.Now().Unix()), "baseFeePerGas": "0x3b9aca00"}
		case "eth_getCode", "eth_call":
			result = "0x"
		case "eth_getTransactionCount":
			result = fmt.Sprintf("0x%x", nonce.Load())
		case "eth_maxPriorityFeePerGas":
			result = "0x1"
		case "eth_estimateGas":
			result = "0x5208"
		case "eth_getBalance":
			result = "0xde0b6b3a7640000"
		default:
			t.Error("unexpected RPC or real broadcast", request.Method)
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	defer rpc.Close()
	implementation, err := evm.NewWithEndpoints(map[string]string{source.Network: rpc.URL})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &submittedSwapAdapter{composedIntentsAdapter: &composedIntentsAdapter{Adapter: implementation, t: t, path: folder, source: source, target: target}, nonce: &nonce}
	adapters := []model.Adapter{adapter}
	for _, other := range chains.All() {
		if _, isEVM := other.(*evm.Adapter); !isEVM {
			adapters = append(adapters, other)
		}
	}
	provider := &composedIntentsAPI{}
	raw, err := os.ReadFile("../intents/routes/testdata/tokens-20261201.json")
	if err != nil || json.Unmarshal(raw, &provider.tokens) != nil {
		t.Fatal("public token fixture", err)
	}
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: folder, Environment: "mainnet"}
	session := walletcore.NewSession(child, walletcore.Services{Adapters: adapters, NewIntents: func() walletcore.IntentsClient { return provider }, VerifyIntentsQuote: composedIntentsVerify})
	defer session.Close()
	a, ui, _ := fixture(t)
	a.core, a.coreGeneration = session, session.Generation()
	a.state = snapshot{Locked: true, WalletExists: true, VaultState: "present"}
	a.active, a.networks = "group/0", nil
	session.SetOnPrompt(a.privatePrompt)
	newReview := false
	ordinaryReviews, passwordInputs, currentSwapReviews := 0, 0, 0
	ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
		reply := uiprompt.Reply{PromptID: p.ID, Accepted: true}
		switch p.Kind {
		case "input":
			if newReview {
				t.Error("new swap requested another password or unlock prompt", p.Title)
			}
			if p.Title == "Reauthenticate this transfer" {
				passwordInputs++
			} else if p.Title != "Unlock local wallet" {
				t.Error("unexpected secret prompt", p.Title)
			}
			reply.Values = []string{composedIntentsPassword}
		case "confirm":
			if strings.HasPrefix(p.Title, "Review exact Near intents swap") {
				currentSwapReviews++
				reply.Accepted = false // No new payment is sent by this test.
			} else {
				ordinaryReviews++
				if newReview {
					t.Error("swap requested approval/broadcast of an earlier source payment", p.Title)
				}
			}
		default:
			t.Error("unexpected cross-screen/pending-payment dialog", p.Kind)
		}
		return reply, nil
	}
	a.event(webui.Event{ID: "unlock"})
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	var original model.Plan
	if err := session.CallAt(session.Generation(), "prepare", model.Transfer{AccountID: source.ID, Asset: "ethereum-mainnet:native", Recipient: "0x3333333333333333333333333333333333333333", Amount: "0.002"}, &original); err != nil {
		t.Fatal(err)
	}
	a.active = "wallet/" + source.ID
	a.plan = &original
	a.paymentAction("send", original.ID)
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	if ordinaryReviews != 1 || passwordInputs != 1 || adapter.submits != 1 || adapter.checks != 0 {
		t.Fatal("original setup did not use its ordinary exact review")
	}
	newReview = true
	a.event(webui.Event{ID: "nearIntents"})
	a.event(webui.Event{ID: "intentsRefreshAssets"})
	pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
	for _, field := range []struct{ key, value string }{{"intentsSourceAccount", source.ID}, {"intentsSourceAsset", "ethereum-mainnet:native"}, {"intentsTargetAccount", target.ID}, {"intentsTargetAsset", evm.BaseUSDCAsset}, {"intentsAmount", "0.01"}, {"intentsSlippage", "0.5"}} {
		a.event(webui.Event{ID: "field/" + field.key, Value: field.value})
	}
	a.event(webui.Event{ID: "intentsQuote"})
	pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
	a.event(webui.Event{ID: "intentsReview"})
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	stored := composedIntentsStored(t, folder)
	defer stored.Destroy()
	if a.active != "intents" || adapter.checks != 1 || ordinaryReviews != 1 || passwordInputs != 1 || currentSwapReviews != 1 || adapter.prepares != 2 || adapter.submits != 1 || len(stored.Operations) != 2 {
		t.Fatal("new swap stopped, navigated, reapproved or rebroadcast the original instead of checking it")
	}
	old, fresh := stored.Operations[0], stored.Operations[1]
	if old.Plan.ID != original.ID || old.State != "CONFIRMED" || old.Signed == nil || !bytes.Equal(old.Signed.Bytes, adapter.originalTx.Bytes) || fresh.Plan.Nonce != "8" || fresh.State != "CANCELLED" || fresh.Signed != nil {
		t.Fatal("original confirmation did not preserve signed identity and prepare a fresh nonce")
	}
}

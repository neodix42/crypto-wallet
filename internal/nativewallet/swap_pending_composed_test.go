package nativewallet

// Real controller -> coordinator -> private signer regression. Only the
// provider and chain observations are fixtures; all profiles are disposable.
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/walletcore"
	"localwallet/internal/webui"
)

type pendingComposedAdapter struct {
	*composedIntentsAdapter
	prepareError error
}

func (a *pendingComposedAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	p, err := a.composedIntentsAdapter.Prepare(ctx, account, transfer)
	a.prepareError = err
	return p, err
}

func TestSwapPendingControllerResolvesOriginalThroughRealCoordinatorAndSigner(t *testing.T) {
	folder, source, target := composedIntentsProfileData(t)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid local RPC")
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
			result = "0x7"
		case "eth_maxPriorityFeePerGas":
			result = "0x1"
		case "eth_estimateGas":
			result = "0x5208"
		case "eth_getBalance":
			result = "0xde0b6b3a7640000"
		default:
			t.Error("unexpected RPC or broadcast", request.Method)
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	defer rpc.Close()
	evmAdapter, err := evm.NewWithEndpoints(map[string]string{source.Network: rpc.URL})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &pendingComposedAdapter{composedIntentsAdapter: &composedIntentsAdapter{Adapter: evmAdapter, t: t, path: folder, source: source, target: target}}
	adapters := []model.Adapter{adapter}
	for _, implementation := range chains.All() {
		if _, isEVM := implementation.(*evm.Adapter); !isEVM {
			adapters = append(adapters, implementation)
		}
	}
	provider := &composedIntentsAPI{}
	raw, err := os.ReadFile("../intents/routes/testdata/tokens-20261201.json")
	if err != nil || json.Unmarshal(raw, &provider.tokens) != nil {
		t.Fatal("public provider catalogue fixture", err)
	}
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: folder, Environment: "mainnet"}
	session := walletcore.NewSession(child, walletcore.Services{Adapters: adapters, NewIntents: func() walletcore.IntentsClient { return provider }, VerifyIntentsQuote: composedIntentsVerify})
	defer session.Close()
	a, ui, _ := fixture(t)
	a.core, a.coreGeneration = session, session.Generation()
	a.state = snapshot{Locked: true, WalletExists: true, VaultState: "present"}
	a.active, a.networks = "group/0", nil
	session.SetOnPrompt(a.privatePrompt)
	originalID := ""
	pendingChoices, economicReviews := 0, 0
	ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
		reply := uiprompt.Reply{PromptID: p.ID}
		switch p.Kind {
		case "input":
			if p.Title != "Unlock local wallet" {
				t.Error("unexpected password or replacement-payment prompt", p.Title)
			}
			reply.Accepted, reply.Values = true, []string{composedIntentsPassword}
		case "pending":
			pendingChoices++
			if originalID == "" || !strings.Contains(p.Summary, originalID) {
				t.Error("pending recovery omitted the exact original identity")
			}
			for _, choice := range p.Choices {
				if strings.Contains(strings.ToLower(choice.Label), "cancel") {
					reply.Accepted, reply.Values = true, []string{choice.ID}
					return reply, nil
				}
			}
			t.Error("original unsigned preview had no explicit cancellation")
		case "confirm":
			if strings.HasPrefix(p.Title, "Review exact Near intents swap") {
				economicReviews++
				// Exercise fresh exact review after recovery, then cancel it.
				return reply, nil
			}
			if !strings.Contains(p.Title, "Cancel") || !strings.Contains(p.Summary, originalID) {
				t.Error("unexpected original/replacement payment confirmation", p.Title)
			}
			reply.Accepted = true
		default:
			t.Error("unexpected private prompt", p.Kind)
		}
		return reply, nil
	}
	a.event(webui.Event{ID: "unlock"})
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	if a.state.Locked || len(a.errorQueue) != 0 {
		t.Fatal("fixture unlock failed")
	}
	var original model.Plan
	if err := session.CallAt(session.Generation(), "prepare", model.Transfer{AccountID: source.ID, Asset: "ethereum-mainnet:native", Recipient: "0x3333333333333333333333333333333333333333", Amount: "0.002"}, &original); err != nil {
		t.Fatalf("prepare original unsigned payment: %v; prepares=%d fixture prepare=%v", err, adapter.prepares, adapter.prepareError)
	}
	originalID = original.ID
	stored := composedIntentsStored(t, folder)
	if len(stored.Operations) != 1 || stored.Operations[0].State != "PREPARED" {
		t.Fatal("original was not durably prepared")
	}
	originalDigest := stored.Operations[0].Digest
	originalPlan, _ := json.Marshal(stored.Operations[0].Plan)
	stored.Destroy()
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
	if len(a.errorQueue) != 0 || a.intents.uncertain || adapter.prepares != 1 || adapter.submits != 0 || pendingChoices != 0 || economicReviews != 0 || provider.quotes != 1 {
		t.Fatal("known blocker became an opaque error, new preparation, quote allocation or authority", len(a.errorQueue), adapter.prepares, provider.quotes)
	}
	if text := viewText(a.intentsPage()); !strings.Contains(text, originalID) || !strings.Contains(text, source.Address) || !strings.Contains(text, "PREPARED") {
		t.Fatal("swap page did not reveal the original wallet/payment/state")
	}
	a.event(webui.Event{ID: "swapPendingResolve/intents"})
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	data := composedIntentsStored(t, folder)
	if len(data.Operations) != 1 {
		t.Fatal("explicit cancellation lost or added an original operation")
	}
	checkedPlan, _ := json.Marshal(data.Operations[0].Plan)
	if pendingChoices != 1 || data.Operations[0].Plan.ID != originalID || data.Operations[0].State != "CANCELLED" || data.Operations[0].Signed != nil || data.Operations[0].Digest != originalDigest || string(checkedPlan) != string(originalPlan) || adapter.prepares != 1 || adapter.submits != 0 {
		t.Fatal("explicit original cancellation replaced or sent a payment")
	}
	data.Destroy()
	// A new request is explicit and uses a fresh quote; recovery never resumes
	// the consumed/blocked review or signs its original prepared payment.
	a.event(webui.Event{ID: "nearIntents"})
	a.event(webui.Event{ID: "intentsQuote"})
	pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
	a.event(webui.Event{ID: "intentsReview"})
	pumpComposedIntents(t, ui, func() bool { return !a.busy })
	data = composedIntentsStored(t, folder)
	defer data.Destroy()
	if economicReviews != 1 || adapter.prepares != 2 || adapter.submits != 0 || len(data.Operations) != 2 || data.Operations[0].Plan.ID != originalID || data.Operations[0].State != "CANCELLED" || data.Operations[1].State != "CANCELLED" {
		t.Fatal("fresh swap did not reach one separately cancellable native review after resolving the original")
	}
}

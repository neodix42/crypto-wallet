package walletcore

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/btcsuite/btcd/chaincfg"
	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/btcsuite/btcd/wire"

	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

// This checks the coordinator's Bitcoin-specific dust probe and fee-budget
// adaptation. Independent transaction/script checks live in the real adapter.
type bitcoinBudgetAdapter struct {
	*maxAdapter
	requests []string
}

func (a *bitcoinBudgetAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	a.requests = append(a.requests, transfer.Amount)
	value, err := strconv.ParseInt(transfer.Amount, 10, 64)
	if err != nil || value < 546 {
		return model.Plan{}, errors.New("Bitcoin dust output")
	}
	fee := int64(100)
	if len(a.requests) > 1 {
		fee = 900
	}
	if value+fee > 10000 {
		return model.Plan{}, &bitcoin.InsufficientFeeBalanceError{MaxFee: strconv.FormatInt(fee, 10), FeeAsset: transfer.Asset}
	}
	plan, err := a.maxAdapter.Prepare(ctx, account, transfer)
	plan.MaxFee = strconv.FormatInt(fee, 10)
	return plan, err
}

func TestBitcoinMaximumRespectsDustAndReestimatesCoinSelectionFees(t *testing.T) {
	base, account := maxFeeFixture("bitcoin", "unit-testnet:BTC", "unit-testnet:BTC", "10000", "", "100", nil)
	adapter := &bitcoinBudgetAdapter{maxAdapter: base}
	plan, err := maxPlan(context.Background(), adapter, account, model.Transfer{AccountID: account.ID, Asset: "unit-testnet:BTC", Recipient: "public-Bitcoin-destination"})
	if err != nil || plan.Amount != "9100" || plan.MaxFee != "900" || !reflect.DeepEqual(adapter.requests, []string{"546", "9900", "9100"}) || adapter.submits != 0 {
		t.Fatal("Bitcoin Max ignored dust/changed UTXO fees or submitted a payment", plan, err, adapter.requests)
	}
	if code := ipc.PublicErrorCode(paymentQuoteError(&bitcoin.InsufficientFeeBalanceError{MaxFee: "900", FeeAsset: "unit-testnet:BTC"})); code != "PAYMENT_QUOTE_INSUFFICIENT_FUNDS" {
		t.Fatal("Bitcoin insufficient-funds quote lost its fixed safe category", code)
	}
}

func TestBitcoinMaximumUsesConfirmedReceiveAndChangeUTXOsWithoutBroadcast(t *testing.T) {
	adapter := bitcoin.New()
	account, err := adapter.Derive(bytes.Repeat([]byte{3}, 64), 0, "bitcoin-testnet")
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := adapter.Derive(bytes.Repeat([]byte{4}, 64), 0, account.Network)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := bitcoin.OwnedAddresses(account)
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := bitcoin.OwnedScripts(account)
	if err != nil {
		t.Fatal(err)
	}
	funding := wire.NewMsgTx(2)
	funding.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{1}, 0), []byte{0}, nil))
	funding.AddTxOut(wire.NewTxOut(50000, scripts[0]))
	funding.AddTxOut(wire.NewTxOut(70000, scripts[1]))
	var raw bytes.Buffer
	if err := funding.Serialize(&raw); err != nil {
		t.Fatal(err)
	}
	identity := funding.TxHash().String()
	blockHash := strings.Repeat("2", 64)
	status := map[string]any{"confirmed": true, "block_height": 1200, "block_hash": blockHash, "block_time": time.Now().Add(-time.Hour).Unix()}
	reads, posts := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			posts++
			t.Error("Max attempted an economic request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reads++
		switch r.URL.Path {
		case "/block-height/0":
			fmt.Fprint(w, chaincfg.TestNet3Params.GenesisHash)
		case "/blocks/tip/height":
			fmt.Fprint(w, "1234")
		case "/block-height/1234":
			fmt.Fprint(w, strings.Repeat("1", 64))
		case "/block-height/1200":
			fmt.Fprint(w, blockHash)
		case "/fee-estimates":
			fmt.Fprint(w, `{"6":2.5}`)
		case "/tx/" + identity + "/hex":
			fmt.Fprint(w, hex.EncodeToString(raw.Bytes()))
		case "/tx/" + identity + "/status":
			_ = json.NewEncoder(w).Encode(status)
		case "/tx/" + identity + "/outspend/0", "/tx/" + identity + "/outspend/1":
			fmt.Fprint(w, `{"spent":false}`)
		case "/address/" + addresses[0] + "/utxo":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"txid": identity, "vout": 0, "value": 50000, "status": status}})
		case "/address/" + addresses[1] + "/utxo":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{"txid": identity, "vout": 1, "value": 70000, "status": status}})
		default:
			t.Errorf("unexpected Bitcoin Max request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	if err := adapter.SetEndpoint(account.Network, server.URL); err != nil {
		t.Fatal(err)
	}
	plan, err := maxPlan(context.Background(), adapter, account, model.Transfer{AccountID: account.ID, Asset: account.Network + ":BTC", Recipient: recipient.Address})
	if err != nil {
		t.Fatal("Bitcoin Max failed with verified native SegWit funding", err)
	}
	value, valueErr := strconv.ParseInt(plan.Amount, 10, 64)
	fee, feeErr := strconv.ParseInt(plan.MaxFee, 10, 64)
	var payload bitcoin.Payload
	if json.Unmarshal(plan.Payload, &payload) != nil || valueErr != nil || feeErr != nil || value < 546 || fee <= 0 || value+fee != 120000 || payload.Change != 0 || len(payload.Inputs) != 2 || payload.FeeRate != 3 || adapter.ValidatePlan(plan) != nil || posts != 0 || reads == 0 {
		t.Fatal("Bitcoin Max lost receive/change funds, native fee or read-only bounds", plan, payload, reads, posts)
	}
}

package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/model"
)

func TestQNTPromotedImportKeepsOneCanonicalAsset(t *testing.T) {
	prior := model.ERC20Token{
		Network:  "ethereum-mainnet",
		Asset:    model.Asset{ID: QNTAsset, Contract: QNTContract, Symbol: "OLD", Decimals: 6},
		CodeHash: "0x" + strings.Repeat("a", 64),
	}
	if ValidateStoredTokenPolicy(prior) != nil || ValidateTokenPolicy(prior) == nil {
		t.Fatal("historical metadata should load and new imports should be rejected")
	}
	a, err := New().WithTokens([]model.ERC20Token{prior})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, n := range a.Networks() {
		for _, s := range n.Assets {
			if s.Contract != QNTContract {
				continue
			}
			found++
			if n.ID != "ethereum-mainnet" || n.ChainID != "1" || n.Testnet || s.ID != QNTAsset || s.Decimals != 18 || s.Symbol != "QNT" {
				t.Fatal("incorrect QNT network or asset identity", n.ID, s)
			}
		}
	}
	if found != 1 || len(a.tokens) != 0 {
		t.Fatal("historical import overrode or duplicated pinned QNT")
	}
}

func TestQNTEthereumERC20BalanceAndStandardTransfer(t *testing.T) {
	// Deployed Ethereum bytecode, cross-checked against Sourcify's on-chain runtime.
	code := qntRuntimeCode(t)
	precision := "0x" + hex.EncodeToString(word(big.NewInt(18)))
	rejectTransfer := false
	f := fakeNode(t, "ethereum-mainnet")
	f.intercept = func(method string, params []json.RawMessage) (any, bool) {
		switch method {
		case "eth_getCode":
			var address string
			_ = json.Unmarshal(params[0], &address)
			if address == QNTContract {
				return code, true
			}
		case "eth_call":
			var call map[string]string
			_ = json.Unmarshal(params[0], &call)
			if call["to"] == QNTContract {
				if call["data"] == callData("decimals()") {
					return precision, true
				}
				if strings.HasPrefix(call["data"], "0xa9059cbb") && rejectTransfer {
					return "0x" + strings.Repeat("0", 64), true
				}
			}
		}
		return nil, false
	}
	ctx := context.Background()
	seed := syntheticSeed()
	ac, err := f.a.Derive(seed, 0, "ethereum-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	balance, err := f.a.SpendableBalance(ctx, ac, QNTAsset)
	if err != nil || balance != "1000000000000000000000000" {
		t.Fatal("QNT spendable balance unavailable", balance, err)
	}
	const recipient = "0x1111111111111111111111111111111111111111"
	transfer := model.Transfer{AccountID: ac.ID, Asset: QNTAsset, Recipient: recipient, Amount: "1250000000000000000"}
	plan, err := f.a.Prepare(ctx, ac, transfer)
	if err != nil || plan.FeeAsset != "ethereum-mainnet:native" || plan.Asset != QNTAsset {
		t.Fatal("QNT transfer must use native ETH for gas", plan, err)
	}
	signed, err := f.a.Sign(seed, plan)
	if err != nil {
		t.Fatal(err)
	}
	var tx types.Transaction
	if err := tx.UnmarshalBinary(signed.Bytes); err != nil {
		t.Fatal(err)
	}
	wantData := "a9059cbb" + strings.Repeat("0", 24) + recipient[2:] + strings.Repeat("0", 48) + "1158e460913d0000"
	if tx.To() == nil || tx.To().Hex() != QNTContract || tx.ChainId().Cmp(big.NewInt(1)) != 0 || tx.Value().Sign() != 0 || hex.EncodeToString(tx.Data()) != wantData {
		t.Fatal("signed transaction changed QNT transfer effects")
	}
	transfer.Recipient = QNTContract
	if _, err := f.a.Prepare(ctx, ac, transfer); err == nil {
		t.Fatal("accepted a token contract as the receiving wallet")
	}
	transfer.Recipient = recipient
	rejectTransfer = true
	if _, err := f.a.Prepare(ctx, ac, transfer); err == nil {
		t.Fatal("accepted a false transfer simulation")
	}
	precision = "0x" + hex.EncodeToString(word(big.NewInt(6)))
	if _, err := f.a.SpendableBalance(ctx, ac, QNTAsset); err == nil {
		t.Fatal("accepted changed token precision")
	}
	code = "0x6000"
	if _, err := f.a.SpendableBalance(ctx, ac, QNTAsset); err == nil || !strings.Contains(err.Error(), "runtime code hash mismatch") {
		t.Fatal("accepted changed QNT runtime", err)
	}
}

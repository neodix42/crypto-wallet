package signer

import (
	"strings"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func receiptWithdrawal(account model.Account, token model.ERC20Token) ExchangeIntent {
	return ExchangeIntent{Kind: "withdraw", AccountID: account.ID, AssetID: token.Asset.ID, Fee: "0.1", FeeCoin: "SLP", ChainType: "Ethereum", ContractAddress: token.Asset.Contract, Withdrawal: &bybit.WithdrawalRequest{Coin: "SLP", Chain: "ETH", Address: account.Address, Amount: "2", ForceChain: 1, AccountType: "FUND", FeeType: 1}}
}

func TestReceiptOnlyERC20WithdrawalRequiresApprovedPolicyExactRouteAndOneUseConsent(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	token := signerToken(account.Network)
	token.Asset.Symbol = "SLP"
	if _, err := e.PrepareExchangeCurrentFunds(receiptWithdrawal(account, token)); err == nil {
		t.Fatal("untracked contract became withdrawal authority")
	}
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.ImportToken(account.ID, token); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.exchangeAsset(account.ID, token.Asset.ID); err == nil {
		t.Fatal("receiving policy widened legacy deposit/swap identity")
	}
	for _, change := range []string{"contract", "chain", "address", "coin", "account"} {
		intent := receiptWithdrawal(account, token)
		switch change {
		case "contract":
			intent.ContractAddress = "0x2222222222222222222222222222222222222222"
		case "chain":
			intent.Withdrawal.Chain, intent.ChainType = "RON", "Ronin"
		case "address":
			intent.Withdrawal.Address = "0x2222222222222222222222222222222222222222"
		case "coin":
			intent.Withdrawal.Coin = "OTHER"
		case "account":
			intent.AccountID = "unowned"
		}
		if _, err := e.PrepareExchangeCurrentFunds(intent); err == nil {
			t.Fatal("changed token/owned route prepared", change)
		}
	}
	operation, err := e.PrepareExchangeCurrentFunds(receiptWithdrawal(account, token))
	if err != nil {
		t.Fatal(err)
	}
	confirmedBefore := len(ui.summaries)
	operation, err = e.AuthorizeExchange(operation.ID)
	if err != nil || len(ui.summaries) != confirmedBefore+1 {
		t.Fatal("exact withdrawal confirmation missing", err)
	}
	last := ui.summaries[len(ui.summaries)-1]
	for _, detail := range []string{token.Asset.Contract, account.Address, "SLP", "Token decimals: 6", "Total debit including withdrawal fee: 2 SLP", "only receipt"} {
		if !strings.Contains(last, detail) {
			t.Fatal("confirmation omitted receipt identity", detail, last)
		}
	}
	if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err != nil || auth.Signature == "" {
		t.Fatal("approved receipt did not authenticate", err)
	}
	if _, err := e.ExchangeAuth(exchangeRequest(operation)); err == nil {
		t.Fatal("withdrawal POST replayed")
	}
	e.Lock()
	restarted := New(e.Files, ui, []model.Adapter{evm.New()})
	restarted.parameters = e.parameters
	t.Cleanup(restarted.Lock)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := restarted.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, asset, err := restarted.exchangeWithdrawalAsset(account.ID, token.Asset.ID); err != nil || asset != token.Asset {
		t.Fatal("registered receiving policy lost on restart", asset, err)
	}
	if _, err := restarted.ExchangeAuth(exchangeRequest(operation)); err == nil {
		t.Fatal("restart revived consumed withdrawal authority")
	}
}

func TestReceiptOnlyERC20WithdrawalRefusesChangedRegisteredDescriptorBeforeAuthentication(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	token := signerToken(account.Network)
	token.Asset.Symbol = "SLP"
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.ImportToken(account.ID, token); err != nil {
		t.Fatal(err)
	}
	op, err := e.PrepareExchangeCurrentFunds(receiptWithdrawal(account, token))
	if err != nil {
		t.Fatal(err)
	}
	op, err = e.AuthorizeExchange(op.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.data.ERC20Tokens[0].Asset.Symbol = "OTHER"
	if _, err = e.ExchangeAuth(exchangeRequest(op)); err == nil {
		t.Fatal("changed token policy authenticated an old withdrawal")
	}
}

func TestQNTWalletDefaultPreservesOnlyPreviouslyApprovedExchangeReceipt(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	token := model.ERC20Token{Network: account.Network, Asset: model.Asset{ID: evm.QNTAsset, Contract: evm.QNTContract, Symbol: "QNT", Decimals: 18}, CodeHash: "0x37a685d7f4eca5e68dbfeae3fecdd7ec467dcac37d5c0c90591de54d5ea525c1"}
	intent := receiptWithdrawal(account, token)
	intent.FeeCoin, intent.Withdrawal.Coin = token.Asset.Symbol, token.Asset.Symbol
	if _, _, err := e.exchangeAsset(account.ID, token.Asset.ID); err == nil {
		t.Fatal("QNT wallet default granted general exchange eligibility")
	}
	if _, err := e.PrepareExchangeCurrentFunds(intent); err == nil {
		t.Fatal("QNT wallet default authorized a withdrawal without the prior policy")
	}
	incorrect := token
	incorrect.CodeHash = "0x" + strings.Repeat("a", 64)
	e.data.ERC20Tokens = []model.ERC20Token{incorrect}
	if _, err := e.PrepareExchangeCurrentFunds(intent); err == nil {
		t.Fatal("mismatched historical QNT runtime authorized a withdrawal")
	}
	e.data.ERC20Tokens = []model.ERC20Token{token}
	operation, err := e.PrepareExchangeCurrentFunds(intent)
	if err != nil {
		t.Fatal("prior exact QNT receiving policy was lost", err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err != nil || auth.Signature == "" {
		t.Fatal("approved historical QNT receipt could not authenticate", err)
	}
	if _, asset, err := e.exchangeOperationAsset(operation); err != nil || asset != token.Asset {
		t.Fatal("original withdrawal no longer resolves the exact QNT receipt identity", asset, err)
	}
}

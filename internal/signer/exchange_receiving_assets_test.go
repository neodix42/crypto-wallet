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

func TestQNTWalletDefaultAllowsExactBybitWithdrawal(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	token := model.ERC20Token{Network: account.Network, Asset: model.Asset{ID: evm.QNTAsset, Contract: evm.QNTContract, Symbol: "QNT", Decimals: 18}}
	intent := receiptWithdrawal(account, token)
	intent.FeeCoin, intent.Withdrawal.Coin = token.Asset.Symbol, token.Asset.Symbol
	intent.ChainType = "Ethereum (ERC20)"
	for _, mutate := range []func(*ExchangeIntent){
		func(i *ExchangeIntent) { i.ContractAddress = evm.USDTContract },
		func(i *ExchangeIntent) { i.Withdrawal.Chain = "BASE" },
		func(i *ExchangeIntent) { i.Withdrawal.AccountType = "UTA" },
		func(i *ExchangeIntent) { i.Withdrawal.Tag = "123" },
	} {
		changed := intent
		withdrawal := *intent.Withdrawal
		changed.Withdrawal = &withdrawal
		mutate(&changed)
		if _, err := e.PrepareExchangeCurrentFunds(changed); err == nil {
			t.Fatal("changed QNT route or funding policy prepared", changed)
		}
	}
	operation, err := e.PrepareExchangeCurrentFunds(intent)
	if err != nil {
		t.Fatal("default QNT withdrawal refused without an import", err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err != nil || auth.Signature == "" {
		t.Fatal("approved QNT withdrawal could not authenticate", err)
	}
	// Previously persisted imports stay inert. An original withdrawal resolves
	// through the pinned descriptor even if old display metadata differs.
	token.CodeHash = "0x" + strings.Repeat("a", 64)
	canonical := token.Asset
	token.Asset.Symbol, token.Asset.Decimals = "OLD", 6
	e.data.ERC20Tokens = []model.ERC20Token{token}
	if _, asset, err := e.exchangeOperationAsset(operation); err != nil || asset != canonical {
		t.Fatal("original withdrawal no longer resolves the exact QNT receipt identity", asset, err)
	}
}

func TestUnregisteredERC20CanReceiveBybitWithdrawalWithExactScopedAuthority(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	token := signerToken(account.Network)
	token.Asset.Symbol = "SLP"
	intent := receiptWithdrawal(account, token)
	intent.ReceivingAsset = &token.Asset
	negative := map[string]func(*ExchangeIntent){
		"foreign wallet":           func(i *ExchangeIntent) { i.AccountID = "unowned" },
		"foreign recipient":        func(i *ExchangeIntent) { i.Withdrawal.Address = "0x2222222222222222222222222222222222222222" },
		"wrong contract":           func(i *ExchangeIntent) { i.ContractAddress = evm.USDCContract },
		"wrong chain":              func(i *ExchangeIntent) { i.Withdrawal.Chain = "BASE" },
		"wrong symbol":             func(i *ExchangeIntent) { i.ReceivingAsset.Symbol = "OTHER" },
		"wrong precision":          func(i *ExchangeIntent) { i.Withdrawal.Amount = "2.0000001" },
		"borrowed funding account": func(i *ExchangeIntent) { i.Withdrawal.AccountType = "UTA" },
		"memo":                     func(i *ExchangeIntent) { i.Withdrawal.Tag = "123" },
		"generic trade":            func(i *ExchangeIntent) { i.Kind = "swap" },
		"legacy workflow":          func(i *ExchangeIntent) { i.WizardID = "wizard" },
		"override registered token": func(i *ExchangeIntent) {
			i.AssetID, i.ContractAddress = evm.USDCAsset, evm.USDCContract
			*i.ReceivingAsset = model.Asset{ID: evm.USDCAsset, Symbol: "SLP", Decimals: 6, Contract: evm.USDCContract}
		},
	}
	for name, mutate := range negative {
		changed, asset, withdrawal := intent, *intent.ReceivingAsset, *intent.Withdrawal
		changed.ReceivingAsset, changed.Withdrawal = &asset, &withdrawal
		mutate(&changed)
		if _, err := e.PrepareExchangeCurrentFunds(changed); err == nil {
			t.Fatal("unregistered token created out-of-scope authority", name)
		}
	}
	if _, err := e.PrepareExchange(intent); err == nil {
		t.Fatal("unregistered token authorized a legacy withdrawal")
	}
	op, err := e.PrepareExchangeCurrentFunds(intent)
	if err != nil || op.ReceivingAsset == nil || *op.ReceivingAsset != token.Asset || !op.ValidReceivingAsset(account) {
		t.Fatal("exact receipt descriptor failed to prepare", err)
	}
	if len(e.TokenPolicies()) != 0 {
		t.Fatal("receipt descriptor installed a token policy")
	}
	if _, _, err = e.exchangeAsset(account.ID, token.Asset.ID); err == nil {
		t.Fatal("receipt descriptor granted wallet-linked trading access")
	}
	op.ReceivingAsset.Symbol = "MUTATED"
	op = authorizeExchange(t, e, ui, op)
	if op.ReceivingAsset.Symbol != "SLP" {
		t.Fatal("returned descriptor aliases immutable vault operation")
	}
	details := ui.summaries[len(ui.summaries)-1]
	for _, expected := range []string{token.Asset.Contract, account.Address, "Token decimals: 6", "Total debit including withdrawal fee: 2 SLP", "only authorizes receipt"} {
		if !strings.Contains(details, expected) {
			t.Fatal("withdrawal approval omitted exact receiving details", expected)
		}
	}
	request := exchangeRequest(op)
	if auth, err := e.ExchangeAuth(request); err != nil || auth.Signature == "" {
		t.Fatal("approved standalone withdrawal did not authenticate", err)
	}
	if _, err = e.ExchangeAuth(request); err == nil {
		t.Fatal("standalone withdrawal request was replayable")
	}
	e.Lock()
	restarted := New(e.Files, ui, []model.Adapter{evm.New()})
	restarted.parameters = e.parameters
	t.Cleanup(restarted.Lock)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := restarted.Unlock(); err != nil {
		t.Fatal(err)
	}
	original, err := restarted.ExchangeOperation(op.ID)
	if err != nil || original.ReceivingAsset == nil || *original.ReceivingAsset != token.Asset ||
		len(restarted.TokenPolicies()) != 0 || original.Digest != op.Digest {
		t.Fatal("restart lost the exact original receipt scope", err)
	}
	if _, _, err := restarted.exchangeOperationAsset(original); err != nil {
		t.Fatal("authorized original receipt descriptor could not be resolved", err)
	}
	if _, err := restarted.ExchangeAuth(request); err == nil {
		t.Fatal("restart restored consumed withdrawal authority")
	}
}

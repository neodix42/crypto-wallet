package nativewallet

import (
	"strings"
	"time"
	"unicode"

	"localwallet/internal/amount"
	"localwallet/internal/model"
)

// These DTOs contain public coordinator observations only. No provider endpoint,
// signing bytes, credential or arbitrary request can be supplied by this page.
type intentsAsset struct {
	AssetID  string `json:"assetId"`
	Network  string `json:"network"`
	Symbol   string `json:"symbol"`
	Decimals uint8  `json:"decimals"`
	Enabled  bool   `json:"enabled"`
	Reason   string `json:"reason"`
	Send     bool   `json:"send"`
	Receive  bool   `json:"receive"`
	Refund   bool   `json:"refund"`
}
type intentsAssetsResult struct {
	Assets     []intentsAsset `json:"assets"`
	ObservedAt int64          `json:"observedAt"`
}
type intentsQuoteRequest struct {
	SourceAccountID string `json:"sourceAccountId"`
	SourceAssetID   string `json:"sourceAssetId"`
	TargetAccountID string `json:"targetAccountId"`
	TargetAssetID   string `json:"targetAssetId"`
	Amount          string `json:"amount"`
	Slippage        string `json:"slippage"`
}
type intentsFlow struct {
	ID                  string   `json:"id"`
	State               string   `json:"state"`
	SourceAccountID     string   `json:"sourceAccountId"`
	SourceAssetID       string   `json:"sourceAssetId"`
	TargetAccountID     string   `json:"targetAccountId"`
	TargetAssetID       string   `json:"targetAssetId"`
	SourceCoin          string   `json:"sourceCoin"`
	TargetCoin          string   `json:"targetCoin"`
	Amount              string   `json:"amount"`
	Slippage            string   `json:"slippage"`
	ExpectedOutput      string   `json:"expectedOutput"`
	MinimumOutput       string   `json:"minimumOutput"`
	GasFee              string   `json:"gasFee"`
	Costs               []string `json:"costs"`
	RecipientAddress    string   `json:"recipientAddress"`
	RefundAddress       string   `json:"refundAddress"`
	ExpiresAt           int64    `json:"expiresAt"`
	Message             string   `json:"message"`
	DepositOperationID  string   `json:"depositOperationId"`
	DepositTransaction  string   `json:"depositTransaction"`
	ProviderStatus      string   `json:"providerStatus"`
	SourceState         string   `json:"sourceState,omitempty"`
	SourceObservedAt    int64    `json:"sourceObservedAt,omitempty"`
	ProviderObservedAt  int64    `json:"providerObservedAt,omitempty"`
	DeliveryTransaction string   `json:"deliveryTransaction,omitempty"`
	RefundTransaction   string   `json:"refundTransaction,omitempty"`

	AwaitingReceiptFinality bool `json:"awaitingReceiptFinality,omitempty"`
}

func intentsSafeText(value string, max int) bool {
	if len(value) > max {
		return false
	}
	for _, c := range value {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}
func intentsSafeID(value string) bool {
	return value != "" && intentsSafeText(value, 128) && !strings.ContainsAny(value, "/\\ ")
}
func (a *App) intentsAsset(accountID, assetID string) (model.Asset, bool) {
	return a.intentsAssetIncludingHidden(accountID, assetID, false)
}
func (a *App) intentsAssetIncludingHidden(accountID, assetID string, allowHidden bool) (model.Asset, bool) {
	account, owned := a.account(accountID)
	if !owned || account.Hidden && !allowHidden {
		return model.Asset{}, false
	}
	for _, asset := range a.network(account.Network).Assets {
		if asset.ID == assetID {
			return asset, true
		}
	}
	return model.Asset{}, false
}
func (a *App) validIntentsAssets(out intentsAssetsResult) bool {
	if len(out.Assets) > 200 || out.ObservedAt <= 0 || out.ObservedAt > time.Now().Unix()+60 {
		return false
	}
	seen := map[string]bool{}
	for _, entry := range out.Assets {
		if seen[entry.AssetID] || !intentsSafeText(entry.Reason, 512) {
			return false
		}
		seen[entry.AssetID] = true
		found := false
		for _, network := range a.networks {
			for _, asset := range network.Assets {
				if asset.ID == entry.AssetID && network.ID == entry.Network && asset.Symbol == entry.Symbol && asset.Decimals == entry.Decimals {
					found = true
				}
			}
		}
		if !found || entry.Enabled && (!entry.Send && !entry.Receive && !entry.Refund) {
			return false
		}
	}
	return true
}
func intentsDecimal(value string, decimals uint8, positive bool) bool {
	atomic, err := amount.Parse(value, decimals)
	return err == nil && (!positive || atomic != "0")
}
func intentsSlippage(value string) bool {
	return intentsDecimal(value, 2, false) && (intentsNumericEqual(value, "0", 2) || wizardAtMost(value, "50"))
}
func (a *App) validIntentsFlow(out intentsFlow) bool { return a.validateIntentsFlow(out, false) }
func (a *App) validateIntentsFlow(out intentsFlow, allowHidden bool) bool {
	source, sourceOK := a.account(out.SourceAccountID)
	target, targetOK := a.account(out.TargetAccountID)
	input, inputOK := a.intentsAssetIncludingHidden(out.SourceAccountID, out.SourceAssetID, allowHidden)
	output, outputOK := a.intentsAssetIncludingHidden(out.TargetAccountID, out.TargetAssetID, allowHidden)
	if !intentsSafeID(out.ID) || !sourceOK || !targetOK || !inputOK || !outputOK || out.RecipientAddress != target.Address || out.RefundAddress != source.Address || out.SourceCoin != input.Symbol || out.TargetCoin != output.Symbol || out.SourceAssetID == out.TargetAssetID || !intentsDecimal(out.Amount, input.Decimals, true) || !intentsDecimal(out.ExpectedOutput, output.Decimals, true) || !intentsDecimal(out.MinimumOutput, output.Decimals, true) || !wizardAtMost(out.MinimumOutput, out.ExpectedOutput) || !intentsSlippage(out.Slippage) || !intentsSafeText(out.State, 64) || out.State == "" || out.ExpiresAt <= 0 || len(out.Costs) > 20 || !intentsSafeText(out.Message, 1024) || !intentsSafeText(out.GasFee, 256) || !intentsSafeText(out.ProviderStatus, 128) || !intentsSafeText(out.DepositTransaction, 256) || out.DepositOperationID != "" && !intentsSafeID(out.DepositOperationID) {
		return false
	}
	for _, cost := range out.Costs {
		if !intentsSafeText(cost, 256) {
			return false
		}
	}
	if !intentsSafeText(out.SourceState, 64) || !intentsSafeText(out.DeliveryTransaction, 256) || !intentsSafeText(out.RefundTransaction, 256) || out.SourceObservedAt < 0 || out.ProviderObservedAt < 0 || out.SourceObservedAt > time.Now().Unix()+60 || out.ProviderObservedAt > time.Now().Unix()+60 || (out.SourceState != "" || out.SourceObservedAt > 0) && out.DepositOperationID == "" {
		return false
	}
	if out.AwaitingReceiptFinality {
		providerTerminal := out.State == "PROVIDER_SUCCESS" && out.ProviderStatus == "SUCCESS" || out.State == "PROVIDER_REFUNDED" && out.ProviderStatus == "REFUNDED"
		if !providerTerminal || out.DepositOperationID == "" || out.ProviderObservedAt == 0 || out.DeliveryTransaction != "" || out.RefundTransaction != "" {
			return false
		}
	}
	return true
}

// A hidden owned wallet remains recorded but cannot become a new payment
// selection. Its otherwise exact saved row must not hide compatible siblings.
func (a *App) unavailableIntentsFlow(out intentsFlow) bool {
	source, sourceOK := a.account(out.SourceAccountID)
	target, targetOK := a.account(out.TargetAccountID)
	return out.State != "PREVIEW" && sourceOK && targetOK && (source.Hidden || target.Hidden) && a.validateIntentsFlow(out, true)
}
func intentsNumericEqual(a, b string, decimals uint8) bool {
	left, err := amount.Parse(a, decimals)
	right, other := amount.Parse(b, decimals)
	return err == nil && other == nil && left == right
}
func (r intentsQuoteRequest) matches(out intentsFlow) bool {
	return r.SourceAccountID == out.SourceAccountID && r.SourceAssetID == out.SourceAssetID && r.TargetAccountID == out.TargetAccountID && r.TargetAssetID == out.TargetAssetID && intentsNumericEqual(r.Amount, out.Amount, 36) && intentsNumericEqual(r.Slippage, out.Slippage, 2)
}
func intentsKnownState(state string) bool {
	switch state {
	case "PREVIEW", "REVIEWED", "PREPARED", "SOURCE_PENDING", "WAITING", "PROCESSING", "INCOMPLETE", "PROVIDER_SUCCESS", "PROVIDER_REFUNDED", "CONFIRMED", "REFUNDED", "FAILED", "UNKNOWN":
		return true
	}
	return false
}
func intentsTerminal(state string) bool {
	return state == "CONFIRMED" || state == "REFUNDED" || state == "FAILED"
}

package walletcore

import (
	"context"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
	"sync"
	"time"
)

type intentsAPI interface {
	Tokens(context.Context) ([]oneclick.Token, error)
	Quote(context.Context, oneclick.QuoteRequest) (oneclick.QuoteResponse, error)
	Status(context.Context, string, string) (oneclick.StatusResponse, error)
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
type intentsDraft struct {
	view           intentsFlow
	request        intentsQuoteRequest
	source, target model.Account
	input, output  model.Asset
	quote          oneclick.QuoteResponse
	started        bool
	created        time.Time
}
type intentsSession struct {
	mu             sync.Mutex
	epoch          uint64
	drafts         map[string]*intentsDraft
	catalogue      []oneclick.Token
	observed       time.Time
	poll           map[string]time.Time
	attempts       map[string]int
	sourceObserved map[string]int64
	cancel         context.CancelFunc

	awaitingReceiptFinality map[string]bool
}

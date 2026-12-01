// Package oneclick implements the bounded public 1Click origin-chain swap API.
// It never owns wallet keys, API credentials, token approvals or spending authority.
package oneclick

import (
	"encoding/json"
	"errors"
)

const Endpoint = "https://1click.chaindefuser.com"
const ManagerPublicKey = "ed25519:reYaWhvwu8Jzo3WUM3zhn6VrhuMEF4eADL17qtRVifc"

var (
	ErrInvalidRequest   = errors.New("invalid 1Click request")
	ErrInvalidResponse  = errors.New("invalid 1Click response")
	ErrInvalidSignature = errors.New("invalid 1Click quote signature")
	ErrUnavailable      = errors.New("1Click service unavailable")
)

type APIError struct{ HTTPStatus int }

func (*APIError) Error() string { return "1Click rejected the request" }

type Token struct {
	AssetID         string      `json:"assetId"`
	Decimals        uint8       `json:"decimals"`
	Blockchain      string      `json:"blockchain"`
	Symbol          string      `json:"symbol"`
	ContractAddress string      `json:"contractAddress,omitempty"`
	Price           json.Number `json:"price"`
	PriceUpdatedAt  string      `json:"priceUpdatedAt"`
	CoinGeckoID     string      `json:"coingeckoId,omitempty"`
}

// Only exact-input, public origin-chain funding and owned-chain delivery/refund
// are supported. Credentials, app fees, referrals and arbitrary contract calls
// are deliberately absent from the request surface.
type QuoteRequest struct {
	Dry                bool   `json:"dry"`
	SwapType           string `json:"swapType"`
	SlippageTolerance  int    `json:"slippageTolerance"`
	OriginAsset        string `json:"originAsset"`
	DepositType        string `json:"depositType"`
	DestinationAsset   string `json:"destinationAsset"`
	Amount             string `json:"amount"`
	RefundTo           string `json:"refundTo"`
	RefundType         string `json:"refundType"`
	Recipient          string `json:"recipient"`
	RecipientType      string `json:"recipientType"`
	Deadline           string `json:"deadline"`
	Confidentiality    string `json:"confidentiality"`
	DepositMode        string `json:"depositMode,omitempty"`
	QuoteWaitingTimeMS int    `json:"quoteWaitingTimeMs,omitempty"`
}

type Quote struct {
	AmountIn           string      `json:"amountIn"`
	AmountInFormatted  string      `json:"amountInFormatted"`
	AmountInUSD        string      `json:"amountInUsd"`
	MinAmountIn        string      `json:"minAmountIn"`
	AmountOut          string      `json:"amountOut"`
	AmountOutFormatted string      `json:"amountOutFormatted"`
	AmountOutUSD       string      `json:"amountOutUsd"`
	MinAmountOut       string      `json:"minAmountOut"`
	DepositAddress     string      `json:"depositAddress,omitempty"`
	DepositMemo        string      `json:"depositMemo,omitempty"`
	Deadline           string      `json:"deadline,omitempty"`
	TimeWhenInactive   string      `json:"timeWhenInactive,omitempty"`
	TimeEstimate       json.Number `json:"timeEstimate,omitempty"`
	RefundFee          string      `json:"refundFee,omitempty"`
	WithdrawFee        string      `json:"withdrawFee,omitempty"`
}

type QuoteResponse struct {
	CorrelationID string       `json:"correlationId"`
	Timestamp     string       `json:"timestamp"`
	Signature     string       `json:"signature"`
	QuoteRequest  QuoteRequest `json:"quoteRequest"`
	Quote         Quote        `json:"quote"`
	// Preserve the complete exact signed response for encrypted transaction
	// history/disputes and independent signer verification. Never log it.
	Raw json.RawMessage `json:"-"`
}

type TransactionDetails struct {
	Hash        string `json:"hash"`
	ExplorerURL string `json:"explorerUrl"`
}
type SwapDetails struct {
	IntentHashes             []string             `json:"intentHashes"`
	NEARTxHashes             []string             `json:"nearTxHashes"`
	OriginChainTxHashes      []TransactionDetails `json:"originChainTxHashes"`
	DestinationChainTxHashes []TransactionDetails `json:"destinationChainTxHashes"`
	AmountIn                 string               `json:"amountIn,omitempty"`
	AmountOut                string               `json:"amountOut,omitempty"`
	RefundedAmount           string               `json:"refundedAmount,omitempty"`
	DepositedAmount          string               `json:"depositedAmount,omitempty"`
	WithdrawFee              string               `json:"withdrawFee,omitempty"`
	RefundReason             string               `json:"refundReason,omitempty"`
}

// Status and SwapDetails are TLS-authenticated observations, not signed by the
// quote's Ed25519 signature. On-chain receipts supply independent delivery proof.
type StatusResponse struct {
	CorrelationID string          `json:"correlationId"`
	QuoteResponse QuoteResponse   `json:"quoteResponse"`
	Status        string          `json:"status"`
	UpdatedAt     string          `json:"updatedAt"`
	SwapDetails   SwapDetails     `json:"swapDetails"`
	Raw           json.RawMessage `json:"-"`
}
type DepositSubmission struct {
	TxHash            string `json:"txHash"`
	DepositAddress    string `json:"depositAddress"`
	NearSenderAccount string `json:"nearSenderAccount,omitempty"`
	Memo              string `json:"memo,omitempty"`
}

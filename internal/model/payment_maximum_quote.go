package model

// PaymentMaximumQuote is a read-only amount observation. It contains no plan,
// signed payload, nonce, operation identity, or authorization capability.
// FeeReady=false means the separate native currency still cannot cover fees;
// the token Amount remains its verified spendable quantity.
type PaymentMaximumQuote struct {
	Account   Account `json:"account"`
	Asset     string  `json:"asset"`
	Recipient string  `json:"recipient"`
	Memo      string  `json:"memo"`
	Amount    string  `json:"amount"`
	Expires   int64   `json:"expires"`
	FeeReady  bool    `json:"feeReady"`
	FeeCode   string  `json:"feeCode,omitempty"`
}

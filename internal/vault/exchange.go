package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/amount"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
)

// ExchangeData is authenticated by the same encrypted envelope as the wallet
// root. API credentials and remote-operation history are not derived from the
// recovery phrase and are never included in public wallet snapshots.
type ExchangeData struct {
	AutomaticSwaps      []*AutomaticSwapRecord `json:"automaticSwaps,omitempty"`
	Credentials         *ExchangeCredentials   `json:"credentials,omitempty"`
	SelectedProvider    string                 `json:"selectedProvider,omitempty"`
	ProviderCredentials []*ExchangeCredentials `json:"providerCredentials,omitempty"`
	Operations          []ExchangeOperation    `json:"operations"`
	Wizard              *exchange.WizardState  `json:"wizard,omitempty"`
	WizardCredentialID  string                 `json:"wizardCredentialId,omitempty"`
}
type ExchangeCredentials struct {
	Provider   string `json:"provider,omitempty"`
	Endpoint   string `json:"endpoint"`
	APIKey     []byte `json:"apiKey"`
	Secret     []byte `json:"secret"`
	Passphrase []byte `json:"passphrase,omitempty"`
	KeyVersion int    `json:"keyVersion,omitempty"`
}
type ExchangeOperation struct {
	// CurrentFunds is an independently approved request backed by a fresh
	// selected-account balance observation. Absent preserves legacy digests.
	CurrentFunds    bool                  `json:"currentFunds,omitempty"`
	ID              string                `json:"id"`
	Kind            string                `json:"kind"`
	Endpoint        string                `json:"endpoint"`
	CredentialID    string                `json:"credentialId"`
	AccountID       string                `json:"accountId"`
	AssetID         string                `json:"assetId"`
	Payload         string                `json:"payload"`
	Digest          string                `json:"digest"`
	State           string                `json:"state"`
	CreatedAt       int64                 `json:"createdAt"`
	ExpiresAt       int64                 `json:"expiresAt"`
	ExternalID      string                `json:"externalId,omitempty"`
	RejectionCode   int64                 `json:"rejectionCode,omitempty"`
	LastPrice       string                `json:"lastPrice,omitempty"`
	Fee             string                `json:"fee,omitempty"`
	FeeCoin         string                `json:"feeCoin,omitempty"`
	ChainType       string                `json:"chainType,omitempty"`
	ContractAddress string                `json:"contractAddress,omitempty"`
	Venue           *exchange.VenueLedger `json:"venue,omitempty"`
	ReceivingAsset  *model.Asset          `json:"receivingAsset,omitempty"`
}

// ValidReceivingAsset binds a verified receiving descriptor to one owned
// Bybit Funding withdrawal. The descriptor does not register a wallet token.
func (o ExchangeOperation) ValidReceivingAsset(account model.Account) bool {
	s := o.ReceivingAsset
	provider, ok := exchange.ProviderForEndpoint(o.Endpoint)
	if s == nil || !ok || provider.ID != "bybit" || !o.CurrentFunds || o.Kind != "withdraw" || o.Venue != nil || o.LastPrice != "" ||
		account.ID == "" || account.ID != o.AccountID || account.Family != "evm" || o.AssetID != s.ID ||
		len(s.Contract) != 42 || !common.IsHexAddress(s.Contract) || common.HexToAddress(s.Contract) == (common.Address{}) ||
		common.HexToAddress(s.Contract).Hex() != s.Contract || s.ID != account.Network+":erc20:"+s.Contract ||
		!bybit.ValidCoin(s.Symbol) || s.Decimals > 77 || o.FeeCoin != "" && o.FeeCoin != s.Symbol {
		return false
	}
	var request bybit.WithdrawalRequest
	if strictjson.Decode([]byte(o.Payload), &request) != nil || bybit.ValidateWithdrawal(request) != nil ||
		request.RequestID != o.ID || request.Coin != s.Symbol || request.Address != account.Address || request.Tag != "" {
		return false
	}
	if _, err := amount.Parse(request.Amount, s.Decimals); err != nil {
		return false
	}
	chain := bybit.Chain{Chain: request.Chain, ChainType: o.ChainType, ContractAddress: o.ContractAddress}
	return exchange.ERC20ReceivingNetwork(account, chain) &&
		exchange.ValidateProviderRoute(provider.ID, account, *s, chain.Chain, chain.ChainType, chain.ContractAddress) == nil
}

func (d *ExchangeData) Selected() string {
	if d == nil || d.SelectedProvider == "" {
		return "bybit"
	}
	return d.SelectedProvider
}

func (d *ExchangeData) Credential(provider string) *ExchangeCredentials {
	if d == nil {
		return nil
	}
	if provider == "" || provider == "bybit" {
		return d.Credentials
	}
	for _, credential := range d.ProviderCredentials {
		if credential != nil && credential.Provider == provider {
			return credential
		}
	}
	return nil
}

// SetCredential updates one explicitly selected service. It does not remove
// another service's encrypted credential or any operation history.
func (d *ExchangeData) SetCredential(provider string, credential *ExchangeCredentials) {
	if provider == "" || provider == "bybit" {
		d.Credentials = credential
		return
	}
	for i, old := range d.ProviderCredentials {
		if old != nil && old.Provider == provider {
			if credential == nil {
				d.ProviderCredentials = append(d.ProviderCredentials[:i], d.ProviderCredentials[i+1:]...)
			} else {
				d.ProviderCredentials[i] = credential
			}
			return
		}
	}
	if credential != nil {
		d.ProviderCredentials = append(d.ProviderCredentials, credential)
	}
}

func (d *ExchangeData) Destroy() {
	if d.Credentials != nil {
		clear(d.Credentials.APIKey)
		clear(d.Credentials.Secret)
		clear(d.Credentials.Passphrase)
		d.Credentials = nil
	}
	for _, credential := range d.ProviderCredentials {
		if credential != nil {
			clear(credential.APIKey)
			clear(credential.Secret)
			clear(credential.Passphrase)
		}
	}
	d.ProviderCredentials = nil
	d.Operations = nil
	d.Wizard = nil
	d.WizardCredentialID = ""
	d.AutomaticSwaps = nil
}

// ExchangeDigest authenticates the immutable approval intent. Status and the
// independently obtained remote identifier are the only mutable fields.
func ExchangeDigest(o ExchangeOperation) string {
	o.Digest, o.State, o.ExternalID = "", "", ""
	o.RejectionCode = 0
	b, _ := json.Marshal(o)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func exchangeText(s string, limit int, empty bool) bool {
	return (empty || s != "") && len(s) <= limit && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}
func exchangeHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}
func ExchangeCredentialID(c *ExchangeCredentials) string {
	if c == nil {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(c.Endpoint))
	h.Write([]byte{0})
	h.Write(c.APIKey)
	return hex.EncodeToString(h.Sum(nil))
}
func validateExchange(d *ExchangeData, accounts map[string]model.Account) error {
	if d == nil {
		return nil
	}
	if len(d.Operations) > 1000 {
		return ErrFormat
	}
	if d.Wizard == nil && d.WizardCredentialID != "" || d.Wizard != nil && (!d.Wizard.Valid() || !exchangeHex(d.WizardCredentialID, 64) || accounts[d.Wizard.SourceAccount].ID == "" || d.Wizard.TradeAccount != "" && accounts[d.Wizard.TradeAccount].ID == "" || d.Wizard.WithdrawAccount != "" && accounts[d.Wizard.WithdrawAccount].ID == "") {
		return ErrFormat
	}
	if _, ok := exchange.ProviderByID(d.SelectedProvider); !ok || len(d.ProviderCredentials) > 2 {
		return ErrFormat
	}
	credentials := append([]*ExchangeCredentials{}, d.ProviderCredentials...)
	if d.Credentials != nil {
		credentials = append(credentials, d.Credentials)
	}
	seenProviders := map[string]bool{}
	for _, c := range credentials {
		if c == nil {
			return ErrFormat
		}
		provider, ok := exchange.ProviderForEndpoint(c.Endpoint)
		if !ok || c.Provider != "" && c.Provider != provider.ID || c == d.Credentials && provider.ID != "bybit" || c != d.Credentials && (provider.ID == "bybit" || c.Provider == "") || seenProviders[provider.ID] || len(c.APIKey) < 8 || len(c.APIKey) > 128 || len(c.Secret) < 16 || len(c.Secret) > 512 {
			return ErrFormat
		}
		if provider.RequiresPassphrase {
			if len(c.Passphrase) < 1 || len(c.Passphrase) > 256 || c.KeyVersion != 2 && c.KeyVersion != 3 {
				return ErrFormat
			}
		} else if len(c.Passphrase) != 0 || c.KeyVersion != 0 {
			return ErrFormat
		}
		seenProviders[provider.ID] = true
	}
	seen := map[string]bool{}
	for _, o := range d.Operations {
		provider, known := exchange.ProviderForEndpoint(o.Endpoint)
		if !known || o.CurrentFunds && provider.ID != "bybit" {
			return ErrFormat
		}
		account, owned := accounts[o.AccountID]
		walletIdentity := owned && exchangeText(o.AssetID, 256, false)
		if o.ReceivingAsset != nil {
			walletIdentity = owned && o.ValidReceivingAsset(account)
		} else if o.Venue != nil {
			walletIdentity = provider.ID == "bybit" && o.CurrentFunds && o.AccountID == "" && o.AssetID == "" && o.ChainType == "" && o.ContractAddress == "" && o.Venue.ValidPayload(o.Kind, o.ID, o.Payload)
		}
		if !exchangeHex(o.ID, 32) || seen[o.ID] || !walletIdentity || !exchangeText(o.Endpoint, 128, false) || !exchangeHex(o.CredentialID, 64) || len(o.Payload) == 0 || len(o.Payload) > 8192 || !utf8.ValidString(o.Payload) || o.CreatedAt <= 0 || o.ExpiresAt <= o.CreatedAt || o.ExpiresAt-o.CreatedAt > 600 || !exchangeText(o.ExternalID, 128, true) || !exchangeText(o.LastPrice, 80, true) || !exchangeText(o.Fee, 80, true) || !exchangeText(o.FeeCoin, 24, true) || !exchangeText(o.ChainType, 80, true) || !exchangeText(o.ContractAddress, 256, true) || o.Digest != ExchangeDigest(o) {
			return ErrFormat
		}
		seen[o.ID] = true
		if o.RejectionCode != 0 && (provider.ID != "bybit" || o.State != "FAILED" || o.ExternalID != "" || !ExchangeOperationRejectionAllowed(o.Kind, o.RejectionCode)) {
			return ErrFormat
		}
		switch o.Kind {
		case "swap", "transfer", "withdraw":
		default:
			return ErrFormat
		}
		switch o.State {
		case "PREPARED", "AUTHORIZED", "SUBMITTING", "PENDING", "UNKNOWN", "CONFIRMED", "FAILED", "CANCELLED":
		default:
			return ErrFormat
		}
	}
	return nil
}

// ExchangeRejectionAllowed is intentionally limited to documented REST
// parameter/authentication/permission failures before acceptance. A duplicate,
// timeout, HTTP failure, rate limit or undocumented code grants no release.
func ExchangeRejectionAllowed(code int64) bool {
	switch code {
	case 10001, 10003, 10004, 10005:
		return true
	case 131093, 131098, 131089:
		return true
	}
	return false
}

// The documented address-whitelist/new-address/security-lock refusals apply
// only to a withdrawal's original first POST, never to an order or transfer.
func ExchangeOperationRejectionAllowed(kind string, code int64) bool {
	if !ExchangeRejectionAllowed(code) {
		return false
	}
	switch code {
	case 131093, 131098, 131089:
		return kind == "withdraw"
	}
	return true
}

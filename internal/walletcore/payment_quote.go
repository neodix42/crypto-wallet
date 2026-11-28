package walletcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"localwallet/internal/amount"
	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
)

type paymentQuoteRequest struct {
	AccountID  strictjson.Text    `json:"accountId"`
	Asset      strictjson.Text    `json:"asset"`
	Recipient  strictjson.Text    `json:"recipient"`
	Amount     strictjson.Text    `json:"amount"`
	Memo       strictjson.Text    `json:"memo"`
	Maximum    *bool              `json:"maximum"`
	AmountOnly exchangeActionFlag `json:"amountOnly,omitempty"`
}

func (r paymentQuoteRequest) transfer() model.Transfer {
	return model.Transfer{AccountID: string(r.AccountID), Asset: string(r.Asset), Recipient: string(r.Recipient), Amount: string(r.Amount), Memo: string(r.Memo)}
}

var (
	errQuoteBalance      = errors.New("payment balance is unavailable")
	errQuoteInsufficient = errors.New("payment exceeds spendable balance and required reserves")
	errQuoteNativeFee    = errors.New("native network fee balance is insufficient")
	errQuoteUnstable     = errors.New("maximum fee estimate did not stabilize")
)

// This private error retains the already verified spendable token quantity
// when only its separate native fee currency is insufficient. It is projected
// only by the explicit read-only amount quote; ordinary quotes remain errors.
type maximumFeeAmountError struct {
	quote model.PaymentMaximumQuote
	cause error
}

func (*maximumFeeAmountError) Error() string {
	return "native fee currency is insufficient for token maximum"
}
func (e *maximumFeeAmountError) Unwrap() error      { return e.cause }
func (*maximumFeeAmountError) Is(target error) bool { return target == errQuoteNativeFee }

func tokenMaximumFeeError(adapter model.Adapter, account model.Account, transfer model.Transfer, policies map[string]model.Asset, nativeAsset, feeAsset, fee string, spendable *big.Int, cause error) error {
	selected, selectedOK := policies[transfer.Asset]
	native, nativeOK := policies[feeAsset]
	gas, feeErr := amount.Atomic(fee)
	if !selectedOK || selected.Contract == "" || !nativeOK || native.Contract != "" || feeAsset != nativeAsset || feeAsset == transfer.Asset || account.ID != transfer.AccountID || !maximumRecipientEqual(adapter, account, transfer.Recipient, transfer.Recipient) || feeErr != nil || gas.Sign() <= 0 || gas.BitLen() > 256 || spendable == nil || spendable.Sign() <= 0 || spendable.BitLen() > 256 {
		return cause
	}
	return &maximumFeeAmountError{quote: model.PaymentMaximumQuote{Account: account, Asset: transfer.Asset, Recipient: transfer.Recipient, Memo: transfer.Memo, Amount: spendable.String(), Expires: time.Now().Add(time.Minute).Unix(), FeeReady: false, FeeCode: "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT"}, cause: cause}
}

func validPaymentMaximumAmount(adapter model.Adapter, account model.Account, transfer model.Transfer, quote model.PaymentMaximumQuote) bool {
	if !reflect.DeepEqual(quote.Account, account) || quote.Asset != transfer.Asset || quote.Recipient != transfer.Recipient || quote.Memo != transfer.Memo || quote.Expires <= time.Now().Unix() || quote.Expires > time.Now().Add(time.Minute).Unix() || quote.FeeReady && quote.FeeCode != "" || !quote.FeeReady && quote.FeeCode != "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT" {
		return false
	}
	value, err := amount.Atomic(quote.Amount)
	if err != nil || value.Sign() <= 0 || value.BitLen() > 256 || adapter.ValidateAddress(account.Network, quote.Recipient) != nil {
		return false
	}
	return true
}

func validPaymentQuoteInput(t model.Transfer, maximum bool) bool {
	return t.AccountID != "" && len(t.AccountID) <= 512 && t.Asset != "" && len(t.Asset) <= 512 && t.Recipient != "" && len(t.Recipient) <= 512 && t.Recipient == strings.TrimSpace(t.Recipient) && len(t.Amount) <= 4096 && (maximum || t.Amount != "") && len(t.Memo) <= 4096 && utf8.ValidString(t.Memo) && !strings.ContainsRune(t.Memo, 0)
}

func validPaymentQuotePlan(adapter model.Adapter, account model.Account, transfer model.Transfer, plan model.Plan, maximum bool) bool {
	want, e1 := json.Marshal(account)
	got, e2 := json.Marshal(plan.Account)
	if e1 != nil || e2 != nil || !bytes.Equal(want, got) || plan.ID == "" || len(plan.ID) > 512 || plan.Asset != transfer.Asset || !maximumRecipientEqual(adapter, account, transfer.Recipient, plan.Recipient) || plan.Memo != transfer.Memo || plan.Expires <= time.Now().Unix() || plan.Expires > time.Now().Add(30*time.Minute).Unix() || !maximum && plan.Amount != transfer.Amount {
		return false
	}
	value, err := amount.Atomic(plan.Amount)
	if err != nil || value.Sign() <= 0 {
		return false
	}
	if _, err := amount.Atomic(plan.MaxFee); err != nil || adapter.ValidatePlan(plan) != nil {
		return false
	}
	selected, fee := 0, 0
	for _, network := range adapter.Networks() {
		if network.ID == account.Network {
			for _, asset := range network.Assets {
				if asset.ID == plan.Asset {
					selected++
				}
				if asset.ID == plan.FeeAsset {
					fee++
				}
			}
		}
	}
	return selected == 1 && fee == 1
}

func paymentQuoteError(err error) error {
	var evmFee *evm.InsufficientFeeBalanceError
	var tonFee *ton.InsufficientNativeFeeBalanceError
	var bitcoinFee *bitcoin.InsufficientFeeBalanceError
	switch {
	case errors.Is(err, ton.ErrRateLimited):
		return ipc.NewRequestError("TON_RPC_RATE_LIMITED")
	case errors.Is(err, errQuoteBalance):
		return ipc.NewRequestError("PAYMENT_QUOTE_BALANCE_UNAVAILABLE")
	case errors.Is(err, errQuoteNativeFee), errors.As(err, &evmFee), errors.As(err, &tonFee):
		return ipc.NewRequestError("PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT")
	case errors.Is(err, errQuoteInsufficient), errors.Is(err, evm.ErrInsufficientPendingFunds), errors.As(err, &bitcoinFee):
		return ipc.NewRequestError("PAYMENT_QUOTE_INSUFFICIENT_FUNDS")
	case errors.Is(err, errQuoteUnstable):
		return ipc.NewRequestError("PAYMENT_QUOTE_UNSTABLE")
	default:
		return ipc.NewRequestError("PAYMENT_QUOTE_UNAVAILABLE")
	}
}

func (c *core) pendingPaymentAt(message ipc.Message, epoch uint64) (any, error) {
	var request struct {
		AccountID strictjson.Text `json:"accountId"`
	}
	if strictjson.Decode(message.Body, &request) != nil || request.AccountID == "" || len(request.AccountID) > 512 {
		return nil, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
	}
	account, err := c.account(string(request.AccountID))
	if err != nil {
		return nil, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
	}
	operation, err := c.accountPaymentReservationAt(epoch, account)
	if err != nil {
		return nil, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
	}
	if operation != nil {
		public := *operation
		public.Signed = nil
		operation = &public
	}
	return struct {
		Operation *journal.Operation `json:"operation"`
	}{operation}, nil
}

// Scan bounded signer pages, then retrieve and bind the unique original record.
// This is read-only; even expired or unsigned reservations are returned intact.
func (c *core) accountPaymentReservationAt(epoch uint64, account model.Account) (*journal.Operation, error) {
	const unavailable = "payment reservation unavailable"
	cursor, revision := "", ""
	seen := map[string]bool{}
	var reservation *journal.Operation
	for pages := 0; ; pages++ {
		if pages >= 10000 {
			return nil, errors.New(unavailable)
		}
		var page journalPage
		if err := c.childCallAt(epoch, "journalPage", struct {
			AccountID string `json:"accountId"`
			Asset     string `json:"asset"`
			Cursor    string `json:"cursor"`
		}{account.ID, "", cursor}, &page); err != nil {
			return nil, errors.New(unavailable)
		}
		if len(page.Operations) > 128 || page.Total < 0 || page.Total > 10000 || page.Total < len(page.Operations) || page.Revision == "" || revision != "" && revision != page.Revision || page.Complete != (page.NextCursor == "") || !page.Complete && (len(page.Operations) == 0 || page.NextCursor == cursor) {
			return nil, errors.New(unavailable)
		}
		revision = page.Revision
		for _, operation := range page.Operations {
			if operation.Plan.ID == "" || seen[operation.Plan.ID] || operation.Plan.Account.ID != account.ID || operation.Signed != nil || len(seen) >= 10000 {
				return nil, errors.New(unavailable)
			}
			seen[operation.Plan.ID] = true
			if !journal.Terminal(operation.State) {
				if reservation != nil {
					return nil, errors.New(unavailable)
				}
				original := operation
				reservation = &original
			}
		}
		if page.Complete {
			if len(seen) != page.Total {
				return nil, errors.New(unavailable)
			}
			break
		}
		cursor = page.NextCursor
	}
	if reservation == nil {
		return nil, nil
	}
	var original journal.Operation
	if err := c.childCallAt(epoch, "operation", struct {
		ID string `json:"id"`
	}{reservation.Plan.ID}, &original); err != nil {
		return nil, errors.New(unavailable)
	}
	public := original
	public.Signed = nil
	// Visibility is presentation metadata. Compare copies so a later Hide or
	// Show cannot orphan an original reservation or rewrite its approved plan.
	originalAccount, currentAccount := original.Plan.Account, account
	originalAccount.Hidden, currentAccount.Hidden = false, false
	if !reflect.DeepEqual(public, *reservation) || !reflect.DeepEqual(originalAccount, currentAccount) || original.Digest != journal.Digest(original.Plan) {
		return nil, errors.New(unavailable)
	}
	return &original, nil
}

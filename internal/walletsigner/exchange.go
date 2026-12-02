package walletsigner

import (
	"encoding/json"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/signer"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// These methods belong only to the inherited core/signer channel. The public
// portfolio bridge has a separate, smaller coordinator-owned allowlist.
func handleExchange(e *signer.Engine, method string, raw json.RawMessage) (json.RawMessage, error) {
	var out any
	var err error
	switch method {
	case "exchangeAutomaticCompleteWithdrawal":
		var in struct {
			ID          strictjson.Text `json:"id"`
			OperationID strictjson.Text `json:"operationId"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.CompleteAutomaticWithdrawal(string(in.ID), string(in.OperationID))
		}
	case "exchangeAutomaticBalanceCheck":
		var in struct {
			WorkflowID strictjson.Text             `json:"workflowId"`
			Check      vault.AutomaticBalanceCheck `json:"check"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.RecordAutomaticBalanceCheck(string(in.WorkflowID), in.Check)
		}
	case "exchangeAutomaticSaved":
		if err = signer.DecodeBody(raw, &struct{}{}); err == nil {
			out, err = e.SavedAutomaticSwaps()
		}
	case "exchangeAutomaticResume", "exchangeAutomaticDelete":
		var in struct {
			ID strictjson.Text `json:"id"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			if method == "exchangeAutomaticDelete" {
				err = e.DeleteAutomaticSwap(string(in.ID))
			} else {
				out, err = e.ResumeAutomaticSwap(string(in.ID))
			}
		}
	case "exchangeAutomaticRecover":
		var in struct {
			Policy signer.AutomaticSwapPolicy `json:"policy"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.RecoverAutomaticSwap(in.Policy)
		}
	case "exchangeAutomaticBegin":
		var in signer.AutomaticSwapPolicy
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.BeginAutomaticSwap(in)
		}
	case "exchangeAutomaticPrepare":
		var in struct {
			WorkflowID strictjson.Text       `json:"workflowId"`
			Stage      int                   `json:"stage"`
			Intent     signer.ExchangeIntent `json:"intent"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.PrepareAutomaticExchange(string(in.WorkflowID), in.Stage, in.Intent)
		}
	case "exchangeAutomaticAuthorize", "exchangeAutomaticAdvance", "exchangeAutomaticCancel":
		var in struct {
			WorkflowID strictjson.Text `json:"workflowId"`
			ID         strictjson.Text `json:"id,omitempty"`
			Stage      int             `json:"stage,omitempty"`
			Amount     strictjson.Text `json:"amount,omitempty"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			switch method {
			case "exchangeAutomaticAuthorize":
				if in.Amount != "" {
					err = signer.ErrDenied
				} else {
					out, err = e.AuthorizeAutomaticExchange(string(in.WorkflowID), in.Stage, string(in.ID))
				}
			case "exchangeAutomaticAdvance":
				err = e.AdvanceAutomaticSwap(string(in.WorkflowID), in.Stage, string(in.ID), string(in.Amount))
			case "exchangeAutomaticCancel":
				if in.ID != "" || in.Stage != 0 || in.Amount != "" {
					err = signer.ErrDenied
				} else {
					err = e.CancelAutomaticSwap(string(in.WorkflowID))
				}
			}
		}
	case "exchangePrepareVenue":
		var in signer.VenueExchangeIntent
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.PrepareVenueExchange(in)
		}
	case "exchangeWizardDepositConfirmed":
		var in struct {
			WizardID         strictjson.Text `json:"wizardId"`
			DepositOperation strictjson.Text `json:"depositOperation"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.ConfirmExchangeWizardDeposit(string(in.WizardID), string(in.DepositOperation))
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangeWizardCancel":
		var in struct {
			ID strictjson.Text `json:"id"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.CancelExchangeWizardOperation(string(in.ID))
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangeWizardSave":
		var in exchange.WizardState
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.SaveExchangeWizard(in)
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangeStatus", "exchangeDisconnect":
		err = signer.DecodeBody(raw, &struct{}{})
		if err == nil && method == "exchangeDisconnect" {
			err = e.DisconnectExchange()
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangeConnect":
		var in struct {
			Provider strictjson.Text `json:"provider,omitempty"`
			Endpoint strictjson.Text `json:"endpoint"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.ConnectExchangeProvider(string(in.Provider), string(in.Endpoint))
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangeSelect":
		var in struct {
			Provider strictjson.Text `json:"provider"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.SelectExchange(string(in.Provider))
		}
		if err == nil {
			out, err = e.ExchangeStatus()
		}
	case "exchangePrepare", "exchangePrepareCurrentFunds":
		var in signer.ExchangeIntent
		if err = signer.DecodeBody(raw, &in); err == nil {
			if method == "exchangePrepareCurrentFunds" {
				out, err = e.PrepareExchangeCurrentFunds(in)
			} else {
				out, err = e.PrepareExchange(in)
			}
		}
	case "exchangeAuthorize", "exchangeOperation", "exchangeCancel", "exchangeCancelConfirmed":
		var in struct {
			ID strictjson.Text `json:"id"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			switch method {
			case "exchangeAuthorize":
				out, err = e.AuthorizeExchange(string(in.ID))
			case "exchangeOperation":
				out, err = e.ExchangeOperation(string(in.ID))
			case "exchangeCancel":
				err = e.CancelExchange(string(in.ID))
				if err == nil {
					out, err = e.ExchangeStatus()
				}
			case "exchangeCancelConfirmed":
				err = e.CancelExchangeConfirmed(string(in.ID))
				if err == nil {
					out, err = e.ExchangeStatus()
				}
			}
		}
	case "exchangeAuth":
		var in bybit.AuthRequest
		if err = signer.DecodeBody(raw, &in); err == nil {
			out, err = e.ExchangeAuth(in)
		}
	case "exchangeUpdate":
		var in struct {
			ID         strictjson.Text `json:"id"`
			State      strictjson.Text `json:"state"`
			ExternalID strictjson.Text `json:"externalId"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.UpdateExchange(string(in.ID), string(in.State), string(in.ExternalID))
		}
		if err == nil {
			out, err = e.ExchangeOperation(string(in.ID))
		}
	case "exchangeReject":
		var in struct {
			ID   strictjson.Text `json:"id"`
			Code int64           `json:"code"`
		}
		if err = signer.DecodeBody(raw, &in); err == nil {
			err = e.RejectExchange(string(in.ID), in.Code)
		}
		if err == nil {
			out, err = e.ExchangeOperation(string(in.ID))
		}
	default:
		return nil, signer.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

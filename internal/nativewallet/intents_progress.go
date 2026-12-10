package nativewallet

import (
	"strconv"
	"time"

	"localwallet/internal/webui"
)

// Each checkmark is backed by its own observation. Provider success does not
// establish source finality or an owned destination receipt.
func intentsProgress(flow intentsFlow) webui.Node {
	type step struct{ title, state, description string }
	steps := []step{
		{"Quote ready", "complete", "The signed quote fixes the selected assets, amount, slippage and owned receiving/refund wallets."},
		{"Source payment sent", "waiting", "Review swap requires your exact native confirmation before sending the source payment."},
		{"Source payment confirmed", "waiting", "Waiting for the original source transaction's network confirmation."},
		{"NEAR Intents processing", "waiting", "Waiting for the provider to observe and process the original deposit."},
		{"Wallet receipt verified", "waiting", "The exact incoming transaction must meet the approved minimum in your owned receiving wallet."},
	}
	switch flow.SourceState {
	case "SUBMITTED", "CONFIRMED":
		steps[1].state, steps[1].description = "complete", "The original payment was submitted. It will not be sent again by a status check."
	case "SIGNED_NOT_SUBMITTED", "SUBMITTING":
		steps[1].state, steps[1].description = "current", "The exact original payment is signed; its original submission result still needs verification."
	case "UNKNOWN", "REORGED":
		steps[1].state, steps[1].description = "unknown", "The original payment outcome is uncertain. Only its original status is checked; no replacement is sent."
	case "FAILED", "CANCELLED", "REPLACED":
		steps[1].state, steps[1].description = "failed", "The original source payment ended with status "+flow.SourceState+". No replacement is authorized."
	case "PREPARED", "AWAITING_CONFIRMATION", "":
		if flow.State != "PREVIEW" {
			steps[1].description = "The original payment is recorded. Check its status to load the verified source outcome."
		}
	default:
		steps[1].state, steps[1].description = "unknown", "Unrecognized original source status: "+flow.SourceState
	}
	if flow.SourceState == "CONFIRMED" {
		steps[2].state, steps[2].description = "complete", "The original source transaction is confirmed by its network."
	} else if steps[1].state == "complete" {
		steps[2].state, steps[2].description = "current", "The source payment is submitted; its network confirmation is still being checked."
	}
	if flow.ProviderStatus != "" {
		steps[3].state, steps[3].description = "current", "Provider report: "+flow.ProviderStatus+". This does not prove receipt in your wallet."
	}
	if flow.ProviderStatus == "SUCCESS" || flow.ProviderStatus == "REFUNDED" || flow.State == "CONFIRMED" || flow.State == "REFUNDED" {
		steps[3].state, steps[3].description = "complete", "The provider reports processing complete. The owned wallet receipt is verified separately."
	}
	if flow.State == "INCOMPLETE" {
		steps[3].state, steps[3].description = "unknown", "The provider reports an incomplete deposit. No additional payment or automatic top-up is authorized."
	}
	if flow.State == "CONFIRMED" {
		steps[4].state, steps[4].description = "complete", "The exact receiving-wallet transaction is confirmed and meets the approved minimum."
	} else if flow.State == "REFUNDED" {
		steps[4].state, steps[4].description = "complete", "The exact refund is confirmed in your owned source wallet, after the quoted refund fee."
	} else if flow.State == "PROVIDER_REFUNDED" || flow.ProviderStatus == "REFUNDED" {
		steps[4].state, steps[4].description = "current", "The provider reports a refund. Its exact incoming transaction in your source wallet is still unverified."
		if flow.AwaitingReceiptFinality {
			steps[4].description = "The matching refund is in a block and awaiting network finality."
		}
	} else if flow.State == "PROVIDER_SUCCESS" || flow.ProviderStatus == "SUCCESS" {
		steps[4].state, steps[4].description = "current", "The provider reports delivery. The exact destination transaction still needs final receipt/minimum verification."
		if flow.AwaitingReceiptFinality {
			steps[4].description = "The matching payout is in a block and awaiting network finality."
		}
	}
	completed := 0
	rows := make([]webui.Node, 0, len(steps))
	for i, step := range steps {
		if step.state == "complete" {
			completed++
		}
		r := row(label(step.title), label(step.description))
		r.ID, r.Value = "intentsStage/"+strconv.Itoa(i+1), step.state
		rows = append(rows, r)
	}
	result := node("column", "intentsProgress", "", strconv.Itoa(completed))
	result.Children = rows
	return result
}

func intentsStatusLabel(state string) string {
	switch state {
	case "PREVIEW":
		return "Ready for your review"
	case "REVIEWED", "PREPARED":
		return "Original payment prepared"
	case "SOURCE_PENDING":
		return "Checking the original source payment"
	case "WAITING":
		return "Waiting for the original deposit to be processed"
	case "PROCESSING":
		return "The provider is processing the swap"
	case "INCOMPLETE":
		return "The provider reports an incomplete deposit"
	case "PROVIDER_SUCCESS":
		return "Provider delivery reported; verifying your wallet receipt"
	case "PROVIDER_REFUNDED":
		return "Provider refund reported; verifying your source-wallet receipt"
	case "CONFIRMED":
		return "Delivery verified in your receiving wallet"
	case "REFUNDED":
		return "Refund verified in your source wallet"
	case "FAILED":
		return "Original swap stopped or failed"
	case "UNKNOWN":
		return "The original swap outcome is not yet verified"
	default:
		return "Unknown state: " + state
	}
}

func intentsObservationTime(name string, at int64) string {
	if at <= 0 {
		return name + ": not checked yet"
	}
	return name + ": " + time.Unix(at, 0).UTC().Format(time.RFC3339)
}

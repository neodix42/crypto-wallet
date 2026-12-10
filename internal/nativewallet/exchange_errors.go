package nativewallet

import (
	"strings"

	"localwallet/internal/ipc"
)

func exchangeReadReason(code string) (string, bool) {
	stage, cause, ok := ipc.ExchangeReadErrorParts(code)
	if !ok {
		return "", false
	}
	name := map[string]string{"KEY": "Checking exchange API credentials", "COIN": "Reading the selected asset's deposit and withdrawal networks", "BALANCE": "Reading exchange Funding/Unified balances", "INSTRUMENT": "Reading the selected spot pair", "TICKER": "Reading the spot price", "FEE": "Reading the account's spot trading fee", "DEPOSIT_ADDRESS": "Reading the exact network's exchange deposit address", "WALLET_FEE": "Estimating the wallet payment and native network fee"}[stage]
	var reason string
	if stage == "DEPOSIT_CREDIT" {
		name = "Verifying the original deposit's Bybit credit"
	}
	if stage == "EXECUTIONS" {
		name = "Verifying the original spot order's executed amounts and fees"
	}
	if stage == "WITHDRAWALS" {
		name = "Reading recent Bybit withdrawal requests"
	}
	if stage == "WITHDRAW_ADDRESS" {
		name = "Checking the owned withdrawal address in Bybit"
	}
	if stage == "ORDER_STATUS" {
		name = "Reading the original spot order's status"
	}
	if stage == "TRANSFER_STATUS" {
		name = "Reading the original internal transfer's status"
	}
	if strings.HasPrefix(cause, "SPOT_") {
		field := map[string]string{
			"SPOT_RESPONSE": "JSON envelope or field representation", "SPOT_PAGE": "record list", "SPOT_CURSOR": "pagination cursor",
			"SPOT_CATEGORY": "unleveraged spot category", "SPOT_IDENTITY": "original order, request or execution identity",
			"SPOT_SIDE": "Buy or Sell direction", "SPOT_ORDER_TYPE": "order type", "SPOT_ORDER_QTY": "original order quantity",
			"SPOT_MARKET_UNIT": "baseCoin or quoteCoin unit", "SPOT_LEVERAGE": "unleveraged account flag",
			"SPOT_CUM_EXEC_QTY": "cumulative executed quantity", "SPOT_CUM_EXEC_VALUE": "cumulative executed value",
			"SPOT_CUM_EXEC_FEE": "cumulative trading fee", "SPOT_AVG_PRICE": "average execution price", "SPOT_ORDER_STATUS": "order status",
			"SPOT_REJECT_REASON": "rejection field", "SPOT_EXEC_PRICE": "execution price", "SPOT_EXEC_QTY": "execution quantity",
			"SPOT_EXEC_VALUE": "execution value", "SPOT_EXEC_FEE": "execution fee", "SPOT_FEE_CURRENCY": "fee currency",
			"SPOT_EXTRA_FEES": "extra trading-fee or tax details",
		}[cause]
		reason = "Bybit's original spot-order response has a missing, invalid or inconsistent " + field + ". The original request and any acknowledged order remain recorded. Check that original swap after updating; a failed read does not prove the trade failed or authorize another order. Provider values and response JSON are not displayed."
	} else if strings.HasPrefix(cause, "BALANCE_") {
		reason = map[string]string{
			"BALANCE_SHAPE":              "Bybit's single-coin balance result or balance object is missing or has an invalid type.",
			"BALANCE_ACCOUNT_TYPE":       "Bybit's balance does not identify the requested Funding or Unified account type.",
			"BALANCE_ACCOUNT_ID":         "Bybit's optional account identifier has an invalid representation. This field is not used as ownership proof.",
			"BALANCE_MEMBER_ID":          "Bybit's balance owner UID is missing, invalid, or different from the authenticated API key's UID.",
			"BALANCE_MEMBER_ID_MISSING":  "The balance response did not include an owner UID and its signed request could not be matched to the same verified API connection. Refresh balances to obtain a new authenticated observation.",
			"BALANCE_MEMBER_ID_TYPE":     "Bybit's balance owner UID has an unsupported representation or conflicting fields. No provider values or response JSON are displayed.",
			"BALANCE_MEMBER_ID_MISMATCH": "The balance explicitly identifies a different owner from the freshly authenticated API key. The wallet refused to use that account's funds.",
			"BALANCE_COIN":               "Bybit's single-coin balance names a missing or different asset.",
			"BALANCE_WALLET":             "Bybit's walletBalance is missing or is not a valid nonnegative decimal amount.",
			"BALANCE_TRANSFER":           "Bybit's transferBalance is missing or is not a valid nonnegative decimal amount for this operation.",
			"BALANCE_SAFE":               "Bybit did not return a valid transferSafeAmount proving the amount available for withdrawal. The displayed wallet balance alone does not establish withdrawal availability.",
			"BALANCE_LTV":                "Bybit's institutional-loan transfer limit is not a valid amount for the requested Unified-to-Funding transfer.",
		}[cause]
	} else if strings.HasPrefix(cause, "DEPOSIT_RECORD_REVIEW_") {
		reason = map[string]string{"DEPOSIT_RECORD_REVIEW_NULL": "Bybit returned null instead of a review result. The original deposit's review remains unclassified.", "DEPOSIT_RECORD_REVIEW_EMPTY": "Bybit returned an empty review result. The original deposit's review remains unclassified.", "DEPOSIT_RECORD_REVIEW_TYPE": "Bybit's review result is neither an integer nor a canonical numeric string.", "DEPOSIT_RECORD_REVIEW_VALUE": "Bybit returned an unknown review state; it was not treated as approved.", "DEPOSIT_RECORD_REVIEW_SHADOW": "Bybit returned conflicting spellings of its review field."}[cause]
	} else if strings.HasPrefix(cause, "DEPOSIT_RECORD_") {
		field := map[string]string{"RESPONSE": "response envelope", "PAGE": "record list", "CURSOR": "pagination cursor", "ID": "unique record ID", "COIN": "asset", "TRANSACTION": "transaction identity", "CHAIN": "network", "AMOUNT": "amount", "ADDRESS": "receiving address", "SOURCE": "sender address", "MEMO": "memo", "STATUS": "credit status", "FEE": "reported fee", "TIME": "success time", "CONFIRMATIONS": "confirmation count", "TYPE": "deposit type", "REVIEW": "Travel Rule review"}[strings.TrimPrefix(cause, "DEPOSIT_RECORD_")]
		reason = "Bybit's deposit response has a missing, invalid or inconsistent " + field + ". Its record could not be verified. The response body and credentials are not displayed."
	} else if strings.HasPrefix(cause, "CREDIT_") {
		reason = map[string]string{"CREDIT_TRANSACTION": "The confirmed TON receipt has no checked transaction hash suitable for matching Bybit credit.", "CREDIT_COIN": "Bybit's matching deposit record names a different asset.", "CREDIT_CHAIN": "Bybit's matching deposit record names a different network.", "CREDIT_ADDRESS": "Bybit's matching deposit record has a different receiving address from the original signed deposit.", "CREDIT_SOURCE": "Bybit's matching deposit record has a different sender from the checked original wallet.", "CREDIT_MEMO": "Bybit's matching deposit record has a different memo from the original signed deposit.", "CREDIT_DUPLICATE": "Bybit returned multiple records for the same checked deposit transaction.", "CREDIT_PAGINATION": "Bybit's deposit record pages looped or exceeded the bounded lookup.", "CREDIT_AMOUNT": "Bybit's reported deposit amount is invalid or exceeds the original signed deposit.", "CREDIT_FEE": "Bybit's reported deposit fee is invalid or exceeds the deposit's conservative transfer limit."}[cause]
	} else if strings.HasPrefix(cause, "METADATA_") {
		field := map[string]string{"METADATA_IDENTITY": "network identity/contract", "METADATA_DUPLICATE_CHAIN": "duplicate network identifiers", "METADATA_FLAGS": "deposit/withdrawal availability flags", "METADATA_DEPOSIT_LIMIT": "minimum deposit", "METADATA_WITHDRAWAL_LIMIT": "withdrawal minimum, maximum or fee", "METADATA_PRECISION": "network decimal precision", "METADATA_CONFIRMATIONS": "deposit/security confirmation counts"}[cause]
		reason = "Bybit's selected coin/network metadata has missing or invalid " + field + ". The wallet cannot safely use that route. Other fully validated networks remain available; the response body and credentials are not logged or displayed."
	} else if strings.HasPrefix(cause, "BYBIT_") {
		number := strings.TrimPrefix(cause, "BYBIT_")
		reason = "Bybit returned API code " + number + ". "
		switch number {
		case "10003", "10007", "-2015":
			reason += "The API key was not accepted. Select the region where the key was created and check that it is active."
		case "10004":
			reason += "The request signature was rejected. Reconnect with the matching system-generated API key and API secret."
		case "10005":
			reason += "This API key lacks permission for this endpoint. Check its Spot and Wallet permissions and any symbol restrictions. Deposit does not require spot-market or trading-fee access."
		case "10008", "10028", "100028":
			reason += "This endpoint is unavailable for the account mode. Spot trading uses a Unified account; an on-chain deposit is a separate operation."
		case "10009", "10010":
			reason += "Bybit rejected the client's IP address. Check the key's IP restrictions and Bybit account access."
		case "10002", "-1":
			reason += "The request timestamp is outside Bybit's accepted window. The app adjusts signed requests using Bybit server time; refresh the connection to try a new read. Network delays or server-time differences can cause this even when the PC clock is correct. Saved API credentials are retained."
		case "10006", "429":
			reason += "The service rate limit was reached. Wait before refreshing."
		case "10001", "131001", "131002":
			reason += "The service rejected the selected asset, account or request. Check that this asset and network are available for the selected Bybit region."
		case "131093":
			reason += "This exact withdrawal address is not in Bybit's whitelist. Its address spelling, network and memo must match the saved entry."
		case "131098":
			reason += "Bybit currently blocks withdrawals to this newly added address. Check the new-address withdrawal lock in Bybit."
		case "131089":
			reason += "Bybit reports a 24-hour withdrawal restriction after a sensitive account-security change."
		default:
			reason += "Check this numeric code with Bybit for the selected region, asset and account. The provider's private response text is not displayed."
		}
	} else if strings.HasPrefix(cause, "PAYMENT_QUOTE_") || strings.HasPrefix(cause, "EVM_PAYMENT_") || cause == "TON_RPC_RATE_LIMITED" {
		reason = safeError(ipc.NewRequestError(cause))
	} else {
		reason, ok = detailedError(cause)
		if !ok {
			reason = "The read failed without a classified public reason. No provider message, credentials or response body is exposed."
		}
	}
	if stage == "WALLET_FEE" {
		reason += " Exchange Funding holdings are separate from the source wallet. If the funds were already deposited, open the saved swap and Resume, or select that original payment under Deposit to use before estimating."
	}
	return name + " failed.\n\n" + reason + "\n\nThis read did not authorize a wallet payment, trade or withdrawal. It does not resolve any older pending operation.", true
}

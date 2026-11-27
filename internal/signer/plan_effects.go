package signer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"localwallet/internal/strictjson"
)

const invalidPlanEffects = "Invalid effects — approval must be rejected"
const maxReadablePlanPayload = 64 << 10

type planEffectField struct {
	key, label, kind string
	optional         bool
	children         []planEffectField
}

// readablePlanEffects formats only the reviewed payment payload schemas. The
// adapter still validates/authorizes the immutable plan; this function neither
// normalizes its bytes nor interprets user memo/comment strings as structures.
// Unknown fields or shapes produce no partial approval description.
func readablePlanEffects(payload json.RawMessage) string {
	if len(payload) == 0 || len(payload) > maxReadablePlanPayload || !utf8.Valid(payload) || !validEffectEscapes(payload) {
		return invalidPlanEffects
	}
	var object map[string]json.RawMessage
	if strictjson.Decode(payload, &object) != nil || object == nil || len(object) == 0 || len(object) > 32 {
		return invalidPlanEffects
	}
	scalar := func(key, label, kind string) planEffectField {
		return planEffectField{key: key, label: label, kind: kind}
	}
	var fields []planEffectField
	switch {
	case object["chainId"] != nil:
		fields = []planEffectField{
			scalar("chainId", "Chain ID", "string"), scalar("to", "Transaction destination", "string"), scalar("value", "Native value (atomic units)", "string"), scalar("data", "Encoded call data", "string"),
			scalar("gas", "Gas limit", "string"), scalar("feeCap", "Maximum fee per gas (wei)", "string"), scalar("tipCap", "Priority fee cap per gas (wei)", "string"),
			scalar("dataFeeReserve", "Data fee reserve (wei)", "string"), scalar("operatorFeeReserve", "Operator fee reserve (wei)", "string"),
			scalar("stateBlock", "Observed block (RPC quantity)", "string"), scalar("stateHash", "Observed block hash", "string"), scalar("stateTime", "Observed block time (RPC quantity)", "string"),
		}
	case object["rawTransactionBCS"] != nil:
		fields = []planEffectField{scalar("version", "Payload version", "number"), scalar("rawTransactionBCS", "Unsigned transaction bytes (BCS hex)", "string"), scalar("maxGasUnits", "Maximum gas units", "string"), scalar("gasUnitPrice", "Gas unit price (octas)", "string"), scalar("ledgerVersion", "Observed ledger version", "string"), scalar("prepared", "Prepared at (Unix seconds)", "number")}
	case object["blockHash"] != nil:
		fields = []planEffectField{scalar("version", "Payload version", "number"), scalar("blockHash", "Observed block hash", "string"), scalar("blockHeight", "Observed block height", "string"), scalar("protocol", "Protocol version", "string"), scalar("gas", "Prepaid gas units", "string"), scalar("gasPrice", "Gas price (yoctoNEAR per gas unit)", "string"), scalar("storageReserve", "Storage reserve (yoctoNEAR)", "string"), scalar("recipientExists", "Recipient account exists", "bool"), scalar("prepared", "Prepared at (Unix seconds)", "number"), scalar("feePolicy", "Fee policy", "string")}
	case object["seqno"] != nil:
		fields = []planEffectField{scalar("seqno", "Wallet sequence number", "number"), scalar("deploy", "Deploy wallet", "bool"), scalar("bounce", "Bounce enabled", "bool"), scalar("sourceBalance", "Observed source balance (nanoGRAM)", "string"), scalar("estimatedFee", "Estimated fee (nanoGRAM)", "string"), scalar("storageReserve", "Storage reserve (nanoGRAM)", "string"), scalar("sourceDataHash", "Source account data hash", "string"), scalar("masterSeqno", "Observed masterchain sequence number", "number")}
		fields = append(fields, planEffectField{key: "kind", label: "Operation kind", kind: "string", optional: true})
	case object["action"] != nil:
		fields = []planEffectField{{key: "action", label: "Transfer action", kind: "object", children: []planEffectField{scalar("type", "Action type", "string"), scalar("signatureChainId", "Signature chain ID", "string"), scalar("hyperliquidChain", "Hyperliquid chain", "string"), scalar("destination", "Destination", "string"), scalar("token", "Exact token identity", "string"), scalar("amount", "Amount", "string"), scalar("time", "Action time (Unix milliseconds)", "number")}}, scalar("recipientRole", "Recipient role", "string"), scalar("sourceRole", "Source role", "string"), scalar("sourceAbstraction", "Source account abstraction", "string"), scalar("stateTime", "Observed state time (Unix milliseconds)", "number")}
	default:
		return invalidPlanEffects
	}
	var text strings.Builder
	if !writePlanEffectFields(&text, object, fields, 0) || text.Len() > 2*maxReadablePlanPayload {
		return invalidPlanEffects
	}
	return strings.TrimSuffix(text.String(), "\n")
}

func writePlanEffectFields(text *strings.Builder, object map[string]json.RawMessage, fields []planEffectField, depth int) bool {
	if depth > 4 || len(object) > 32 {
		return false
	}
	known := make(map[string]bool, len(fields))
	for _, field := range fields {
		known[field.key] = true
		raw, exists := object[field.key]
		if !exists {
			if field.optional {
				continue
			}
			return false
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if decoder.Decode(&value) != nil {
			return false
		}
		var displayed string
		switch field.kind {
		case "string":
			v, ok := value.(string)
			if !ok {
				return false
			}
			displayed = v
			if v == "" {
				displayed = "(empty string)"
			} else if strings.IndexFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
				displayed = strconv.Quote(v)
			}
		case "number":
			v, ok := value.(json.Number)
			if !ok {
				return false
			}
			displayed = v.String()
		case "bool":
			v, ok := value.(bool)
			if !ok {
				return false
			}
			displayed = strconv.FormatBool(v)
		case "object":
			var nested map[string]json.RawMessage
			if strictjson.Decode(raw, &nested) != nil || nested == nil {
				return false
			}
			fmt.Fprintf(text, "%s%s:\n", strings.Repeat("  ", depth), field.label)
			if !writePlanEffectFields(text, nested, field.children, depth+1) {
				return false
			}
			continue
		default:
			return false
		}
		fmt.Fprintf(text, "%s%s: %s\n", strings.Repeat("  ", depth), field.label, displayed)
	}
	for key := range object {
		if !known[key] {
			return false
		}
	}
	return true
}

// encoding/json replaces unmatched UTF-16 surrogates with U+FFFD. Reject them
// rather than silently changing an exact field value in an approval display.
func validEffectEscapes(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		value, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
		if value >= 0xd800 && value <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

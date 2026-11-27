package signer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func readableEffectsFixtures() map[string]string {
	return map[string]string{
		"evm":       `{"chainId":"8453","to":"0x1111111111111111111111111111111111111111","value":"900719925474099312345678901234567890","data":"0xdeadbeef","gas":"21000","feeCap":"2000000001","tipCap":"1","dataFeeReserve":"0","operatorFeeReserve":"17","stateBlock":"0x123","stateHash":"0xabcdef","stateTime":"0x456"}`,
		"aptos":     `{"version":1,"rawTransactionBCS":"abcd0011","maxGasUnits":"2000","gasUnitPrice":"100","ledgerVersion":"9007199254740993","prepared":1700000000}`,
		"near":      `{"version":1,"blockHash":"public-hash","blockHeight":"123","protocol":"74","gas":"30000000000000","gasPrice":"100000000","storageReserve":"123456789012345678901234","recipientExists":true,"prepared":1700000000,"feePolicy":"protocol-assessed fee"}`,
		"ton":       `{"seqno":42,"deploy":false,"bounce":true,"sourceBalance":"12345678901234567890","estimatedFee":"123456","storageReserve":"10000000","sourceDataHash":"public-data-hash","masterSeqno":9007199254740993}`,
		"hypercore": `{"action":{"type":"sendAsset","signatureChainId":"0xa4b1","hyperliquidChain":"Mainnet","destination":"0x1111111111111111111111111111111111111111","token":"HYPE","amount":"1.23456789","time":18446744073709551615},"recipientRole":"existing-user","sourceRole":"user","sourceAbstraction":"unified","stateTime":9007199254740993}`,
	}
}

func TestReadablePlanEffectsPreserveEveryValueWithoutSerializedObjectDump(t *testing.T) {
	for name, raw := range readableEffectsFixtures() {
		t.Run(name, func(t *testing.T) {
			payload := json.RawMessage(raw)
			before := bytes.Clone(payload)
			text := readablePlanEffects(payload)
			if text == invalidPlanEffects || strings.Contains(text, `{"`) || strings.Contains(text, `":"`) || !bytes.Equal(payload, before) {
				t.Fatal("known payload was rejected, dumped or changed", text)
			}
			var object map[string]any
			decoder := json.NewDecoder(strings.NewReader(raw))
			decoder.UseNumber()
			_ = decoder.Decode(&object)
			var check func(map[string]any)
			check = func(values map[string]any) {
				for _, value := range values {
					switch v := value.(type) {
					case string:
						if !strings.Contains(text, v) {
							t.Error("field value omitted", v)
						}
					case json.Number:
						if !strings.Contains(text, v.String()) {
							t.Error("number precision/lexeme changed", v)
						}
					case bool:
						if v && !strings.Contains(text, "true") || !v && !strings.Contains(text, "false") {
							t.Error("boolean value omitted")
						}
					case map[string]any:
						check(v)
					default:
						t.Fatal("unhandled fixture type")
					}
				}
			}
			check(object)
		})
	}
	if text := readablePlanEffects(json.RawMessage(readableEffectsFixtures()["evm"])); !strings.Contains(text, "Maximum fee per gas (wei): 2000000001") || !strings.Contains(text, "Native value (atomic units): 900719925474099312345678901234567890") {
		t.Fatal("exact economic fields lost their readable labels", text)
	}
}

func TestReadablePlanEffectsRejectUnknownInvalidOrOversizedDataWithoutEcho(t *testing.T) {
	valid := readableEffectsFixtures()["evm"]
	for _, payload := range []string{"", `null`, `[]`, `{}`, `{"PRIVATE":1}`, valid + " trailing", strings.Replace(valid, `"gas":"21000"`, `"gas":null`, 1), strings.Replace(valid, `"gas":"21000"`, `"gas":21000`, 1), strings.Replace(valid, `"gas":"21000",`, "", 1), strings.Replace(valid, `"gas":"21000"`, `"gas":"1","gas":"2"`, 1), strings.TrimSuffix(valid, "}") + `,"PRIVATE":"secret"}`, strings.Repeat("[", 40) + strings.Repeat("]", 40), strings.Repeat(" ", maxReadablePlanPayload+1), strings.Replace(valid, "0xdeadbeef", `\ud800`, 1), strings.Replace(valid, "0xdeadbeef", `\udc00`, 1), string([]byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'})} {
		if got := readablePlanEffects(json.RawMessage(payload)); got != invalidPlanEffects {
			t.Fatal("unsafe/unknown payload produced partial approval details", got)
		}
	}
	hyper := readableEffectsFixtures()["hypercore"]
	if got := readablePlanEffects(json.RawMessage(strings.Replace(hyper, `"type":"sendAsset"`, `"type":"a","type":"b"`, 1))); got != invalidPlanEffects {
		t.Fatal("duplicate nested fields accepted")
	}
}

func TestReadablePlanEffectsKeepOpaqueJSONLikeTextAndExactNumberLexemes(t *testing.T) {
	near := strings.Replace(readableEffectsFixtures()["near"], `"protocol-assessed fee"`, `"{\"memo\":\"actual user text\"}"`, 1)
	if text := readablePlanEffects(json.RawMessage(near)); !strings.Contains(text, `Fee policy: {"memo":"actual user text"}`) {
		t.Fatal("opaque text was parsed, rewritten or discarded", text)
	}
	hyper := strings.Replace(readableEffectsFixtures()["hypercore"], `9007199254740993`, `9.007199254740993e+15`, 1)
	if text := readablePlanEffects(json.RawMessage(hyper)); !strings.Contains(text, `9.007199254740993e+15`) || !strings.Contains(text, `18446744073709551615`) {
		t.Fatal("numeric lexeme was rounded or normalized", text)
	}
	evm := strings.Replace(readableEffectsFixtures()["evm"], `0xdeadbeef`, `\ud83d\ude00`, 1)
	if text := readablePlanEffects(json.RawMessage(evm)); !strings.Contains(text, "😀") {
		t.Fatal("valid Unicode field changed", text)
	}
}

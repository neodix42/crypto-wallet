package bitcoin

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/btcsuite/btcd/wire"
)

func TestBitcoinWireCountsAreBoundToAvailableBytesBeforeAllocation(t *testing.T) {
	var count bytes.Buffer
	_ = wire.WriteVarInt(&count, 0, 500_000)
	tooManyInputs := append([]byte{2, 0, 0, 0}, count.Bytes()...)
	tooManyInputs = append(tooManyInputs, 0, 0, 0, 0)
	// The smallest witness transaction has a single input and output. Only
	// the witness item count is enormous; no item bytes follow it.
	witness := append([]byte{2, 0, 0, 0, 0, 1, 1}, make([]byte, 36)...)
	witness = append(witness, 0, 0xff, 0xff, 0xff, 0xff, 1)
	witness = append(witness, make([]byte, 8)...)
	witness = append(witness, 0)
	count.Reset()
	_ = wire.WriteVarInt(&count, 0, 4_000_000)
	witness = append(witness, count.Bytes()...)
	witness = append(witness, 0, 0, 0, 0)
	for _, raw := range [][]byte{
		nil,
		{2, 0, 0, 0, 0, 2},       // Unsupported witness flag.
		{2, 0, 0, 0, 0xfd, 1, 0}, // Noncanonical varint.
		tooManyInputs,
		witness,
		bytes.Repeat([]byte{0}, MaxPayloadBytes+1),
	} {
		if preflightRawTransaction(raw) == nil {
			t.Fatal("hostile count or invalid layout passed bounded preflight")
		}
		if _, err := DecodeTransaction(raw); err == nil {
			t.Fatal("hostile count reached an accepted transaction")
		}
	}
	if allocations := testing.AllocsPerRun(100, func() { _ = preflightRawTransaction(witness) }); allocations != 0 {
		t.Fatal("hostile witness preflight allocated from untrusted counts", allocations)
	}
}

func FuzzBitcoinWireBounds(f *testing.F) {
	f.Add([]byte{2, 0, 0, 0, 0, 1})
	_, _, plan := signingPlan(f, 5, true)
	var payload Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	raw, _ := hex.DecodeString(payload.Inputs[0].PreviousTx)
	f.Add(raw)
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > MaxPayloadBytes {
			return
		}
		if preflightRawTransaction(raw) == nil {
			_, _ = DecodeTransaction(raw)
		}
	})
}

package near

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

// Only structural cursor parsing runs here. Account/provider identity, frozen
// FINAL head and token-runtime checks remain mandatory in historicalFairPosition
// and are covered by the RPC fixture regressions, without network use in fuzzing.
func FuzzNEARFairHistoryCursor(f *testing.F) {
	for _, tokens := range []bool{false, true} {
		p := historicalFairPosition{Version: 2, Position: historicalPosition{Version: 1, Binding: strings.Repeat("a", 64), Head: historyHash(23), Height: "12345", Before: "1700000000000000001", Pinned: true}, Streams: []historicalStreamPosition{{Phase: "txns", Next: base64.StdEncoding.EncodeToString([]byte("original-keyset"))}, {Phase: "receipts", Next: base64.StdEncoding.EncodeToString([]byte("original-receipt-keyset"))}}}
		if tokens {
			p.Streams = append(p.Streams, historicalStreamPosition{Phase: "ft-txns", Done: true})
			p.Position.Tokens = 3
		}
		encoded, err := encodeHistoricalFairPosition(p)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(encoded, tokens)
		for _, raw := range []string{`{}`, `{"version":2,"version":1}`, `{"version":2,"streams":null}`, `{"version":2,"streams":[{"phase":"https://untrusted.invalid"}]}`} {
			f.Add(base64.RawURLEncoding.EncodeToString([]byte(raw)), tokens)
		}
	}
	f.Add("", false)
	f.Add(strings.Repeat("A", 4097), true)
	f.Fuzz(func(t *testing.T, cursor string, tokens bool) {
		expected := []historicalStreamPosition{{Phase: "txns"}, {Phase: "receipts"}}
		if tokens {
			expected = append(expected, historicalStreamPosition{Phase: "ft-txns"})
		}
		got, err := decodeHistoricalFairPosition(cursor, expected)
		if err != nil {
			return
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(cursor) > 4096 || len(raw) > 3072 || base64.RawURLEncoding.EncodeToString(raw) != cursor || got.Version != 2 || got.Position.Version != 1 || !got.Position.Pinned || got.Position.Phase != "" || got.Position.Next != "" || len(got.Streams) != len(expected) {
			t.Fatal("noncanonical or detached structural cursor accepted")
		}
		active := false
		for i, stream := range got.Streams {
			if stream.Phase != expected[i].Phase || stream.Done && stream.Next != "" || !stream.Done && stream.Next == "" || len(stream.Next) > 1024 {
				t.Fatal("stream identity, completion or provider position bound changed")
			}
			if stream.Next != "" {
				key, err := base64.StdEncoding.DecodeString(stream.Next)
				if err != nil || len(key) == 0 || base64.StdEncoding.EncodeToString(key) != stream.Next {
					t.Fatal("invalid provider keyset position accepted")
				}
			}
			active = active || !stream.Done
		}
		if !active {
			t.Fatal("exhausted scan gained a continuation")
		}
		// Canonical encoding must retain all independent positions and the exact
		// frozen context. It cannot drop a stream to fit the response-size bound.
		roundtrip, err := encodeHistoricalFairPosition(got)
		if err != nil {
			return // verbose but structurally valid input can exceed canonical budget
		}
		again, err := decodeHistoricalFairPosition(roundtrip, expected)
		if err != nil || !reflect.DeepEqual(again, got) {
			t.Fatal("canonical roundtrip lost an index position")
		}
	})
}

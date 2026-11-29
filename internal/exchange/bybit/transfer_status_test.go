package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestTransferStatusReadCursorMetadata(t *testing.T) {
	// Bybit documents a nonempty nextPageCursor even on a one-record page.
	// The UUID-filtered record supplies proof; the cursor supplies no status.
	for _, cursor := range []string{"", "eyJtaW5JRCI6MTM1ODQ2OCwibWF4SUQiOjEzNTg0Njh9", strings.Repeat("a", 1024)} {
		for _, status := range []string{"absent", "SUCCESS", "PENDING", "FAILED", "STATUS_UNKNOWN"} {
			t.Run(status+"/"+strconvInt(len(cursor)), func(t *testing.T) {
				rows := []TransferRecord{}
				if status != "absent" {
					rows = append(rows, TransferRecord{TransferID: fixtureUUID, Coin: "APT", Amount: "1.23456789", FromAccountType: "UNIFIED", ToAccountType: "FUND", Timestamp: "1700000000000", Status: status})
				}
				raw, err := json.Marshal(map[string]any{"list": rows, "nextPageCursor": cursor})
				if err != nil {
					t.Fatal(err)
				}
				client := testClient(t, "{}")
				reads := 0
				client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
					reads++
					if request.Method != "GET" || request.URL.Path != "/v5/asset/transfer/query-inter-transfer-list" || request.URL.RawQuery != "limit=50&transferId="+fixtureUUID {
						t.Error("status read changed the exact UUID filter or attempted another request", request.Method, request.URL)
					}
					return resultResponse(string(raw)), nil
				})
				result, err := client.TransferStatus(context.Background(), fixtureUUID)
				if err != nil || reads != 1 {
					t.Fatal("valid cursor metadata prevented an exact transfer lookup", result, err, reads)
				}
				if status == "absent" {
					if result != nil {
						t.Fatal("cursor invented a missing transfer", result)
					}
				} else if result == nil || *result != rows[0] {
					t.Fatal("cursor changed the original transfer record", result)
				}
			})
		}
	}
}

func TestTransferStatusReadRejectsMalformedCursorAndAmbiguousRows(t *testing.T) {
	row := TransferRecord{TransferID: fixtureUUID, Coin: "APT", Amount: "1", FromAccountType: "UNIFIED", ToAccountType: "FUND", Status: "SUCCESS"}
	for _, scenario := range []string{"oversized-cursor", "control-in-cursor", "duplicate-record", "foreign-id", "missing-list", "null-list"} {
		t.Run(scenario, func(t *testing.T) {
			result := map[string]any{"list": []TransferRecord{row}, "nextPageCursor": "valid/page=1+2"}
			switch scenario {
			case "oversized-cursor":
				result["nextPageCursor"] = strings.Repeat("a", 1025)
			case "control-in-cursor":
				result["nextPageCursor"] = "invalid\ncursor"
			case "duplicate-record":
				result["list"] = []TransferRecord{row, row}
			case "foreign-id":
				foreign := row
				foreign.TransferID = "00000000-0000-0000-0000-000000000001"
				result["list"] = []TransferRecord{foreign}
			case "missing-list":
				delete(result, "list")
			case "null-list":
				result["list"] = nil
			}
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if record, err := testClient(t, string(raw)).TransferStatus(context.Background(), fixtureUUID); !errors.Is(err, ErrInvalidResponse) || record != nil {
				t.Fatal("invalid cursor or record established transfer status", record, err)
			}
		})
	}
}

package nativewallet

import (
	"strings"
	"testing"

	"localwallet/internal/model"
)

const maximumDisplayAtomic = "115792089237316195423570985008687907853269984665640564039457584007913129639935"

func TestOverviewBalanceFormatsFourPlacesWithExactHalfUpRounding(t *testing.T) {
	for _, test := range []struct {
		name, value, want string
		decimals          uint8
	}{
		{"zero", "0", "0.0000", 18},
		{"integer asset", "42", "42.0000", 0},
		{"two-place asset", "12.3", "12.3000", 2},
		{"two-place minimum", "0.01", "0.0100", 2},
		{"four-place asset", "12.3456", "12.3456", 4},
		{"eight-place below tie", "0.00004999", "0.0000", 8},
		{"eight-place tie", "0.00005", "0.0001", 8},
		{"eighteen-place asset", "1.123456789012345678", "1.1235", 18},
		{"even tie rounds up", "1.23445", "1.2345", 8},
		{"odd tie rounds up", "1.23455", "1.2346", 8},
		{"carry into integer", "9.99995", "10.0000", 8},
		{"beyond float integer precision", "9007199254740993.12345", "9007199254740993.1235", 18},
		{"maximum integer remains exact", maximumDisplayAtomic, maximumDisplayAtomic + ".0000", 0},
		{"maximum supported precision", "1." + maximumDisplayAtomic[1:], "1.1579", 77},
		{"minimum supported fraction", "0." + strings.Repeat("0", 76) + "1", "0.0000", 77},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := formatOverviewBalance(test.value, test.decimals)
			if err != nil || got != test.want {
				t.Fatalf("formatOverviewBalance(%q, %d) = %q, %v; want %q", test.value, test.decimals, got, err, test.want)
			}
		})
	}
}

func TestOverviewBalanceRejectsInvalidValuesRatherThanInventingZero(t *testing.T) {
	for _, test := range []struct {
		value    string
		decimals uint8
	}{
		{"", 18}, {"Unknown", 18}, {"-1", 18}, {"+1", 18}, {"01", 18},
		{"1.", 18}, {".1", 18}, {"1e-4", 18}, {"1,000", 18}, {"1 000", 18},
		{"0.123", 2}, {"1", 78},
		{maximumDisplayAtomic[:len(maximumDisplayAtomic)-1] + "6", 0},
	} {
		if got, err := formatOverviewBalance(test.value, test.decimals); err == nil || got != "" {
			t.Fatalf("invalid overview amount %q/%d became %q, %v", test.value, test.decimals, got, err)
		}
	}
}

func TestOverviewBalanceHoverRetainsFullValueAndNetworkWalletPrecision(t *testing.T) {
	a, _, _ := fixture(t)
	account := ethAccount(t, a)
	native := a.network(account.Network).Assets[0]
	var token model.Asset
	for _, asset := range a.network(account.Network).Assets {
		if asset.Contract != "" && asset.Decimals == 6 {
			token = asset
			break
		}
	}
	if token.ID == "" {
		t.Fatal("fixture has no six-decimal token")
	}
	a.balances[account.ID] = []model.Balance{
		{Asset: native.ID, Atomic: "1234567890123456789", State: "provider-observed", At: "public-precision-block"},
		{Asset: token.ID, Atomic: "123456789", State: "provider-observed", At: "public-token-block"},
	}
	a.fields["asset/"+account.ID] = token.ID
	row, found := findNode(a.groupPage(0).Nodes, "open/"+account.ID)
	if !found || len(row.Children) < 2 {
		t.Fatal("overview wallet row missing")
	}
	balance := row.Children[1]
	if balance.Text != "1.2346 "+native.Symbol || balance.Tooltip != "Full balance: 1.234567890123456789 "+native.Symbol+"\nProvider observed · provider-observed · public-precision-block" {
		t.Fatalf("overview lost native rounding, exact hover value, or observation: %+v", balance)
	}
	for _, selected := range []model.Asset{native, token} {
		a.fields["asset/"+account.ID] = selected.ID
		page := a.walletPage(account)
		want := map[string]string{native.ID: "1.234567890123456789", token.ID: "123.456789"}[selected.ID]
		found := false
		for _, node := range page.Nodes {
			found = found || node.Kind == "heading" && node.Text == want+" "+selected.Symbol
		}
		if !found {
			t.Fatal("network wallet heading lost full precision", selected.ID)
		}
		assetRow, found := findNode(page.Nodes, "walletAsset/"+account.ID+"/"+selected.ID)
		if !found || len(assetRow.Children) != 3 || assetRow.Children[1].Text != want {
			t.Fatal("network wallet token table lost full precision", selected.ID)
		}
	}
}

func TestOverviewBalanceDistinguishesVerifiedZeroFromUnavailableObservations(t *testing.T) {
	for _, mode := range []string{"zero", "missing", "duplicate", "failed", "unknown", "missing checkpoint", "malformed amount"} {
		t.Run(mode, func(t *testing.T) {
			a, _, _ := fixture(t)
			account := ethAccount(t, a)
			asset := a.network(account.Network).Assets[0]
			observation := model.Balance{Asset: asset.ID, Atomic: "0", State: "provider-observed", At: "public-zero-block"}
			a.balances[account.ID] = []model.Balance{observation}
			switch mode {
			case "missing":
				delete(a.balances, account.ID)
			case "duplicate":
				a.balances[account.ID] = append(a.balances[account.ID], observation)
			case "failed":
				a.balanceErrors[account.ID] = true
			case "unknown":
				a.balances[account.ID][0].State = "unknown"
			case "missing checkpoint":
				a.balances[account.ID][0].At = ""
			case "malformed amount":
				a.balances[account.ID][0].Atomic = "00"
			}
			node := a.overviewBalanceNode(account, asset)
			if mode == "zero" {
				if node.Text != "0.0000 "+asset.Symbol || node.Tooltip != "Full balance: 0 "+asset.Symbol+"\nProvider observed · provider-observed · public-zero-block" {
					t.Fatal("verified zero was not displayed with four places and exact hover", node)
				}
			} else if node.Text != "Unknown "+asset.Symbol || node.Tooltip != "Balance unavailable; no balance has been verified." {
				t.Fatal("unavailable observation became a rounded amount or lost its explanation", node)
			}
		})
	}
	a, _, _ := fixture(t)
	account := model.Account{ID: "public-disconnected", Family: "decred", Network: "decred-mainnet"}
	node := a.overviewBalanceNode(account, model.Asset{ID: "decred-mainnet:DCR", Symbol: "DCR", Decimals: 8})
	if node.Text != "Connection required DCR" || node.Tooltip != "Configure authenticated TLS dcrd RPC before reading a verified balance." {
		t.Fatal("connection-required state was reformatted as a numeric balance", node)
	}
}

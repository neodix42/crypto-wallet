package nativewallet

import (
	"errors"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains/ton"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

// Exercise the exact screen selection and ten-USDT draft from the report.
// Bybit and the registered wallet may use different encodings of one master.
func TestCoinWithdrawalTONUSDTRecognizesTheSameMasterAcrossAddressEncodings(t *testing.T) {
	master := address.MustParseRawAddr(ton.USDTMaster)
	for name, contract := range map[string]string{
		"raw": master.StringRaw(), "bounceable": master.Bounce(true).String(),
		"nonbounceable": master.Bounce(false).String(),
	} {
		t.Run(name, func(t *testing.T) {
			a, ui, backend, owned := stablecoinFreeFixture(t)
			autoStatus(t, a)
			a.wizard.viewStep = 5
			var asset model.Asset
			for _, candidate := range a.network(owned.Network).Assets {
				if candidate.Symbol == "USDT" {
					asset = candidate
				}
			}
			if asset.Contract != ton.USDTMaster {
				t.Fatal("fixture lacks the registered canonical TON USDT master")
			}
			destination := wizardDestination{AccountID: owned.ID, AssetID: asset.ID, Network: owned.Network, NetworkName: "TON Mainnet", Chain: "TON", Coin: "USDT", Address: owned.Address, Index: owned.GroupIndex(), Precision: "6", Minimum: "1", Fee: "1", PercentageFee: "0"}
			withdrawals := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "exchangeInventory":
					page := nativeInventoryPage("USDT")
					page.Rows[0].Funding = freeInventoryPool{State: "observed", WalletBalance: "1549.606"}
					page.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: "5.0940127"}
					return answer(out, page)
				case "exchangeWithdrawOptions":
					assertCoinWithdrawalRead(t, method, body, owned, "USDT")
					return answer(out, readyRegisteredWithdrawalReply(destination, contract, "1549.606"))
				case "exchangeWithdraw":
					request := freeRequestFields(t, body)
					if request["accountId"] != owned.ID || request["assetId"] != asset.ID || request["amount"] != "10" || request["existingFunds"] != true || request["fundingOnly"] != true || request["address"] != nil {
						t.Error("withdrawal replaced the exact owned Funding-only request", request)
					}
					withdrawals++
					return answer(out, wizardResult{ID: strings.Repeat("b", 32), Kind: "withdraw", State: "SUBMITTED"})
				case "exchangeWizardLoad":
					return answer(out, map[string]any{"operations": []any{}})
				default:
					t.Error("route selection acquired unrelated authority", method)
					return errors.New("unexpected authority")
				}
			}
			a.nextFreeInventory()
			ui.apply(t)
			a.event(webui.Event{ID: "freeSelectWithdrawal/USDT"})
			ui.apply(t)
			a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: owned.ID + "|TON|" + contract})
			a.event(webui.Event{ID: "field/freeWithdrawAmount", Value: "10"})
			button, _ := findNode(a.exchangePage(), "freeWithdraw")
			if button.Disabled || a.fields["freeDestination"] != owned.ID+"|"+asset.ID || withdrawals != 0 {
				t.Fatal("a verified ten-USDT TON withdrawal stayed disabled or selection sent funds", button, a.fields)
			}
			a.event(webui.Event{ID: "freeWithdraw"})
			ui.apply(t)
			if withdrawals != 1 || len(a.freeData().operations) != 1 {
				t.Fatal("explicit withdrawal did not retain its single original identity")
			}
		})
	}
}

func TestCoinWithdrawalReportsUnavailableFundingInsteadOfSilentlyDisabling(t *testing.T) {
	a, ui, backend, source := coinWithdrawalFixture(t)
	observeCoinWithdrawalLedger(t, a, ui, backend)
	asset := registerWithdrawalSLPFixture(a, source)
	response := readyCoinWithdrawalReply(source, asset)
	response["fundingState"] = "unavailable"
	delete(response, "fundingAvailable")
	response["fundingError"] = "EXCHANGE_READ_BALANCE__BALANCE_SAFE"
	backend.handler = func(_ uint64, method string, body, out any) error {
		assertCoinWithdrawalRead(t, method, body, source, "SLP")
		return answer(out, response)
	}
	a.event(webui.Event{ID: "freeSelectWithdrawal/SLP"})
	ui.apply(t)
	notice := a.view().ErrorNotice
	if notice == nil || notice.Code != "EXCHANGE_READ_BALANCE__BALANCE_SAFE" || !strings.Contains(notice.Message, "transferSafeAmount") || strings.Contains(notice.Message, "malformed or inconsistent") || a.freeData().coinWithdrawal.page == nil {
		t.Fatal("failed Funding proof hid its precise error or erased valid routes", notice)
	}
	button, _ := findNode(a.exchangePage(), "freeWithdraw")
	if !button.Disabled || a.freeWithdrawalAvailable("SLP") != "" || len(a.freeData().operations) != 0 || backend.killed.Load() != 0 {
		t.Fatal("an unavailable safe amount acquired withdrawal authority", button)
	}
	if code := ipc.PublicErrorCode(ipc.NewRequestError(notice.Code)); code != notice.Code {
		t.Fatal("field diagnostic did not survive the public boundary")
	}
}

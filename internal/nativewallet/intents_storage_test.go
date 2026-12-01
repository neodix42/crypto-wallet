package nativewallet

import (
	"localwallet/internal/model"
	"strings"
	"testing"
)

func TestIntentsNEARStorageUsesSeparateOwnedRegistrationAndOriginalSend(t *testing.T) {
	for _, role := range []string{"Source", "Target"} {
		t.Run(role, func(t *testing.T) {
			a, ui, backend := fixture(t)
			account, token, _ := nearTokenFixture(t, a)
			a.active = "intents"
			a.fields["intents"+role+"Account"], a.fields["intents"+role+"Asset"] = account.ID, token.ID
			plan := nearRegistrationFixture(account, token)
			calls := []string{}
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls = append(calls, method)
				fields := freeRequestFields(t, body)
				switch method {
				case "nearTokenStorage":
					if fields["accountId"] != account.ID || fields["asset"] != token.ID {
						t.Error("storage read changed owned selection")
					}
					return answer(out, nearStorageFixture(account, token))
				case "prepareNearTokenRegistration":
					if fields["accountId"] != account.ID || fields["asset"] != token.ID {
						t.Error("registration changed token")
					}
					return answer(out, plan)
				case "send":
					if len(fields) != 1 || fields["id"] != plan.ID {
						t.Error("registration replaced original payment")
					}
					return answer(out, model.Receipt{Identity: "original-registration", State: "UNKNOWN"})
				default:
					t.Error("registration gained swap authority", method)
					return nil
				}
			}
			button, found := findNode(a.intentsStorageNodes(false), "intentsRegister/"+role)
			if !found || button.Disabled {
				t.Fatal("no separately approved registration action")
			}
			a.intentsAction(button.ID, "")
			ui.apply(t)
			if strings.Join(calls, ",") != "nearTokenStorage,prepareNearTokenRegistration,send" || a.intents != nil && a.intents.result != nil || !strings.Contains(a.status, "UNKNOWN") {
				t.Fatal("storage action prepared a swap or hid original uncertainty", calls, a.status)
			}
		})
	}
}

func TestIntentsNEARStorageCannotSignForeignPlanOrDuplicateRegistration(t *testing.T) {
	for _, mode := range []string{"registered", "foreign-plan", "foreign-observation", "locked"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, backend := fixture(t)
			account, token, _ := nearTokenFixture(t, a)
			a.active = "intents"
			a.fields["intentsSourceAccount"], a.fields["intentsSourceAsset"] = account.ID, token.ID
			if mode == "locked" {
				a.state.Locked = true
			}
			calls := 0
			backend.handler = func(_ uint64, method string, _, out any) error {
				calls++
				if method == "nearTokenStorage" {
					storage := nearStorageFixture(account, token)
					if mode == "registered" {
						storage.Registered = true
						storage.Total = storage.MinDeposit
					}
					if mode == "foreign-observation" {
						storage.AccountID = "foreign.near"
					}
					return answer(out, storage)
				}
				if method == "prepareNearTokenRegistration" {
					plan := nearRegistrationFixture(account, token)
					plan.Recipient = "foreign.near"
					return answer(out, plan)
				}
				t.Error("inconsistent or already registered storage reached signing", method)
				return nil
			}
			a.intentsAction("intentsRegister/Source", "")
			if mode != "locked" {
				ui.apply(t)
			}
			if mode == "locked" && calls != 0 {
				t.Fatal("locked registration ran")
			}
			if mode == "registered" && calls != 1 {
				t.Fatal("already registered wallet prepared a payment")
			}
		})
	}
}

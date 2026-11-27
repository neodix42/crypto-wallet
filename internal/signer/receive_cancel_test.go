package signer

import (
	"bytes"
	"errors"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/model"
	"localwallet/internal/qr"
	"localwallet/internal/uiprompt"
)

type receiveHookUI struct {
	*receiveCopyUI
	hook func()
}

func (u *receiveHookUI) ReceiveAddress(title, summary, address string, png []byte) bool {
	accepted := u.receiveCopyUI.ReceiveAddress(title, summary, address, png)
	u.hook()
	return accepted
}

func TestReceiveDismissalIsCancellationAndKeepsExactAddressAndVault(t *testing.T) {
	for _, modern := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy UI", true: "address UI"}[modern], func(t *testing.T) {
			e, base, _ := newEngine(t, []model.Adapter{evm.New()})
			createImported(t, e, base, "testnet")
			account := findAccount(t, e, "ethereum-sepolia")
			before, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			generation := e.data.Generation
			ui := &receiveCopyUI{testUI: base}
			if modern {
				e.UI = ui
			}
			base.approve = false
			image, err := e.Receive(account.ID)
			if !errors.Is(err, uiprompt.ErrCancelled) || errors.Is(err, ErrDenied) || len(image) != 0 {
				t.Fatal("ordinary receive dismissal must be a normal cancellation", err)
			}
			if modern {
				decoded, err := qr.Decode(ui.images[0])
				if err != nil || decoded != account.Address || ui.addresses[0] != account.Address {
					t.Fatal("dismissed QR was not bound to the Go-owned address", err)
				}
			}
			after, err := e.Files.Read("vault.lwv")
			current, accountErr := e.account(account.ID)
			if err != nil || accountErr != nil || !bytes.Equal(before, after) || e.data.Generation != generation || current.Address != account.Address || base.copied != "" {
				t.Fatal("receive dismissal changed storage, account identity or clipboard", err, accountErr)
			}
		})
	}
}

func TestReceivePromptCannotOutliveAuthorization(t *testing.T) {
	for _, mutation := range []string{"lock", "recovery gate", "generation"} {
		for _, accepted := range []bool{false, true} {
			t.Run(mutation+map[bool]string{false: "/dismiss", true: "/close"}[accepted], func(t *testing.T) {
				e, base, _ := newEngine(t, []model.Adapter{evm.New()})
				createImported(t, e, base, "mainnet")
				account := findAccount(t, e, "ethereum-mainnet")
				base.approve = accepted
				e.UI = &receiveHookUI{receiveCopyUI: &receiveCopyUI{testUI: base}, hook: func() {
					switch mutation {
					case "lock":
						e.Lock()
					case "recovery gate":
						e.data.RecoveryConfirmed = false
					case "generation":
						e.data.Generation++
					}
				}}
				if image, err := e.Receive(account.ID); !errors.Is(err, ErrDenied) || errors.Is(err, uiprompt.ErrCancelled) || len(image) != 0 {
					t.Fatal("stale receive dialog bypassed authorization or masked denial as cancellation", err)
				}
			})
		}
	}
}

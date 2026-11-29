package walletcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"localwallet/internal/ipc"
	"localwallet/internal/uiprompt"
)

// Exercise the production childCallAt/relayPrompt/replyPrompt path over an
// actual inherited-pipe child. A child-method allowlist omission must fail here,
// even though synthetic automatic-swap fixtures can otherwise return a grant
// without ever opening the signer's fresh confirmation dialog.
func TestAutomaticResumeAndRecoveryRelayFreshConfirmationThroughChildIPC(t *testing.T) {
	for _, method := range []string{"exchangeAutomaticResume", "exchangeAutomaticRecover"} {
		for _, accepted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/accepted=%t", method, accepted), func(t *testing.T) {
				c, path := fakeCoordinator(t, &publicAdapter{}, nil)
				state := readPublicState(t, path)
				state["promptMethod"] = method
				writePublicState(t, path, state)
				var wire bytes.Buffer
				c.publicChannel = &ipc.Channel{W: &wire}
				c.requestID, c.requestSession, c.requestEpoch = "automatic-fresh-confirmation", "automatic-public-session", c.epoch
				prompts := 0
				c.child.OnPrompt = func(body json.RawMessage) error {
					if err := c.relayPrompt(body); err != nil {
						return err
					}
					frame, err := (&ipc.Channel{R: &wire}).Read()
					if err != nil || frame.Method != "prompt" || frame.ID != c.requestID || frame.Session != c.requestSession {
						return fmt.Errorf("fresh automatic confirmation lost its original request: %v", err)
					}
					prompt, err := uiprompt.DecodePrompt(frame.Body)
					if err != nil || prompt.Kind != "confirm" || prompt.Summary != "Go signer supplied public fixture summary" {
						return fmt.Errorf("fresh automatic confirmation changed its signer-authored body: %v", err)
					}
					prompts++
					answer, _ := json.Marshal(uiprompt.Reply{PromptID: prompt.ID, Accepted: accepted})
					foreign := ipc.Message{Version: 1, ID: "another-request", Session: frame.Session, Method: "promptReply", Body: answer}
					if c.replyPrompt(foreign) == nil {
						return fmt.Errorf("automatic confirmation accepted an answer for another request")
					}
					return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: answer})
				}
				var result json.RawMessage
				if err := c.childCallAt(c.epoch, method, struct{}{}, &result); err != nil {
					t.Fatal("fresh automatic confirmation could not cross the production IPC boundary", err)
				}
				if prompts != 1 || c.promptPending {
					t.Fatal("automatic confirmation was skipped or its pending state survived completion")
				}
				if c.replyPrompt(ipc.Message{Version: 1, ID: c.requestID, Session: c.requestSession, Method: "promptReply", Body: []byte(`{"promptId":"0123456789abcdef0123456789abcdef","accepted":true}`)}) == nil {
					t.Fatal("completed automatic confirmation accepted a replayed reply")
				}
			})
		}
	}
}

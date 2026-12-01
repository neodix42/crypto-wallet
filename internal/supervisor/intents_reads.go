package supervisor

import (
	"context"
	"errors"
)

func intentsReadMethod(method string) bool {
	return method == "intentsAssets" || method == "intentsQuote" || method == "intentsStatus" || method == "intentsList"
}

// CallIntentsReadAt interrupts only this public observation. The review that
// prepares, approves and sends a payment keeps the foreground request lifecycle.
func (c *Child) CallIntentsReadAt(ctx context.Context, generation uint64, method string, body, out any) error {
	if ctx == nil || c.SelfRole != "--internal-core" || !intentsReadMethod(method) {
		return errors.New("intents observations require a core read context")
	}
	return c.callContext(&generation, method, body, out, ctx)
}

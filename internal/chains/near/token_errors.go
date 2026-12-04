package near

import "errors"

// These categories describe checked token preconditions without carrying RPC
// text, account identities or any authority to retry an original transaction.
var (
	ErrTokenSenderUnregistered      = errors.New("NEAR token sender is not registered")
	ErrTokenRecipientUnregistered   = errors.New("NEAR token recipient is not registered")
	ErrTokenBalanceInsufficient     = errors.New("insufficient NEAR token balance")
	ErrTokenNativeFundsInsufficient = errors.New("insufficient native NEAR for token operation")
	ErrTokenPolicyChanged           = errors.New("NEAR token policy changed")
	ErrTokenStorageUnsupported      = errors.New("NEAR token storage requirement is unsupported")
	ErrTokenRegistrationChanged     = errors.New("NEAR token registration changed")
	ErrTokenObservationUnavailable  = errors.New("NEAR token observation is unavailable")
)

// PublicTokenErrorCode recognizes authored error identities, never provider
// messages. The caller still applies its transport and operation-state rules.
func PublicTokenErrorCode(err error) string {
	for _, entry := range []struct {
		err  error
		code string
	}{
		{ErrTokenSenderUnregistered, "NEAR_TOKEN_SENDER_UNREGISTERED"},
		{ErrTokenRecipientUnregistered, "NEAR_TOKEN_RECIPIENT_UNREGISTERED"},
		{ErrTokenBalanceInsufficient, "NEAR_TOKEN_BALANCE_INSUFFICIENT"},
		{ErrTokenNativeFundsInsufficient, "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT"},
		{ErrTokenPolicyChanged, "NEAR_TOKEN_POLICY_CHANGED"},
		{ErrTokenStorageUnsupported, "NEAR_TOKEN_STORAGE_UNSUPPORTED"},
		{ErrTokenRegistrationChanged, "NEAR_TOKEN_REGISTRATION_CHANGED"},
		{ErrTokenObservationUnavailable, "NEAR_TOKEN_OBSERVATION_UNAVAILABLE"},
	} {
		if errors.Is(err, entry.err) {
			return entry.code
		}
	}
	return ""
}

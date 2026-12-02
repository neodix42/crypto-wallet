# Find a source-wallet payment blocking a swap

`PAYMENT_PENDING` means the selected paying wallet has an unresolved local
payment. This account-wide reservation includes its other assets: native coins
and tokens can share a nonce, sequence or fee balance. It does not mean a new
Bybit trade or NEAR Intents deposit was submitted.

The original lives in the encrypted `vault.lwv` operation journal. **Settings →
Wallet** shows the actual storage folder for the current profile. Closing a page,
deleting a swap from its list or updating the app does not erase that journal.

The blocked swap page shows the original wallet, network, source address,
operation ID, state, recipient, amount and transaction ID when available. A
NEAR Intents original also retains its workflow link. These details belong to
the original payment, separately from the new swap draft.

1. Select **Refresh original pending payment** to reread the local record.
   This does not sign, cancel, broadcast or prepare another payment.
2. Select **Open / resolve original payment** to open the exact owned wallet
   and its recovery dialog. The original ID is checked again before any action;
   a different record cannot silently replace it.
3. For `PREPARED` or an abandoned `AWAITING_CONFIRMATION`, explicitly choose
   cancellation of the unsigned original if it is no longer wanted. The signer
   refuses cancellation during active signing/approval, when signature or
   receipt evidence exists, or when durable storage is uncertain.
4. For signed or submitted operations, check their original status. A managed
   NEAR Intents payment reopens its original swap, whose status read checks the
   original source transaction; it cannot use ordinary Send. Any permitted
   original-byte broadcast remains a separate explicit approval, never part of
   a status read.
5. After cancellation or verified finality releases the reservation, return to
   the swap and request a fresh quote/estimate and review. Recovery does not
   automatically restart the attempted swap or reuse its consent.

`PAYMENT_PENDING_UNAVAILABLE` means the original record could not be verified;
it is not presented as an identified payment or a cleared reservation. Unknown
transaction outcomes retain their original reservations. A balance increase or
receiving-side payout alone does not establish source transaction finality.

For a Bybit attempt stopped before creating a deposit, **Delete pending swap**
discards only that session-local attempt. It does not cancel the older payment
that blocked it. Request a new estimate and Execute after resolving the blocker.
A workflow with an original deposit retains its IDs and approved Resume path.

A quote expiring during native swap confirmation no longer leaves an unsigned
`AWAITING_CONFIRMATION` reservation behind. Cleanup before cryptographic signing
requires the same exact owned original and healthy durable storage. Signed,
possibly submitted, modified or uncertain records remain intact.

Offline regressions use disposable encrypted profiles, fixture providers and
loopback chain observations. The composed controller/coordinator/private-signer
test checks discovery, explicit cancellation and a fresh native review with zero
broadcasts:

```sh
./scripts/with-go.sh go test -race ./internal/nativewallet -run 'SwapPending|ManagedPendingPayment|PendingPayment' -count=1
./scripts/with-go.sh go test -race ./internal/walletcore -run 'Pending|AutomaticDeleteUnstarted' -count=1
./scripts/with-go.sh go test -race ./internal/signer -run 'Expired.*Consent|Stale.*Approval|LiveOrdinaryAndPrivateReview|DeniedReview|ReopenedSigned|SignMarker|ExpiredReviewCleanup|StaleNativeDenial|CancelPrepared' -count=1
```

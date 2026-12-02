# Find a source-wallet payment blocking a swap

`PAYMENT_PENDING` means the selected paying wallet has an unresolved local
payment. This account-wide reservation includes its other assets: native coins
and tokens can share a nonce, sequence or fee balance. It does not mean a new
Bybit trade or NEAR Intents deposit was submitted.

The original lives in the encrypted `vault.lwv` operation journal. **Settings →
Wallet** shows the actual storage folder for the current profile. Closing a page,
deleting a swap from its list or updating the app does not erase that journal.

Before preparing a new payment, explicit **Review swap** in Near intents and
**Execute** in Bybit Automatic Swap check an earlier signed, possibly submitted
payment by its exact original identity. This is a read-only network check on the
current page. It does not open another wallet, request approval of the earlier
payment or repeat its password prompt. If independently verified terminal source
status is durably saved and its reservation is released, the new swap proceeds
to its own exact review. No earlier transfer is signed or broadcast again.

If that check cannot resolve the reservation, the swap page shows the original
wallet, network, source address,
operation ID, state, recipient, amount and transaction ID when available. A
NEAR Intents original also retains its workflow link. These details belong to
the original payment, separately from the new swap draft.

1. Select **Refresh original pending payment** to reread the local record.
   This does not sign, cancel, broadcast or prepare another payment.
2. For `SUBMITTING`, `SUBMITTED`, `UNKNOWN` or `REORGED`, select
   **Check original transaction status** to check it again inline. The exact
   original and owned wallet are checked; this action never signs, retries,
   broadcasts or prepares a payment. An unavailable or uncertain response keeps
   the reservation and explains the result on the current page.
3. For `PREPARED` or an abandoned `AWAITING_CONFIRMATION`, use
   **Resolve original unsigned payment** and explicitly choose
   cancellation of the unsigned original if it is no longer wanted. The signer
   refuses cancellation during active signing/approval, when signature or
   receipt evidence exists, or when durable storage is uncertain.
4. `SIGNED_NOT_SUBMITTED` stays recorded without acquiring broadcast authority
   from a new swap. Any separately requested original-byte broadcast retains
   the wallet's existing exact approval policy. Opening a saved Intents workflow
   remains available for its full delivery/refund progress.
5. After an inline check or explicit unsigned cancellation releases the
   reservation, request a fresh quote/estimate and review if the attempted swap
   already stopped. A status-check button does not restart it or reuse consent.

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
broadcasts. A second composed test first submits a disposable fixture payment,
then checks it from a new swap without leaving the page, approving the old
payment again or sending it twice. Loading/layout tests ensure polling adds no
"Reading Near intents…" row or temporary route-warning gap:

```sh
./scripts/with-go.sh go test -race ./internal/nativewallet -run 'SwapPending|Swap.*Original|ManagedPendingPayment|PendingPayment|SubmittedOriginal|Intents.*Loading|IntentsStatusPoll' -count=1
./scripts/with-go.sh go test -race ./internal/walletcore -run 'Pending|AutomaticDeleteUnstarted|SwapExplicitReview|SwapOriginal|SwapPreflight' -count=1
./scripts/with-go.sh go test -race ./internal/signer -run 'Expired.*Consent|Stale.*Approval|LiveOrdinaryAndPrivateReview|DeniedReview|ReopenedSigned|SignMarker|ExpiredReviewCleanup|StaleNativeDenial|CancelPrepared' -count=1
```

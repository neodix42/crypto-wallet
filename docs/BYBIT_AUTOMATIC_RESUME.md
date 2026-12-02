# Resume an Automatic Swap

If the first deposit stage stops with `PAYMENT_PENDING`, resolve the paying
wallet's original operation before estimating another swap. Deleting the blocked
attempt does not clear that older payment. [Pending payment recovery](SWAP_PENDING_RECOVERY.md).

Automatic Swap distinguishes an original on-chain payment from Bybit's credited
deposit record. A confirmation email and an exchange balance do not identify the
exact credited payment. The app matches the checked transaction, coin, network,
destination and memo, then applies the original amount, fee and review restrictions.

Bybit can store a TON transaction hash using a different hex/base64 spelling from
the wallet. After filtered lookups, a bounded coin-only history scan compares the
decoded hashes of the verified source/recipient transaction legs. The fallback
uses Bybit's default recent 30-day range and at most ten pages of 50 records.
The sender's token-wallet transaction is checked first for USDT. The source owner,
source token wallet and recipient token wallet execute separate transactions;
discarding the middle transaction can hide a credited deposit. An optional
recipient-owner transaction is accepted only when its exact incoming notification
is linked to the already verified token delivery. A one-nano notification credit
can have a skipped/aborted compute phase without undoing that token delivery.
The external message hash is never substituted for a transaction. Documented successful deposit
statuses 3, 10012 and 70012 can establish credit; pending, reversed and review states
cannot. Duplicate matching records and foreign hashes/destinations/memos fail closed.

## A swap created with this version

1. Open **Exchange → Bybit → Automatic Swap**.
2. Select **Open saved swap** for the intended original workflow.
3. Inspect its original stage IDs and progress, then select **Resume automatic swap**.
4. Approve the exact remaining route, amounts and limits in the fresh dialog.

Opening saved progress is read-only. Resume rechecks the selected account,
credentials, owned destination, Bybit network and withdrawal eligibility. The
existing minimum output, slippage and maximum fee remain binding. Submitted
requests are reconciled by original ID; they never receive another signature.
Only a provably unsigned cancelled draft can be replaced after fresh approval.
Later stage budgets use only the checked original credit or actual net fills.

Check status and Open saved swap reconcile an existing original exchange request
read-only, including a withdrawal still pending after automatic polling stopped.
They keep past errors inline without reopening a failure dialog. A confirmed
original final withdrawal finishes its saved workflow even after approval expiry,
Stop or restart; no new approval or withdrawal is created. Earlier stages do not
advance to another economic request from a status read. An explicit Execute,
Resume or continuing stage still reports a new failure. A response with a failure
code cannot enable background progression, even if it also says Running or
Waiting. A transport failure stops progression until a successful original-status
read clears the uncertainty; only fresh approval can resume future stages.

Bybit can include an opaque pagination cursor alongside one withdrawal selected
by its exact acknowledged withdrawal ID. That cursor does not invalidate an
otherwise exact record. The withdrawal ID, asset, chain, address and memo still
have to match, and its reported status must establish completion. A confirmation
email, wallet balance change or unrelated incoming transfer cannot supply that
identity. Final balance snapshots remain corroborating telemetry; an unavailable
balance read cannot hold an independently confirmed original withdrawal open.

Inactivity locking pauses while the automatic exchange workflow is active,
including its waiting stages and navigation to other pages. Completion or
**Stop automatic swap** restores the normal five-minute interval from that point.
Opening Exchange or requesting a quote alone does not pause locking. Manual
**Lock**, closing the app and the workflow's spending-approval expiry retain
their existing effects; submitted operations stay recorded for read-only checks.

Authorization, connection and network errors keep their fixed classified causes
through the private signer and Bybit client. Provider or private error text stays
withheld. `EXCHANGE_AUTOMATIC_ORDER_UNCONFIRMED` means no acknowledgement or exact
original order record is available. Resume checks the same request ID and can
continue when Bybit returns its verified fills. A missing record never authorizes
a replacement order.

The approved slippage is a maximum. Immediately before an unsent Spot order, the
app checks the fresh bid/ask, trading fee, whole base-asset trading lots and withdrawal precision against the
original minimum output. It selects the largest allowed execution percentage
that still meets that floor, reducing the percentage when necessary. Bybit's
[Percent tolerance](https://bybit-exchange.github.io/docs/v5/order/create-order)
uses the current bid/ask and accepts steps of 0.01%. The saved approval's maximum,
minimum output and input budget remain unchanged.

The original credited or transferred budget can have finer precision than the
current market's allowed order increment. Only the largest permitted order
amount within that budget is used; its remainder stays in Unified. A market buy
also rounds the base amount down to its trading lot before applying fees and
checking the saved minimum. These are the current
[instrument precision and order limits](https://bybit-exchange.github.io/docs/v5/market/instrument),
read again before a new order. Fresh previews include these trading lots; saved
approvals retain their original minimum even when older previews did not.

If no positive allowed percentage can satisfy the original floor, the app stops
with `EXCHANGE_AUTOMATIC_PRICE_LIMIT` before submitting a new Spot order. Resume
can check those same approved limits again. An already submitted or uncertain
order is reconciled with its original payload and ID, including its original
execution percentage; it is never repriced or posted again.

Zero-value TON deployment operations are retained in history and excluded from
legacy deposit candidates. Saved swaps and positive deposit candidates continue
to load alongside them. Reviewed Arbitrum USDT0 records use the exchange's USDT
ledger label while retaining their original full asset ID and contract.
An encrypted historical swap can still contain an earlier wallet/asset definition,
such as the former TON symbol for the current GRAM asset ID. It remains preserved
and is marked unavailable for execution. A compatible saved USDT-to-APT swap can
still be opened alongside it. Duplicate identities, malformed progress or balance
metadata and a conflicting known destination still reject the response.

Stops now distinguish approval expiry, missing Spot Trade permission, changed
market identity, current amount limits and an original fill below its approved
minimum. `EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM` means the original order already
executed; its exact proceeds and ID remain recorded. Resume cannot lower that
immutable minimum or issue a replacement order. The separately approved
Step-by-Step account controls remain available to review actual holdings and
approve an independent transfer or withdrawal.

## Additional custody balance checks

The app records safe available Funding and Unified balances before the deposit,
Funding → Unified, Unified → Funding and withdrawal, then compares them with
fresh observations. The original baseline is immutable and the latest comparison
is retained in the encrypted workflow record, including after restart. Progress
shows the coin, both accounts' before/after amounts and the original operation ID.
The section starts collapsed. Expanding it shows a compact table with Funding and
Unified before/after columns, one stage comparison per row, and its original ID,
reason and observation time beneath. Expansion is local presentation only and
does not request approval, refresh balances or advance the swap.

A matching increase during a deposit wait remains **WAITING** until its exact
original exchange credit is identified. Other activity, holds or provider lag can
make a comparison inconclusive. These observations never enlarge the approved
amount, establish completion by themselves or cause another payment to be sent.
Unavailable balances remain unavailable rather than zero. Identical polling does
not rewrite the vault. A legacy recovered deposit has no historical baseline;
the app does not fabricate one from its current balance.

Encrypted records preserve policy, descriptors, original IDs and stage budgets.
Signing authority remains in memory, expires after 30 minutes and ends on lock,
restart or Stop. No action automatically restores it. A new Stop during Resume
preflight or consent prevents further progression. A failed or ambiguous original
request remains explicit and cannot be replaced automatically.

## An older swap stopped while waiting for deposit credit

Older versions saved the original payment but kept the automatic route only in
memory. That route cannot be reconstructed reliably after an update.

1. Open Automatic Swap and refresh saved swaps if needed.
2. Under **Deposit to use**, select the existing payment by amount, asset,
   network and original operation ID. Its source and amount remain fixed.
3. Select the intended Spot market/direction and owned withdrawal wallet/network.
4. Select **Estimate swap**, then **Execute**, and approve recovery of the existing
   deposit and the newly selected remaining route.

Recovery does not prepare, sign or submit another deposit or request another
wallet fee estimate for funds already sent. It verifies that the
original signed payment matches the authenticated Bybit destination/memo and
checks its original chain result and exact Bybit credit. A deposit already linked
to a saved workflow must use that workflow's Resume. Legacy recovery is refused
when later recorded debits make its unconsumed provenance ambiguous. Existing
Step-by-Step current-funds actions retain their separate approvals.

For a new deposit, **Estimate swap** still needs the source wallet's tokens and
native network currency for fees. Exchange Funding holdings cannot pay that
wallet payment. A failed estimate distinguishes insufficient tokens, insufficient
native gas, rate limiting and network failures, without exposing provider text.
For funds already sent, select the original payment or resume the saved workflow
instead of estimating another deposit.

## Verification

Synthetic provider and encrypted-vault tests cover legacy recovery without another
payment, restart at each of five stages, pending-request reconciliation, declined
consent, changed credentials/destinations, unsigned draft recovery, cancellation
during Resume, real prompt relay and replay rejection. Deposit tests cover hash
spellings, documented success/reversal states, unrelated history, duplicate matches
and bounded pagination. No real credentials or mainnet funds are used.

The 1,000 USDT-on-TON → APT regression covers a pre-existing 1,535.606 USDT Funding
balance, the observed increase to 2,535.606, exact source-token credit matching,
stop/restart/resume without redepositing, a 1,000 USDT trade and withdrawal of only
the actual net APT output. Separate raw-BOC and independent local TVM tests cover
the canonical USDT trace and notification credit behavior without funded networks.

A 100 USDT-on-TON → APT fixture reproduces an ask change from 3.757 to 3.758.
Resume starts at the saved third stage, tightens the order from the approved
0.50% maximum to 0.45% after accounting for APT's 0.01 trading lot, and completes through the actual encrypted signer process
and framed prompt/HMAC interface. It preserves the original signed payment,
completed Funding transfer, approved output floor and unrelated custody balances.
Separate real-signer and real-Bybit-client HTTP regressions cover a classified
read-authorization failure and an accepted spot order whose acknowledgement was
lost. Fresh Resume recovers each case with one spot POST total; the latter first
observes missing realtime/history results, then reconciles that same visible
order and finishes the remaining transfer/withdrawal without redepositing.
Separate Buy/Sell tests check price/fee changes, percentage-grid boundaries,
coarse precision, credited amounts between order increments, retained source
remainders, stopped records and pending-order reconciliation. The actual-signer
fixture executes the worst valid tick permitted by the submitted tolerance. The
previous 0.47% check could receive 26.48 APT and fail the original net floor;
the lot-aware 0.45% check permits 26.49 APT and preserves that floor. A second
case checks a much more favorable observed market without rewriting the saved
policy. A separate encrypted checkpoint contains an already confirmed older
order below its original minimum: fresh Resume reads that exact order and fills,
reports the specific limit failure and preserves its payload, IDs and proceeds,
with no new POST or spending signature. Actual encrypted historical and current
swaps also round-trip through the public JSON/native UI parser with both
deposit/transfer balance snapshots. Providers
and balances are synthetic; no real exchange order or mainnet payment is sent.

The same five-stage coordinator path is tested in both buy and sell directions
for native Bitcoin BTC, Ethereum ETH, canonical Base ZEN and HyperEVM HYPE.
The tests check each registered asset's precision and route, existing Funding and
Unified holdings, exact original credit, fee-adjusted fills, owned withdrawals
and resume without replaying a pending transfer. Base ZEN uses separate ETH gas.
Base requires Bybit's exact `BASE` service chain and HyperEVM requires `HYPEREVM`;
HyperCore is a separate
ledger and is not an Automatic Swap route. Wrong chains, token contracts,
addresses, credit identities and fee currencies are rejected.

### Order status cursors and quote-price bounds

Bybit's [realtime order](https://bybit-exchange.github.io/docs/v5/order/open-order)
and [order history](https://bybit-exchange.github.io/docs/v5/order/order-list)
examples include an opaque nonempty `nextPageCursor` with a single order. An
exact filtered lookup accepts bounded cursor metadata without following it;
the single result must still match the original symbol, request ID, order type,
unit and unleveraged spot policy. Previously the cursor alone caused
`EXCHANGE_READ_ORDER_STATUS__PROVIDER_INVALID_RESPONSE`. Raw HTTP regressions
cover both endpoints and directions, malformed cursors and foreign records.
An actual-signer recovery test preserves an acknowledged order through an invalid
status read and completes it after fresh Resume with one order POST total.

Order-status and execution-read validation now retains a fixed field category,
such as `EXCHANGE_READ_EXECUTIONS__SPOT_ORDER_QTY`, `SPOT_FEE_CURRENCY` or
`SPOT_EXTRA_FEES`, instead of losing every shape mismatch in one generic code.
These diagnostics contain authored field names only; authenticated response
values, credentials and JSON never enter the error. A zero execution `orderQty`
is accepted as non-spending metadata, while the exact original order, positive
actual fill quantities/value, complete fees and approved spend remain checked.
No missing field or unknown fee becomes zero. This addresses a reproducible
response shape; it does not establish which field occurred in a user response
that was not captured. Check or Resume retains the original acknowledged order
and reconciles it without a replacement order or another deposit.

New workflows show and retain the executable ask (Buy) or bid (Sell) above
Estimated received. This optional encrypted policy field binds the original
reference price independently of rounded asset lots. Before a new order, fresh
ask/bid and its submitted Percent allowance must fit both the reference-price
maximum and the original fee-adjusted minimum. Private signer authorization
checks that same reference. Favorable movement can retain the full allowance;
adverse movement consumes it. Bybit's minimum representable allowance is 0.01%,
so an exhausted allowance stops safely before an order. Price observations are
snapshots; fills and fees still require independent exact-original verification.
Old records without a captured reference retain their original policy and do
not acquire an invented price. Reconciliation of an already submitted order
never applies a new quote or places a replacement order.

### Earlier source payments

Before a new **Execute** prepares a deposit, the coordinator checks an earlier
signed, possibly submitted source payment by its original identity. This stays
on the Automatic Swap page and never approves, signs or resends the old payment.
Only durably verified terminal source status releases its reservation. Otherwise
the original details and **Check original transaction status** remain inline;
see [source-payment recovery](SWAP_PENDING_RECOVERY.md).

### Delete a pending workflow

The **Delete pending swap** button asks for confirmation of that exact saved
workflow. It revokes further automation and archives the encrypted workflow,
removing it from the saved list. It preserves all original IDs, signed bytes,
payloads, budgets and exchange operations. The deposit remains marked as used;
it cannot reappear as an unused legacy recovery deposit. An archived workflow
cannot be resumed after restart. Submitted requests may still complete; deletion
does not cancel an exchange order, reverse a transfer or refund a payment.

These coordinator tests use synthetic exchange and signing fixtures. Independent
Bitcoin transaction vectors and owned local EVM execution cover chain signing,
recipient effects and gas separately, including the pinned ZEN runtime. They do
not claim live Bybit acceptance or perform real exchange trades or withdrawals.

```sh
./scripts/with-go.sh go test -race ./internal/signer ./internal/walletsigner ./internal/walletcore ./internal/nativewallet ./internal/exchange/bybit -run 'Automatic|DepositCredit|DepositRecord|DepositHistory|CreditStatus'
```

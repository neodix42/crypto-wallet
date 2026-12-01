# 1Click API and quote verification

The Go client uses only `https://1click.chaindefuser.com`, with bounded responses,
timeouts, TLS, no redirects, no environment proxy, and no automatic POST replay.
It sends no JWT, application fee, wallet key, password or phrase. The provider
receives the public origin refund and destination addresses needed for a quote.
Unauthenticated requests use the provider's documented additional 0.25% fee.

Supported operations are a public token catalogue, public `EXACT_INPUT` quote
with `ORIGIN_CHAIN` funding and refund plus `DESTINATION_CHAIN` delivery, exact
original-address/memo status, and an optional original deposit-hash notification.
Other balances, custom recipient contract calls, confidential modes, insurance,
rebates and application-fee routing are outside this client surface.

The fixed production Ed25519 key and canonical field projection follow the
[official SDK](https://github.com/defuse-protocol/one-click-sdk-typescript/blob/ae8b24e064785c8cba8081263e03e52fed4de089/src/quote-signature.ts).
The signature verifies the UTF-8 text of the Base58-encoded SHA256 of stable JSON.
Dry signatures authenticate eight amount fields. Live signatures additionally
authenticate the deposit address/memo, address deadline/inactive time, ETA and
refund/withdrawal fees when present. Optional dry execution/fee fields are cleared
from the authenticated typed result. The SDK's merge means the live quote's
address deadline overrides the request deadline in the signed object; a fresh
request must therefore also match its complete original request echo.

Session IDs, correlation IDs, connected wallets, application fees, partner/user
IDs and deposit mode are excluded by the upstream signature. Confidentiality and
insurance metadata are not signed either. The client requests public mode,
rejects unsupported modifiers, and derives execution metadata only from signed
fields. It rejects critical field aliases that could otherwise exploit Go's
case-insensitive JSON struct decoder.

`VerifyQuote` authenticates historical quotes without granting spending
authority. `ValidateQuote` additionally requires the exact original request,
recent timestamp, future request deadline and future live address expiry. A
status response's embedded quote is signed; its status and swap details are TLS
observations, not covered by that signature. The coordinator must bind the
saved original request and verify actual chain delivery separately. Status must
never cause a second payment or replace an uncertain original transaction.

The client has no persistent cache. The provider's [terms](https://docs.near-intents.org/security-compliance/terms-of-service),
section 4.1(e), restrict caching API data beyond 24 hours except static transaction
records strictly needed for user history. Keep token/price/catalogue/preview and
raw polling caches within that limit. The official `QuoteResponse` schema asks
clients to retain the entire original quote and signature for disputes; retain
those immutable fields only as encrypted original wallet-operation evidence
with its exact source plan and any signed deposit. Prepared/cancelled/expired
originals remain history entries needed to distinguish their immutable allocation
from an executed payment. Applying the static-history exception to these original
operation records is an implementation interpretation; the terms do not expressly
limit history to successful transactions or expressly name cancelled quotes.
Persist minimal status/hash/amount history rather than
an indefinite raw polling cache.

The terms also require developer end-user terms and disclosures (section 4.2),
including irreversible transaction, wallet-security, network-fee, slippage,
cross-chain and restricted-person/jurisdiction risks, no guaranteed price,
execution or uptime, and the provider's warranty/liability limitations. Sections
2.6 and 20.3 describe processing of IP/request/public-wallet metadata; disclose
that transmission and send only necessary operational data. This technical
contract does not replace applicable end-user terms or legal review.

Source references: [request flow](https://docs.near-intents.org/integration/distribution-channels/1click-api/quickstart/making-a-request),
[signature contract](https://docs.near-intents.org/integration/distribution-channels/1click-api/verify-quote-signature),
[official generated schemas](https://github.com/defuse-protocol/one-click-sdk-typescript/tree/ae8b24e064785c8cba8081263e03e52fed4de089/src/models).
Independent frozen SDK vectors live in `internal/intents/oneclick/testdata`.

Run local regressions with `./scripts/with-toolchain.sh go test -race ./internal/intents/oneclick`.
The optional `sh scripts/oneclick-read-smoke.sh --read-only [eth-base-usdc|ton-usdt-arb-usdc|near-arb]`
performs a public catalogue read and one dry quote using published disposable
fixture addresses. The default case is `eth-base-usdc`; arbitrary assets,
addresses, endpoints and keys cannot be supplied to this script.
It cannot request a live address or fund, sign, approve, notify, or execute a swap.
See [observed compatibility](NEAR_INTENTS.md#observed-provider-compatibility-2026-12-01)
for actual dry-quote results, including independently reproduced BTC signature
failures. A provider-listed identity, a valid signed quote and a verified payout
remain three separate facts.

`tokens-20261201.json` is **synthetic test data**, generated locally from the reviewed `bindings()` in `routes.go`, the wallet's static native/token registry, and its pinned issuer identities. It is not a saved `/v0/tokens` response. The date in the filename identifies the route-policy review, not a retained market snapshot.

The 20 entries comprise the 18 configured provider identities and two deliberately separate negative NEAR-wrapped ETH/BTC siblings. Every price is the invented value `1`, every price timestamp is `2000-01-01T00:00:00Z`, and market metadata such as CoinGecko IDs is absent. Symbols come from the wallet registry. The tests cover all 22 reviewed wallet asset routes, including four absent identities and two directional restrictions; generating fixtures must never invent listing or execution support for those routes. `TestCatalogueFixtureContainsOnlySyntheticDisplayMetadata` guards this distinction.

Static identities are configuration, not an availability, price, liquidity or settlement claim. Canonical NEAR USDC and USDT still require a separately approved tracked token policy. No wallet information, quote, amount, deposit address, API signature or runtime price payload is retained here.

The canonical NEAR Tether contract reports the exact symbol `USDt`, not `USDT`. The synthetic fixture and full coordinator matrix use that actual spelling. The reviewed route also accepts the legacy `USDT` descriptor for the exact same mainnet asset ID, `usdt.tether-token.near` contract and six decimals; other spellings/contracts/networks/precisions remain refused. Neither spelling bypasses the NEAR adapter's fresh exact approved runtime/metadata policy or separate storage-registration approval.

This fact was checked read-only at `2026-12-01T13:36:49Z` through `status` (requiring `chain_id: mainnet`) and `query/call_function` with `finality: final`, `method_name: ft_metadata`, empty arguments. Both primary RPCs returned `ft-1.0.0`, `USDt`/6 for `usdt.tether-token.near`, and `USDC`/6 for `17208628f84f5d6ad33f0da3bbbeb27ffcb398eac501a31bd6ad2011e36133a1`:

| RPC | Final block height | Final block hash |
| --- | --- | --- |
| `https://rpc.mainnet.fastnear.com` | 227070485 | `EKZdFj2agHpxetahoW1bUgJtKe9Vicv6KtGHfHwYeFM1` |
| `https://rpc.mainnet.near.org` | 227070494 | `CaHb3HFp1CzLTBbXeBGHR6Gr8wn3bgnJuECTRh7HZwZS` |

The decoded on-chain metadata byte digests matched across both providers: USDt SHA-256 `527c1369696dcb51395c46709352bfa3d2dee71b88e8cf392d23d4c918c3b352`; USDC SHA-256 `1e7a705bd38761cb35d43477e173723866a7e2f4b52b104bef54083fd9bf2bec`. These are trusted RPC observations, not independent consensus proofs. Only static identity fields, block references and digests are retained; this is not a 1Click market-data snapshot.

The primary identity and transfer references are the [1Click token schema](https://docs.near-intents.org/api-reference/oneclick/get-supported-tokens), [Hyperliquid funding/ledger guide](https://docs.near-intents.org/integration/distribution-channels/1click-api/hyperliquid), [managed native NEAR guide](https://docs.near-intents.org/integration/verifier-contract/deposits-and-withdrawals/near-token), [Circle issuer contracts](https://developers.circle.com/stablecoins/usdc-contract-addresses) and [Tether issuer protocols](https://tether.to/en/supported-protocols/). Native NEAR uses a managed deposit, never a direct native transfer to `intents.near` or `wrap.near`. Eight-decimal HyperCore spot USDC remains separate from the six-decimal HyperEVM ERC-20 identity; a quote does not prove its destination ledger.

The 2026-12-01 read-only smoke observations are retained as timestamps, directions, result/failure categories and digests only. The 234-entry catalogue response digest was SHA-256 `5ca16e8350e704881973a8a944fd71987d69cd22c2d20945c68ea4bbd069cea2`; its payload and temporary quote captures were removed. No deposit was allocated, signed or submitted.

| Observed dry direction | HTTP | Verification/result |
| --- | --- | --- |
| ETH → BTC | 201 | Production Go signature rejected; fresh verbatim 10/90-minute deadline responses also rejected by the pinned upstream SDK. |
| BTC → ETH | 201 | Production Go signature rejected; no independent fresh SDK probe was run for this direction. |
| Native NEAR → Ethereum USDT | 201 | Production Go signature passed; managed `SIMPLE` quote only. |
| NEAR USDT → Ethereum USDT | 201 | Production Go signature passed; quote only. |
| HyperCore USDC8 → Ethereum USDT | 201 | Production Go signature passed; source route remains blocked because an exact spot refund is unverified. |
| HyperEVM USDC6 → Ethereum USDT | 400 | Provider explicitly rejected this origin direction. |
| Ethereum USDT → HyperEVM USDC6 | 201 | Production Go signature passed; destination ledger remains unverified. |

HTTP success does not establish an executable signed quote or a delivered swap. No signature verifier was relaxed. API errors, missing catalogue identities, provider signature incompatibility and unverified local ledger semantics remain distinct results. Runtime API caches and raw smoke captures must not be archived as repository fixtures.

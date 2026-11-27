# Bybit USDT deposit network metadata

Bybit's authenticated coin-info response contains all networks for a coin.
One unrelated network with missing/null contract metadata, a missing network
label or an invalid field type previously rejected the entire USDT response,
including valid Ethereum and TON routes.

Each named network is now decoded and validated separately. Invalid rows remain
quarantined; they cannot supply deposit/withdrawal availability or limits.
Independently valid route identity fields remain available for ambiguity checks.
Missing/unusable network identifiers and duplicate identifiers still reject the
response. An invalid selected route, competing routes or a mismatched full
contract never fall back to a ticker, default network or old cached address.

The selected route still requires its exact reviewed full contract, current
deposit-enabled flag, precision and deposit minimum. The separately fetched
deposit address must match the selected network, corroborate the full contract
or its documented six-character suffix, pass wallet address validation and
retain the exact TON memo. Payments keep their existing exact approval and
durable original-operation protections.

Primary API references: [coin/network metadata](https://bybit-exchange.github.io/docs/v5/asset/coin-info)
and [master deposit address](https://bybit-exchange.github.io/docs/v5/asset/deposit/master-deposit-addr).
Metadata lookup uses only the existing authenticated GET; it does not change
Bybit's deposit-account setting, authorize a payment, or resolve an old operation.

Regression fixtures cover incomplete unrelated networks before/after valid
ETH/TON USDT rows, missing/null/wrong-type identity fields, duplicate identifiers,
invalid competing TON routes and selected invalid metadata. Coordinator fixtures
check previews remain read-only and explicit USDT payments preserve six-decimal
atomic amounts, the checked destination and TON memo. They use synthetic data;
no live account credentials, deposit or mainnet transaction are part of these tests.

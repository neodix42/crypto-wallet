# Bitcoin

The native Bitcoin adapter supports BTC on `bitcoin-mainnet` and testnet3 on
`bitcoin-testnet`. BTC has eight decimal places. Mainnet is the default app
profile; the testnet app profile keeps its own encrypted vault and Bitcoin keys.
Bitcoin appears in newly created accounts, phrase imports and existing account
groups after unlock. An upgrade preserves existing wallet identities, hidden
groups, transaction records and encrypted seeds.

## Addresses and recovery

The registered profile is `bitcoin-bip84-p2wpkh-v1`. It derives the fixed receiving
address at `m/84'/0'/account'/0/0` on mainnet and
`m/84'/1'/account'/0/0` on testnet3. Change uses branch 1, index 0 of that same
account. The account index belongs to the derivation path; imported roots have
their own local group and start at account zero. Imported roots stay encrypted
under the existing app password. Receive and change addresses are checked
against their public keys and rederived from the correct root on unlock/signing.

This version monitors those two fixed addresses per account. It does not rotate
addresses, scan arbitrary BIP44/BIP49/Taproot paths, discover later address
indices from another Bitcoin wallet, or restore local journal records from a
phrase. Reusing addresses has privacy costs. Keep the original derivation path
and account index with any recovery record. Recovering the same phrase with its
original BIP39 passphrase reconstructs these canonical addresses.

## Providers and observations

The defaults are Blockstream Esplora at `https://blockstream.info/api` and
`https://blockstream.info/testnet/api`. Settings → Networks accepts an Esplora
base URL, including an explicit loopback HTTP instance for local development;
remote endpoints require HTTPS. Bitcoin Core JSON-RPC is a different protocol
and is not a supported replacement URL. Custom endpoint credentials are not
part of the Bitcoin adapter.

Reads verify the configured network's genesis identity, bound responses and
reject malformed or inconsistent data. UTXO and history indexes provide
candidates; transaction bytes, hashes, previous outputs and owned scripts are
checked locally. The server still supplies chain/confirmation observations and
can omit transactions, censor requests or misreport chain state. This is a
trusted-provider wallet, not an SPV/full-consensus client. Provider failures
remain unavailable observations rather than successful zero balances.

## Sending and transaction records

Balances and coin selection use confirmed spendable outputs at both owned
addresses, excluding immature coinbase funds. Unconfirmed incoming funds are
not spendable. Payments select bounded UTXOs and create the exact recipient
output plus owned change when needed. Values use integer satoshis. The signer
checks input funding transactions, scripts, sums, fees, change ownership and the
complete immutable plan before signing with SIGHASH_ALL. Each payment requires
its own approval and app-password confirmation.

The fee estimate targets six blocks and is rounded up to an integer sat/vbyte.
The signed transaction fixes its actual input-minus-output fee. Conservative
546-satoshi dust limits apply to recipient/change outputs; a remainder that
cannot cover change and its output fee is included in the exact reviewed fee.
The wallet bounds observations to 128 UTXOs and each payment to 32 inputs,
with a 192 KiB aggregate plan-payload limit, a 1,000 sat/vbyte rate ceiling and
1,000,000-satoshi fee ceiling. Oversized funding transactions or combined
funding metadata require another wallet; these bounds preserve access to the
original operation through the app's recovery pages. Transactions disable opt-in RBF. The wallet
does not automatically replace a transaction, choose new inputs after signing,
rebroadcast on restart, or infer failure solely because an original transaction
is absent from an index. Lost submission acknowledgements remain UNKNOWN with
the original bytes and account reservation. Six observed confirmations are
required for the wallet's CONFIRMED state; reorganizations remain possible.

History presents checked native BTC effects, block timestamps and fixed-network
Blockstream explorer links. Unknown multi-input peers are left unknown rather
than inferred from descriptive provider text. Comments remain empty. Bitcoin
support does not add a reviewed Bitcoin exchange deposit/withdrawal route.

## References and evidence scope

Primary specifications are [BIP84 native SegWit derivation](https://github.com/bitcoin/bips/blob/master/bip-0084.mediawiki),
[BIP143 witness signatures](https://github.com/bitcoin/bips/blob/master/bip-0143.mediawiki)
and the [Esplora API](https://github.com/Blockstream/esplora/blob/master/API.md).
Cryptographic and transaction primitives come from checksum-pinned btcsuite
modules; their redistribution notices are embedded with the application.

Tests use public derivation vectors, synthetic transactions and disposable local
HTTP providers to check derivation, signing/interpreter acceptance, transaction
tampering, provider failures, selected-chain identity, fee/Max behavior, history,
encrypted recovery and account upgrades. No real user storage or secrets are
used, and no Bitcoin mainnet transaction is sent by the tests. Funded live-chain
acceptance and an independent security review remain separate evidence gates.

# Vault and recovery format v1

The optional `importedSeeds` member stores up to 20 separately imported BIP39
roots inside the authenticated encrypted plaintext. Each root records its
public `group`, secret `entropy` and secret original BIP39 `passphrase`. The
same Argon2id/XChaCha20-Poly1305 vault envelope and current app password protect
all roots; there are no separate plaintext phrase files or browser records.
Password rotation re-encrypts the complete vault. Destroy/lock clears imported
entropy and passphrase buffers alongside the Main root.

Imported account descriptors include optional `importedGroup`, in the uint32
range starting at 2147483648, and a correspondingly namespaced account ID.
Their actual derivation `index` identifies that imported root’s deterministic
account, beginning at zero. Existing index-zero group IDs remain unchanged;
later imported indices use separate bounded public group keys. The stored
`importedGroup` continues to identify the original root, and account IDs retain
the same root namespace. Grouping never changes a chain path, public key,
address or TON StateInit. Validation requires a unique stored
root for every imported group, supported entropy lengths and bounded
passphrases. The signer rederives every descriptor from its exact root on unlock
and selects that root again for signing. Public snapshots contain descriptors
only. Legacy descriptors omit the new field and preserve their serialized
identities and original journal digests. Existing vaults without imported roots
remain readable; older application versions may reject vaults containing this
extension. Main-root phrase recovery does not reconstruct imported roots.

Current address-book extension: optional `addressBook` entries are encrypted and
authenticated inside the same schema-1 plaintext. Each records `id`, `accountId`,
automatically assigned exact `network`, `name`, `address` and optional TON `memo`.
Validation binds an existing active owned descriptor, its chain address syntax,
unique bounded IDs/names/destinations and count/text limits. Older vaults without
this member load unchanged; older applications that reject this member cannot be
assumed to read newly written vaults. Final deletion uses canonical absent
metadata, preserving encode/decode recovery verification. It grants no payment
authority and is not reconstructed from a phrase. See [ADDRESS_BOOK.md](ADDRESS_BOOK.md).
Current dialogs use Wails/WebKitGTK; Electron references below record historical
interface details and do not describe the current shipped runtime.

The live vault uses the authenticated binary envelope below. This document describes `internal/vault`; it is not a cryptographic audit. No plaintext keystore or OS-keyring wrapping is used. Product recovery now imports a recorded BIP39 phrase, rather than creating/verifying/restoring portable encrypted backup files. Existing local ciphertext remains encrypted with the same algorithms and resource bounds.

All integers in the 72-byte header are unsigned big endian. The complete header is XChaCha20-Poly1305 associated data.

| Offset | Bytes | Meaning |
|---|---:|---|
| 0 | 8 | ASCII `LWVLT001` |
| 8 | 2 | Format version 1 |
| 10 | 1 | KDF identifier 1: Argon2id v1.3 |
| 11 | 1 | AEAD identifier 1: XChaCha20-Poly1305 |
| 12 | 4 | Argon2 memory, KiB |
| 16 | 4 | Argon2 passes |
| 20 | 1 | Argon2 lanes |
| 21 | 3 | Reserved, must be zero |
| 24 | 16 | Fresh OS-random salt |
| 40 | 24 | Fresh OS-random nonce |
| 64 | 8 | Ciphertext bytes including 16-byte tag |
| 72 | variable | Ciphertext and tag |

The derived storage key is 32 bytes. Default parameters are 262144 KiB, 3 passes, 4 lanes. Accepted memory is 65536–524288 KiB in multiples of 1024, passes 3–6, exactly four lanes. Format, lengths and these resource bounds are checked before any KDF. A process-wide mutex permits one active KDF. Plaintext is nonempty and at most 16 MiB. Truncation, appended data, unsupported versions/algorithms, nonzero reserved bytes and any authentication failure release no partial plaintext. Password creation accepts 12–4096 UTF-8 bytes with no normalization. Decryption permits legacy shorter inputs only to authenticate an existing envelope; no shorter password can be created by v1. Fresh salt/nonce are drawn with `crypto/rand` for every encryption, with no fallback.

Unlock authenticates and validates the existing envelope and descriptors. If no
restart-recovery state changes, it preserves the current/previous ciphertext,
generation and stored KDF parameters instead of re-encrypting unchanged data.
Payment `PREPARED`/`AWAITING_CONFIRMATION` cancellation, `SUBMITTING` → `UNKNOWN`,
unsigned exchange cancellation and clearing a present retired backup flag still
commit a new authenticated generation before returning an unlocked session. Any
such commit failure locks the signer. These writes retain their independent
decrypt-and-compare verification and full atomic persistence path. Signed bytes,
original identities and unresolved reservations are preserved across later
read-only unlocks; the change adds no stored key or password-verification cache.

The encrypted plaintext is strict JSON schema version 1: wallet ID, positive generation, `bip39-english-v1`, entropy (16/20/24/28/32 bytes), optional BIP39 passphrase, mainnet/testnet environment, creation birthday, `recoveryConfirmed`, account descriptors, transaction journal and encrypted RPC settings/credentials. `recoveryConfirmed` is true only after Go verification of the recorded words entered in the isolated Electron prompt for generated/pending roots or acknowledgement of the recovery limits during known-phrase import. False or absent means setup is pending and cannot authorize receive, preparation or signing on either profile. A former schema-1 `backupVerified` member is accepted only for compatibility with existing local ciphertext; it is ignored as authority and does not imply `recoveryConfirmed`. Authenticated unlock clears this deprecated flag before persisting the current local vault. Older installed versions that reject the new member cannot be assumed to open newly written vaults. Duplicate keys at every depth, other unknown fields, trailing data and nesting above 32 are rejected. Account count and operation count are each bounded at 10000. Root/account/profile/journal metadata are authenticated together. Signed artifacts remain encrypted with the root. Public snapshots expose the completion boolean but omit all signed bytes, entropy, phrases, passphrases, passwords and RPC credentials. The separately typed transient prompt/reply transport is the explicit owner-authorized exception for entered credentials and phrase display/import; it is not persisted and is unavailable to the ordinary portfolio bridge. It passes through the coordinator, Electron main and a dedicated prompt renderer/preload. Binary seeds, entropy, vault keys and private/extended keys never cross into Electron. This interface change does not alter vault encryption, derivation or authenticated completion semantics.

Descriptors preserve family, immutable profile, actual index, network, public key, full address, contract/discovery/association parameters and hidden status. Hidden accounts remain recoverable and retain their index. Profile IDs and exact protocol details are in source and [chain evidence](STATUS.md). Decred stores xpub, receive/change counters, birthday, gap, per-branch address limit and block budget. NEAR named associations and Aptos rotated-address associations are checked against the derived key during recovery and current network authority before signing. TON retains its V5R1 parameters. Password rotation changes envelope encryption, never derivation.

The owner's later Exchange request adds an optional `exchange` member to the encrypted schema-1 plaintext. This is an explicit extension of the original v1 scope, which excluded trading; it does not enable arbitrary exchange actions or general token discovery. Existing vaults without the member remain readable and keep the same root/account identities. A version that predates this member cannot be assumed to read a newly written vault, because unknown fields fail closed. The authenticated envelope, KDF and file permissions are unchanged.

`exchange.credentials` stores the selected fixed Bybit production endpoint, HMAC API key and API secret inside the existing encrypted envelope. Byte slices use JSON's base64 representation inside that ciphertext; base64 is not an additional encryption layer. The signer clears the credential buffers on lock/destruction as a best-effort measure. The ordinary portfolio receives connection state, endpoint and the key's last four characters, never the complete API key or secret. The entered key/secret use the existing masked isolated Electron prompt transport. Subsequent authenticated requests return only their exact API key/HMAC header capability over the private signer/core channel; the API secret is not returned. The network-enabled core needs those headers to contact Bybit, and the HTTP client does not retain a credential cache.

`exchange.operations` holds at most 1,000 records; reaching the bound refuses another operation instead of silently deleting unresolved history. Each record contains a random 32-character hexadecimal operation ID, operation kind (`swap`, `transfer`, `withdraw`), endpoint and credential namespace, selected owned account/asset, canonical request payload of at most 8,192 bytes, immutable-intent digest, creation/expiry, state and any observed remote ID or fixed rejection code. Transfer UUIDs are formatted from the same durable ID; spot orders use it as `orderLinkId` and withdrawals as `requestId`. The credential namespace hashes the endpoint and API key, so unresolved records cannot silently move to another configured key/endpoint. It is not proof of an independently verified Bybit account identity. Status exposes a bounded recent window plus older unresolved records to the private coordinator; the coordinator projects only public operation fields for the portfolio. The raw request payload, credential namespace and beneficiary information are absent from that public projection.

Exchange states are `PREPARED`, `AUTHORIZED`, `SUBMITTING`, `PENDING`, `UNKNOWN`, `CONFIRMED`, `FAILED` and `CANCELLED`. Preparation persists the request before confirmation. Exact Go-authored approval and password reauthentication create a digest-bound in-memory one-use capability after persisting `AUTHORIZED`. The signer consumes that capability and durably commits `SUBMITTING` before releasing an HMAC for the exact allowlisted request. Lock destroys the capability; unlock durably cancels unsigned `PREPARED`/`AUTHORIZED` records while preserving already-submitting/pending/unknown records. Expired or altered requests cannot reuse an approval. A persistence error locks the signer and releases no undurable HMAC capability. A lost or ambiguous response blocks new exchange writes; it does not create another ID or automatically retry the POST. Only a direct first-POST REST rejection with code `10001`, `10003`, `10004` or `10005` can persist `FAILED` without a remote ID. This exception cannot resolve an earlier `UNKNOWN`, a duplicate response or a known remote record. State, observed remote ID and rejection code are mutable observations excluded from the immutable-intent digest; the envelope authenticates them together with the complete record.

UAE withdrawals to the user's owned personal wallet collect eight documented beneficiary fields in two masked Electron dialogs. The canonical request contains the documented legacy `beneficiary` object; no UAE questionnaire schema is invented. The final Go approval shows the exact fields and `https://api.bybit.ae` before authorizing their transmission. The information remains encrypted in the operation journal, including a cancelled prepared record and retained encrypted prior generations. It is never put in ordinary snapshots, logs, browser storage, QR or clipboard. The private coordinator sees it because it must send the approved request to Bybit; that is an explicit privacy boundary. Known TR/KZ/EU/ID withdrawal endpoints are refused until their separate required forms are implemented. Other account-specific checks may still be required by Bybit. See its [withdrawal fields](https://bybit-exchange.github.io/docs/v5/asset/withdraw) and [published questionnaire coverage](https://bybit-exchange.github.io/docs/v5/asset/withdraw/questionnaire).

The recovery phrase reconstructs wallet keys, not Bybit credentials, balances held in custody, beneficiary records or the exchange operation journal. A fresh phrase restoration must reconnect the exchange separately and reconcile any previous exchange activity with Bybit before authorizing replacement operations. An intact encrypted vault retains the original IDs and uncertainty states. Disconnecting clears stored credentials and unsigned approvals while keeping unresolved operation records; it neither revokes the key at Bybit nor recalls an accepted order/withdrawal. Password rotation protects the same exchange metadata under the new envelope password; old encrypted generations remain recoverable with their former passwords.

Storage directory migration changes no encryption/AAD/schema identity: startup atomically renames the old `localwallet` root to `cryptowallet`; it never decrypts, merges or overwrites existing directories. See [migration safeguards](STORAGE_DIRECTORY.md).

Live profiles are `$XDG_CONFIG_HOME/cryptowallet/{testnet,mainnet}`, defaulting to `~/.config/cryptowallet/…`. `vault.lwv` is current, `vault.previous.lwv` preserves the previous ciphertext, and `writer.lock` is a single-writer flock. Directory creation and traversal use verified directory FDs and no-follow semantics. Private live-profile directories must be owned by the current UID with mode 0700; files are regular owner-only mode 0600 with one link. Symlinks, hardlinks, FIFOs and unexpected owners/modes are rejected. Atomic same-directory ciphertext writes use an unpredictable exclusive temporary file, full write, file fsync, rename and directory fsync. Temporary files contain ciphertext only. Tests inject failures at write/sync/rename/directory-sync and resource limits; either the complete old or complete new file may survive a crash. On live-vault persistence error the engine locks and returns no undurable signed artifact.

Creation persists an encrypted pending root before displaying its phrase, so cancelling or terminating during recording does not replace it with a new root. Correct recorded-word confirmation persists `recoveryConfirmed` through the ordinary authenticated atomic-write path. A persistence failure locks the engine rather than granting undurable authority. Resuming pending setup requires app-password reauthentication checked in Go; an already confirmed root has no setup-completion action. The separate Settings backup display authenticates the current app password and displays numbered words without persisting any change to ciphertext, generation, completion or journal. Password rotation re-encrypts the same root and preserves completion. The app no longer offers portable encrypted-file export, verification or file restore. A recovery phrase plus its original optional BIP39 passphrase reproduces canonical keys into an empty profile under a newly chosen storage password; it does not reproduce every field of the old vault.

Generation detects inconsistent application state within a loaded session; it cannot detect an attacker restoring the entire directory or older valid ciphertext. There is no external monotonic counter or anti-rollback service. Replacing a confirmed vault with older authenticated pending ciphertext can restore recovery-completion eligibility after password authentication; setup-completion state is not rollback-proof. The separately authenticated backup display does not reset it. Phrase-only restoration does not contain additional account indices, hidden labels, associations, settings, DCR receive/change counters or transaction records. It reconstructs canonical index-zero accounts, with explicitly bounded account/address discovery for later activity. Reconcile prior payment identities before another payment: a fresh installation cannot recover a missing local journal from the phrase. Unknown outcomes in an intact journal preserve reservations and are never automatically re-signed.

Only schema 1 is supported. Unknown future versions fail closed. The optional completion member and ignored former backup member provide the stated in-schema compatibility; no successful cross-schema migration is claimed. Preserve and authenticate existing ciphertext and record the recovery phrase before relying on a new installation. `vault.previous.lwv` is a crash-recovery aid, not an independent backup. The phrase does not carry network selection or restore noncanonical associations; follow [RECOVERY.md](RECOVERY.md) and compare known public addresses.

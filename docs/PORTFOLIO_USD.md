# Account and network USD balances

The account heading and each network wallet row value native currency, every
tracked token with an available price, and supported NEAR staking positions.
The native-balance column retains four decimals and full precision on hover;
the **In USD** column uses cents. Exact rational quantities are summed before rounding
each displayed subtotal. Wallet asset quantities and payment amounts are unchanged.

The Network column fits each complete network name and avatar. Long addresses
and balances retain their full text in independent scroll areas, leaving the
Copy and QR controls in their own column. Narrow windows can scroll the table.

NEAR includes both AstroStakers and Atomic Nodes, plus a valid selected custom
pool. Each position contributes staked plus unstaked funds once. Withdrawable
funds are part of unstaked funds; compounded rewards are already in staked funds.
Pool observations must match the wallet descriptor and the liquid balance’s
exact final block. Old pre-withdrawal pool values cannot be added to a new liquid
balance. Failed pool reads stay partial while successful pools remain visible.
While an overview is open, periodic refresh obtains a new coherent liquid and
pool observation. Failed liquid reads retry with a backoff. Opening Send pauses
this background staking work so it cannot delay fee and Max calculations.
Refresh wallet state also obtains a new coherent balance/pool observation.

Prices are indicative public observations:

- Reviewed native/issuer identities use existing public Bybit/Binance spot data.
  The observed [Coinbase USDT/USD rate](https://api.coinbase.com/v2/exchange-rates?currency=USDT)
  converts these values to USD. A valid fresh HTTP Date is required; USDT is
  never assumed to be exactly one dollar.
- Tracked EVM and NEAR tokens may use exact network/contract USD prices from
  [DefiLlama](https://docs.llama.fi/list-your-project/how-to-request-token-pricing).
  Returned decimals must match verified local metadata; confidence must be at
  least 0.99. Symbols never identify a price. Missing prices stay unpriced.

Reads are cached for one minute. Spot/conversion observations expire after two
minutes; contract prices expire after fifteen minutes and future observations
are refused. Failed or malformed responses do not become zero balances. No
prices are assigned to testnet assets. Hidden wallets and exchange custody
remain outside account totals.

Public pricing sends only fixed currency requests and bounded tracked-token
contract identities (up to 512 assets, 64 per contract-price request). It sends
no wallet addresses, quantities, RPC credentials, API keys, passwords or signing
material. Price sources can still misprice, omit, delay or deny data; these
estimates do not establish spendability or an executable exchange offer.

Base history and automatic token discovery are separate from balance/pricing
reads. Their public explorer fallbacks are bounded and explicitly partial;
tracked ZEN and other approved tokens retain independent on-chain balance
verification. See [Base history scope](BASE_HISTORY.md).

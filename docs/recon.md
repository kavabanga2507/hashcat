# Finding the real parameters

`hcminer`'s defaults are the *shape* these contracts usually take. Before
mining for real, replace them with what the site actually does. Three sources,
cheapest first.

## 1. The site's own JavaScript

The browser miner contains the exact preimage and the exact contract call.

```sh
./scripts/recon.sh https://hashcats.fun/mine ./recon
npx prettier --write ./recon/js     # the bundles are minified
less ./recon/findings.txt
```

What to pull out of it:

- **Contract address** — the 20-byte hex that appears near the mining code.
- **RPC endpoint and chain id** — hashcats mints on Robinhood Chain, so this is
  its RPC, not an Ethereum mainnet one.
- **The preimage order.** Find the `keccak256(...)` or `solidityPacked(...)`
  call in the mining loop. The argument order there *is* `--layout`. If it
  packs `[address, uint256, bytes32, bytes32]` from `[account, nonce, lastWork,
  blockHash]`, that is the default `addr,nonce,work,block`. Any other order,
  and every hash you find will be rejected.
- **The nonce width.** A JS miner often uses a `uint256` nonce; if it packs a
  `uint64`, use `nonce:8`.
- **The mint call** — its name and argument types become `--sig-mint`, and what
  the browser passes becomes `--mint-args`.
- **Whether a price is attached** — an `msg.value` in the browser's transaction
  means `--sig-price` must resolve, or the mint reverts.

## 2. The contract itself

```sh
export HC_RPC=... HC_CONTRACT=0x...
./hcminer probe
```

`probe` calls a list of view functions common to PoW mints and prints the ones
that answer. That confirms the names for `--sig-target`, `--sig-work` and
`--sig-price`. Add your own guesses with `--also 'foo()(uint256)'`.

If the contract is verified on the chain's explorer, read its source instead —
the `require` that checks the hash tells you the preimage exactly, and it is
worth more than any amount of probing.

## 3. A past mint transaction

Open the contract's activity on the explorer, pick any successful mint, and
look at its input data. The first four bytes are the selector of the mint
function; the arguments after it are what `--mint-args` has to reproduce, in
that order. The value attached is the price.

## Confirming before you spend

```sh
./hcminer mine --dry-run
```

This finds one real nonce against the live target and prints it without
sending. Then let the real run estimate gas: `hcminer` estimates before
submitting, and a failed estimate means the contract would have rejected the
solution — it reports that instead of paying for a revert.

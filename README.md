# hcminer

A proof-of-work mint miner, built to run on a rented box (RunPod or anything
else that gives you a shell) instead of in a browser tab.

Sites like [hashcats.fun](https://hashcats.fun/) mint an NFT by proof of work:
your browser hashes `keccak256(your address ‖ nonce ‖ previous winning hash ‖ a
recent block hash)`, and the first hash that sorts below the contract's target
is a ticket you send on-chain with the epoch's price attached. A browser does a
few hundred thousand hashes a second. One idle server core does about two
million.

`hcminer` does the same search across every core, watches the contract so it
restarts the moment someone else mints, and submits the winning nonce itself.

**Nothing about the contract is hard-coded.** Point it at one with cast-style
signatures, so the same binary works when the site changes its ABI, or for a
different mint entirely.

## Read this before you run it

- **You still have to fill in the contract details.** The defaults below are
  the common shape of these contracts, not hashcats' actual ABI. Get the real
  values with `scripts/recon.sh` (see [docs/recon.md](docs/recon.md)) and check
  them with `hcminer probe`. Mining against a guessed layout finds hashes the
  contract will reject, and every rejected submission still costs gas.
- **Check RunPod's terms yourself.** RunPod's acceptable-use policy has
  historically restricted cryptocurrency mining. Whether a one-off NFT mint
  counts is a question for them, not for this README — but a terminated account
  mid-mint loses both the pod and the race.
- **A key on a rented machine is a key someone else's hardware has seen.** Use
  a fresh wallet funded with the mint price plus gas, and nothing else.
- **Raw hashrate is probably not your bottleneck.** See
  [docs/tuning.md](docs/tuning.md): these races are usually won on latency to
  the RPC and on fee priority, not on cores.

## Build

```sh
go build -o hcminer ./cmd/hcminer
./hcminer bench            # how fast is this machine?
```

## Use

```sh
export HC_PRIVATE_KEY=0x...          # never passed as a flag
export HC_RPC=https://<chain-rpc>
export HC_CONTRACT=0x...

./hcminer addr                       # which address will be mining
./hcminer probe                      # which view functions the contract answers

./hcminer mine --dry-run             # find one nonce, print it, send nothing
./hcminer mine --max-mints 1         # mine for real
```

### Describing the contract

| Flag | Env | Default | What it is |
| --- | --- | --- | --- |
| `--layout` | `HC_LAYOUT` | `addr,nonce,work,block` | preimage field order, as `abi.encodePacked` would render it |
| `--sig-target` | `HC_SIG_TARGET` | `target()(uint256)` | view returning the difficulty target |
| `--sig-work` | `HC_SIG_WORK` | `lastWork()(bytes32)` | view returning the previous winning hash (empty to omit) |
| `--sig-price` | `HC_SIG_PRICE` | `price()(uint256)` | view returning the mint price in wei (empty if free) |
| `--sig-mint` | `HC_SIG_MINT` | `mine(uint256)` | the call that claims the mint |
| `--mint-args` | `HC_MINT_ARGS` | `nonce` | which values to pass to it, in order |

Preimage fields are `addr`, `nonce`, `work`, `block`, `epoch`, `price`, `salt`.
Each takes its natural width (20 bytes for an address, 32 for everything else);
override with `name:bytes`, e.g. `addr,nonce:8,work`. `--mint-args` draws from
the same names plus `digest`, the winning hash.

So a contract with `claim(bytes32 digest, uint256 nonce)` and a preimage of
`keccak256(work ‖ addr ‖ nonce)` is:

```sh
./hcminer mine \
  --layout 'work,addr,nonce' \
  --sig-mint 'claim(bytes32,uint256)' \
  --mint-args 'digest,nonce'
```

### Tuning the race

| Flag | Default | What it does |
| --- | --- | --- |
| `--threads` | all cores | parallel search workers |
| `--refresh` | `3s` | how often to re-read state and abandon stale work |
| `--block-offset` | `1` | use the hash of `head-N` in the preimage |
| `--fee-bump` | `1.5` | multiply the node's suggested fee to land sooner |
| `--tip-gwei`, `--fee-gwei` | node's suggestion | set fees outright |
| `--legacy-tx` | off | pre-EIP-1559 transaction |
| `--max-mints` | `1` | `0` runs until you stop it |

## Running it on RunPod

See [deploy/runpod/README.md](deploy/runpod/README.md).

## Layout

```
cmd/hcminer/      CLI: mine, bench, probe, addr
internal/pow/     preimage template + the parallel keccak256 search
internal/chain/   signature parsing, eth_call, transaction submission
internal/mine/    the mint loop: read state, search, submit, restart when stale
deploy/runpod/    Dockerfile and pod instructions
scripts/recon.sh  pull a mint site's JS to find its contract and preimage
```

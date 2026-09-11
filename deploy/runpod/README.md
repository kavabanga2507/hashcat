# Running hcminer on RunPod

Two routes. The pod terminal is the fast one; the custom image is the one worth
having once the parameters are settled.

Before either: **check RunPod's acceptable-use policy on cryptocurrency
mining.** It has historically restricted it. Losing the pod halfway through a
mint costs you the race and the gas.

## Pick a CPU pod, not a GPU pod

This miner is keccak256 on the CPU. A GPU does nothing for it, and a mint race
is usually decided by how fast your transaction reaches a block, not by how
many hashes you threw at it — see [../../docs/tuning.md](../../docs/tuning.md).

Rough numbers, measured with `hcminer bench`:

| where | hashrate |
| --- | --- |
| browser tab (JS/WASM) | ~0.1–0.5 MH/s |
| 4-core CPU pod | ~9 MH/s |
| 32-core CPU pod | ~70 MH/s |

So the cheapest CPU pod already buys you a 20–50× edge over the site's own
miner. Start there, and pick a region close to the chain's RPC endpoint.

## Route 1: a pod terminal (fastest to try)

1. RunPod → **Pods** → **Deploy** → **CPU**. Any instance; more vCPU is more
   hashrate, and there is no GPU to pay for.
2. Template: any Ubuntu/base image with a shell. No ports needed — the miner
   only makes outbound calls.
3. **Connect** → **Start Web Terminal** (or SSH), then:

```sh
apt-get update && apt-get install -y golang-go git tmux
git clone https://github.com/kavabanga2507/hashcat && cd hashcat
go build -o hcminer ./cmd/hcminer
./hcminer bench

export HC_RPC=https://<chain-rpc>
export HC_CONTRACT=0x...
read -rs HC_PRIVATE_KEY && export HC_PRIVATE_KEY   # typed, not echoed, not in history
./hcminer addr        # fund this address, then:

tmux new -s mine      # so the miner survives the terminal closing
./hcminer probe
./hcminer mine --dry-run
./hcminer mine --max-mints 1
```

`read -rs` keeps the key out of your shell history and out of
`ps`. Detach from tmux with `Ctrl-b d`; reattach with `tmux attach -t mine`.

## Route 2: a custom template (repeatable)

Build and push the image:

```sh
docker build -f deploy/runpod/Dockerfile -t <you>/hcminer:1 .
docker push <you>/hcminer:1
```

In RunPod → **Templates** → **New Template**:

- **Container image**: `<you>/hcminer:1`
- **Container start command**: `mine --max-mints 1`
- **Environment variables**:

| name | value |
| --- | --- |
| `HC_RPC` | the chain's RPC endpoint |
| `HC_CONTRACT` | the mint contract |
| `HC_PRIVATE_KEY` | a **fresh** key, funded with the mint price plus gas |
| `HC_LAYOUT` | e.g. `addr,nonce,work,block` |
| `HC_SIG_TARGET` | e.g. `target()(uint256)` |
| `HC_SIG_WORK` | e.g. `lastWork()(bytes32)` |
| `HC_SIG_PRICE` | e.g. `price()(uint256)` |
| `HC_SIG_MINT` | e.g. `mine(uint256)` |
| `HC_MINT_ARGS` | e.g. `nonce` |

Deploy a CPU pod from the template. Logs show the puzzle, the hashrate every
ten seconds, and the transaction hash when it submits. The container exits after
`--max-mints` mints, so the pod stops billing once it has won.

Dry-run the image locally first — same env, no money at risk:

```sh
docker compose -f deploy/runpod/docker-compose.yml run --rm miner
```

## Cost

The pod bills by the second while it runs. Set `--max-mints 1` so it exits on
success, and set a spending limit on the pod: a miner left running against a
target it can never hit will happily bill all week.

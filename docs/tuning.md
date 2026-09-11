# Where the race is actually won

## Hashrate is the part that looks important

`hcminer bench` on a 4-core box: ~9 MH/s, so ~2.2 MH/s per core. A browser
managing 0.2 MH/s is 45× slower. Scaling cores is linear, so a 32-core pod is
around 70 MH/s.

That matters only up to the point where you find a valid hash before the puzzle
moves. Past that, extra cores buy nothing.

## Two clocks you are racing

Both of these invalidate work in flight, and `hcminer` restarts the search when
either fires:

- **Someone else mints.** The previous winning hash is in the preimage, so
  every mint resets the search for everyone. On a busy mint this is the clock
  that matters.
- **The block rolls.** A recent block hash is in the preimage too. Once the
  contract stops accepting that block, hashes found against it are dead.

So the useful question is not "how many hashes per second" but "do I find one
inside the window". If a 4-core pod finds a solution in two seconds and the
window is thirty, 32 cores wins you nothing.

Estimate it: at rate `R` hashes/sec against a target that accepts one hash in
`2^d`, expect `2^d / R` seconds. `bench` prints `R`; the target comes from
`hcminer probe`. A target of `2^232` in a 256-bit space is one in `2^24` —
about two seconds at 9 MH/s.

## What actually decides it

1. **RPC latency.** You learn a competitor minted, and your own transaction
   lands, over the same connection. Put the pod in the region nearest the RPC
   endpoint. A private endpoint beats a public one that rate-limits you at the
   moment you need it most.
2. **Fee priority.** Finding the nonce first means nothing if another
   transaction is ordered ahead of yours. `--fee-bump 1.5` is a starting point;
   raise it on a contested mint. On a chain with a centralised sequencer,
   arrival order at the sequencer can matter more than the fee.
3. **`--refresh`.** The poll interval sets how long you keep hashing at a dead
   puzzle. Shorter reacts faster but costs RPC calls; if the endpoint rate
   limits you, back off to 5s and lose a little.
4. **Gas limit.** `--gas-limit` skips the estimate call, shaving a round trip
   off submission. Take the number from a successful mint on the explorer and
   add headroom. You lose the pre-flight check that catches a wrong preimage, so
   only do this after a mint has actually succeeded.

## Why not a GPU

Keccak256 does port to a GPU, and a datacentre card would reach into the GH/s.
It is the wrong trade here: it is a CUDA kernel to write and debug, RunPod bills
a GPU pod many times a CPU pod, and it optimises the one term that is already
not the bottleneck. Reach for it only if `bench` says you genuinely cannot find
a solution inside the window.

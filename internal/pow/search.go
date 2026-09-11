package pow

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/crypto"
)

// Solution is a nonce whose keccak256 digest sorts below the target.
type Solution struct {
	Nonce  uint64
	Digest [32]byte
}

// Search hashes nonces from start, stepping by stride, until the digest sorts
// below target, ctx is cancelled, or the nonce space wraps. Every hash tried is
// added to counter, which may be nil.
func Search(ctx context.Context, t *Template, target []byte, start, stride uint64, counter *atomic.Uint64) (Solution, bool) {
	w := t.Clone()
	st := crypto.NewKeccakState()
	var digest [32]byte
	var local uint64

	for nonce := start; ; nonce += stride {
		w.setNonce(nonce)
		st.Reset()
		st.Write(w.buf)
		st.Read(digest[:])

		local++
		if local&0xffff == 0 {
			if counter != nil {
				counter.Add(local)
			}
			local = 0
			select {
			case <-ctx.Done():
				return Solution{}, false
			default:
			}
		}

		if bytes.Compare(digest[:], target) < 0 {
			if counter != nil {
				counter.Add(local)
			}
			return Solution{Nonce: nonce, Digest: digest}, true
		}
		if nonce+stride < nonce { // wrapped
			if counter != nil {
				counter.Add(local)
			}
			return Solution{}, false
		}
	}
}

// SearchParallel runs threads workers over interleaved nonce ranges and returns
// the first solution any of them finds.
func SearchParallel(ctx context.Context, t *Template, target []byte, start uint64, threads int, counter *atomic.Uint64) (Solution, bool) {
	if threads < 1 {
		threads = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		found bool
		sol   Solution
	)
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, ok := Search(ctx, t, target, start+uint64(i), uint64(threads), counter)
			if !ok {
				return
			}
			mu.Lock()
			if !found {
				found, sol = true, s
			}
			mu.Unlock()
			cancel()
		}(i)
	}
	wg.Wait()
	return sol, found
}

// Package mine drives the mint loop: read the contract's current puzzle,
// search for a nonce, submit it, and restart whenever the puzzle moves.
package mine

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"log"
	"math/big"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/kavabanga2507/hashcat/internal/chain"
	"github.com/kavabanga2507/hashcat/internal/pow"
)

// Config describes one PoW-mint contract and how hard to push at it. Every
// signature is a cast-style string so the miner can be pointed at a contract
// without regenerating bindings.
type Config struct {
	Contract common.Address
	Key      *ecdsa.PrivateKey

	Layout    string // preimage field order, e.g. "addr,nonce,work,block"
	SigTarget string // view returning the difficulty target
	SigWork   string // view returning the previous winning hash ("" if unused)
	SigPrice  string // view returning the mint price in wei ("" if free)
	SigMint   string // the state-changing call that claims the mint
	MintArgs  []string

	BlockOffset uint64        // hash of head-BlockOffset goes into the preimage
	Threads     int           // parallel search workers
	Refresh     time.Duration // how often to re-read contract state
	MaxMints    int           // stop after this many successful mints (0 = forever)
	DryRun      bool

	Tx chain.TxOpts
}

// Miner holds the parsed configuration for one mint target.
type Miner struct {
	cfg  Config
	cl   *chain.Client
	from common.Address

	sigTarget, sigWork, sigPrice, sigMint *chain.Sig

	hashes atomic.Uint64
}

// New parses cfg's signatures and binds the miner to a connected client.
func New(cl *chain.Client, cfg Config) (*Miner, error) {
	if cfg.Key == nil {
		return nil, errors.New("no private key: set HC_PRIVATE_KEY")
	}
	if cfg.Threads < 1 {
		cfg.Threads = 1
	}
	if cfg.Refresh <= 0 {
		cfg.Refresh = 3 * time.Second
	}
	m := &Miner{cfg: cfg, cl: cl, from: crypto.PubkeyToAddress(cfg.Key.PublicKey)}

	var err error
	if m.sigTarget, err = chain.ParseSig(cfg.SigTarget); err != nil {
		return nil, err
	}
	if cfg.SigWork != "" {
		if m.sigWork, err = chain.ParseSig(cfg.SigWork); err != nil {
			return nil, err
		}
	}
	if cfg.SigPrice != "" {
		if m.sigPrice, err = chain.ParseSig(cfg.SigPrice); err != nil {
			return nil, err
		}
	}
	if m.sigMint, err = chain.ParseSig(cfg.SigMint); err != nil {
		return nil, err
	}
	if len(cfg.MintArgs) != len(m.sigMint.In) {
		return nil, fmt.Errorf("%s takes %d arguments but --mint-args names %d", m.sigMint.Canon, len(m.sigMint.In), len(cfg.MintArgs))
	}
	return m, nil
}

// From is the address that mines and pays.
func (m *Miner) From() common.Address { return m.from }

// state is one snapshot of the contract's puzzle. When any of it changes, work
// in flight is worthless and the search restarts.
type state struct {
	target   [32]byte
	work     [32]byte
	block    common.Hash
	blockNum uint64
	price    *big.Int
}

func (s state) equal(o state) bool {
	return s.target == o.target && s.work == o.work && s.block == o.block
}

func (m *Miner) readState(ctx context.Context) (state, error) {
	var s state
	var err error
	if s.target, err = m.cl.CallScalar(ctx, m.cfg.Contract, m.sigTarget); err != nil {
		return s, err
	}
	if isZero(s.target[:]) {
		return s, fmt.Errorf("%s returned zero: no nonce can ever be below it", m.sigTarget.Canon)
	}
	if m.sigWork != nil {
		if s.work, err = m.cl.CallScalar(ctx, m.cfg.Contract, m.sigWork); err != nil {
			return s, err
		}
	}
	if m.sigPrice != nil {
		p, err := m.cl.CallScalar(ctx, m.cfg.Contract, m.sigPrice)
		if err != nil {
			return s, err
		}
		s.price = new(big.Int).SetBytes(p[:])
	}
	if s.block, s.blockNum, err = m.cl.BlockHashBack(ctx, m.cfg.BlockOffset); err != nil {
		return s, err
	}
	return s, nil
}

// fields maps preimage/argument names to their raw big-endian values.
func (m *Miner) fields(s state) map[string][]byte {
	f := map[string][]byte{
		"addr":  m.from.Bytes(),
		"work":  s.work[:],
		"block": s.block.Bytes(),
	}
	if s.price != nil {
		f["price"] = s.price.Bytes()
	}
	return f
}

// Run mines until the context is cancelled or MaxMints is reached.
func (m *Miner) Run(ctx context.Context) error {
	go m.reportHashrate(ctx)

	mints := 0
	for ctx.Err() == nil {
		s, err := m.readState(ctx)
		if err != nil {
			log.Printf("state read failed, retrying: %v", err)
			if !sleep(ctx, m.cfg.Refresh) {
				return ctx.Err()
			}
			continue
		}
		log.Printf("puzzle: target=0x%x work=0x%x block=%d/%s price=%s",
			trim(s.target[:]), trim(s.work[:]), s.blockNum, short(s.block), weiStr(s.price))

		sol, ok, err := m.searchUntilStale(ctx, s)
		if err != nil {
			return err
		}
		if !ok {
			continue // state moved under us; re-read and start over
		}

		log.Printf("solution: nonce=%d digest=0x%x", sol.Nonce, sol.Digest)
		if m.cfg.DryRun {
			log.Printf("dry run: not submitting")
			return nil
		}
		if err := m.submit(ctx, s, sol); err != nil {
			log.Printf("submit failed: %v", err)
			continue
		}
		mints++
		if m.cfg.MaxMints > 0 && mints >= m.cfg.MaxMints {
			log.Printf("minted %d, stopping", mints)
			return nil
		}
	}
	return ctx.Err()
}

// searchUntilStale hashes for a solution to s, giving up as soon as a poll
// shows the contract has moved on. ok=false means "state changed, go again".
func (m *Miner) searchUntilStale(ctx context.Context, s state) (pow.Solution, bool, error) {
	tmpl, err := pow.BuildTemplate(m.cfg.Layout, m.fields(s))
	if err != nil {
		return pow.Solution{}, false, err
	}

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stale := make(chan struct{})
	go func() {
		defer close(stale)
		for {
			if !sleep(sctx, m.cfg.Refresh) {
				return
			}
			cur, err := m.readState(sctx)
			if err != nil {
				continue
			}
			if !cur.equal(s) {
				log.Printf("puzzle moved (someone else minted, or the block rolled) - restarting search")
				cancel()
				return
			}
		}
	}()

	start := uint64(time.Now().UnixNano())
	sol, found := pow.SearchParallel(sctx, tmpl, s.target[:], start, m.cfg.Threads, &m.hashes)
	cancel()
	<-stale

	if !found {
		if ctx.Err() != nil {
			return pow.Solution{}, false, ctx.Err()
		}
		return pow.Solution{}, false, nil
	}
	// Re-derive the digest outside the hot loop so a bad template shows up here
	// and not as a reverted, paid-for transaction.
	check := crypto.Keccak256(tmpl.Preimage(sol.Nonce))
	if !bytes.Equal(check, sol.Digest[:]) {
		return pow.Solution{}, false, fmt.Errorf("internal error: digest mismatch for nonce %d", sol.Nonce)
	}
	return sol, true, nil
}

func (m *Miner) submit(ctx context.Context, s state, sol pow.Solution) error {
	vals := m.fields(s)
	vals["nonce"] = new(big.Int).SetUint64(sol.Nonce).Bytes()
	vals["digest"] = sol.Digest[:]

	args := make([]any, len(m.cfg.MintArgs))
	for i, name := range m.cfg.MintArgs {
		raw, ok := vals[name]
		if !ok {
			return fmt.Errorf("--mint-args names %q, which is not a known field", name)
		}
		v, err := chain.Coerce(m.sigMint.In[i].Type, raw)
		if err != nil {
			return fmt.Errorf("argument %d (%s): %w", i, name, err)
		}
		args[i] = v
	}

	opts := m.cfg.Tx
	if opts.Value == nil && s.price != nil {
		opts.Value = s.price
	}

	hash, err := m.cl.Send(ctx, m.cfg.Key, m.cfg.Contract, m.sigMint, opts, args...)
	if err != nil {
		return err
	}
	log.Printf("submitted %s (value %s)", hash.Hex(), weiStr(opts.Value))
	return m.awaitReceipt(ctx, hash)
}

func (m *Miner) awaitReceipt(ctx context.Context, hash common.Hash) error {
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		rcpt, err := m.cl.Eth.TransactionReceipt(ctx, hash)
		if err == nil {
			if rcpt.Status == 1 {
				log.Printf("mined in block %d, gas used %d", rcpt.BlockNumber, rcpt.GasUsed)
				return nil
			}
			return fmt.Errorf("transaction %s reverted in block %d", hash.Hex(), rcpt.BlockNumber)
		}
		if !sleep(ctx, time.Second) {
			return ctx.Err()
		}
	}
	return fmt.Errorf("transaction %s not mined within 2 minutes", hash.Hex())
}

func (m *Miner) reportHashrate(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	last, lastAt := uint64(0), time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			now, at := m.hashes.Load(), time.Now()
			rate := float64(now-last) / at.Sub(lastAt).Seconds()
			last, lastAt = now, at
			log.Printf("%.2f MH/s (%d hashes total)", rate/1e6, now)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func isZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// trim drops leading zero bytes so a target prints at a readable width.
func trim(b []byte) []byte {
	i := 0
	for i < len(b)-1 && b[i] == 0 {
		i++
	}
	return b[i:]
}

func short(h common.Hash) string { return h.Hex()[:10] }

func weiStr(v *big.Int) string {
	if v == nil {
		return "0"
	}
	eth := new(big.Float).Quo(new(big.Float).SetInt(v), big.NewFloat(1e18))
	return fmt.Sprintf("%s wei (%.6f)", v, eth)
}

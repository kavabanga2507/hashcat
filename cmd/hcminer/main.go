// Command hcminer mines a proof-of-work NFT mint: it reads the contract's
// current target, searches keccak256 nonces across every core, and submits the
// first one that lands below the target.
//
// Nothing about the contract is hard-coded. Point it at one with the --sig-*
// flags, which take cast-style signatures.
package main

import (
	"context"
	"crypto/ecdsa"
	"flag"
	"fmt"
	"log"
	"math/big"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/kavabanga2507/hashcat/internal/chain"
	"github.com/kavabanga2507/hashcat/internal/mine"
	"github.com/kavabanga2507/hashcat/internal/pow"
)

const usage = `hcminer - proof-of-work mint miner

  hcminer mine    search for nonces and submit them
  hcminer bench   measure keccak256 hashrate on this machine
  hcminer probe   guess which view functions a contract exposes
  hcminer addr    print the address of HC_PRIVATE_KEY

Run a subcommand with -h for its flags.
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "mine":
		err = cmdMine(ctx, os.Args[2:])
	case "bench":
		err = cmdBench(ctx, os.Args[2:])
	case "probe":
		err = cmdProbe(ctx, os.Args[2:])
	case "addr":
		err = cmdAddr()
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("error: %v", err)
	}
}

// env reads a setting from the environment, falling back to def.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadKey parses HC_PRIVATE_KEY. The key never becomes a flag, so it cannot
// end up in shell history or a process listing.
func loadKey() (*ecdsa.PrivateKey, error) {
	raw := strings.TrimSpace(os.Getenv("HC_PRIVATE_KEY"))
	if raw == "" {
		return nil, fmt.Errorf("HC_PRIVATE_KEY is not set")
	}
	return crypto.HexToECDSA(strings.TrimPrefix(raw, "0x"))
}

func cmdAddr() error {
	key, err := loadKey()
	if err != nil {
		return err
	}
	fmt.Println(crypto.PubkeyToAddress(key.PublicKey).Hex())
	return nil
}

func cmdMine(ctx context.Context, argv []string) error {
	fs := flag.NewFlagSet("mine", flag.ExitOnError)
	rpc := fs.String("rpc", env("HC_RPC", ""), "JSON-RPC endpoint (env HC_RPC)")
	contract := fs.String("contract", env("HC_CONTRACT", ""), "mint contract address (env HC_CONTRACT)")
	layout := fs.String("layout", env("HC_LAYOUT", "addr,nonce,work,block"), "preimage field order, abi.encodePacked (env HC_LAYOUT)")
	sigTarget := fs.String("sig-target", env("HC_SIG_TARGET", "target()(uint256)"), "view returning the difficulty target")
	sigWork := fs.String("sig-work", env("HC_SIG_WORK", "lastWork()(bytes32)"), "view returning the previous winning hash (empty to omit)")
	sigPrice := fs.String("sig-price", env("HC_SIG_PRICE", "price()(uint256)"), "view returning the mint price in wei (empty if free)")
	sigMint := fs.String("sig-mint", env("HC_SIG_MINT", "mine(uint256)"), "the call that claims the mint")
	mintArgs := fs.String("mint-args", env("HC_MINT_ARGS", "nonce"), "fields to pass to --sig-mint, in order: nonce,digest,work,block,addr,price")
	blockOffset := fs.Uint64("block-offset", 1, "use the hash of head-N in the preimage")
	threads := fs.Int("threads", runtime.NumCPU(), "parallel search workers")
	refresh := fs.Duration("refresh", 3*time.Second, "how often to re-read contract state")
	maxMints := fs.Int("max-mints", 1, "stop after this many mints (0 = run forever)")
	dryRun := fs.Bool("dry-run", false, "find a solution and print it without sending a transaction")
	gasLimit := fs.Uint64("gas-limit", 0, "gas limit (0 = estimate)")
	tipGwei := fs.Float64("tip-gwei", 0, "priority fee override, gwei")
	feeGwei := fs.Float64("fee-gwei", 0, "max fee override, gwei")
	feeBump := fs.Float64("fee-bump", 1.5, "multiply the node's suggested fee, to win the race to the block")
	legacy := fs.Bool("legacy-tx", false, "send a pre-EIP-1559 transaction")
	valueWei := fs.String("value", "", "override the mint value in wei (default: whatever --sig-price returns)")
	fs.Parse(argv)

	if *rpc == "" || *contract == "" {
		return fmt.Errorf("--rpc and --contract are required")
	}
	if !common.IsHexAddress(*contract) {
		return fmt.Errorf("--contract %q is not an address", *contract)
	}
	key, err := loadKey()
	if err != nil {
		return err
	}

	cl, err := chain.Dial(ctx, *rpc)
	if err != nil {
		return err
	}
	defer cl.Close()
	log.Printf("connected to %s (chain id %s)", *rpc, cl.ChainID)

	cfg := mine.Config{
		Contract:    common.HexToAddress(*contract),
		Key:         key,
		Layout:      *layout,
		SigTarget:   *sigTarget,
		SigWork:     *sigWork,
		SigPrice:    *sigPrice,
		SigMint:     *sigMint,
		MintArgs:    splitList(*mintArgs),
		BlockOffset: *blockOffset,
		Threads:     *threads,
		Refresh:     *refresh,
		MaxMints:    *maxMints,
		DryRun:      *dryRun,
		Tx: chain.TxOpts{
			GasLimit: *gasLimit, TipCapGwei: *tipGwei, FeeCapGwei: *feeGwei,
			FeeBump: *feeBump, Legacy: *legacy,
		},
	}
	if *valueWei != "" {
		v, ok := new(big.Int).SetString(*valueWei, 10)
		if !ok {
			return fmt.Errorf("--value %q is not a decimal integer", *valueWei)
		}
		cfg.Tx.Value = v
	}

	m, err := mine.New(cl, cfg)
	if err != nil {
		return err
	}

	bal, err := cl.Eth.BalanceAt(ctx, m.From(), nil)
	if err != nil {
		return fmt.Errorf("balance: %w", err)
	}
	log.Printf("mining as %s (balance %s wei)", m.From().Hex(), bal)
	if bal.Sign() == 0 && !*dryRun {
		return fmt.Errorf("%s has no balance: it cannot pay the mint price or gas", m.From().Hex())
	}
	log.Printf("preimage: keccak256(%s), %d threads", *layout, *threads)

	return m.Run(ctx)
}

func cmdBench(ctx context.Context, argv []string) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	threads := fs.Int("threads", runtime.NumCPU(), "parallel workers")
	seconds := fs.Int("seconds", 10, "how long to hash for")
	layout := fs.String("layout", "addr,nonce,work,block", "preimage layout to benchmark")
	fs.Parse(argv)

	tmpl, err := pow.BuildTemplate(*layout, map[string][]byte{
		"addr":  make([]byte, 20),
		"work":  make([]byte, 32),
		"block": make([]byte, 32),
		"price": make([]byte, 32),
		"epoch": make([]byte, 32),
		"salt":  make([]byte, 32),
	})
	if err != nil {
		return err
	}

	// An unreachable target, so the workers never stop early.
	target := make([]byte, 32)

	var counter atomic.Uint64
	bctx, cancel := context.WithTimeout(ctx, time.Duration(*seconds)*time.Second)
	defer cancel()

	log.Printf("hashing %d-byte preimages on %d threads for %ds...", tmpl.Size(), *threads, *seconds)
	start := time.Now()
	pow.SearchParallel(bctx, tmpl, target, 0, *threads, &counter)
	elapsed := time.Since(start).Seconds()

	rate := float64(counter.Load()) / elapsed
	fmt.Printf("%.2f MH/s (%d hashes in %.1fs, %d threads)\n", rate/1e6, counter.Load(), elapsed, *threads)
	fmt.Printf("at this rate a target of 1/2^d needs about 2^d/%.0f seconds of hashing\n", rate)
	return nil
}

// probeCandidates are the view functions PoW mints tend to expose. probe calls
// each one and reports which the contract actually answers.
var probeCandidates = []string{
	"target()(uint256)", "getTarget()(uint256)", "miningTarget()(uint256)",
	"difficulty()(uint256)", "getMiningDifficulty()(uint256)",
	"challenge()(bytes32)", "getChallengeNumber()(bytes32)", "challengeNumber()(bytes32)",
	"lastWork()(bytes32)", "work()(bytes32)", "lastHash()(bytes32)", "previousHash()(bytes32)",
	"price()(uint256)", "mintPrice()(uint256)", "currentPrice()(uint256)", "getPrice()(uint256)",
	"epoch()(uint256)", "currentEpoch()(uint256)", "epochCount()(uint256)",
	"totalSupply()(uint256)", "maxSupply()(uint256)", "minted()(uint256)",
	"name()(string)", "symbol()(string)",
}

func cmdProbe(ctx context.Context, argv []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	rpc := fs.String("rpc", env("HC_RPC", ""), "JSON-RPC endpoint (env HC_RPC)")
	contract := fs.String("contract", env("HC_CONTRACT", ""), "contract address (env HC_CONTRACT)")
	extra := fs.String("also", "", "comma-separated extra signatures to try")
	fs.Parse(argv)

	if *rpc == "" || !common.IsHexAddress(*contract) {
		return fmt.Errorf("--rpc and a valid --contract are required")
	}
	cl, err := chain.Dial(ctx, *rpc)
	if err != nil {
		return err
	}
	defer cl.Close()

	addr := common.HexToAddress(*contract)
	code, err := cl.Eth.CodeAt(ctx, addr, nil)
	if err != nil {
		return fmt.Errorf("code at %s: %w", addr.Hex(), err)
	}
	if len(code) == 0 {
		return fmt.Errorf("%s has no code on chain %s", addr.Hex(), cl.ChainID)
	}
	fmt.Printf("%s: %d bytes of code on chain %s\n\n", addr.Hex(), len(code), cl.ChainID)

	cands := probeCandidates
	if *extra != "" {
		cands = append(append([]string{}, splitList(*extra)...), cands...)
	}
	for _, c := range cands {
		sig, err := chain.ParseSig(c)
		if err != nil {
			fmt.Printf("  ?? %-34s unparseable: %v\n", c, err)
			continue
		}
		vals, err := cl.CallView(ctx, addr, sig)
		if err != nil {
			continue // not present, or it reverted: nothing to report
		}
		fmt.Printf("  OK %-34s %v\n", c, vals)
	}
	fmt.Println("\nMatch these against the site's own mining code before mining for real.")
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

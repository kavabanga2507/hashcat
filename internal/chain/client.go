package chain

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

// Client is a thin wrapper over ethclient for signature-described calls.
type Client struct {
	Eth     *ethclient.Client
	ChainID *big.Int
}

// Dial connects to an RPC endpoint and learns its chain id.
func Dial(ctx context.Context, rpcURL string) (*Client, error) {
	ec, err := ethclient.DialContext(ctx, rpcURL)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", rpcURL, err)
	}
	id, err := ec.ChainID(ctx)
	if err != nil {
		ec.Close()
		return nil, fmt.Errorf("eth_chainId: %w", err)
	}
	return &Client{Eth: ec, ChainID: id}, nil
}

func (c *Client) Close() { c.Eth.Close() }

// CallView performs an eth_call and decodes the result per the signature.
func (c *Client) CallView(ctx context.Context, to common.Address, sig *Sig, args ...any) ([]any, error) {
	data, err := sig.Pack(args...)
	if err != nil {
		return nil, err
	}
	out, err := c.Eth.CallContract(ctx, ethereum.CallMsg{To: &to, Data: data}, nil)
	if err != nil {
		return nil, fmt.Errorf("call %s: %w", sig.Canon, err)
	}
	vals, err := sig.Unpack(out)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", sig.Canon, err)
	}
	return vals, nil
}

// CallScalar is CallView for a signature with exactly one return value,
// normalised to 32 big-endian bytes.
func (c *Client) CallScalar(ctx context.Context, to common.Address, sig *Sig, args ...any) ([32]byte, error) {
	vals, err := c.CallView(ctx, to, sig, args...)
	if err != nil {
		return [32]byte{}, err
	}
	if len(vals) != 1 {
		return [32]byte{}, fmt.Errorf("%s returned %d values, want 1", sig.Canon, len(vals))
	}
	return ToBytes32(vals[0])
}

// BlockHashBack returns the hash of the block `back` blocks behind the head,
// along with that block's number.
func (c *Client) BlockHashBack(ctx context.Context, back uint64) (common.Hash, uint64, error) {
	head, err := c.Eth.BlockNumber(ctx)
	if err != nil {
		return common.Hash{}, 0, fmt.Errorf("eth_blockNumber: %w", err)
	}
	if back > head {
		return common.Hash{}, 0, fmt.Errorf("chain head is only at block %d", head)
	}
	n := head - back
	hdr, err := c.Eth.HeaderByNumber(ctx, new(big.Int).SetUint64(n))
	if err != nil {
		return common.Hash{}, 0, fmt.Errorf("header %d: %w", n, err)
	}
	return hdr.Hash(), n, nil
}

// TxOpts are the fee and value knobs for a submitted mint.
type TxOpts struct {
	Value    *big.Int
	GasLimit uint64
	// TipCapGwei and FeeCapGwei override the node's suggestion when > 0.
	TipCapGwei float64
	FeeCapGwei float64
	// FeeBump multiplies the suggested fee cap, to outbid other miners.
	FeeBump float64
	Legacy  bool
}

// Send signs and broadcasts a call described by sig.
func (c *Client) Send(ctx context.Context, key *ecdsa.PrivateKey, to common.Address, sig *Sig, opts TxOpts, args ...any) (common.Hash, error) {
	data, err := sig.Pack(args...)
	if err != nil {
		return common.Hash{}, err
	}
	from := crypto.PubkeyToAddress(key.PublicKey)
	nonce, err := c.Eth.PendingNonceAt(ctx, from)
	if err != nil {
		return common.Hash{}, fmt.Errorf("pending nonce: %w", err)
	}
	value := opts.Value
	if value == nil {
		value = new(big.Int)
	}

	gasLimit := opts.GasLimit
	if gasLimit == 0 {
		est, err := c.Eth.EstimateGas(ctx, ethereum.CallMsg{From: from, To: &to, Value: value, Data: data})
		if err != nil {
			return common.Hash{}, fmt.Errorf("estimate gas (the contract rejected this solution): %w", err)
		}
		gasLimit = est + est/4 // headroom; a reverted mint still costs the race
	}

	var tx *types.Transaction
	if opts.Legacy {
		gp, err := c.Eth.SuggestGasPrice(ctx)
		if err != nil {
			return common.Hash{}, fmt.Errorf("suggest gas price: %w", err)
		}
		gp = bump(gp, opts.FeeBump)
		if opts.FeeCapGwei > 0 {
			gp = gwei(opts.FeeCapGwei)
		}
		tx = types.NewTx(&types.LegacyTx{Nonce: nonce, To: &to, Value: value, Gas: gasLimit, GasPrice: gp, Data: data})
	} else {
		tip, err := c.Eth.SuggestGasTipCap(ctx)
		if err != nil {
			tip = big.NewInt(0)
		}
		if opts.TipCapGwei > 0 {
			tip = gwei(opts.TipCapGwei)
		}
		head, err := c.Eth.HeaderByNumber(ctx, nil)
		if err != nil {
			return common.Hash{}, fmt.Errorf("head header: %w", err)
		}
		base := head.BaseFee
		if base == nil {
			base = new(big.Int)
		}
		feeCap := new(big.Int).Add(new(big.Int).Mul(base, big.NewInt(2)), tip)
		feeCap = bump(feeCap, opts.FeeBump)
		if opts.FeeCapGwei > 0 {
			feeCap = gwei(opts.FeeCapGwei)
		}
		if feeCap.Cmp(tip) < 0 {
			feeCap = new(big.Int).Set(tip)
		}
		tx = types.NewTx(&types.DynamicFeeTx{
			ChainID: c.ChainID, Nonce: nonce, To: &to, Value: value,
			Gas: gasLimit, GasTipCap: tip, GasFeeCap: feeCap, Data: data,
		})
	}

	signed, err := types.SignTx(tx, types.LatestSignerForChainID(c.ChainID), key)
	if err != nil {
		return common.Hash{}, fmt.Errorf("sign: %w", err)
	}
	if err := c.Eth.SendTransaction(ctx, signed); err != nil {
		return signed.Hash(), fmt.Errorf("broadcast: %w", err)
	}
	return signed.Hash(), nil
}

func bump(v *big.Int, factor float64) *big.Int {
	if factor <= 1 || v.Sign() == 0 {
		return v
	}
	f := new(big.Float).Mul(new(big.Float).SetInt(v), big.NewFloat(factor))
	out, _ := f.Int(nil)
	return out
}

func gwei(v float64) *big.Int {
	f := new(big.Float).Mul(big.NewFloat(v), big.NewFloat(1e9))
	out, _ := f.Int(nil)
	return out
}

// Package chain wraps the small slice of Ethereum JSON-RPC this miner needs:
// view calls and transactions described by a human-readable signature.
package chain

import (
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Sig is a parsed function signature in the familiar cast/foundry form:
//
//	mine(uint256,bytes32)          -- a call with no decoded return
//	target()(uint256)              -- a view call returning one value
//	state()(uint256,bytes32,uint256)
type Sig struct {
	Name     string
	In       abi.Arguments
	Out      abi.Arguments
	Selector [4]byte
	Canon    string // "name(t1,t2)", the string the selector is taken over
}

// ParseSig parses a signature string. Argument names, if present ("uint256
// nonce"), are ignored.
func ParseSig(s string) (*Sig, error) {
	s = strings.TrimSpace(s)
	open := strings.Index(s, "(")
	if open <= 0 {
		return nil, fmt.Errorf("signature %q: expected name(...)", s)
	}
	name := strings.TrimSpace(s[:open])
	rest := s[open:]

	inTypes, rest, err := takeGroup(rest)
	if err != nil {
		return nil, fmt.Errorf("signature %q: inputs: %w", s, err)
	}
	var outTypes []string
	if rest = strings.TrimSpace(rest); rest != "" {
		outTypes, rest, err = takeGroup(rest)
		if err != nil {
			return nil, fmt.Errorf("signature %q: outputs: %w", s, err)
		}
		if strings.TrimSpace(rest) != "" {
			return nil, fmt.Errorf("signature %q: trailing %q", s, rest)
		}
	}

	in, err := toArgs(inTypes)
	if err != nil {
		return nil, fmt.Errorf("signature %q: %w", s, err)
	}
	out, err := toArgs(outTypes)
	if err != nil {
		return nil, fmt.Errorf("signature %q: %w", s, err)
	}

	canon := name + "(" + strings.Join(inTypes, ",") + ")"
	sig := &Sig{Name: name, In: in, Out: out, Canon: canon}
	copy(sig.Selector[:], crypto.Keccak256([]byte(canon))[:4])
	return sig, nil
}

// takeGroup consumes one parenthesised, comma-separated type list from the
// front of s and returns the types plus whatever follows.
func takeGroup(s string) ([]string, string, error) {
	if !strings.HasPrefix(s, "(") {
		return nil, "", fmt.Errorf("expected '(' at %q", s)
	}
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				body := strings.TrimSpace(s[1:i])
				if body == "" {
					return nil, s[i+1:], nil
				}
				var types []string
				for _, t := range strings.Split(body, ",") {
					t = strings.TrimSpace(t)
					// drop an argument name, keeping the type
					if f := strings.Fields(t); len(f) > 1 {
						t = f[0]
					}
					types = append(types, t)
				}
				return types, s[i+1:], nil
			}
		}
	}
	return nil, "", fmt.Errorf("unbalanced parentheses in %q", s)
}

func toArgs(types []string) (abi.Arguments, error) {
	args := make(abi.Arguments, 0, len(types))
	for _, t := range types {
		at, err := abi.NewType(t, "", nil)
		if err != nil {
			return nil, fmt.Errorf("type %q: %w", t, err)
		}
		// go-ethereum accepts widths it cannot pack, such as uint999; catch
		// them here rather than at the first transaction.
		if at.T == abi.UintTy || at.T == abi.IntTy {
			if at.Size < 8 || at.Size > 256 || at.Size%8 != 0 {
				return nil, fmt.Errorf("type %q: integer width must be 8..256 and a multiple of 8", t)
			}
		}
		args = append(args, abi.Argument{Type: at})
	}
	return args, nil
}

// Pack renders calldata for this signature.
func (s *Sig) Pack(args ...any) ([]byte, error) {
	body, err := s.In.Pack(args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.Canon, err)
	}
	return append(s.Selector[:], body...), nil
}

// Unpack decodes a view call's return data.
func (s *Sig) Unpack(data []byte) ([]any, error) {
	if len(s.Out) == 0 {
		return nil, nil
	}
	return s.Out.Unpack(data)
}

// Coerce converts a raw big-endian byte value into the Go type abi packing
// expects for t. Numbers are right-aligned, byte strings left-aligned, which is
// how abi.encodePacked would have rendered them in the preimage.
func Coerce(t abi.Type, raw []byte) (any, error) {
	switch t.T {
	case abi.UintTy, abi.IntTy:
		n := new(big.Int).SetBytes(raw)
		switch t.Size {
		case 8, 16, 32, 64:
			v := reflect.New(t.GetType()).Elem()
			if t.T == abi.UintTy {
				v.SetUint(n.Uint64())
			} else {
				v.SetInt(n.Int64())
			}
			return v.Interface(), nil
		default:
			return n, nil
		}
	case abi.AddressTy:
		return common.BytesToAddress(raw), nil
	case abi.BytesTy:
		return append([]byte(nil), raw...), nil
	case abi.FixedBytesTy:
		if len(raw) > t.Size {
			return nil, fmt.Errorf("%d bytes does not fit bytes%d", len(raw), t.Size)
		}
		v := reflect.New(t.GetType()).Elem()
		reflect.Copy(v, reflect.ValueOf(raw))
		return v.Interface(), nil
	case abi.BoolTy:
		return new(big.Int).SetBytes(raw).Sign() != 0, nil
	}
	return nil, fmt.Errorf("cannot build a %s from raw bytes", t.String())
}

// ToBytes32 renders a decoded ABI value as 32 big-endian bytes, so a uint256
// target and a bytes32 work value can be compared and hashed the same way.
func ToBytes32(v any) ([32]byte, error) {
	var out [32]byte
	switch x := v.(type) {
	case *big.Int:
		if x.BitLen() > 256 {
			return out, fmt.Errorf("value wider than 256 bits")
		}
		x.FillBytes(out[:])
	case [32]byte:
		out = x
	case common.Hash:
		out = x
	case []byte:
		if len(x) > 32 {
			return out, fmt.Errorf("%d bytes is wider than 32", len(x))
		}
		copy(out[32-len(x):], x)
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Uint || rv.Kind() == reflect.Uint8 || rv.Kind() == reflect.Uint16 || rv.Kind() == reflect.Uint32 || rv.Kind() == reflect.Uint64 {
			new(big.Int).SetUint64(rv.Uint()).FillBytes(out[:])
			return out, nil
		}
		return out, fmt.Errorf("cannot render %T as bytes32", v)
	}
	return out, nil
}

// Package pow implements the hash search half of a proof-of-work mint:
// build a fixed preimage template once, then hammer the nonce slot.
package pow

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
)

// DefaultSizes are the abi.encodePacked widths of the fields a PoW-mint
// preimage is normally built from. Override per field with "name:bytes".
var DefaultSizes = map[string]int{
	"addr":  20, // the miner's address
	"nonce": 32, // the value being searched
	"work":  32, // the winning hash of the previous mint
	"block": 32, // a recent block hash
	"epoch": 32,
	"price": 32,
	"salt":  32,
}

// Template is a preimage with every field baked in except the nonce, which
// lives in a fixed window that workers overwrite in place.
type Template struct {
	buf      []byte
	nonceOff int
	nonceLen int
}

type field struct {
	name string
	size int
}

func parseLayout(layout string) ([]field, error) {
	var out []field
	seenNonce := false
	for _, tok := range strings.Split(layout, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		name, sizeStr, hasSize := strings.Cut(tok, ":")
		name = strings.ToLower(strings.TrimSpace(name))
		size, ok := DefaultSizes[name]
		if !ok && !hasSize {
			return nil, fmt.Errorf("unknown preimage field %q (give an explicit width as %s:32)", name, name)
		}
		if hasSize {
			n, err := strconv.Atoi(strings.TrimSpace(sizeStr))
			if err != nil || n <= 0 || n > 32 {
				return nil, fmt.Errorf("bad width in %q: want 1..32 bytes", tok)
			}
			size = n
		}
		if name == "nonce" {
			seenNonce = true
		}
		out = append(out, field{name: name, size: size})
	}
	if !seenNonce {
		return nil, fmt.Errorf("preimage layout %q has no nonce field", layout)
	}
	return out, nil
}

// BuildTemplate lays out the preimage described by layout (a comma-separated
// field list such as "addr,nonce,work,block") using vals for every field but
// the nonce. Values are right-aligned into their field width, matching how
// abi.encodePacked renders a uint256 or a short bytes value.
func BuildTemplate(layout string, vals map[string][]byte) (*Template, error) {
	fields, err := parseLayout(layout)
	if err != nil {
		return nil, err
	}
	t := &Template{}
	for _, f := range fields {
		off := len(t.buf)
		t.buf = append(t.buf, make([]byte, f.size)...)
		if f.name == "nonce" {
			t.nonceOff, t.nonceLen = off, f.size
			continue
		}
		v, ok := vals[f.name]
		if !ok {
			return nil, fmt.Errorf("preimage field %q has no value", f.name)
		}
		if len(v) > f.size {
			return nil, fmt.Errorf("value for %q is %d bytes, field is %d", f.name, len(v), f.size)
		}
		copy(t.buf[off+f.size-len(v):off+f.size], v)
	}
	return t, nil
}

// Size is the length in bytes of the preimage this template produces.
func (t *Template) Size() int { return len(t.buf) }

// Clone returns an independent copy so each worker can write its own nonce.
func (t *Template) Clone() *Template {
	c := &Template{buf: make([]byte, len(t.buf)), nonceOff: t.nonceOff, nonceLen: t.nonceLen}
	copy(c.buf, t.buf)
	return c
}

// Preimage renders the full preimage for one nonce. Use it to reproduce a
// solution outside the hot loop; the search writes the nonce in place.
func (t *Template) Preimage(nonce uint64) []byte {
	c := t.Clone()
	c.setNonce(nonce)
	return c.buf
}

// setNonce writes nonce big-endian into the low 8 bytes of the nonce window.
func (t *Template) setNonce(nonce uint64) {
	end := t.nonceOff + t.nonceLen
	if t.nonceLen >= 8 {
		binary.BigEndian.PutUint64(t.buf[end-8:end], nonce)
		return
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], nonce)
	copy(t.buf[t.nonceOff:end], b[8-t.nonceLen:])
}

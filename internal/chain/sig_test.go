package chain

import (
	"encoding/hex"
	"math/big"
	"testing"
)

func TestParseSigSelector(t *testing.T) {
	// Selector of transfer(address,uint256), the canonical worked example.
	s, err := ParseSig("transfer(address to, uint256 amount)(bool)")
	if err != nil {
		t.Fatal(err)
	}
	if s.Canon != "transfer(address,uint256)" {
		t.Errorf("canon = %q", s.Canon)
	}
	if got := hex.EncodeToString(s.Selector[:]); got != "a9059cbb" {
		t.Errorf("selector = %s, want a9059cbb", got)
	}
	if len(s.Out) != 1 {
		t.Errorf("got %d outputs, want 1", len(s.Out))
	}
}

func TestParseSigNoOutputs(t *testing.T) {
	s, err := ParseSig("mine(uint256)")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.In) != 1 || len(s.Out) != 0 {
		t.Fatalf("in=%d out=%d", len(s.In), len(s.Out))
	}
	data, err := s.Pack(big.NewInt(5))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 4+32 {
		t.Fatalf("calldata is %d bytes, want 36", len(data))
	}
}

func TestParseSigRejectsJunk(t *testing.T) {
	for _, bad := range []string{"noparens", "f(uint999)", "f(uint256", "f()(uint256)junk"} {
		if _, err := ParseSig(bad); err == nil {
			t.Errorf("ParseSig(%q) succeeded, want an error", bad)
		}
	}
}

func TestCoerceAndRoundTrip(t *testing.T) {
	s, err := ParseSig("claim(uint256,bytes32,address)")
	if err != nil {
		t.Fatal(err)
	}
	nonce, _ := Coerce(s.In[0].Type, big.NewInt(1234).Bytes())
	digest, _ := Coerce(s.In[1].Type, make([]byte, 32))
	addr, _ := Coerce(s.In[2].Type, make([]byte, 20))
	if _, err := s.Pack(nonce, digest, addr); err != nil {
		t.Fatalf("pack: %v", err)
	}
	b, err := ToBytes32(big.NewInt(258))
	if err != nil {
		t.Fatal(err)
	}
	if b[30] != 1 || b[31] != 2 {
		t.Errorf("ToBytes32(258) = %x", b)
	}
}

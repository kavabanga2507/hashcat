package pow

import (
	"context"
	"encoding/hex"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
)

func vals() map[string][]byte {
	addr, _ := hex.DecodeString("1111111111111111111111111111111111111111")
	work := make([]byte, 32)
	work[31] = 7
	block := make([]byte, 32)
	block[0] = 0xab
	return map[string][]byte{"addr": addr, "work": work, "block": block}
}

func TestTemplateMatchesEncodePacked(t *testing.T) {
	tmpl, err := BuildTemplate("addr,nonce,work,block", vals())
	if err != nil {
		t.Fatal(err)
	}
	if got := tmpl.Size(); got != 20+32+32+32 {
		t.Fatalf("preimage is %d bytes, want 116", got)
	}

	const nonce = 0xdeadbeef
	got := hex.EncodeToString(tmpl.Preimage(nonce))
	want := "1111111111111111111111111111111111111111" +
		"00000000000000000000000000000000000000000000000000000000deadbeef" +
		"0000000000000000000000000000000000000000000000000000000000000007" +
		"ab00000000000000000000000000000000000000000000000000000000000000"
	if got != want {
		t.Errorf("preimage mismatch\n got %s\nwant %s", got, want)
	}
}

func TestLayoutOrderChangesPreimage(t *testing.T) {
	a, err := BuildTemplate("addr,nonce,work,block", vals())
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildTemplate("work,addr,nonce,block", vals())
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Preimage(1)) == string(b.Preimage(1)) {
		t.Error("reordering the layout did not change the preimage")
	}
}

func TestLayoutErrors(t *testing.T) {
	for _, layout := range []string{"addr,work", "addr,nonce,bogus", "addr,nonce:99"} {
		if _, err := BuildTemplate(layout, vals()); err == nil {
			t.Errorf("layout %q was accepted, want an error", layout)
		}
	}
}

func TestSearchFindsAVerifiableSolution(t *testing.T) {
	tmpl, err := BuildTemplate("addr,nonce,work,block", vals())
	if err != nil {
		t.Fatal(err)
	}
	// Roughly 1 in 2^20: quick, but not so quick it passes by accident.
	target := make([]byte, 32)
	target[1] = 0x10

	var counter atomic.Uint64
	sol, ok := SearchParallel(context.Background(), tmpl, target, 0, 4, &counter)
	if !ok {
		t.Fatal("no solution found")
	}
	digest := crypto.Keccak256(tmpl.Preimage(sol.Nonce))
	if string(digest) != string(sol.Digest[:]) {
		t.Fatalf("digest for nonce %d does not reproduce", sol.Nonce)
	}
	if string(digest) >= string(target) {
		t.Fatalf("digest %x is not below target %x", digest, target)
	}
	if counter.Load() == 0 {
		t.Error("hash counter stayed at zero")
	}
}

func TestSearchStopsOnCancel(t *testing.T) {
	tmpl, err := BuildTemplate("addr,nonce,work,block", vals())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := SearchParallel(ctx, tmpl, make([]byte, 32), 0, 2, nil); ok {
		t.Error("found a solution below an all-zero target")
	}
}

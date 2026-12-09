package merkle

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func TestPublishedVectors(t *testing.T) {
	b, e := os.ReadFile("../../../docs/en/merkle-vectors.json")
	if e != nil {
		t.Fatal(e)
	}
	var v struct {
		Canonical, Leaves []string
		Root              string
	}
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	var leaves [][]byte
	for i, c := range v.Canonical {
		h := Leaf([]byte(c))
		if hex.EncodeToString(h) != v.Leaves[i] {
			t.Fatal("leaf mismatch", i)
		}
		leaves = append(leaves, h)
	}
	root := Parent(Parent(leaves[0], leaves[1]), Parent(leaves[2], leaves[2]))
	if hex.EncodeToString(root) != v.Root {
		t.Fatal("root mismatch")
	}
}

func TestBuildEveryProof(t *testing.T) {
	for _, count := range []int{1, 2, 3, 5, 999, 1000} {
		leaves := make([][]byte, count)
		for i := range leaves {
			leaves[i] = Leaf([]byte(fmt.Sprintf("product-%d", i)))
		}
		root, proofs, err := Build(leaves)
		if err != nil {
			t.Fatal(err)
		}
		for i, proof := range proofs {
			current := leaves[i]
			for _, step := range proof {
				hash, err := hex.DecodeString(step.Hash)
				if err != nil {
					t.Fatal(err)
				}
				if step.Left {
					current = Parent(hash, current)
				} else {
					current = Parent(current, hash)
				}
			}
			if !bytes.Equal(current, root) {
				t.Fatalf("proof %d/%d failed", i, count)
			}
		}
	}
	for _, leaves := range [][][]byte{nil, make([][]byte, 1001), {[]byte("short")}} {
		if _, _, err := Build(leaves); err == nil {
			t.Fatal("accepted invalid leaves")
		}
	}
}

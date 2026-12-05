package merkle

import (
	"encoding/hex"
	"errors"
)

type Step struct {
	Hash string `json:"hash"`
	Left bool   `json:"left"`
}

// Build preserves input order and duplicates the last node at odd levels.
func Build(leaves [][]byte) ([]byte, [][]Step, error) {
	if len(leaves) < 1 || len(leaves) > 1000 {
		return nil, nil, errors.New("a batch must contain 1 to 1000 leaves")
	}
	paths := make([][]Step, len(leaves))
	type node struct {
		hash    []byte
		members []int
	}
	nodes := make([]node, len(leaves))
	for i, leaf := range leaves {
		if len(leaf) != 32 {
			return nil, nil, errors.New("invalid leaf length")
		}
		paths[i] = []Step{}
		nodes[i] = node{leaf, []int{i}}
	}
	for len(nodes) > 1 {
		next := make([]node, 0, (len(nodes)+1)/2)
		for i := 0; i < len(nodes); i += 2 {
			left := nodes[i]
			right := node{left.hash, nil}
			if i+1 < len(nodes) {
				right = nodes[i+1]
			}
			for _, m := range left.members {
				paths[m] = append(paths[m], Step{hex.EncodeToString(right.hash), false})
			}
			for _, m := range right.members {
				paths[m] = append(paths[m], Step{hex.EncodeToString(left.hash), true})
			}
			members := append(append([]int{}, left.members...), right.members...)
			next = append(next, node{Parent(left.hash, right.hash), members})
		}
		nodes = next
	}
	return nodes[0].hash, paths, nil
}

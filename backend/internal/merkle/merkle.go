package merkle

import "golang.org/x/crypto/sha3"
func Hash(b []byte) []byte {h:=sha3.NewLegacyKeccak256();h.Write(b);return h.Sum(nil)}
func Leaf(b []byte) []byte {return Hash(append([]byte{0},b...))}
func Parent(left,right []byte) []byte {b:=append([]byte{1},left...);return Hash(append(b,right...))}

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/sha3"
	"net/http"
	"os"
	"strings"
	"time"
)

func chainHash(b []byte) []byte { h := sha3.NewLegacyKeccak256(); h.Write(b); return h.Sum(nil) }
func (a *app) verificationData(ctx context.Context, id string) map[string]any {
	result := map[string]any{"result": "unconfirmed", "reason": "awaiting_batch"}
	var canonical, leaf, root, proof, tx, contract, registry []byte
	var batch, status string
	var version int
	var chain int64
	var checked *time.Time
	err := a.db.QueryRow(ctx, `SELECT v.canonical_bytes,p.leaf_hash,b.batch_root,p.merkle_proof,b.transaction_hash,b.contract_address,b.batch_id::text,b.finality_status,v.version,b.chain_id,b.checked_at,b.registry_key FROM items i JOIN item_versions v ON v.item_id=i.item_id AND v.version=i.current_version JOIN item_batch_proofs p ON p.item_id=v.item_id AND p.version=v.version JOIN blockchain_batches b USING(batch_id) WHERE i.item_id=$1`, id).Scan(&canonical, &leaf, &root, &proof, &tx, &contract, &batch, &status, &version, &chain, &checked, &registry)
	if err != nil {
		return result
	}
	var actual []byte
	err = a.db.QueryRow(ctx, `SELECT jsonb_build_object('item_id',v.item_id::text,'producer_id',v.producer_id,'sku',v.sku,'name',v.name,'description',v.description,'attributes',v.attributes,'schema_version',v.schema_version,'canonicalization_version',v.canonicalization_version,'version',v.version) FROM item_versions v WHERE item_id=$1 AND version=$2`, id, version).Scan(&actual)
	var storedFields, actualFields any
	if err != nil || json.Unmarshal(canonical, &storedFields) != nil || json.Unmarshal(actual, &actualFields) != nil {
		result["reason"] = "data_unavailable"
		return result
	}
	storedJSON, _ := json.Marshal(storedFields)
	actualJSON, _ := json.Marshal(actualFields)
	if !bytes.Equal(storedJSON, actualJSON) {
		result["reason"] = "data_mismatch"
		return result
	}
	result["batch_id"] = batch
	result["version"] = version
	result["chain_id"] = chain
	result["leaf_hash"] = "0x" + hex.EncodeToString(leaf)
	result["batch_root"] = "0x" + hex.EncodeToString(root)
	result["contract_address"] = "0x" + hex.EncodeToString(contract)
	result["transaction_hash"] = "0x" + hex.EncodeToString(tx)
	result["checked_at"] = checked
	result["canonical_bytes"] = string(canonical)
	var steps []struct {
		Hash string `json:"hash"`
		Left bool   `json:"left"`
	}
	if json.Unmarshal(proof, &steps) != nil {
		result["reason"] = "invalid_proof"
		return result
	}
	result["proof"] = steps
	computed := chainHash(append([]byte{0}, canonical...))
	if !bytes.Equal(computed, leaf) {
		result["reason"] = "hash_mismatch"
		return result
	}
	for _, step := range steps {
		s, e := hex.DecodeString(step.Hash)
		if e != nil || len(s) != 32 {
			result["reason"] = "invalid_proof"
			return result
		}
		data := []byte{1}
		if step.Left {
			data = append(data, s...)
			data = append(data, computed...)
		} else {
			data = append(data, computed...)
			data = append(data, s...)
		}
		computed = chainHash(data)
	}
	if !bytes.Equal(computed, root) {
		result["reason"] = "invalid_proof"
		return result
	}
	result["reason"] = "awaiting_finality"
	if status != "confirmed" || checked == nil || time.Since(*checked) > 30*time.Second {
		return result
	}
	rpc := os.Getenv("AUTHEO_RPC_URL")
	if rpc == "" {
		result["reason"] = "rpc_unavailable"
		return result
	}
	// Check current chain and root before returning a positive result.
	var chainHex string
	if rpcCall(ctx, rpc, "eth_chainId", []any{}, &chainHex) != nil || chainHex != fmt.Sprintf("0x%x", chain) {
		result["reason"] = "rpc_unavailable"
		return result
	}
	idBytes, err := hex.DecodeString(strings.ReplaceAll(batch, "-", ""))
	if err != nil {
		return result
	}
	selector := chainHash([]byte("batchRoot(bytes32)"))[:4]
	key := append(make([]byte, 16), idBytes...)
	if len(registry) == 32 {
		key = registry
	}
	call := append(selector, key...)
	var onchain string
	if rpcCall(ctx, rpc, "eth_call", []any{map[string]string{"to": "0x" + hex.EncodeToString(contract), "data": "0x" + hex.EncodeToString(call)}, "latest"}, &onchain) != nil || !strings.EqualFold(onchain, "0x"+hex.EncodeToString(root)) {
		result["reason"] = "root_unavailable"
		return result
	}
	result["result"] = "confirmed"
	result["reason"] = "verified"
	return result
}
func rpcCall(ctx context.Context, url, method string, params []any, out any) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var envelope struct {
		Result json.RawMessage
		Error  json.RawMessage
	}
	if err = json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return err
	}
	if len(envelope.Error) > 0 {
		return fmt.Errorf("RPC error")
	}
	return json.Unmarshal(envelope.Result, out)
}
func (a *app) getVerification(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("itemID")
	if !isUUID(id) {
		writeError(w, r, 400, "invalid_item_id", "item_id must be a UUID")
		return
	}
	var exists bool
	if err := a.db.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM items WHERE item_id=$1)", id).Scan(&exists); err != nil {
		writeError(w, r, 503, "unavailable", "database unavailable")
		return
	}
	if !exists {
		writeError(w, r, 404, "not_found", "item not found")
		return
	}
	writeJSONValue(w, 200, a.verificationData(r.Context(), id))
}

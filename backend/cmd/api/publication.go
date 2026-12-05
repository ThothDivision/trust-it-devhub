package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"trust-it/internal/merkle"
)

func publicationData(id string, root []byte, count int) []byte {
	raw, _ := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	data := append([]byte{}, chainHash([]byte("commitBatch(bytes32,bytes32,uint256)"))[:4]...)
	data = append(data, make([]byte, 16)...)
	data = append(data, raw...)
	data = append(data, root...)
	n := make([]byte, 32)
	binary.BigEndian.PutUint64(n[24:], uint64(count))
	return append(data, n...)
}
func registryKey(wallet, id string) []byte {
	address, _ := hex.DecodeString(strings.TrimPrefix(wallet, "0x"))
	raw, _ := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return chainHash(append(append(address, make([]byte, 16)...), raw...))
}

type publicationItem struct {
	ID        string `json:"item_id"`
	Name      string `json:"name"`
	Version   int    `json:"version"`
	canonical []byte
	batch     string
}

func (a *app) preparePublication(w http.ResponseWriter, r *http.Request) {
	a.prepareItems(w, r, []string{r.PathValue("itemID")}, true)
}
func (a *app) prepareBatchPublication(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"item_ids"`
	}
	// walletBody has an 8 KiB login limit; selections may contain 1000 UUIDs.
	if !readPublicationBody(w, r, &in) {
		return
	}
	a.prepareItems(w, r, in.IDs, false)
}
func readPublicationBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || d.Decode(v) != nil {
		writeError(w, r, 400, "invalid_request", "Invalid publication request")
		return false
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		writeError(w, r, 400, "invalid_request", "Expected one JSON object")
		return false
	}
	return true
}
func normalizeSelection(ids []string) ([]string, error) {
	if len(ids) < 1 || len(ids) > 1000 {
		return nil, fmt.Errorf("Select 1 to 1000 products")
	}
	seen := map[string]bool{}
	result := make([]string, len(ids))
	for i, id := range ids {
		id = strings.ToLower(id)
		if !isUUID(id) || seen[id] {
			return nil, fmt.Errorf("Select unique, valid product IDs")
		}
		seen[id] = true
		result[i] = id
	}
	return result, nil
}
func (a *app) resumePublication(w http.ResponseWriter, r *http.Request) {
	u := r.Context().Value(userContextKey{}).(user)
	batch := r.PathValue("batchID")
	if !isUUID(batch) {
		writeError(w, r, 400, "invalid_batch", "Invalid batch ID")
		return
	}
	rows, err := a.db.Query(r.Context(), `SELECT p.item_id::text FROM item_batch_proofs p JOIN item_versions v USING(item_id,version) JOIN blockchain_batches b USING(batch_id) WHERE p.batch_id=$1 AND v.producer_id=$2 AND b.publisher_address=decode($3,'hex') ORDER BY p.leaf_index`, batch, u.ID, strings.TrimPrefix(u.Wallet, "0x"))
	if err != nil {
		writeError(w, r, 503, "unavailable", "Publication unavailable")
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	scanErr := rows.Err()
	rows.Close()
	if err != nil || scanErr != nil {
		writeError(w, r, 503, "unavailable", "Publication unavailable")
		return
	}
	if len(ids) == 0 {
		writeError(w, r, 404, "not_found", "Batch not found")
		return
	}
	a.prepareItems(w, r, ids, false)
}
func (a *app) prepareItems(w http.ResponseWriter, r *http.Request, input []string, allowWholeBatch bool) {
	u := r.Context().Value(userContextKey{}).(user)
	if !walletAddress(u.Wallet) {
		writeError(w, r, 403, "wallet_required", "Sign in with MetaMask to publish products")
		return
	}
	ids, err := normalizeSelection(input)
	if err != nil {
		writeError(w, r, 400, "invalid_selection", err.Error())
		return
	}
	contract := os.Getenv("AUTHEO_CONTRACT_ADDRESS")
	chain, e := strconv.ParseInt(env("AUTHEO_CHAIN_ID", "21270"), 10, 64)
	if !walletAddress(contract) || e != nil || chain <= 0 {
		writeError(w, r, 503, "chain_not_configured", "Wallet registry is not configured")
		return
	}

	var chainHex, registryVersion, headHex string
	rpc := os.Getenv("AUTHEO_RPC_URL")
	versionCall := map[string]string{"to": contract, "data": "0x" + hex.EncodeToString(chainHash([]byte("REGISTRY_VERSION()"))[:4])}
	if rpcCall(r.Context(), rpc, "eth_chainId", []any{}, &chainHex) != nil || chainHex != fmt.Sprintf("0x%x", chain) || rpcCall(r.Context(), rpc, "eth_call", []any{versionCall, "latest"}, &registryVersion) != nil || registryVersion != "0x"+strings.Repeat("0", 63)+"2" || rpcCall(r.Context(), rpc, "eth_blockNumber", []any{}, &headHex) != nil {
		writeError(w, r, 503, "registry_unavailable", "Configure and deploy TrustItRegistry v2 on the selected network before publishing")
		return
	}
	head, err := strconv.ParseInt(strings.TrimPrefix(headHex, "0x"), 16, 64)
	if err != nil || head < 0 {
		writeError(w, r, 503, "registry_unavailable", "Invalid network block height")
		return
	}
	start := head - 16
	if start < 0 {
		start = 0
	}
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeError(w, r, 503, "unavailable", "Publication unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// Serializing preparation per producer gives retries a fresh view of committed membership.
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "publication:"+u.ID); err != nil {
		writeError(w, r, 503, "unavailable", "Could not reserve publication")
		return
	}
	// Lock in UUID order so overlapping selections serialize without deadlocking.
	rows, err := tx.Query(r.Context(), `SELECT i.item_id::text,v.name,v.version,v.canonical_bytes,COALESCE(p.batch_id::text,'') FROM items i JOIN item_versions v ON v.item_id=i.item_id AND v.version=i.current_version LEFT JOIN item_batch_proofs p ON p.item_id=v.item_id AND p.version=v.version WHERE i.item_id=ANY($1::uuid[]) AND v.producer_id=$2 ORDER BY i.item_id FOR UPDATE OF i`, ids, u.ID)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not lock products")
		return
	}
	items := []publicationItem{}
	for rows.Next() {
		var item publicationItem
		if err = rows.Scan(&item.ID, &item.Name, &item.Version, &item.canonical, &item.batch); err != nil {
			break
		}
		items = append(items, item)
	}
	scanErr := rows.Err()
	rows.Close()
	if err != nil || scanErr != nil {
		writeError(w, r, 503, "unavailable", "Could not load products")
		return
	}
	if len(items) != len(ids) {
		writeError(w, r, 404, "not_found", "Some products do not exist or belong to another producer")
		return
	}
	var batch string
	var root []byte
	count := len(items)
	for _, item := range items {
		if item.batch != "" {
			if batch != "" && batch != item.batch {
				writeError(w, r, 409, "batch_conflict", "Products belong to different fixed batches. Resume each batch separately.")
				return
			}
			batch = item.batch
		}
	}
	if batch != "" {
		for _, item := range items {
			if item.batch != batch {
				writeError(w, r, 409, "batch_conflict", "A prepared batch cannot be changed. Publish new products in another batch.")
				return
			}
		}
		var publisher, storedContract []byte
		var storedChain int64
		err = tx.QueryRow(r.Context(), `SELECT batch_root,item_count,publisher_address,chain_id,contract_address FROM blockchain_batches WHERE batch_id=$1`, batch).Scan(&root, &count, &publisher, &storedChain, &storedContract)
		if err != nil {
			writeError(w, r, 503, "unavailable", "Could not load batch")
			return
		}
		if "0x"+hex.EncodeToString(publisher) != u.Wallet || storedChain != chain || !strings.EqualFold("0x"+hex.EncodeToString(storedContract), contract) {
			writeError(w, r, 409, "publication_conflict", "Batch belongs to another wallet or registry")
			return
		}
		if count != len(items) {
			if !allowWholeBatch {
				writeError(w, r, 409, "batch_conflict", "Select the complete fixed batch or use Resume batch")
				return
			}
			items, err = loadPublicationItems(r.Context(), tx, batch, u.ID)
			if err != nil || len(items) != count {
				writeError(w, r, 409, "batch_conflict", "Could not resume complete batch")
				return
			}
		}
	} else {
		batch, err = newUUID()
		if err != nil {
			writeError(w, r, 503, "unavailable", "Could not create batch")
			return
		}
		leaves := make([][]byte, len(items))
		for i, item := range items {
			leaves[i] = merkle.Leaf(item.canonical)
		}
		var paths [][]merkle.Step
		root, paths, err = merkle.Build(leaves)
		if err != nil {
			writeError(w, r, 400, "invalid_batch", err.Error())
			return
		}
		publisher, _ := hex.DecodeString(u.Wallet[2:])
		contractBytes, _ := hex.DecodeString(contract[2:])
		_, err = tx.Exec(r.Context(), `INSERT INTO blockchain_batches(batch_id,batch_root,item_count,protocol_version,created_at,chain_id,contract_address,finality_status,publisher_address,registry_key,scan_from_block,scan_next_block) VALUES($1,$2,$3,1,now(),$4,$5,'pending',$6,$7,$8,$8)`, batch, root, count, chain, contractBytes, publisher, registryKey(u.Wallet, batch), start)
		for i, item := range items {
			if err != nil {
				break
			}
			proof, _ := json.Marshal(paths[i])
			_, err = tx.Exec(r.Context(), `INSERT INTO item_batch_proofs(item_id,version,batch_id,leaf_index,leaf_hash,merkle_proof,created_at) VALUES($1,$2,$3,$4,$5,$6,now())`, item.ID, item.Version, batch, i, leaves[i], proof)
		}
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not prepare publication")
		return
	}
	writeJSONValue(w, 200, map[string]any{"items": items, "item_count": count, "batch_root": "0x" + hex.EncodeToString(root), "batch_id": batch, "registry_key": "0x" + hex.EncodeToString(registryKey(u.Wallet, batch)), "chain_id": fmt.Sprintf("0x%x", chain), "registry_read": map[string]string{"to": contract, "data": "0x" + hex.EncodeToString(append(chainHash([]byte("batchRoot(bytes32)"))[:4], registryKey(u.Wallet, batch)...))}, "transaction": map[string]string{"from": u.Wallet, "to": contract, "data": "0x" + hex.EncodeToString(publicationData(batch, root, count)), "value": "0x0"}})
}
func loadPublicationItems(ctx context.Context, tx pgx.Tx, batch, owner string) ([]publicationItem, error) {
	rows, err := tx.Query(ctx, `SELECT v.item_id::text,v.name,v.version FROM item_batch_proofs p JOIN item_versions v USING(item_id,version) WHERE p.batch_id=$1 AND v.producer_id=$2 ORDER BY p.leaf_index`, batch, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []publicationItem{}
	for rows.Next() {
		var item publicationItem
		if err := rows.Scan(&item.ID, &item.Name, &item.Version); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// A browser hint moves a package into "confirming" only after RPC validates it.
// Finality is established independently by the observer, never by this endpoint.
func (a *app) recordPublicationTransaction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hash string `json:"transaction_hash"`
	}
	if !readPublicationBody(w, r, &in) {
		return
	}
	hash, e := hex.DecodeString(strings.TrimPrefix(in.Hash, "0x"))
	batch := r.PathValue("batchID")
	if e != nil || len(hash) != 32 || !strings.HasPrefix(in.Hash, "0x") || !isUUID(batch) {
		writeError(w, r, 400, "invalid_transaction", "Invalid transaction hash or batch")
		return
	}
	u := r.Context().Value(userContextKey{}).(user)
	var root, contract []byte
	var count int
	var chain int64
	err := a.db.QueryRow(r.Context(), `SELECT batch_root,item_count,contract_address,chain_id FROM blockchain_batches WHERE batch_id=$1 AND publisher_address=decode($2,'hex')`, batch, strings.TrimPrefix(u.Wallet, "0x")).Scan(&root, &count, &contract, &chain)
	if err == pgx.ErrNoRows {
		writeError(w, r, 404, "not_found", "Batch not found")
		return
	}
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not load batch")
		return
	}
	var network string
	var transaction *struct{ From, To, Input, Value string }
	rpc := os.Getenv("AUTHEO_RPC_URL")
	if rpcCall(r.Context(), rpc, "eth_chainId", []any{}, &network) != nil || network != fmt.Sprintf("0x%x", chain) || rpcCall(r.Context(), rpc, "eth_getTransactionByHash", []any{in.Hash}, &transaction) != nil || transaction == nil {
		writeError(w, r, 503, "transaction_unavailable", "Transaction not visible yet; the observer will discover it after mining")
		return
	}
	data, e := hex.DecodeString(strings.TrimPrefix(transaction.Input, "0x"))
	if e != nil || !strings.EqualFold(transaction.From, u.Wallet) || !strings.EqualFold(transaction.To, "0x"+hex.EncodeToString(contract)) || !bytes.Equal(data, publicationData(batch, root, count)) || transaction.Value != "0x0" {
		writeError(w, r, 400, "transaction_mismatch", "Transaction does not publish this batch")
		return
	}
	_, err = a.db.Exec(r.Context(), `UPDATE blockchain_batches SET transaction_hash=$1,submitted_at=COALESCE(submitted_at,now()),finality_status='pending',checked_at=NULL,last_error=NULL WHERE batch_id=$2 AND finality_status<>'confirmed'`, hash, batch)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not record transaction")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

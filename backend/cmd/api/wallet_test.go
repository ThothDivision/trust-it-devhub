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
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"trust-it/internal/merkle"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testSignature(key *secp256k1.PrivateKey, message string) string {
	compact := ecdsa.SignCompact(key, personalHash(message), false)
	return "0x" + hex.EncodeToString(append(compact[1:], compact[0]))
}
func keyAddress(key *secp256k1.PrivateKey) string {
	return "0x" + hex.EncodeToString(chainHash(key.PubKey().SerializeUncompressed()[1:])[12:])
}
func TestWalletSignature(t *testing.T) {
	key, _ := secp256k1.GeneratePrivateKey()
	message := "Trust-it challenge with nonce and domain"
	signature := testSignature(key, message)
	got, err := recoverWallet(message, signature)
	if err != nil || got != keyAddress(key) {
		t.Fatalf("recovery: %s %v", got, err)
	}
	other, _ := recoverWallet(message+"!", signature)
	if other == got {
		t.Fatal("accepted altered message")
	}
	for _, sig := range []string{"", "0x00", signature[:130] + "ff"} {
		if _, err := recoverWallet(message, sig); err == nil {
			t.Fatal("accepted invalid signature")
		}
	}
}
func TestWalletRejectsUntrustedRequests(t *testing.T) {
	t.Setenv("FRONTEND_URL", "http://localhost:5173")
	for _, tc := range []struct {
		origin, body string
		want         int
	}{
		{"https://attacker.invalid", `{}`, 403},
		{"http://localhost:5173", `{} {}`, 400},
		{"http://localhost:5173", `{"unknown":true}`, 400},
		{"http://localhost:5173", `{"address":"0x00","role":"producer"}`, 400},
	} {
		r := httptest.NewRequest("POST", "/api/auth/wallet/challenge", strings.NewReader(tc.body))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		(&app{}).walletChallenge(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s: %d", tc.body, w.Code)
		}
	}
}

// Use a disposable database: migrations intentionally remove legacy accounts.
func TestWalletIntegration(t *testing.T) {
	dsn := os.Getenv("WALLET_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set WALLET_TEST_DATABASE_URL to a disposable database")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var database string
	if err = db.QueryRow(ctx, "SELECT current_database()").Scan(&database); err != nil || database != "trustit_wallet_test" {
		t.Fatal("Integration tests require the disposable trustit_wallet_test database")
	}
	if err = migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FRONTEND_URL", "http://localhost:5173")
	var transactionMu sync.Mutex
	var rpcTransaction any
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Method string }
		json.NewDecoder(r.Body).Decode(&in)
		var result any = "0x" + strings.Repeat("0", 63) + "2"
		if in.Method == "eth_chainId" {
			result = "0x5316"
		}
		if in.Method == "eth_blockNumber" {
			result = "0x100"
		}
		if in.Method == "eth_getTransactionByHash" {
			transactionMu.Lock()
			result = rpcTransaction
			transactionMu.Unlock()
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": result})
	}))
	defer rpc.Close()
	t.Setenv("AUTHEO_RPC_URL", rpc.URL)
	t.Setenv("AUTHEO_CHAIN_ID", "21270")
	t.Setenv("AUTHEO_CONTRACT_ADDRESS", "0x1111111111111111111111111111111111111111")
	a := &app{db: db, publicBaseURL: "http://localhost:5173"}
	call := func(handler http.HandlerFunc, path string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.Header.Set("Origin", frontendURL())
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", secretToken())
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	key, _ := secp256k1.GeneratePrivateKey()
	address := keyAddress(key)
	challenge := call(a.walletChallenge, "/api/auth/wallet/challenge", map[string]string{"address": address, "role": "producer"})
	if challenge.Code != 200 {
		t.Fatalf("challenge %d %s", challenge.Code, challenge.Body)
	}
	var ch struct{ Message string }
	json.Unmarshal(challenge.Body.Bytes(), &ch)
	cookie := challenge.Result().Cookies()[0]
	login := call(a.walletLogin, "/api/auth/wallet/login", map[string]string{"signature": testSignature(key, ch.Message)}, cookie)
	if login.Code != 200 {
		t.Fatalf("login %d %s", login.Code, login.Body)
	}
	var u user
	json.Unmarshal(login.Body.Bytes(), &u)
	if u.Wallet != address || u.Role != "producer" {
		t.Fatalf("profile %+v", u)
	}
	session := login.Result().Cookies()[1]
	replay := call(a.walletLogin, "/api/auth/wallet/login", map[string]string{"signature": testSignature(key, ch.Message)}, cookie)
	if replay.Code != 401 {
		t.Fatal("challenge replay accepted")
	}
	again := call(a.walletChallenge, "/api/auth/wallet/challenge", map[string]string{"address": address, "role": "merchant"})
	json.Unmarshal(again.Body.Bytes(), &ch)
	repeated := call(a.walletLogin, "/api/auth/wallet/login", map[string]string{"signature": testSignature(key, ch.Message)}, again.Result().Cookies()[0])
	var returning user
	json.Unmarshal(repeated.Body.Bytes(), &returning)
	if returning.ID != u.ID || returning.Role != "producer" {
		t.Fatal("wallet role changed")
	}
	// The original session remains valid when logging in without its cookie.
	created := call(a.requireRole("producer", a.createItem), "/api/v1/items", map[string]any{"name": "Wallet test product", "attributes": map[string]any{}}, session)
	if created.Code != 201 {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	var product struct {
		ID string `json:"item_id"`
	}
	json.Unmarshal(created.Body.Bytes(), &product)
	prepare := func(id string, c *http.Cookie) *httptest.ResponseRecorder {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("itemID", id)
			a.requireRole("producer", a.preparePublication)(w, r)
		})
		return call(handler, "/api/v1/items/"+id+"/publication", nil, c)
	}
	pub := prepare(product.ID, session)
	if pub.Code != 200 {
		t.Fatalf("publication %d %s", pub.Code, pub.Body)
	}
	repeatedPub := prepare(product.ID, session)
	if repeatedPub.Code != 200 || !bytes.Equal(pub.Body.Bytes(), repeatedPub.Body.Bytes()) {
		t.Fatal("publication retry changed transaction")
	}
	var payload struct {
		BatchID     string `json:"batch_id"`
		Transaction struct{ From, Data string }
	}
	json.Unmarshal(pub.Body.Bytes(), &payload)
	if payload.Transaction.From != address || len(payload.Transaction.Data) != 202 {
		t.Fatal("invalid wallet transaction")
	}
	// An unrelated producer cannot prepare this product's publication.
	stranger := user{ID: "00000000-0000-4000-8000-000000000001", Role: "producer", Wallet: "0x2222222222222222222222222222222222222222"}
	request := httptest.NewRequest("POST", "/publication", nil)
	request.SetPathValue("itemID", product.ID)
	request = request.WithContext(context.WithValue(ctx, userContextKey{}, stranger))
	denied := httptest.NewRecorder()
	a.preparePublication(denied, request)
	if denied.Code != 404 {
		b, _ := io.ReadAll(denied.Result().Body)
		t.Fatalf("foreign publication %d %s", denied.Code, b)
	}

	createProduct := func(name string) string {
		response := call(a.requireRole("producer", a.createItem), "/api/v1/items", map[string]any{"name": name, "attributes": map[string]any{}}, session)
		if response.Code != 201 {
			t.Fatalf("save product %d %s", response.Code, response.Body)
		}
		var value struct {
			ID string `json:"item_id"`
		}
		json.Unmarshal(response.Body.Bytes(), &value)
		return value.ID
	}
	bulk := func(ids []string) *httptest.ResponseRecorder {
		return call(a.requireRole("producer", a.prepareBatchPublication), "/api/v1/publications", map[string]any{"item_ids": ids}, session)
	}
	type batchPayload struct {
		BatchID     string            `json:"batch_id"`
		Count       int               `json:"item_count"`
		Items       []publicationItem `json:"items"`
		Transaction map[string]string `json:"transaction"`
	}
	three := []string{createProduct("Odd leaf A"), createProduct("Odd leaf B"), createProduct("Odd leaf C")}
	batchResponse := bulk(three)
	if batchResponse.Code != 200 {
		t.Fatalf("batch %d %s", batchResponse.Code, batchResponse.Body)
	}
	var fixed batchPayload
	json.Unmarshal(batchResponse.Body.Bytes(), &fixed)
	if fixed.Count != 3 || len(fixed.Items) != 3 {
		t.Fatal("missing batch members")
	}
	data, _ := hex.DecodeString(strings.TrimPrefix(fixed.Transaction["data"], "0x"))
	if binary.BigEndian.Uint64(data[len(data)-8:]) != 3 {
		t.Fatal("wrong calldata count")
	}
	reordered := bulk([]string{three[2], three[0], three[1]})
	if reordered.Code != 200 || !bytes.Equal(reordered.Body.Bytes(), batchResponse.Body.Bytes()) {
		t.Fatal("retry changed fixed batch")
	}
	if bulk(three[:1]).Code != 409 {
		t.Fatal("allowed partial fixed batch")
	}
	if prepare(three[0], session).Code != 200 {
		t.Fatal("could not resume full batch from a member")
	}
	fresh := createProduct("Next package")
	if bulk([]string{three[0], fresh}).Code != 409 {
		t.Fatal("modified prepared batch")
	}
	for _, ids := range [][]string{nil, {fresh, fresh}, make([]string, 1001)} {
		if bulk(ids).Code != 400 {
			t.Fatal("invalid selection accepted")
		}
	}
	missing, _ := newUUID()
	if bulk([]string{fresh, missing}).Code != 404 {
		t.Fatal("accepted missing product")
	}
	// Concurrent retries and reversed selections must resolve to the same batch.
	concurrentIDs := []string{createProduct("Concurrent A"), createProduct("Concurrent B")}
	var concurrent [2]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i := range concurrent {
		wg.Add(1)
		go func(i int) { defer wg.Done(); concurrent[i] = bulk(concurrentIDs) }(i)
	}
	wg.Wait()
	if concurrent[0].Code != 200 || concurrent[1].Code != 200 || !bytes.Equal(concurrent[0].Body.Bytes(), concurrent[1].Body.Bytes()) {
		t.Fatal("concurrent retry produced different batches")
	}
	thousand := make([]string, 1000)
	for i := range thousand {
		thousand[i] = createProduct(fmt.Sprintf("Batch 1000 product %04d", i))
	}
	maxResponse := bulk(thousand)
	if maxResponse.Code != 200 {
		t.Fatalf("1000-product batch %d %s", maxResponse.Code, maxResponse.Body)
	}
	var maxBatch batchPayload
	json.Unmarshal(maxResponse.Body.Bytes(), &maxBatch)
	if maxBatch.Count != 1000 {
		t.Fatal("wrong max batch size")
	}
	rows, err := db.Query(ctx, `SELECT p.leaf_hash,p.merkle_proof,b.batch_root FROM item_batch_proofs p JOIN blockchain_batches b USING(batch_id) WHERE p.batch_id=$1`, maxBatch.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	proofCount := 0
	for rows.Next() {
		var leaf, rawProof, root []byte
		rows.Scan(&leaf, &rawProof, &root)
		var proof []merkle.Step
		if json.Unmarshal(rawProof, &proof) != nil {
			t.Fatal("invalid proof JSON")
		}
		computed := leaf
		for _, step := range proof {
			hash, _ := hex.DecodeString(step.Hash)
			if step.Left {
				computed = merkle.Parent(hash, computed)
			} else {
				computed = merkle.Parent(computed, hash)
			}
		}
		if !bytes.Equal(computed, root) {
			t.Fatal("invalid stored membership proof")
		}
		proofCount++
	}
	rows.Close()
	if proofCount != 1000 {
		t.Fatal("not all products have proofs")
	}
	// Registering a transaction requires its exact wallet, contract, root and count.
	transactionMu.Lock()
	rpcTransaction = map[string]string{"from": address, "to": os.Getenv("AUTHEO_CONTRACT_ADDRESS"), "input": fixed.Transaction["data"], "value": "0x0"}
	transactionMu.Unlock()
	hint := func(batch string) *httptest.ResponseRecorder {
		return call(a.requireRole("producer", func(w http.ResponseWriter, r *http.Request) {
			r.SetPathValue("batchID", batch)
			a.recordPublicationTransaction(w, r)
		}), "/transaction", map[string]string{"transaction_hash": "0x" + strings.Repeat("1", 64)}, session)
	}
	if result := hint(fixed.BatchID); result.Code != 204 {
		t.Fatalf("transaction hint %d %s", result.Code, result.Body)
	}
	if hint(maxBatch.BatchID).Code != 400 {
		t.Fatal("accepted transaction for a different batch")
	}
	list := func(status string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "/api/v1/items?mine=true&publication_status="+status, nil)
		request.AddCookie(session)
		w := httptest.NewRecorder()
		a.requireRole("producer", a.listItems)(w, request)
		return w
	}
	confirming := list("confirming")
	if confirming.Code != 200 {
		t.Fatalf("confirming list %d %s", confirming.Code, confirming.Body)
	}
	var listed struct{ Items []itemListEntry }
	json.Unmarshal(confirming.Body.Bytes(), &listed)
	if len(listed.Items) != 3 {
		t.Fatalf("expected 3 confirming products, got %d", len(listed.Items))
	}
	db.Exec(ctx, `UPDATE blockchain_batches SET finality_status='confirmed',checked_at=now() WHERE batch_id=$1`, fixed.BatchID)
	published := list("published")
	json.Unmarshal(published.Body.Bytes(), &listed)
	if len(listed.Items) != 3 {
		t.Fatal("batch members did not move together to published")
	}
	expired := call(a.walletChallenge, "/api/auth/wallet/challenge", map[string]string{"address": address, "role": "producer"})
	json.Unmarshal(expired.Body.Bytes(), &ch)
	expiredCookie := expired.Result().Cookies()[0]
	db.Exec(ctx, `UPDATE wallet_challenges SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, tokenHash(expiredCookie.Value))
	expiredLogin := call(a.walletLogin, "/api/auth/wallet/login", map[string]string{"signature": testSignature(key, ch.Message)}, expiredCookie)
	if expiredLogin.Code != 401 {
		t.Fatal("expired signature accepted")
	}
}

func TestMetaMaskPersonalSignCompatibility(t *testing.T) {
	// Independent eth-account encode_defunct/sign_message vector (public test key 1).
	const signature = "0x6ebdfd0c7df4cf31b10882243d9deb3edb680043cceb7a0c77e5c572619512f45c82ab804476bd81f90434f1653b9a28cb44e97f3b7c27d6b935f943b44a1ed31b"
	got, err := recoverWallet("Trust-it test challenge", signature)
	if err != nil || got != "0x7e5f4552091a69125d5dfcb7b8c2659029395bdf" {
		t.Fatalf("Ethereum personal_sign compatibility: %s %v", got, err)
	}
}

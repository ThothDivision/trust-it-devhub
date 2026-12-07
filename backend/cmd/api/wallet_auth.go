package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
)

func walletAddress(s string) bool {
	b, e := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	return strings.HasPrefix(s, "0x") && e == nil && len(b) == 20 && !bytes.Equal(b, make([]byte, 20))
}
func personalHash(message string) []byte {
	return chainHash([]byte(fmt.Sprintf("\x19Ethereum Signed Message:\n%d%s", len(message), message)))
}
func recoverWallet(message, signature string) (string, error) {
	sig, err := hex.DecodeString(strings.TrimPrefix(signature, "0x"))
	if err != nil || len(sig) != 65 {
		return "", fmt.Errorf("invalid signature")
	}
	v := sig[64]
	if v >= 27 {
		v -= 27
	}
	if v > 1 {
		return "", fmt.Errorf("invalid recovery ID")
	}
	compact := append([]byte{27 + v}, sig[:64]...)
	pub, _, err := ecdsa.RecoverCompact(compact, personalHash(message))
	if err != nil {
		return "", err
	}
	return "0x" + hex.EncodeToString(chainHash(pub.SerializeUncompressed()[1:])[12:]), nil
}
func walletBody(w http.ResponseWriter, r *http.Request, v any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Origin") != frontendURL() {
		writeError(w, r, 403, "invalid_origin", "Request origin is not allowed")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		writeError(w, r, 400, "invalid_request", "Invalid wallet request")
		return false
	}
	return true
}
func (a *app) walletChallenge(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address, Role string }
	if !walletBody(w, r, &in) {
		return
	}
	in.Address = strings.ToLower(in.Address)
	if !walletAddress(in.Address) || (in.Role != "producer" && in.Role != "merchant") {
		writeError(w, r, 400, "invalid_wallet", "Choose a wallet and role")
		return
	}
	var attempts int
	err := a.db.QueryRow(r.Context(), `INSERT INTO password_auth_limits(key_hash,attempts,resets_at) VALUES($1,1,now()+interval '15 minutes') ON CONFLICT(key_hash) DO UPDATE SET attempts=CASE WHEN password_auth_limits.resets_at<=now() THEN 1 ELSE password_auth_limits.attempts+1 END,resets_at=CASE WHEN password_auth_limits.resets_at<=now() THEN now()+interval '15 minutes' ELSE password_auth_limits.resets_at END RETURNING attempts`, tokenHash("wallet:"+in.Address)).Scan(&attempts)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Sign-in unavailable")
		return
	}
	if attempts > 20 {
		w.Header().Set("Retry-After", "900")
		writeError(w, r, 429, "too_many_attempts", "Too many sign-in attempts. Try again in 15 minutes.")
		return
	}
	nonce := secretToken()
	now := time.Now().UTC()
	expiry := now.Add(5 * time.Minute)
	origin, _ := url.Parse(frontendURL())
	message := fmt.Sprintf("%s wants you to sign in with your Ethereum account:\n%s\n\nSign in to Trust-it. This does not authorize a transaction.\n\nURI: %s\nVersion: 1\nChain ID: %s\nNonce: %s\nIssued At: %s\nExpiration Time: %s", origin.Host, in.Address, frontendURL(), env("AUTHEO_CHAIN_ID", "21270"), nonce, now.Format(time.RFC3339), expiry.Format(time.RFC3339))
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeError(w, r, 503, "unavailable", "Sign-in unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	if c, e := r.Cookie("trustit_wallet"); e == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM wallet_challenges WHERE token_hash=$1`, tokenHash(c.Value))
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM wallet_challenges WHERE expires_at<now()`)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `INSERT INTO wallet_challenges VALUES($1,$2,$3,$4,$5)`, tokenHash(nonce), in.Address, in.Role, message, expiry)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, r, 503, "unavailable", "Sign-in unavailable")
		return
	}
	authCookie(w, "trustit_wallet", nonce, 300)
	writeJSONValue(w, 200, map[string]string{"message": message})
}
func (a *app) walletLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Signature string }
	if !walletBody(w, r, &in) {
		return
	}
	c, err := r.Cookie("trustit_wallet")
	if err != nil {
		writeError(w, r, 401, "invalid_challenge", "Request a new sign-in message")
		return
	}
	var address, role, message string
	// Consume before checking: a challenge can be attempted only once.
	err = a.db.QueryRow(r.Context(), `DELETE FROM wallet_challenges WHERE token_hash=$1 AND expires_at>now() RETURNING address,role,message`, tokenHash(c.Value)).Scan(&address, &role, &message)
	authCookie(w, "trustit_wallet", "", -1)
	recovered, e := recoverWallet(message, in.Signature)
	if err != nil || e != nil || recovered != address {
		writeError(w, r, 401, "invalid_signature", "Signature expired or does not match the wallet")
		return
	}
	id, err := newUUID()
	if err != nil {
		writeError(w, r, 503, "unavailable", "Sign-in unavailable")
		return
	}
	for _, admin := range strings.Split(os.Getenv("ADMIN_WALLETS"), ",") {
		if strings.EqualFold(strings.TrimSpace(admin), address) {
			role = "admin"
		}
	}
	var u user
	err = a.db.QueryRow(r.Context(), `INSERT INTO users(user_id,email,name,role,wallet_address) VALUES($1,$2,$3,$4,$3) ON CONFLICT(wallet_address) DO UPDATE SET wallet_address=EXCLUDED.wallet_address RETURNING user_id::text,email,name,role,wallet_address`, id, address+"@wallet.invalid", address, role).Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Wallet)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Sign-in unavailable")
		return
	}
	a.createSession(w, r, u, 200)
}

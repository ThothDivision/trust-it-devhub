package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
)

type user struct {
	ID     string `json:"id"`
	Wallet string `json:"wallet_address,omitempty"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}
type userContextKey struct{}

func frontendURL() string {
	return strings.TrimRight(env("FRONTEND_URL", "http://localhost:5173"), "/")
}
func secretToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func tokenHash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func authCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(frontendURL(), "https://"), SameSite: http.SameSiteLaxMode, MaxAge: age})
}
func (a *app) currentUser(r *http.Request) (user, error) {
	var u user
	c, err := r.Cookie("trustit_session")
	if err != nil {
		return u, err
	}
	err = a.db.QueryRow(r.Context(), `SELECT u.user_id::text,u.email,u.name,u.role,COALESCE(u.wallet_address,'') FROM user_sessions s JOIN users u USING(user_id) WHERE s.token_hash=$1 AND s.expires_at>now()`, tokenHash(c.Value)).Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Wallet)
	return u, err
}
func (a *app) requireRole(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" && r.Header.Get("Origin") != frontendURL() {
			writeError(w, r, 403, "invalid_origin", "Request origin is not allowed")
			return
		}
		u, err := a.currentUser(r)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, http.ErrNoCookie) {
				writeError(w, r, 401, "unauthorized", "Please sign in")
			} else {
				writeError(w, r, 503, "unavailable", "Session service unavailable")
			}
			return
		}
		if role != "" && u.Role != role {
			writeError(w, r, 403, "forbidden", "Your role cannot perform this action")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userContextKey{}, u)))
	}
}
func (a *app) me(w http.ResponseWriter, r *http.Request) {
	writeJSONValue(w, 200, r.Context().Value(userContextKey{}))
}
func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("trustit_session"); err == nil {
		if _, err = a.db.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash=$1`, tokenHash(c.Value)); err != nil {
			writeError(w, r, 503, "unavailable", "Could not sign out")
			return
		}
	}
	authCookie(w, "trustit_session", "", -1)
	w.WriteHeader(204)
}
func (a *app) adminStats(w http.ResponseWriter, r *http.Request) {
	var producers, items int64
	err := a.db.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM users WHERE role='producer'),(SELECT count(*) FROM items)`).Scan(&producers, &items)
	if err != nil {
		writeError(w, r, 503, "unavailable", "Statistics unavailable")
		return
	}
	writeJSONValue(w, 200, map[string]int64{"producers": producers, "items": items})
}

// Browser visits to legacy API QR URLs open the same React passport as new codes.
func (a *app) publicItem(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.Header.Get("Accept"), "text/html") {
		id := r.PathValue("itemID")
		if !isUUID(id) {
			writeError(w, r, 400, "invalid_item_id", "item_id must be a UUID")
			return
		}
		if dir := staticDir(); dir != "" {
			// The pages are served from this origin: show the app instead of redirecting to itself.
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		http.Redirect(w, r, frontendURL()+"/i/"+id, http.StatusSeeOther)
		return
	}
	a.getItem(w, r)
}
func (a *app) createSession(w http.ResponseWriter, r *http.Request, u user, status int) {
	token := secretToken()
	tx, err := a.db.Begin(r.Context())
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not create session")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO user_sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+interval '7 days')`, tokenHash(token), u.ID)
	if err == nil {
		if previous, e := r.Cookie("trustit_session"); e == nil {
			_, err = tx.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash=$1`, tokenHash(previous.Value))
		}
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		writeError(w, r, 503, "unavailable", "Could not create session. Please sign in again.")
		return
	}
	authCookie(w, "trustit_session", token, 7*24*3600)
	writeJSONValue(w, status, u)
}

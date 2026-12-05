package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoleGuardRejectsMissingSessionAndForeignOrigin(t *testing.T) {
	t.Setenv("FRONTEND_URL", "http://localhost:5173")
	a := &app{}
	for _, tc := range []struct {
		method, origin string
		want           int
	}{{"GET", "", 401}, {"POST", "http://attacker.example", 403}, {"POST", "http://localhost:5173", 401}} {
		r := httptest.NewRequest(tc.method, "/api/v1/items", nil)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		a.requireRole("producer", func(_w http.ResponseWriter, _r *http.Request) { t.Fatal("unauthorized handler called") })(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s origin %s: got %d, want %d", tc.method, tc.origin, w.Code, tc.want)
		}
	}
}
func TestSessionCookieFlags(t *testing.T) {
	t.Setenv("FRONTEND_URL", "https://trust.example")
	w := httptest.NewRecorder()
	authCookie(w, "trustit_session", "opaque", 3600)
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("unsafe cookie: %+v", c)
	}
}

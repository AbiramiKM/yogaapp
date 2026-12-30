package google

import (
	"encoding/json"
	"net/http"

	"github.com/abiramikk/yogaapp/pkg/auth"
)

// Logout is self-contained: `vercel dev` compiles each handler file on its
// own, so it must not rely on helpers declared in sibling files such as me.go.
func Logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "method not allowed"})
		return
	}
	// No body, so only the origin is checked.
	if !auth.SameOrigin(r) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "request from another origin", "code": "cross_origin_request"})
		return
	}
	auth.ClearCookie(w, r, auth.SessionCookie)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

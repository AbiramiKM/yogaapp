package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

// AdultConfirmation serves POST /api/onboarding/adult-confirmation. The server
// sets the time; the client only sends {"confirmed": true}.
func AdultConfirmation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if !auth.SameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross_origin_request", "request from another origin")
		return
	}
	user, err := auth.ReadSession(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "authentication_required", "authentication required")
		return
	}
	if !auth.JSONBody(r) {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json")
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	decoder.DisallowUnknownFields()
	var input *struct {
		Confirmed bool `json:"confirmed"`
	}
	if err := decoder.Decode(&input); err != nil || input == nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid confirmation data")
		return
	}
	if !input.Confirmed {
		writeError(w, http.StatusUnprocessableEntity, "confirmation_required", "confirm that you are 18 or older")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	confirmedAt, err := store.ConfirmAdult(ctx, user.ID)
	switch {
	case errors.Is(err, store.ErrProfileRequired):
		writeError(w, http.StatusForbidden, "profile_required", "complete onboarding first")
	case errors.Is(err, store.ErrAdultsOnly):
		writeError(w, http.StatusForbidden, "adults_only", "workouts are only available to adults")
	case err != nil:
		log.Printf("adult confirmation failed: %v", err)
		writeError(w, http.StatusServiceUnavailable, "confirmation_unavailable", "could not save your confirmation")
	default:
		writeJSON(w, http.StatusOK, map[string]time.Time{"adultConfirmedAt": confirmedAt})
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": message, "code": code})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

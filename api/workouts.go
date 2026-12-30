package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

var workoutIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// Workouts serves GET /api/workouts and GET /api/workouts/{id}. The second path
// reaches this file through the rewrite in vercel.json, because Go tools reject
// files named [id].go. `vercel dev` compiles each handler file on its own, so
// this one must not use helpers declared in sibling files such as onboarding.go.
func Workouts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeWorkoutError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	user, err := auth.ReadSession(r)
	if err != nil {
		writeWorkoutError(w, http.StatusUnauthorized, "authentication_required", "authentication required")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeWorkoutError(w, http.StatusBadRequest, "invalid_request", "invalid query string")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	if id, ok := requestedWorkoutID(r.URL.Path, query); ok {
		if !workoutIDPattern.MatchString(id) {
			writeWorkoutError(w, http.StatusBadRequest, "invalid_workout_id", "invalid workout ID")
			return
		}
		workout, err := store.GetWorkout(ctx, user.ID, id)
		if err != nil {
			writeWorkoutStoreError(w, err)
			return
		}
		writeWorkoutJSON(w, http.StatusOK, map[string]any{"workout": workout})
		return
	}

	category := query.Get("category")
	if values, given := query["category"]; given && (len(values) != 1 || (category != "yoga" && category != "strength")) {
		writeWorkoutError(w, http.StatusBadRequest, "invalid_category", "category must be yoga or strength")
		return
	}
	workouts, err := store.ListWorkouts(ctx, user.ID, category)
	if err != nil {
		writeWorkoutStoreError(w, err)
		return
	}
	writeWorkoutJSON(w, http.StatusOK, map[string]any{"workouts": workouts})
}

// requestedWorkoutID reads the ID from the path or, after the rewrite, from the
// query. It reports false when the request is for the list.
func requestedWorkoutID(path string, query url.Values) (string, bool) {
	if id := strings.TrimPrefix(path, "/api/workouts/"); id != path && id != "" {
		return id, true
	}
	return query.Get("id"), query.Has("id")
}

func writeWorkoutStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrProfileRequired):
		writeWorkoutError(w, http.StatusForbidden, "profile_required", "complete onboarding to see workouts")
	case errors.Is(err, store.ErrAdultsOnly):
		writeWorkoutError(w, http.StatusForbidden, "adults_only", "workouts are only available to adults")
	case errors.Is(err, store.ErrAdultConfirmationRequired):
		writeWorkoutError(w, http.StatusForbidden, "adult_confirmation_required", "confirm that you are 18 or older to see workouts")
	case errors.Is(err, store.ErrWorkoutNotFound):
		writeWorkoutError(w, http.StatusNotFound, "workout_not_found", "workout not found")
	case errors.Is(err, store.ErrEligibilityUnavailable):
		log.Printf("workout access check failed: %v", err)
		writeWorkoutError(w, http.StatusServiceUnavailable, "eligibility_unavailable", "could not check workout access")
	default:
		log.Printf("workout read failed: %v", err)
		writeWorkoutError(w, http.StatusServiceUnavailable, "workouts_unavailable", "could not load workouts")
	}
}

func writeWorkoutError(w http.ResponseWriter, status int, code, message string) {
	writeWorkoutJSON(w, status, map[string]string{"error": message, "code": code})
}

func writeWorkoutJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

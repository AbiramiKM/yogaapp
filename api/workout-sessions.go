package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

// `vercel dev` compiles each handler file on its own, so this one shares no
// names or helpers with the other files in this directory.

var sessionUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

var sessionActions = map[string]store.SessionAction{
	"pause": store.PauseSession, "resume": store.ResumeSession, "advance": store.AdvanceSession,
	"complete": store.CompleteSession, "abandon": store.AbandonSession,
}

// WorkoutSessions serves:
//
//	POST /api/workout-sessions                  start
//	GET  /api/workout-sessions/active           the unfinished session, or null
//	GET  /api/workout-sessions/{id}
//	POST /api/workout-sessions/{id}/{action}    pause, resume, advance, complete, abandon
//
// The longer paths reach this file through the rewrites in vercel.json.
func WorkoutSessions(w http.ResponseWriter, r *http.Request) {
	id, action, ok := sessionRoute(r.URL)
	if !ok {
		writeSessionError(w, http.StatusNotFound, "not_found", "not found", nil)
		return
	}
	method := http.MethodGet
	if id == "" || action != "" {
		method = http.MethodPost
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		writeSessionError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed", nil)
		return
	}
	if method == http.MethodPost && !auth.SameOrigin(r) {
		writeSessionError(w, http.StatusForbidden, "cross_origin_request", "request from another origin", nil)
		return
	}
	user, err := auth.ReadSession(r)
	if err != nil {
		writeSessionError(w, http.StatusUnauthorized, "authentication_required", "authentication required", nil)
		return
	}
	if method == http.MethodPost && !auth.JSONBody(r) {
		writeSessionError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	switch {
	case id == "":
		startSession(ctx, w, r, user.ID)
	case id == "active" && action == "":
		session, err := store.ActiveSession(ctx, user.ID)
		if err != nil {
			writeSessionStoreError(w, err, nil)
			return
		}
		writeSessionJSON(w, http.StatusOK, map[string]any{"session": session})
	case !sessionUUIDPattern.MatchString(id):
		writeSessionError(w, http.StatusBadRequest, "invalid_session_id", "invalid session ID", nil)
	case action == "":
		session, err := store.GetSession(ctx, user.ID, id)
		if err != nil {
			writeSessionStoreError(w, err, nil)
			return
		}
		writeSessionJSON(w, http.StatusOK, map[string]any{"session": session})
	default:
		change, known := sessionActions[action]
		if !known {
			writeSessionError(w, http.StatusNotFound, "not_found", "not found", nil)
			return
		}
		var input struct {
			Revision int `json:"revision"`
		}
		if !decodeSessionBody(w, r, &input) || input.Revision < 1 {
			writeSessionError(w, http.StatusBadRequest, "invalid_request", `send {"revision": n}`, nil)
			return
		}
		session, err := store.UpdateSession(ctx, user.ID, id, input.Revision, change)
		if err != nil {
			writeSessionStoreError(w, err, session)
			return
		}
		writeSessionJSON(w, http.StatusOK, map[string]any{"session": session})
	}
}

func startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string) {
	var input struct {
		WorkoutVersionID string `json:"workoutVersionId"`
		StartRequestID   string `json:"startRequestId"`
	}
	if !decodeSessionBody(w, r, &input) ||
		!sessionUUIDPattern.MatchString(input.WorkoutVersionID) || !sessionUUIDPattern.MatchString(input.StartRequestID) {
		writeSessionError(w, http.StatusBadRequest, "invalid_request", "send workoutVersionId and startRequestId as UUIDs", nil)
		return
	}
	session, created, err := store.StartSession(ctx, userID, input.WorkoutVersionID, input.StartRequestID)
	if err != nil {
		writeSessionStoreError(w, err, session)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeSessionJSON(w, status, map[string]any{"session": session})
}

// sessionRoute reads the ID and action from the path or, after a rewrite, from
// the query.
func sessionRoute(u *url.URL) (id, action string, ok bool) {
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query["id"]) > 1 || len(query["action"]) > 1 {
		return "", "", false
	}
	if rest := strings.TrimPrefix(u.Path, "/api/workout-sessions/"); rest != u.Path && rest != "" {
		id, action, hasAction := strings.Cut(rest, "/")
		return id, action, id != "" && (!hasAction || (action != "" && !strings.Contains(action, "/")))
	}
	id, action = query.Get("id"), query.Get("action")
	if (query.Has("id") && id == "") || (query.Has("action") && (action == "" || id == "")) {
		return "", "", false
	}
	return id, action, true
}

// decodeSessionBody accepts exactly one small JSON object with known fields.
func decodeSessionBody(w http.ResponseWriter, r *http.Request, into any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
	decoder.DisallowUnknownFields()
	return decoder.Decode(into) == nil && errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

var sessionErrors = []struct {
	err    error
	status int
	code   string
}{
	{store.ErrProfileRequired, http.StatusForbidden, "profile_required"},
	{store.ErrAdultsOnly, http.StatusForbidden, "adults_only"},
	{store.ErrAdultConfirmationRequired, http.StatusForbidden, "adult_confirmation_required"},
	{store.ErrWorkoutNotFound, http.StatusNotFound, "workout_not_found"},
	{store.ErrSessionNotFound, http.StatusNotFound, "session_not_found"},
	{store.ErrActiveSession, http.StatusConflict, "active_session_exists"},
	{store.ErrStartRequestReused, http.StatusConflict, "start_request_reused"},
	{store.ErrWorkoutUnavailable, http.StatusConflict, "workout_unavailable"},
	{store.ErrRevisionConflict, http.StatusConflict, "revision_conflict"},
	{store.ErrSessionFinished, http.StatusConflict, "session_finished"},
	{store.ErrSessionPaused, http.StatusConflict, "session_paused"},
	{store.ErrSessionNotPaused, http.StatusConflict, "session_not_paused"},
	{store.ErrAtLastExercise, http.StatusConflict, "at_last_exercise"},
	{store.ErrNotAtLastExercise, http.StatusConflict, "not_at_last_exercise"},
}

func writeSessionStoreError(w http.ResponseWriter, err error, current *store.WorkoutSession) {
	for _, known := range sessionErrors {
		if errors.Is(err, known.err) {
			writeSessionError(w, known.status, known.code, known.err.Error(), current)
			return
		}
	}
	// Details stay in the log.
	log.Printf("workout session request failed: %v", err)
	if errors.Is(err, store.ErrEligibilityUnavailable) {
		writeSessionError(w, http.StatusServiceUnavailable, "eligibility_unavailable", "could not check workout access", nil)
		return
	}
	writeSessionError(w, http.StatusServiceUnavailable, "sessions_unavailable", "could not complete the session request", nil)
}

func writeSessionError(w http.ResponseWriter, status int, code, message string, current *store.WorkoutSession) {
	body := map[string]any{"error": message, "code": code}
	if current != nil {
		body["session"] = current
	}
	writeSessionJSON(w, status, body)
}

func writeSessionJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

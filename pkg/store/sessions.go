package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ErrSessionNotFound     = errors.New("session not found")
	ErrActiveSession       = errors.New("another session is active or paused")
	ErrStartRequestReused  = errors.New("start request ID was used for another workout")
	ErrWorkoutUnavailable  = errors.New("workout contains withdrawn content")
	ErrRevisionConflict    = errors.New("session changed since it was read")
	ErrSessionFinished     = errors.New("session is already finished")
	ErrSessionPaused       = errors.New("session is paused")
	ErrSessionNotPaused    = errors.New("session is not paused")
	ErrAtLastExercise      = errors.New("session is at the last exercise")
	ErrNotAtLastExercise   = errors.New("session is not at the last exercise")
	errUnknownSessionEvent = errors.New("unknown session action")
)

const (
	sessionInProgress = "in_progress"
	sessionPaused     = "paused"
	sessionCompleted  = "completed"
	sessionAbandoned  = "abandoned"
)

// SessionAction is a change a user can ask for on an unfinished session.
type SessionAction string

const (
	PauseSession    SessionAction = "pause"
	ResumeSession   SessionAction = "resume"
	AdvanceSession  SessionAction = "advance"
	CompleteSession SessionAction = "complete"
	AbandonSession  SessionAction = "abandon"
)

// SessionWorkout describes the exact workout version a session was started
// from, which may since have been retired.
type SessionWorkout struct {
	ID               string `json:"id"`
	WorkoutVersionID string `json:"workoutVersionId"`
	Slug             string `json:"slug"`
	Title            string `json:"title"`
	Description      string `json:"description"`
	Category         string `json:"category"`
	Level            string `json:"level"`
	PlannedMinutes   int    `json:"plannedMinutes"`
	Retired          bool   `json:"retired"`
}

// WorkoutSession is a session with its content. A completed session's
// CurrentPosition is StepCount + 1.
type WorkoutSession struct {
	ID              string            `json:"id"`
	Status          string            `json:"status"`
	CurrentPosition int               `json:"currentPosition"`
	StepCount       int               `json:"stepCount"`
	Revision        int               `json:"revision"`
	StartedAt       time.Time         `json:"startedAt"`
	LastActivityAt  time.Time         `json:"lastActivityAt"`
	EndedAt         *time.Time        `json:"endedAt"`
	Workout         SessionWorkout    `json:"workout"`
	Exercises       []WorkoutExercise `json:"exercises"`
}

// sessionTransaction checks eligibility and takes the shared content lock
// before run touches any session, so no withdrawal can commit while content is
// being read. wait, if set, takes whatever else the request may have to wait
// for; eligibility is then checked again and held until commit. Lock order:
// content lock, per-user lock or session row, then profile row.
//
// run may return a session together with an error, to show the caller the
// current state. Nothing is returned if the commit fails.
func sessionTransaction(ctx context.Context, userID string, wait func(pgx.Tx) error, run func(pgx.Tx) (*WorkoutSession, error)) (*WorkoutSession, error) {
	db, err := Pool(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEligibilityUnavailable, err)
	}
	// The content lock requires READ COMMITTED.
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrEligibilityUnavailable, err)
	}
	defer tx.Rollback(ctx)
	if err := checkWorkoutAccess(ctx, tx, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT lock_workout_content(false)`); err != nil {
		return nil, err
	}
	if wait != nil {
		if err := wait(tx); err != nil {
			return nil, err
		}
	}
	if err := holdWorkoutAccess(ctx, tx, userID); err != nil {
		return nil, err
	}
	session, runErr := run(tx)
	// Errors that carry a session are refusals that changed nothing.
	if runErr != nil && session == nil {
		return nil, runErr
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return session, runErr
}

// querySession loads one of the user's own sessions. condition is a constant in
// this file; values are always passed as parameters.
func querySession(ctx context.Context, tx pgx.Tx, userID, condition string, args ...any) (*WorkoutSession, error) {
	var s WorkoutSession
	err := tx.QueryRow(ctx, `SELECT s.id::text, s.status, s.current_position, s.step_count, s.revision,
			s.started_at, s.last_activity_at, s.ended_at,
			w.id::text, v.id::text, w.slug, v.title, v.description, v.category, v.level, v.planned_minutes,
			v.status = 'retired'
		FROM workout_sessions s
		JOIN workout_versions v ON v.id = s.workout_version_id
		JOIN workouts w ON w.id = v.workout_id
		WHERE s.user_id = $1::uuid AND `+condition, append([]any{userID}, args...)...).Scan(
		&s.ID, &s.Status, &s.CurrentPosition, &s.StepCount, &s.Revision,
		&s.StartedAt, &s.LastActivityAt, &s.EndedAt,
		&s.Workout.ID, &s.Workout.WorkoutVersionID, &s.Workout.Slug, &s.Workout.Title, &s.Workout.Description,
		&s.Workout.Category, &s.Workout.Level, &s.Workout.PlannedMinutes, &s.Workout.Retired)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	s.StartedAt, s.LastActivityAt = s.StartedAt.UTC(), s.LastActivityAt.UTC()
	if s.EndedAt != nil {
		ended := s.EndedAt.UTC()
		s.EndedAt = &ended
	}
	if s.Exercises, err = readExercises(ctx, tx, s.Workout.WorkoutVersionID); err != nil {
		return nil, err
	}
	return &s, nil
}

const activeCondition = `s.status IN ('in_progress', 'paused')`

// StartSession starts a session on a published workout version. Repeating a
// request with the same startRequestID returns that session with created false.
// With ErrActiveSession the returned session is the unfinished one.
func StartSession(ctx context.Context, userID, workoutVersionID, startRequestID string) (session *WorkoutSession, created bool, err error) {
	// Makes one user's starts take turns, so the checks below still hold at the
	// insert.
	takeTurn := func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(4206004, hashtext($1::uuid::text))`, userID)
		return err
	}
	session, err = sessionTransaction(ctx, userID, takeTurn, func(tx pgx.Tx) (*WorkoutSession, error) {
		previous, err := querySession(ctx, tx, userID, `s.start_request_id = $2::uuid`, startRequestID)
		if err == nil {
			var same bool
			if err := tx.QueryRow(ctx, `SELECT $1::uuid = $2::uuid`, previous.Workout.WorkoutVersionID, workoutVersionID).Scan(&same); err != nil {
				return nil, err
			}
			if !same {
				return nil, ErrStartRequestReused
			}
			return previous, nil
		}
		if !errors.Is(err, ErrSessionNotFound) {
			return nil, err
		}
		active, err := querySession(ctx, tx, userID, activeCondition)
		if err == nil {
			return active, ErrActiveSession
		}
		if !errors.Is(err, ErrSessionNotFound) {
			return nil, err
		}

		// Drafts, retired and unknown versions all look the same.
		var stepCount int
		var withdrawn bool
		err = tx.QueryRow(ctx, `SELECT v.step_count, EXISTS (
				SELECT 1 FROM workout_version_exercises e
				JOIN exercise_versions x ON x.id = e.exercise_version_id
				WHERE e.workout_version_id = v.id
					AND (x.video_withdrawn_at IS NOT NULL OR x.exercise_withdrawn_at IS NOT NULL))
			FROM workout_versions v WHERE v.id = $1::uuid AND v.status = 'published'`, workoutVersionID).Scan(&stepCount, &withdrawn)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrWorkoutNotFound
		}
		if err != nil {
			return nil, err
		}
		if withdrawn {
			return nil, ErrWorkoutUnavailable
		}
		var id string
		if err := tx.QueryRow(ctx, `INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id)
			VALUES ($1::uuid, $2::uuid, $3, $4::uuid) RETURNING id::text`,
			userID, workoutVersionID, stepCount, startRequestID).Scan(&id); err != nil {
			return nil, err
		}
		created = true
		return querySession(ctx, tx, userID, `s.id = $2::uuid`, id)
	})
	if err != nil && !errors.Is(err, ErrActiveSession) {
		return nil, false, err
	}
	return session, created && err == nil, err
}

// ActiveSession returns the user's unfinished session, or nil when there is none.
func ActiveSession(ctx context.Context, userID string) (*WorkoutSession, error) {
	session, err := sessionTransaction(ctx, userID, nil, func(tx pgx.Tx) (*WorkoutSession, error) {
		return querySession(ctx, tx, userID, activeCondition)
	})
	if errors.Is(err, ErrSessionNotFound) {
		return nil, nil
	}
	return session, err
}

// GetSession returns one of the user's sessions. Other users' sessions are
// reported as not found.
func GetSession(ctx context.Context, userID, sessionID string) (*WorkoutSession, error) {
	return sessionTransaction(ctx, userID, nil, func(tx pgx.Tx) (*WorkoutSession, error) {
		return querySession(ctx, tx, userID, `s.id = $2::uuid`, sessionID)
	})
}

// UpdateSession applies action if the session is still at revision. When it
// refuses, the returned session shows the current state.
func UpdateSession(ctx context.Context, userID, sessionID string, revision int, action SessionAction) (*WorkoutSession, error) {
	// A missing row is reported by the query that follows.
	lockRow := func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT 1 FROM workout_sessions WHERE id = $1::uuid AND user_id = $2::uuid FOR UPDATE`,
			sessionID, userID)
		return err
	}
	return sessionTransaction(ctx, userID, lockRow, func(tx pgx.Tx) (*WorkoutSession, error) {
		current, err := querySession(ctx, tx, userID, `s.id = $2::uuid`, sessionID)
		if err != nil {
			return nil, err
		}
		status, position, err := nextState(current, revision, action)
		if err != nil {
			return current, err
		}
		// Times never move backward, even if the server clock does.
		if _, err := tx.Exec(ctx, `UPDATE workout_sessions SET status = $2, current_position = $3, revision = revision + 1,
				last_activity_at = greatest(clock_timestamp(), last_activity_at),
				ended_at = CASE WHEN $2 IN ('completed', 'abandoned') THEN greatest(clock_timestamp(), last_activity_at) END
			WHERE id = $1::uuid`, current.ID, status, position); err != nil {
			return nil, err
		}
		return querySession(ctx, tx, userID, `s.id = $2::uuid`, current.ID)
	})
}

// nextState holds the session rules. The database triggers enforce them again.
func nextState(s *WorkoutSession, revision int, action SessionAction) (status string, position int, err error) {
	if s.Status == sessionCompleted || s.Status == sessionAbandoned {
		return "", 0, ErrSessionFinished
	}
	if s.Revision != revision {
		return "", 0, ErrRevisionConflict
	}
	switch action {
	case PauseSession, AdvanceSession, CompleteSession:
		if s.Status == sessionPaused {
			return "", 0, ErrSessionPaused
		}
	case ResumeSession:
		if s.Status != sessionPaused {
			return "", 0, ErrSessionNotPaused
		}
	}
	switch action {
	case PauseSession:
		return sessionPaused, s.CurrentPosition, nil
	case ResumeSession:
		return sessionInProgress, s.CurrentPosition, nil
	case AdvanceSession:
		if s.CurrentPosition >= s.StepCount {
			return "", 0, ErrAtLastExercise
		}
		return sessionInProgress, s.CurrentPosition + 1, nil
	case CompleteSession:
		if s.CurrentPosition != s.StepCount {
			return "", 0, ErrNotAtLastExercise
		}
		return sessionCompleted, s.StepCount + 1, nil
	case AbandonSession:
		return sessionAbandoned, s.CurrentPosition, nil
	}
	return "", 0, errUnknownSessionEvent
}

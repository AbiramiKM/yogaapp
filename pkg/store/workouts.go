package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

var (
	ErrProfileRequired           = errors.New("onboarding profile required")
	ErrAdultsOnly                = errors.New("workouts are for adults only")
	ErrAdultConfirmationRequired = errors.New("adult confirmation required")
	ErrEligibilityUnavailable    = errors.New("eligibility could not be checked")
	ErrWorkoutNotFound           = errors.New("workout not found")
)

const (
	contentAvailable   = "available"
	contentUnavailable = "unavailable"
	contentWithdrawn   = "withdrawn"
)

// WorkoutSummary is the published version of a workout.
type WorkoutSummary struct {
	ID               string `json:"id"`
	WorkoutVersionID string `json:"workoutVersionId"`
	Slug             string `json:"slug"`
	Title            string `json:"title"`
	Description      string `json:"description"`
	Category         string `json:"category"`
	Level            string `json:"level"`
	PlannedMinutes   int    `json:"plannedMinutes"`
	StepCount        int    `json:"stepCount"`
	// CanStart is false while any exercise or its video is withdrawn.
	CanStart bool `json:"canStart"`
}

type WorkoutDetails struct {
	WorkoutSummary
	Exercises []WorkoutExercise `json:"exercises"`
}

// WorkoutExercise carries only its position, IDs, name and status once the
// exercise is withdrawn; every other field is then null.
type WorkoutExercise struct {
	Position           int           `json:"position"`
	ExerciseVersionID  string        `json:"exerciseVersionId"`
	Name               string        `json:"name"`
	Status             string        `json:"status"`
	Purpose            *string       `json:"purpose"`
	Instructions       []string      `json:"instructions"`
	BreathingGuidance  *string       `json:"breathingGuidance"`
	CommonMistakes     *string       `json:"commonMistakes"`
	EasierModification *string       `json:"easierModification"`
	SafetyNote         *string       `json:"safetyNote"`
	Equipment          []string      `json:"equipment"`
	DurationSeconds    *int          `json:"durationSeconds"`
	Repetitions        *int          `json:"repetitions"`
	Sets               *int          `json:"sets"`
	RestSeconds        *int          `json:"restSeconds"`
	Video              *WorkoutVideo `json:"video"`
}

// WorkoutVideo never carries the stored media:// reference. URL stays null
// until a media provider is chosen, so a usable video is "unavailable" for now.
type WorkoutVideo struct {
	Status     string  `json:"status"`
	URL        *string `json:"url"`
	MimeType   *string `json:"mimeType"`
	DurationMS *int    `json:"durationMs"`
	SourceType *string `json:"sourceType"`
}

// Both queries share these columns, so neither can reach an unpublished version.
const publishedWorkoutsSQL = `SELECT w.id::text, v.id::text, w.slug, v.title, v.description, v.category, v.level,
	v.planned_minutes, v.step_count, NOT EXISTS (
		SELECT 1 FROM workout_version_exercises e
		JOIN exercise_versions x ON x.id = e.exercise_version_id
		WHERE e.workout_version_id = v.id
			AND (x.video_withdrawn_at IS NOT NULL OR x.exercise_withdrawn_at IS NOT NULL)
	)
	FROM workouts w JOIN workout_versions v ON v.workout_id = w.id AND v.status = 'published'`

func scanWorkoutSummary(row pgx.Row, workout *WorkoutSummary) error {
	return row.Scan(&workout.ID, &workout.WorkoutVersionID, &workout.Slug, &workout.Title, &workout.Description,
		&workout.Category, &workout.Level, &workout.PlannedMinutes, &workout.StepCount, &workout.CanStart)
}

// ListWorkouts returns published workouts. An empty category means all.
func ListWorkouts(ctx context.Context, userID, category string) ([]WorkoutSummary, error) {
	workouts := []WorkoutSummary{}
	err := readWorkoutContent(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, publishedWorkoutsSQL+`
			WHERE $1 = '' OR v.category = $1
			ORDER BY lower(v.title), w.id`, category)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var workout WorkoutSummary
			if err := scanWorkoutSummary(rows, &workout); err != nil {
				return err
			}
			workouts = append(workouts, workout)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return workouts, nil
}

// GetWorkout returns the published version of a workout and its exercises.
func GetWorkout(ctx context.Context, userID, workoutID string) (*WorkoutDetails, error) {
	workout := WorkoutDetails{Exercises: []WorkoutExercise{}}
	err := readWorkoutContent(ctx, userID, func(tx pgx.Tx) error {
		err := scanWorkoutSummary(tx.QueryRow(ctx, publishedWorkoutsSQL+` WHERE w.id = $1::uuid`, workoutID), &workout.WorkoutSummary)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWorkoutNotFound
		}
		if err != nil {
			return err
		}
		workout.Exercises, err = readExercises(ctx, tx, workout.WorkoutVersionID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &workout, nil
}

// readExercises returns a workout version's exercises in position order, with
// withdrawals applied. The caller must hold the content lock.
func readExercises(ctx context.Context, tx pgx.Tx, workoutVersionID string) ([]WorkoutExercise, error) {
	exercises := []WorkoutExercise{}
	rows, err := tx.Query(ctx, `SELECT e.position, x.id::text, x.name, x.purpose, x.instructions, x.breathing_guidance,
			x.common_mistakes, x.easier_modification, x.safety_note, x.equipment,
			e.duration_seconds, e.repetitions, e.sets, e.rest_seconds,
			x.video_mime_type, x.video_duration_ms, x.video_source_type,
			x.video_withdrawn_at IS NOT NULL, x.exercise_withdrawn_at IS NOT NULL
		FROM workout_version_exercises e
		JOIN exercise_versions x ON x.id = e.exercise_version_id
		WHERE e.workout_version_id = $1::uuid
		ORDER BY e.position`, workoutVersionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var video WorkoutVideo
		var videoWithdrawn, exerciseWithdrawn bool
		exercise := WorkoutExercise{Video: &video}
		if err := rows.Scan(&exercise.Position, &exercise.ExerciseVersionID, &exercise.Name, &exercise.Purpose,
			&exercise.Instructions, &exercise.BreathingGuidance, &exercise.CommonMistakes, &exercise.EasierModification,
			&exercise.SafetyNote, &exercise.Equipment, &exercise.DurationSeconds, &exercise.Repetitions, &exercise.Sets,
			&exercise.RestSeconds, &video.MimeType, &video.DurationMS, &video.SourceType,
			&videoWithdrawn, &exerciseWithdrawn); err != nil {
			return nil, err
		}
		exercises = append(exercises, applyWithdrawals(exercise, videoWithdrawn, exerciseWithdrawn))
	}
	return exercises, rows.Err()
}

// applyWithdrawals is the only place that decides what a withdrawal hides.
func applyWithdrawals(exercise WorkoutExercise, videoWithdrawn, exerciseWithdrawn bool) WorkoutExercise {
	if exerciseWithdrawn {
		// Built from scratch so that fields added later stay hidden by default.
		return WorkoutExercise{
			Position: exercise.Position, ExerciseVersionID: exercise.ExerciseVersionID,
			Name: exercise.Name, Status: contentWithdrawn,
		}
	}
	exercise.Status = contentAvailable
	if videoWithdrawn {
		exercise.Video = &WorkoutVideo{Status: contentWithdrawn}
	} else {
		exercise.Video.Status = contentUnavailable
	}
	return exercise
}

// readWorkoutContent checks that the user may see workouts, then runs read
// under the shared content lock. Results may only be used when it returns nil:
// if the commit fails, the lock may have been lost while reading.
func readWorkoutContent(ctx context.Context, userID string, read func(pgx.Tx) error) error {
	db, err := Pool(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrEligibilityUnavailable, err)
	}
	// The lock requires READ COMMITTED: later statements must see any
	// withdrawal that committed while this transaction waited. It starts
	// writable only because the profile row lock needs that.
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadWrite})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrEligibilityUnavailable, err)
	}
	defer tx.Rollback(ctx)
	if err := checkWorkoutAccess(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT lock_workout_content(false)`); err != nil {
		return err
	}
	if err := holdWorkoutAccess(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); err != nil {
		return err
	}
	if err := read(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// checkWorkoutAccess turns ineligible users away before they wait for any
// lock. It does not protect content: holdWorkoutAccess does.
func checkWorkoutAccess(ctx context.Context, tx pgx.Tx, userID string) error {
	return queryWorkoutAccess(ctx, tx, userID, ``)
}

// holdWorkoutAccess checks eligibility again and keeps the profile row from
// changing until the transaction ends. Call it after the last lock the request
// may wait for and before reading content.
func holdWorkoutAccess(ctx context.Context, tx pgx.Tx, userID string) error {
	return queryWorkoutAccess(ctx, tx, userID, ` FOR SHARE`)
}

func queryWorkoutAccess(ctx context.Context, tx pgx.Tx, userID, rowLock string) error {
	var ageGroup string
	var confirmed bool
	err := tx.QueryRow(ctx, `SELECT age_group, adult_confirmed_at IS NOT NULL
		FROM onboarding_profiles WHERE user_id = $1::uuid`+rowLock, userID).Scan(&ageGroup, &confirmed)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrProfileRequired
	case err != nil:
		return fmt.Errorf("%w: %w", ErrEligibilityUnavailable, err)
	case ageGroup != "adult":
		return ErrAdultsOnly
	case !confirmed:
		return ErrAdultConfirmationRequired
	}
	return nil
}

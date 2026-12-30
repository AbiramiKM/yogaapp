package store

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrNotFound = errors.New("onboarding profile not found")

type OnboardingProfile struct {
	AgeGroup           string   `json:"ageGroup"`
	AgeRange           *string  `json:"ageRange"`
	HeightCM           *float64 `json:"heightCm"`
	WeightKG           *float64 `json:"weightKg"`
	BMI                *float64 `json:"bmi"`
	PrimaryGoal        string   `json:"primaryGoal"`
	AdditionalGoals    []string `json:"additionalGoals"`
	Experience         string   `json:"experience"`
	Preference         string   `json:"preference"`
	WorkoutDuration    string   `json:"workoutDuration"`
	WeeklyAvailability *string  `json:"weeklyAvailability"`
	Equipment          []string `json:"equipment"`
}

func SaveOnboarding(ctx context.Context, userID string, profile OnboardingProfile) (OnboardingProfile, error) {
	db, err := Pool(ctx)
	if err != nil {
		return OnboardingProfile{}, err
	}
	if profile.HeightCM != nil && profile.WeightKG != nil {
		heightM := *profile.HeightCM / 100
		bmi := math.Round((*profile.WeightKG/(heightM*heightM))*10) / 10
		profile.BMI = &bmi
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return OnboardingProfile{}, err
	}
	defer tx.Rollback(ctx)
	// A minor's profile must not keep an earlier adult confirmation. Replacing
	// the row clears it, and also works before migration 002 adds that column.
	if profile.AgeGroup == "minor" {
		if _, err := tx.Exec(ctx, `DELETE FROM onboarding_profiles WHERE user_id = $1::uuid`, userID); err != nil {
			return OnboardingProfile{}, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO onboarding_profiles (
		user_id, age_group, age_range, height_cm, weight_kg, bmi, primary_goal,
		additional_goals, experience, preference, workout_duration, weekly_availability, equipment
	) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	ON CONFLICT (user_id) DO UPDATE SET
		age_group = EXCLUDED.age_group, age_range = EXCLUDED.age_range,
		height_cm = EXCLUDED.height_cm, weight_kg = EXCLUDED.weight_kg, bmi = EXCLUDED.bmi,
		primary_goal = EXCLUDED.primary_goal, additional_goals = EXCLUDED.additional_goals,
		experience = EXCLUDED.experience, preference = EXCLUDED.preference,
		workout_duration = EXCLUDED.workout_duration,
		weekly_availability = EXCLUDED.weekly_availability, equipment = EXCLUDED.equipment,
		updated_at = now()`,
		userID, profile.AgeGroup, profile.AgeRange, profile.HeightCM, profile.WeightKG, profile.BMI,
		profile.PrimaryGoal, profile.AdditionalGoals, profile.Experience, profile.Preference,
		profile.WorkoutDuration, profile.WeeklyAvailability, profile.Equipment,
	)
	if err != nil {
		return OnboardingProfile{}, err
	}
	return profile, tx.Commit(ctx)
}

// ConfirmAdult records the user's own statement that they are 18 or older. It
// is not age verification. Repeating it keeps the first time.
func ConfirmAdult(ctx context.Context, userID string) (time.Time, error) {
	db, err := Pool(ctx)
	if err != nil {
		return time.Time{}, err
	}
	var confirmedAt time.Time
	err = db.QueryRow(ctx, `UPDATE onboarding_profiles SET adult_confirmed_at = coalesce(adult_confirmed_at, now())
		WHERE user_id = $1::uuid AND age_group = 'adult' RETURNING adult_confirmed_at`, userID).Scan(&confirmedAt)
	if !errors.Is(err, pgx.ErrNoRows) {
		return confirmedAt.UTC(), err
	}
	var hasProfile bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM onboarding_profiles WHERE user_id = $1::uuid)`, userID).Scan(&hasProfile); err != nil {
		return time.Time{}, err
	}
	if !hasProfile {
		return time.Time{}, ErrProfileRequired
	}
	return time.Time{}, ErrAdultsOnly
}

func GetOnboarding(ctx context.Context, userID string) (OnboardingProfile, error) {
	db, err := Pool(ctx)
	if err != nil {
		return OnboardingProfile{}, err
	}
	var profile OnboardingProfile
	err = db.QueryRow(ctx, `SELECT age_group, age_range, height_cm, weight_kg, bmi, primary_goal,
		additional_goals, experience, preference, workout_duration, weekly_availability, equipment
		FROM onboarding_profiles WHERE user_id = $1::uuid`, userID).Scan(
		&profile.AgeGroup, &profile.AgeRange, &profile.HeightCM, &profile.WeightKG, &profile.BMI,
		&profile.PrimaryGoal, &profile.AdditionalGoals, &profile.Experience, &profile.Preference,
		&profile.WorkoutDuration, &profile.WeeklyAvailability, &profile.Equipment,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return OnboardingProfile{}, ErrNotFound
	}
	return profile, err
}

package store

import (
	"context"
	"errors"
	"math"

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
	_, err = db.Exec(ctx, `INSERT INTO onboarding_profiles (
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
	return profile, err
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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

type onboardingRequest struct {
	AgeGroup           string   `json:"ageGroup"`
	AgeRange           *string  `json:"ageRange"`
	HeightCM           *float64 `json:"heightCm"`
	WeightKG           *float64 `json:"weightKg"`
	PrimaryGoal        string   `json:"primaryGoal"`
	AdditionalGoals    []string `json:"additionalGoals"`
	Experience         string   `json:"experience"`
	Preference         string   `json:"preference"`
	WorkoutDuration    string   `json:"workoutDuration"`
	WeeklyAvailability *string  `json:"weeklyAvailability"`
	Equipment          []string `json:"equipment"`
}

func Onboarding(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ReadSession(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		profile, err := store.GetOnboarding(ctx, user.ID)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"profile": nil})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load onboarding"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profile": profile})
	case http.MethodPut:
		if !auth.SameOrigin(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "request from another origin", "code": "cross_origin_request"})
			return
		}
		if !auth.JSONBody(r) {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "send application/json", "code": "unsupported_media_type"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var input onboardingRequest
		if err := decoder.Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid onboarding data"})
			return
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request must contain one JSON object"})
			return
		}
		if message := validateOnboarding(input); message != "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": message})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		profile, err := store.SaveOnboarding(ctx, user.ID, store.OnboardingProfile{
			AgeGroup: input.AgeGroup, AgeRange: input.AgeRange, HeightCM: input.HeightCM, WeightKG: input.WeightKG,
			PrimaryGoal: input.PrimaryGoal, AdditionalGoals: input.AdditionalGoals, Experience: input.Experience,
			Preference: input.Preference, WorkoutDuration: input.WorkoutDuration,
			WeeklyAvailability: input.WeeklyAvailability, Equipment: input.Equipment,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save onboarding"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profile": profile})
	default:
		w.Header().Set("Allow", "GET, PUT")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

var (
	goalIDs      = map[string]bool{"weight_management": true, "build_strength": true, "flexibility_mobility": true, "balance_coordination": true, "general_fitness": true, "relaxation_stress_management": true}
	equipmentIDs = map[string]bool{"no_equipment": true, "chair_or_wall": true, "resistance_band": true, "light_weights": true}
)

func validateOnboarding(input onboardingRequest) string {
	if input.AgeGroup != "minor" && input.AgeGroup != "adult" {
		return "choose a valid age group"
	}
	if input.AgeGroup == "adult" {
		if input.AgeRange == nil || !oneOf(*input.AgeRange, "18–24", "25–34", "35–44", "45–54", "55–64", "65+") {
			return "choose a valid age range"
		}
		if input.HeightCM == nil || !between(*input.HeightCM, 80, 250) || input.WeightKG == nil || !between(*input.WeightKG, 20, 300) {
			return "enter valid height and weight"
		}
	} else if input.AgeRange != nil || input.HeightCM != nil || input.WeightKG != nil {
		return "minor profiles must not include age range or body measurements"
	}
	if !goalIDs[input.PrimaryGoal] || !oneOf(input.Experience, "beginner", "some_experience", "advanced") || !oneOf(input.Preference, "yoga", "strength", "both", "not_sure") || !oneOf(input.WorkoutDuration, "10", "15", "20", "30") {
		return "select a valid goal, experience, preference, and workout duration"
	}
	if input.WeeklyAvailability != nil && !oneOf(*input.WeeklyAvailability, "1_2_days", "3_4_days", "5_6_days", "every_day") {
		return "choose a valid weekly availability"
	}
	if len(input.Equipment) == 0 || len(input.Equipment) > len(equipmentIDs) || hasDuplicates(input.Equipment) {
		return "choose valid equipment options"
	}
	for _, value := range input.Equipment {
		if !equipmentIDs[value] {
			return "choose valid equipment options"
		}
	}
	if contains(input.Equipment, "no_equipment") && len(input.Equipment) != 1 {
		return "no equipment cannot be combined with other equipment"
	}
	if len(input.AdditionalGoals) > len(goalIDs) || hasDuplicates(input.AdditionalGoals) {
		return "choose valid additional goals"
	}
	for _, value := range input.AdditionalGoals {
		if !goalIDs[value] || value == input.PrimaryGoal {
			return "additional goals must be valid and distinct from the primary goal"
		}
	}
	return ""
}

func between(value, min, max float64) bool { return value >= min && value <= max }
func oneOf(value string, options ...string) bool {
	for _, option := range options {
		if value == option {
			return true
		}
	}
	return false
}
func hasDuplicates(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}
func contains(values []string, target string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == target {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

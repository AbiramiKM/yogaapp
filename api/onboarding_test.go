package handler

import "testing"

func validAdultOnboarding() onboardingRequest {
	ageRange := "25–34"
	availability := "3_4_days"
	height, weight := 170.0, 65.0
	return onboardingRequest{
		AgeGroup: "adult", AgeRange: &ageRange, HeightCM: &height, WeightKG: &weight,
		PrimaryGoal: "general_fitness", AdditionalGoals: []string{"build_strength"},
		Experience: "beginner", Preference: "both", WorkoutDuration: "20",
		WeeklyAvailability: &availability, Equipment: []string{"resistance_band"},
	}
}

func TestValidateOnboarding(t *testing.T) {
	tests := []struct {
		name      string
		edit      func(*onboardingRequest)
		wantValid bool
	}{
		{name: "valid adult profile", wantValid: true},
		{name: "valid minor without measurements", wantValid: true, edit: func(p *onboardingRequest) {
			p.AgeGroup, p.AgeRange, p.HeightCM, p.WeightKG = "minor", nil, nil, nil
		}},
		{name: "reject adult without age range", edit: func(p *onboardingRequest) { p.AgeRange = nil }},
		{name: "reject measurement outside bounds", edit: func(p *onboardingRequest) { h := 251.0; p.HeightCM = &h }},
		{name: "reject primary goal repeated as additional", edit: func(p *onboardingRequest) { p.AdditionalGoals = []string{"general_fitness"} }},
		{name: "reject no equipment combined with tools", edit: func(p *onboardingRequest) { p.Equipment = []string{"no_equipment", "light_weights"} }},
		{name: "reject duplicate equipment", edit: func(p *onboardingRequest) { p.Equipment = []string{"chair_or_wall", "chair_or_wall"} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			profile := validAdultOnboarding()
			if test.edit != nil {
				test.edit(&profile)
			}
			gotValid := validateOnboarding(profile) == ""
			if gotValid != test.wantValid {
				t.Fatalf("valid = %v, want %v", gotValid, test.wantValid)
			}
		})
	}
}

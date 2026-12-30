package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abiramikk/yogaapp/api/onboarding"
	"github.com/abiramikk/yogaapp/pkg/auth"
)

// These tests cover saving a profile, confirming and reading workouts together.

const (
	minorProfile = `{"ageGroup":"minor","ageRange":null,"heightCm":null,"weightKg":null,"primaryGoal":"flexibility_mobility",
		"additionalGoals":["build_strength"],"experience":"beginner","preference":"both","workoutDuration":"10","weeklyAvailability":null,"equipment":["no_equipment"]}`
	adultProfile = `{"ageGroup":"adult","ageRange":"35–44","heightCm":180,"weightKg":81,"primaryGoal":"general_fitness",
		"additionalGoals":[],"experience":"advanced","preference":"strength","workoutDuration":"30","weeklyAvailability":"3_4_days","equipment":["light_weights"]}`
	confirmBody = `{"confirmed":true}`
)

type result struct {
	status      int
	body        string
	header      http.Header
	Code        string    `json:"code"`
	ConfirmedAt time.Time `json:"adultConfirmedAt"`
}

func (d *workoutDB) send(handler http.HandlerFunc, method, user, body string) result {
	d.Helper()
	request := httptest.NewRequest(method, "/", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	if user != "" {
		session, err := auth.CreateSession(auth.User{ID: user, Email: "user@example.test"})
		if err != nil {
			d.Error(err)
		}
		request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	}
	recorder := httptest.NewRecorder()
	handler(recorder, request)
	response := result{status: recorder.Code, body: recorder.Body.String(), header: recorder.Header()}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		d.Errorf("invalid JSON %q: %v", response.body, err)
	}
	return response
}

func (d *workoutDB) confirm(user string) result {
	d.Helper()
	return d.send(onboarding.AdultConfirmation, http.MethodPost, user, confirmBody)
}

func (d *workoutDB) save(user, profile string) {
	d.Helper()
	if response := d.send(Onboarding, http.MethodPut, user, profile); response.status != 200 {
		d.Errorf("save profile: %d %s", response.status, response.body)
	}
}

// stored returns the age group and confirmation, such as "adult confirmed".
func (d *workoutDB) stored(user string) string {
	d.Helper()
	return d.id(`SELECT age_group || CASE WHEN adult_confirmed_at IS NULL THEN ' unconfirmed' ELSE ' confirmed' END
		FROM onboarding_profiles WHERE user_id = $1`, user)
}

func (d *workoutDB) wantStored(user, want string) {
	d.Helper()
	if got := d.stored(user); got != want {
		d.Errorf("stored profile is %q, want %q", got, want)
	}
}

func TestAdultConfirmation(t *testing.T) {
	d := newWorkoutDB(t)
	user, other := d.adult(false), d.adult(false)
	d.wantError(d.get(user, "/api/workouts"), 403, "adult_confirmation_required")

	before := time.Now().Add(-time.Minute)
	first := d.confirm(user)
	if first.status != 200 || first.ConfirmedAt.Before(before) || first.ConfirmedAt.After(time.Now().Add(time.Minute)) || !strings.Contains(first.body, `Z"`) {
		t.Fatalf("got %d %s", first.status, first.body)
	}
	if first.header.Get("Cache-Control") != "no-store" {
		t.Error("response can be cached")
	}
	if response := d.get(user, "/api/workouts"); response.status != 200 {
		t.Errorf("workouts after confirming: %d %s", response.status, response.body)
	}
	if again := d.confirm(user); again.body != first.body {
		t.Errorf("repeating changed the time: %s then %s", first.body, again.body)
	}
	d.wantStored(other, "adult unconfirmed")
}

func TestAdultConfirmationIsRefused(t *testing.T) {
	d := newWorkoutDB(t)
	adult, minor := d.adult(false), d.minor()
	for _, test := range []struct {
		name, method, user, body, code string
		status                         int
	}{
		{"signed out", "POST", "", confirmBody, "authentication_required", 401},
		{"no profile", "POST", d.user(), confirmBody, "profile_required", 403},
		{"minor", "POST", minor, confirmBody, "adults_only", 403},
		{"not confirmed", "POST", adult, `{"confirmed":false}`, "confirmation_required", 422},
		{"missing field", "POST", adult, `{}`, "confirmation_required", 422},
		{"empty body", "POST", adult, ``, "invalid_request", 400},
		{"null", "POST", adult, `null`, "invalid_request", 400},
		{"text instead of true", "POST", adult, `{"confirmed":"true"}`, "invalid_request", 400},
		{"client sends a user", "POST", minor, `{"confirmed":true,"userId":"` + adult + `"}`, "invalid_request", 400},
		{"client sends a time", "POST", adult, `{"confirmed":true,"adultConfirmedAt":"2020-01-01T00:00:00Z"}`, "invalid_request", 400},
		{"two objects", "POST", adult, confirmBody + confirmBody, "invalid_request", 400},
		{"too large", "POST", adult, confirmBody + strings.Repeat(" ", 2000), "invalid_request", 400},
		{"wrong method", "GET", adult, ``, "method_not_allowed", 405},
		{"unusable user ID", "POST", "not-a-uuid", confirmBody, "confirmation_unavailable", 503},
	} {
		if got := d.send(onboarding.AdultConfirmation, test.method, test.user, test.body); got.status != test.status || got.Code != test.code {
			t.Errorf("%s: got %d %s, want %d %s", test.name, got.status, got.body, test.status, test.code)
		}
	}
	d.wantStored(adult, "adult unconfirmed")
	d.wantStored(minor, "minor unconfirmed")
}

func TestProfileChangesAndConfirmation(t *testing.T) {
	d := newWorkoutDB(t)
	user, other := d.user(), d.adult(true)
	d.save(user, adultProfile)
	d.wantStored(user, "adult unconfirmed")
	first := d.confirm(user)

	d.save(user, strings.Replace(adultProfile, `"30"`, `"15"`, 1))
	if again := d.confirm(user); again.body != first.body {
		t.Errorf("editing an adult profile changed the confirmation: %s then %s", first.body, again.body)
	}

	// The reported bug: this used to fail with a 500.
	d.save(user, minorProfile)
	d.wantStored(user, "minor unconfirmed")
	saved := d.send(Onboarding, http.MethodGet, user, "")
	if want := `{"profile":{"ageGroup":"minor","ageRange":null,"heightCm":null,"weightKg":null,"bmi":null,"primaryGoal":"flexibility_mobility",` +
		`"additionalGoals":["build_strength"],"experience":"beginner","preference":"both","workoutDuration":"10","weeklyAvailability":null,"equipment":["no_equipment"]}}`; strings.TrimSpace(saved.body) != want {
		t.Errorf("got  %s\nwant %s", saved.body, want)
	}
	d.wantError(d.get(user, "/api/workouts"), 403, "adults_only")
	d.save(user, minorProfile)

	// Becoming an adult again needs a new confirmation.
	d.save(user, adultProfile)
	d.wantError(d.get(user, "/api/workouts"), 403, "adult_confirmation_required")
	if again := d.confirm(user); again.status != 200 || !again.ConfirmedAt.After(first.ConfirmedAt) {
		t.Errorf("confirming again: %d %s", again.status, again.body)
	}
	d.wantStored(other, "adult confirmed")
}

// A failed save must keep the previous profile, although minors replace the row.
func TestFailedMinorSaveKeepsProfile(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	d.exec(`ALTER TABLE onboarding_profiles ADD CONSTRAINT no_minors CHECK (age_group = 'adult')`)
	defer d.exec(`ALTER TABLE onboarding_profiles DROP CONSTRAINT no_minors`)
	if response := d.send(Onboarding, http.MethodPut, user, minorProfile); response.status != 500 {
		t.Errorf("got %d %s", response.status, response.body)
	}
	d.wantStored(user, "adult confirmed")
}

func TestConfirmingWhileBecomingMinor(t *testing.T) {
	d := newWorkoutDB(t)
	for range 25 {
		user := d.adult(false)
		var confirmation result
		var wait sync.WaitGroup
		wait.Add(2)
		go func() { defer wait.Done(); confirmation = d.confirm(user) }()
		go func() { defer wait.Done(); d.save(user, minorProfile) }()
		wait.Wait()
		if confirmation.status != 200 && confirmation.Code != "adults_only" {
			t.Errorf("confirmation: %d %s", confirmation.status, confirmation.body)
		}
		d.wantStored(user, "minor unconfirmed")
	}
}

// Onboarding must keep working on databases that only have migration 001.
func TestOnboardingWithoutMigration002(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.user()
	d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN adult_confirmed_at TO hidden`)
	defer d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN hidden TO adult_confirmed_at`)
	for _, profile := range []string{adultProfile, minorProfile, minorProfile, adultProfile} {
		d.save(user, profile)
	}
	if got := d.confirm(user); got.status != 503 || got.Code != "confirmation_unavailable" {
		t.Errorf("confirmation: %d %s", got.status, got.body)
	}
}

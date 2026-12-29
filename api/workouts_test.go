package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abiramikk/yogaapp/internal/testdb"
	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

const unknownID = "00000000-0000-4000-8000-000000000000"

// workoutDB is an empty catalog. Tests share one database, so they run in turn.
type workoutDB struct {
	*testing.T
	conn  *pgx.Conn
	count int
}

func newWorkoutDB(t *testing.T) *workoutDB {
	t.Helper()
	t.Setenv("AUTH_SESSION_SECRET", "test-secret")
	d := &workoutDB{T: t, conn: testdb.Connect(t)}
	d.exec(`TRUNCATE app_users, workouts, exercises CASCADE`)
	return d
}

func (d *workoutDB) exec(sql string, args ...any) {
	d.Helper()
	if _, err := d.conn.Exec(context.Background(), sql, args...); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
}

func (d *workoutDB) id(sql string, args ...any) string {
	d.Helper()
	var id string
	if err := d.conn.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
	return id
}

func (d *workoutDB) next() int { d.count++; return d.count }

func (d *workoutDB) user() string {
	d.Helper()
	return d.id(`INSERT INTO app_users (email) VALUES ($1) RETURNING id::text`, fmt.Sprintf("user%d@example.test", d.next()))
}

func (d *workoutDB) minor() string {
	d.Helper()
	user := d.user()
	d.exec(`INSERT INTO onboarding_profiles (user_id, age_group, primary_goal, experience, preference, workout_duration, equipment)
		VALUES ($1, 'minor', 'general_fitness', 'beginner', 'both', '20', '{no_equipment}')`, user)
	return user
}

func (d *workoutDB) adult(confirmed bool) string {
	d.Helper()
	user := d.user()
	d.exec(`INSERT INTO onboarding_profiles (user_id, age_group, age_range, height_cm, weight_kg, bmi, primary_goal,
			experience, preference, workout_duration, equipment, adult_confirmed_at)
		VALUES ($1, 'adult', '25–34', 170, 65, 22.5, 'general_fitness', 'beginner', 'yoga', '20', '{no_equipment}',
			CASE WHEN $2 THEN now() END)`, user, confirmed)
	return user
}

type testExercise struct{ exercise, version string }

// exercise publishes an exercise whose every hidden field contains its name.
func (d *workoutDB) exercise(name string) testExercise {
	d.Helper()
	exercise := d.id(`INSERT INTO exercises (slug) VALUES ($1) RETURNING id::text`, fmt.Sprintf("exercise-%d", d.next()))
	version := d.id(`INSERT INTO exercise_versions (exercise_id, version, name, purpose, instructions, breathing_guidance,
			common_mistakes, easier_modification, safety_note, equipment, video_uri, video_source_type, video_rights_reference,
			video_mime_type, video_duration_ms, video_checksum)
		VALUES ($1, 1, $2, $2 || ' purpose', ARRAY[$2 || ' step 1', $2 || ' step 2'], $2 || ' breathing', $2 || ' mistakes',
			$2 || ' easier', $2 || ' safety', '{chair_or_wall}', 'media://exercises/' || $2 || '/v1/demo', 'ai_generated',
			$2 || ' rights', 'video/mp4', 12000, repeat('0', 64)) RETURNING id::text`, exercise, name)
	d.exec(`UPDATE exercise_versions v SET instructions_reviewed_by = 'rev_k7m2', instructions_reviewed_at = clock_timestamp(),
		instructions_review_fingerprint = exercise_version_instructions_fingerprint(v) WHERE id = $1`, version)
	d.exec(`UPDATE exercise_versions v SET video_reviewed_by = 'rev_k7m2', video_reviewed_at = clock_timestamp(),
		video_review_fingerprint = exercise_version_video_fingerprint(v) WHERE id = $1`, version)
	d.exec(`UPDATE exercise_versions SET status = 'published', published_at = clock_timestamp() WHERE id = $1`, version)
	return testExercise{exercise, version}
}

func (d *workoutDB) workout() string {
	d.Helper()
	return d.id(`INSERT INTO workouts (slug) VALUES ($1) RETURNING id::text`, fmt.Sprintf("workout-%d", d.next()))
}

// version adds a draft whose exercises are stored in reverse, so that reading
// them in position order cannot succeed by accident.
func (d *workoutDB) version(workout string, number int, title, category string, exercises ...testExercise) string {
	d.Helper()
	id := d.id(`INSERT INTO workout_versions (workout_id, version, title, description, category, level, planned_minutes, step_count)
		VALUES ($1, $2, $3, 'About ' || $3, $4, 'beginner', 20, $5) RETURNING id::text`, workout, number, title, category, len(exercises))
	for i := len(exercises); i >= 1; i-- {
		d.exec(`INSERT INTO workout_version_exercises (workout_version_id, position, exercise_version_id, duration_seconds, repetitions, sets, rest_seconds)
			VALUES ($1, $2, $3, CASE WHEN $2 % 2 = 1 THEN 40 END, CASE WHEN $2 % 2 = 0 THEN 10 END, 2, 15)`, id, i, exercises[i-1].version)
	}
	return id
}

func (d *workoutDB) publish(version string) {
	d.Helper()
	d.exec(`UPDATE workout_versions SET status = 'published', published_at = clock_timestamp() WHERE id = $1`, version)
}

func (d *workoutDB) retire(version string) {
	d.Helper()
	d.exec(`UPDATE workout_versions SET status = 'retired', retired_at = clock_timestamp() WHERE id = $1`, version)
}

func (d *workoutDB) published(title, category string, exercises ...testExercise) (workout, version string) {
	d.Helper()
	workout = d.workout()
	version = d.version(workout, 1, title, category, exercises...)
	d.publish(version)
	return workout, version
}

const (
	withdrawVideoSQL    = `SELECT withdraw_video($1, 'rights')`
	withdrawExerciseSQL = `SELECT withdraw_exercise($1, 'unsafe')`
)

type workoutResponse struct {
	status int
	header http.Header
	body   string
	Error  string                 `json:"error"`
	Code   string                 `json:"code"`
	List   []store.WorkoutSummary `json:"workouts"`
	Detail store.WorkoutDetails   `json:"workout"`
}

// get calls the handler as the user, or signed out when user is empty.
func (d *workoutDB) get(user, target string) workoutResponse {
	d.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	if user != "" {
		session, err := auth.CreateSession(auth.User{ID: user, Email: "user@example.test"})
		if err != nil {
			d.Fatal(err)
		}
		request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: session})
	}
	return d.serve(request)
}

func (d *workoutDB) serve(request *http.Request) workoutResponse {
	d.Helper()
	recorder := httptest.NewRecorder()
	Workouts(recorder, request)
	response := workoutResponse{status: recorder.Code, header: recorder.Header(), body: recorder.Body.String()}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		d.Fatalf("invalid JSON %q: %v", response.body, err)
	}
	if got := response.header.Get("Cache-Control"); got != "no-store" {
		d.Errorf("Cache-Control = %q", got)
	}
	return response
}

func (d *workoutDB) wantError(response workoutResponse, status int, code string) {
	d.Helper()
	if response.status != status || response.Code != code || response.Error == "" {
		d.Errorf("got %d %s, want %d %s", response.status, response.body, status, code)
	}
	if strings.Contains(response.body, "workoutVersionId") {
		d.Errorf("error contains workout data: %s", response.body)
	}
}

func (d *workoutDB) wantTitles(user, target string, want ...string) {
	d.Helper()
	response := d.get(user, target)
	titles := []string{}
	for _, workout := range response.List {
		titles = append(titles, workout.Title)
	}
	if response.status != http.StatusOK || !slices.Equal(titles, want) {
		d.Errorf("%s: got %d %v, want %v", target, response.status, titles, want)
	}
}

func TestWorkoutList(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	if response := d.get(user, "/api/workouts"); response.status != 200 || strings.TrimSpace(response.body) != `{"workouts":[]}` {
		t.Errorf("empty catalog: %d %s", response.status, response.body)
	}

	a, b := d.exercise("alpha"), d.exercise("beta")
	strength, strengthVersion := d.published("Strong", "strength", a, b)
	d.published("Calm", "yoga", a)
	d.version(d.workout(), 1, "Draft", "yoga", a)
	_, retired := d.published("Retired", "yoga", a)
	d.retire(retired)
	d.version(strength, 2, "Strong draft", "strength", a)

	d.wantTitles(user, "/api/workouts", "Calm", "Strong")
	d.wantTitles(user, "/api/workouts?category=yoga", "Calm")
	d.wantTitles(user, "/api/workouts?category=strength", "Strong")

	got := d.get(user, "/api/workouts?category=strength").List[0]
	want := store.WorkoutSummary{ID: strength, WorkoutVersionID: strengthVersion, Slug: got.Slug, Title: "Strong", Description: "About Strong",
		Category: "strength", Level: "beginner", PlannedMinutes: 20, StepCount: 2, CanStart: true}
	if got != want || got.Slug == "" {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	for _, query := range []string{"category=", "category=both", "category=Yoga", "category=yoga&category=strength", "category=yoga%27--"} {
		d.wantError(d.get(user, "/api/workouts?"+query), 400, "invalid_category")
	}
	d.wantError(d.get(user, "/api/workouts?category=%zz"), 400, "invalid_request")
}

func TestWorkoutDetails(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	a, b, c := d.exercise("alpha"), d.exercise("beta"), d.exercise("gamma")
	workout, version := d.published("Strong", "strength", c, a, b, a)

	response := d.get(user, "/api/workouts/"+workout)
	if response.status != 200 {
		t.Fatalf("%d %s", response.status, response.body)
	}
	detail := response.Detail
	if detail.ID != workout || detail.WorkoutVersionID != version || detail.StepCount != 4 || !detail.CanStart {
		t.Errorf("unexpected summary %+v", detail.WorkoutSummary)
	}
	names := []string{}
	for i, exercise := range detail.Exercises {
		names = append(names, exercise.Name)
		if exercise.Position != i+1 {
			t.Errorf("exercise %d has position %d", i+1, exercise.Position)
		}
	}
	if !slices.Equal(names, []string{"gamma", "alpha", "beta", "alpha"}) {
		t.Errorf("order %v", names)
	}

	encoded, _ := json.Marshal(detail.Exercises[1])
	want := `{"position":2,"exerciseVersionId":"` + a.version + `","name":"alpha","status":"available","purpose":"alpha purpose",` +
		`"instructions":["alpha step 1","alpha step 2"],"breathingGuidance":"alpha breathing","commonMistakes":"alpha mistakes",` +
		`"easierModification":"alpha easier","safetyNote":"alpha safety","equipment":["chair_or_wall"],"durationSeconds":null,` +
		`"repetitions":10,"sets":2,"restSeconds":15,"video":{"status":"unavailable","url":null,"mimeType":"video/mp4",` +
		`"durationMs":12000,"sourceType":"ai_generated"}}`
	if string(encoded) != want {
		t.Errorf("got  %s\nwant %s", encoded, want)
	}
	// Stored references and review records are internal.
	for _, secret := range []string{"media://", "rights", "rev_k7m2", "v1:", strings.Repeat("0", 64)} {
		if strings.Contains(response.body, secret) {
			t.Errorf("response exposes %q", secret)
		}
	}

	// The path vercel.json rewrites to, and an ID in upper case.
	for _, target := range []string{"/api/workouts?id=" + workout, "/api/workouts/" + workout + "?id=" + workout, "/api/workouts/" + strings.ToUpper(workout)} {
		if other := d.get(user, target); other.body != response.body {
			t.Errorf("%s: %d %s", target, other.status, other.body)
		}
	}
}

func TestWorkoutDetailsOnlyShowsPublishedVersion(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	a := d.exercise("alpha")
	workout := d.workout()
	first := d.version(workout, 1, "First", "yoga", a)
	d.wantError(d.get(user, "/api/workouts/"+workout), 404, "workout_not_found")

	d.publish(first)
	second := d.version(workout, 2, "Second", "yoga", a)
	if got := d.get(user, "/api/workouts/"+workout).Detail; got.Title != "First" {
		t.Errorf("with a newer draft: %+v", got)
	}
	d.retire(first)
	d.wantError(d.get(user, "/api/workouts/"+workout), 404, "workout_not_found")
	d.publish(second)
	if got := d.get(user, "/api/workouts/"+workout).Detail; got.Title != "Second" || got.WorkoutVersionID != second {
		t.Errorf("after republishing: %+v", got)
	}

	// Version IDs and IDs of other things are not workout IDs.
	for _, id := range []string{unknownID, first, second, a.exercise, a.version, user} {
		d.wantError(d.get(user, "/api/workouts/"+id), 404, "workout_not_found")
	}
	// The slug is display data: only the UUID identifies a workout.
	slug := d.get(user, "/api/workouts/"+workout).Detail.Slug
	for _, target := range []string{"/api/workouts/" + slug, "/api/workouts/" + workout + "/extra", "/api/workouts/" + workout + "%27%20OR%201=1",
		"/api/workouts/" + strings.ReplaceAll(workout, "-", ""), "/api/workouts?id="} {
		d.wantError(d.get(user, target), 400, "invalid_workout_id")
	}
}

func TestWorkoutAccess(t *testing.T) {
	d := newWorkoutDB(t)
	workout, _ := d.published("Calm", "yoga", d.exercise("alpha"))
	targets := []string{"/api/workouts", "/api/workouts?category=yoga", "/api/workouts/" + workout, "/api/workouts/" + unknownID}
	confirmed := d.adult(true)
	for _, test := range []struct {
		name, user, code string
		status           int
	}{
		{"signed out", "", "authentication_required", 401},
		{"no profile", d.user(), "profile_required", 403},
		{"deleted user", unknownID, "profile_required", 403},
		{"minor", d.minor(), "adults_only", 403},
		{"unconfirmed adult", d.adult(false), "adult_confirmation_required", 403},
		{"unusable user ID", "not-a-uuid", "eligibility_unavailable", 503},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := &workoutDB{T: t, conn: d.conn}
			for _, target := range targets {
				d.wantError(d.get(test.user, target), test.status, test.code)
				// Naming an eligible user in the request must change nothing.
				separator := "?"
				if strings.Contains(target, "?") {
					separator = "&"
				}
				d.wantError(d.get(test.user, target+separator+"userId="+confirmed+"&user_id="+confirmed), test.status, test.code)
			}
		})
	}
	for _, target := range targets[:3] {
		if response := d.get(confirmed, target); response.status != 200 {
			t.Errorf("confirmed adult: %s: %d %s", target, response.status, response.body)
		}
	}
	// Access follows the stored profile, not the moment of sign-in.
	d.exec(`UPDATE onboarding_profiles SET adult_confirmed_at = NULL WHERE user_id = $1`, confirmed)
	d.wantError(d.get(confirmed, "/api/workouts"), 403, "adult_confirmation_required")
}

func TestWorkoutSessionCookie(t *testing.T) {
	d := newWorkoutDB(t)
	forged, err := auth.CreateSession(auth.User{ID: d.minor(), Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	adult, err := auth.CreateSession(auth.User{ID: d.adult(true), Email: "user@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	// An adult's payload with another session's signature.
	mixed := strings.Split(adult, ".")[0] + "." + strings.Split(forged, ".")[1]
	for _, value := range []string{"", "x", mixed} {
		request := httptest.NewRequest(http.MethodGet, "/api/workouts", nil)
		request.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: value})
		d.wantError(d.serve(request), 401, "authentication_required")
	}
}

func TestWorkoutMethods(t *testing.T) {
	d := &workoutDB{T: t}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		response := d.serve(httptest.NewRequest(method, "/api/workouts", nil))
		d.wantError(response, 405, "method_not_allowed")
		if response.header.Get("Allow") != http.MethodGet {
			t.Errorf("Allow = %q", response.header.Get("Allow"))
		}
	}
}

func TestWorkoutWithdrawals(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	a, b, c := d.exercise("alpha"), d.exercise("beta"), d.exercise("gamma")
	workout, _ := d.published("Mixed", "yoga", a, b, c)
	d.published("Untouched", "yoga", a)

	d.exec(withdrawVideoSQL, b.version)
	response := d.get(user, "/api/workouts/"+workout)
	if response.Detail.CanStart || response.Detail.Exercises[0].Video.Status != "unavailable" {
		t.Errorf("unexpected details %s", response.body)
	}
	beta, _ := json.Marshal(response.Detail.Exercises[1])
	if want := `{"position":2,"exerciseVersionId":"` + b.version + `","name":"beta","status":"available","purpose":"beta purpose",` +
		`"instructions":["beta step 1","beta step 2"],"breathingGuidance":"beta breathing","commonMistakes":"beta mistakes",` +
		`"easierModification":"beta easier","safetyNote":"beta safety","equipment":["chair_or_wall"],"durationSeconds":null,` +
		`"repetitions":10,"sets":2,"restSeconds":15,"video":{"status":"withdrawn","url":null,"mimeType":null,"durationMs":null,"sourceType":null}}`; string(beta) != want {
		t.Errorf("video withdrawal\ngot  %s\nwant %s", beta, want)
	}

	// Beta now has both withdrawals; the exercise withdrawal must win.
	d.exec(withdrawExerciseSQL, b.exercise)
	d.exec(withdrawExerciseSQL, c.exercise)
	response = d.get(user, "/api/workouts/"+workout)
	for i, version := range map[int]string{1: b.version, 2: c.version} {
		name := []string{"alpha", "beta", "gamma"}[i]
		got, _ := json.Marshal(response.Detail.Exercises[i])
		want := fmt.Sprintf(`{"position":%d,"exerciseVersionId":"%s","name":"%s","status":"withdrawn","purpose":null,"instructions":null,`+
			`"breathingGuidance":null,"commonMistakes":null,"easierModification":null,"safetyNote":null,"equipment":null,`+
			`"durationSeconds":null,"repetitions":null,"sets":null,"restSeconds":null,"video":null}`, i+1, version, name)
		if string(got) != want {
			t.Errorf("exercise withdrawal\ngot  %s\nwant %s", got, want)
		}
		if strings.Contains(response.body, name+" ") {
			t.Errorf("response still contains %s guidance: %s", name, response.body)
		}
	}
	if strings.Contains(response.body, "unsafe") || response.Detail.Exercises[0].Status != "available" {
		t.Errorf("unexpected details %s", response.body)
	}

	for _, listed := range d.get(user, "/api/workouts").List {
		if listed.CanStart != (listed.Title == "Untouched") {
			t.Errorf("%s: canStart = %v", listed.Title, listed.CanStart)
		}
	}
}

// waiting starts a request and returns once it waits for the content lock.
func (d *workoutDB) waiting(user, target string) (<-chan workoutResponse, int32) {
	d.Helper()
	done := make(chan workoutResponse, 1)
	go func() { done <- d.get(user, target) }()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		var pid int32
		if err := d.conn.QueryRow(context.Background(), `SELECT coalesce(max(pid), 0) FROM pg_locks
			WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&pid); err != nil {
			d.Fatal(err)
		}
		if pid != 0 {
			return done, pid
		}
	}
	d.Fatal("request never waited for the content lock")
	return nil, 0
}

func TestWorkoutReadsWaitForWithdrawal(t *testing.T) {
	d := newWorkoutDB(t)
	user, a := d.adult(true), d.exercise("alpha")
	workout, _ := d.published("Calm", "yoga", a)
	target := "/api/workouts/" + workout
	begin := func(sql string, args ...any) pgx.Tx {
		tx, err := testdb.Connect(t).Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
		return tx
	}

	withdrawal := begin(withdrawExerciseSQL, a.exercise)
	done, _ := d.waiting(user, target)
	if err := withdrawal.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if response := <-done; response.status != 200 || response.Detail.Exercises[0].Status != "withdrawn" || strings.Contains(response.body, "alpha step") {
		t.Errorf("read after withdrawal: %d %s", response.status, response.body)
	}

	// A lost connection and a timeout both return an error without content.
	holder := begin(`SELECT lock_workout_content(true)`)
	done, pid := d.waiting(user, target)
	d.exec(`SELECT pg_terminate_backend($1)`, pid)
	d.wantError(<-done, 503, "workouts_unavailable")
	done, _ = d.waiting(user, "/api/workouts")
	d.wantError(<-done, 503, "workouts_unavailable")

	// Ineligible users are turned away without waiting for the lock.
	d.wantError(d.get(d.minor(), target), 403, "adults_only")
	if err := holder.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if response := d.get(user, target); response.status != 200 {
		t.Errorf("after recovery: %d %s", response.status, response.body)
	}
}

// Until migration 002 is applied, the endpoints must refuse rather than guess.
func TestWorkoutsWithoutConfirmationColumn(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN adult_confirmed_at TO hidden`)
	defer d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN hidden TO adult_confirmed_at`)
	d.wantError(d.get(user, "/api/workouts"), 503, "eligibility_unavailable")
}

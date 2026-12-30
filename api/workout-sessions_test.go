package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/abiramikk/yogaapp/internal/testdb"
	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/abiramikk/yogaapp/pkg/store"
)

type sessionResponse struct {
	status  int
	body    string
	Code    string                `json:"code"`
	Session *store.WorkoutSession `json:"session"`
}

const sessionsPath = "/api/workout-sessions"

// call sends a request to the session handler as the user, or signed out when
// user is empty. It may be used from several goroutines.
func (d *workoutDB) call(user, method, target, body string) sessionResponse {
	d.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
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
	WorkoutSessions(recorder, request)
	response := sessionResponse{status: recorder.Code, body: recorder.Body.String()}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		d.Errorf("invalid JSON %q: %v", response.body, err)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		d.Errorf("Cache-Control = %q", got)
	}
	return response
}

func startBody(version, key string) string {
	return fmt.Sprintf(`{"workoutVersionId":%q,"startRequestId":%q}`, version, key)
}

func requestID(n int) string { return fmt.Sprintf("10000000-0000-4000-8000-%012d", n) }

func (d *workoutDB) start(user, version string) sessionResponse {
	d.Helper()
	return d.call(user, "POST", sessionsPath, startBody(version, requestID(d.next())))
}

func (d *workoutDB) started(user, version string) *store.WorkoutSession {
	d.Helper()
	response := d.start(user, version)
	if response.status != 201 {
		d.Fatalf("start: %d %s", response.status, response.body)
	}
	return response.Session
}

func (d *workoutDB) act(user, session, action string, revision int) sessionResponse {
	d.Helper()
	return d.call(user, "POST", sessionsPath+"/"+session+"/"+action, fmt.Sprintf(`{"revision":%d}`, revision))
}

// want checks the status and code, and the session state written as
// "status position revision"; an empty state means no session in the body.
func (d *workoutDB) want(response sessionResponse, status int, code, state string) {
	d.Helper()
	got := ""
	if s := response.Session; s != nil {
		got = fmt.Sprintf("%s %d %d", s.Status, s.CurrentPosition, s.Revision)
	}
	if response.status != status || response.Code != code || got != state {
		d.Errorf("got %d %q %q, want %d %q %q\n%s", response.status, response.Code, got, status, code, state, response.body)
	}
}

func (d *workoutDB) row(session string) string {
	d.Helper()
	return d.id(`SELECT concat_ws(' ', status, current_position, revision) FROM workout_sessions WHERE id = $1`, session)
}

// plan returns a confirmed adult and a published three-exercise workout.
func (d *workoutDB) plan() (user, version string, exercises []testExercise) {
	d.Helper()
	exercises = []testExercise{d.exercise("alpha"), d.exercise("beta"), d.exercise("gamma")}
	_, version = d.published("Flow", "yoga", exercises...)
	return d.adult(true), version, exercises
}

func TestSessionAccess(t *testing.T) {
	d := newWorkoutDB(t)
	owner, version, _ := d.plan()
	id := d.started(owner, version).ID
	requests := []struct{ method, target, body string }{
		{"POST", sessionsPath, startBody(version, requestID(900))},
		{"GET", sessionsPath + "/active", ""},
		{"GET", sessionsPath + "/" + id, ""},
	}
	for _, action := range []string{"pause", "resume", "advance", "complete", "abandon"} {
		requests = append(requests, struct{ method, target, body string }{"POST", sessionsPath + "/" + id + "/" + action, `{"revision":1}`})
	}
	for _, c := range []struct {
		name, user, code string
		status           int
	}{
		{"signed out", "", "authentication_required", 401},
		{"no profile", d.user(), "profile_required", 403},
		{"minor", d.minor(), "adults_only", 403},
		{"unconfirmed", d.adult(false), "adult_confirmation_required", 403},
		{"unusable ID", "not-a-uuid", "eligibility_unavailable", 503},
	} {
		for _, r := range requests {
			d.want(d.call(c.user, r.method, r.target, r.body), c.status, c.code, "")
		}
	}

	// Someone else's session looks like one that does not exist.
	other := d.adult(true)
	d.want(d.call(other, "GET", sessionsPath+"/"+id, ""), 404, "session_not_found", "")
	d.want(d.call(other, "GET", sessionsPath+"/active", ""), 200, "", "")
	for _, action := range []string{"pause", "advance", "abandon"} {
		d.want(d.act(other, id, action, 1), 404, "session_not_found", "")
	}
	if got := d.row(id); got != "in_progress 1 1" {
		t.Errorf("row = %s", got)
	}

	// The owner loses access as soon as the confirmation is gone.
	d.exec(`UPDATE onboarding_profiles SET adult_confirmed_at = NULL WHERE user_id = $1`, owner)
	d.want(d.act(owner, id, "advance", 1), 403, "adult_confirmation_required", "")
	d.want(d.call(owner, "GET", sessionsPath+"/active", ""), 403, "adult_confirmation_required", "")
}

func TestStartAndRetry(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	key := requestID(1)
	d.want(d.call(user, "GET", sessionsPath+"/active", ""), 200, "", "")

	first := d.call(user, "POST", sessionsPath, startBody(version, key))
	d.want(first, 201, "", "in_progress 1 1")
	s := first.Session
	if s.StepCount != 3 || s.Workout.WorkoutVersionID != version || s.Workout.Title != "Flow" || s.Workout.Retired || s.EndedAt != nil {
		t.Errorf("session = %s", first.body)
	}
	names := []string{}
	for _, e := range s.Exercises {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"alpha", "beta", "gamma"}) {
		t.Errorf("order = %v", names)
	}
	for _, secret := range []string{"media://", "rights", "rev_k7m2", "v1:", strings.Repeat("0", 64), key} {
		if strings.Contains(first.body, secret) {
			t.Errorf("response exposes %q", secret)
		}
	}

	retry := d.call(user, "POST", sessionsPath, startBody(strings.ToUpper(version), key))
	d.want(retry, 200, "", "in_progress 1 1")
	if retry.Session.ID != s.ID {
		t.Error("retry returned another session")
	}
	_, other := d.published("Other", "yoga", d.exercise("delta"))
	d.want(d.call(user, "POST", sessionsPath, startBody(other, key)), 409, "start_request_reused", "")

	// A second workout is refused and the unfinished one is offered instead.
	refused := d.start(user, other)
	d.want(refused, 409, "active_session_exists", "in_progress 1 1")
	if refused.Session.ID != s.ID {
		t.Error("wrong session offered")
	}
	d.act(user, s.ID, "pause", 1)
	d.want(d.start(user, other), 409, "active_session_exists", "paused 1 2")
	d.want(d.call(user, "GET", sessionsPath+"/active", ""), 200, "", "paused 1 2")
	if got := d.id(`SELECT count(*)::text FROM workout_sessions`); got != "1" {
		t.Errorf("sessions = %s", got)
	}

	// The same key still finds its session after it ends; another user may use it.
	d.act(user, s.ID, "abandon", 2)
	d.want(d.call(user, "POST", sessionsPath, startBody(version, key)), 200, "", "abandoned 1 3")
	d.want(d.call(d.adult(true), "POST", sessionsPath, startBody(version, key)), 201, "", "in_progress 1 1")
	d.want(d.start(user, other), 201, "", "in_progress 1 1")
}

func TestStartNeedsPublishedAvailableContent(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	a, b := d.exercise("alpha"), d.exercise("beta")
	draft := d.version(d.workout(), 1, "Draft", "yoga", a)
	_, retired := d.published("Retired", "yoga", a)
	d.retire(retired)
	workout, withVideo := d.published("No video", "yoga", a)
	_, withExercise := d.published("No exercise", "yoga", b)
	d.exec(withdrawVideoSQL, a.version)
	d.exec(withdrawExerciseSQL, b.exercise)

	for _, id := range []string{draft, retired, unknownID, workout} {
		d.want(d.start(user, id), 404, "workout_not_found", "")
	}
	d.want(d.start(user, withVideo), 409, "workout_unavailable", "")
	d.want(d.start(user, withExercise), 409, "workout_unavailable", "")
	if got := d.id(`SELECT count(*)::text FROM workout_sessions`); got != "0" {
		t.Errorf("sessions = %s", got)
	}
}

func TestSessionProgress(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	id := d.started(user, version).ID

	d.want(d.act(user, id, "resume", 1), 409, "session_not_paused", "in_progress 1 1")
	d.want(d.act(user, id, "complete", 1), 409, "not_at_last_exercise", "in_progress 1 1")
	d.want(d.act(user, id, "pause", 1), 200, "", "paused 1 2")
	for _, action := range []string{"pause", "advance", "complete"} {
		d.want(d.act(user, id, action, 2), 409, "session_paused", "paused 1 2")
	}
	d.want(d.act(user, id, "resume", 2), 200, "", "in_progress 1 3")
	d.want(d.act(user, id, "advance", 3), 200, "", "in_progress 2 4")

	// A repeated or stale request changes nothing and shows the current state.
	d.want(d.act(user, id, "advance", 3), 409, "revision_conflict", "in_progress 2 4")
	d.want(d.act(user, id, "abandon", 99), 409, "revision_conflict", "in_progress 2 4")

	// Looking back happens in the client: reading never moves the position.
	for range 3 {
		d.want(d.call(user, "GET", sessionsPath+"/"+id, ""), 200, "", "in_progress 2 4")
	}
	for _, action := range []string{"previous", "back", "skip"} {
		d.want(d.act(user, id, action, 4), 404, "not_found", "")
	}

	d.want(d.act(user, id, "advance", 4), 200, "", "in_progress 3 5")
	d.want(d.act(user, id, "advance", 5), 409, "at_last_exercise", "in_progress 3 5")
	done := d.act(user, id, "complete", 5)
	d.want(done, 200, "", "completed 4 6")
	s := done.Session
	if s.EndedAt == nil || s.EndedAt.Before(s.StartedAt) || s.LastActivityAt.Before(s.StartedAt) {
		t.Errorf("times: %s", done.body)
	}
}

func TestFinishedSessionsNeverChange(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	_, version := d.published("Short", "yoga", d.exercise("alpha"))

	// The only exercise is also the last, so it can be completed or skipped.
	completed := d.started(user, version).ID
	d.want(d.act(user, completed, "complete", 1), 200, "", "completed 2 2")
	abandoned := d.started(user, version).ID
	d.act(user, abandoned, "pause", 1)
	d.want(d.act(user, abandoned, "abandon", 2), 200, "", "abandoned 1 3")

	for id, state := range map[string]string{completed: "completed 2 2", abandoned: "abandoned 1 3"} {
		before := d.id(`SELECT xmin::text || to_jsonb(s)::text FROM workout_sessions s WHERE id = $1`, id)
		for _, action := range []string{"pause", "resume", "advance", "complete", "abandon"} {
			d.want(d.act(user, id, action, 2), 409, "session_finished", state)
		}
		if after := d.id(`SELECT xmin::text || to_jsonb(s)::text FROM workout_sessions s WHERE id = $1`, id); after != before {
			t.Errorf("finished session changed: %s", after)
		}
		d.want(d.call(user, "GET", sessionsPath+"/"+id, ""), 200, "", state)
	}
	d.want(d.call(user, "GET", sessionsPath+"/active", ""), 200, "", "")
}

func TestConcurrentRequests(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	together := func(n int, run func(i int) sessionResponse) map[int]int {
		var wg sync.WaitGroup
		responses := make([]sessionResponse, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				responses[i] = run(i)
			}()
		}
		wg.Wait()
		statuses := map[int]int{}
		for _, r := range responses {
			statuses[r.status]++
			if r.status >= 500 {
				t.Error(r.body)
			}
		}
		return statuses
	}
	const n = 10
	finish := func() {
		d.exec(`UPDATE workout_sessions SET status = 'abandoned', ended_at = now(), revision = revision + 1
			WHERE status IN ('in_progress', 'paused')`)
	}
	for round := range 5 {
		key := requestID(1000 + round)
		got := together(n, func(int) sessionResponse { return d.call(user, "POST", sessionsPath, startBody(version, key)) })
		if got[201] != 1 || got[200] != n-1 {
			t.Errorf("same key: %v", got)
		}
		finish()
		got = together(n, func(i int) sessionResponse {
			return d.call(user, "POST", sessionsPath, startBody(version, requestID(2000+round*100+i)))
		})
		if got[201] != 1 || got[409] != n-1 {
			t.Errorf("different keys: %v", got)
		}
		id := d.id(`SELECT id::text FROM workout_sessions WHERE status = 'in_progress'`)
		got = together(n, func(i int) sessionResponse {
			return d.act(user, id, []string{"advance", "pause"}[i%2], 1)
		})
		if got[200] != 1 || got[409] != n-1 {
			t.Errorf("same revision: %v", got)
		}
		if row := d.row(id); row != "in_progress 2 2" && row != "paused 1 2" {
			t.Errorf("row = %s", row)
		}
		finish()
	}
}

func TestWithdrawalDuringSession(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, exercises := d.plan()
	id := d.started(user, version).ID
	d.exec(withdrawVideoSQL, exercises[0].version)
	d.exec(withdrawExerciseSQL, exercises[1].exercise)

	// The session carries on; only the content changes.
	for _, response := range []sessionResponse{
		d.call(user, "GET", sessionsPath+"/"+id, ""),
		d.call(user, "GET", sessionsPath+"/active", ""),
		d.start(user, version),
		d.act(user, id, "advance", 1),
		d.act(user, id, "pause", 2),
		d.act(user, id, "resume", 3),
		d.act(user, id, "advance", 4),
		d.act(user, id, "complete", 5),
	} {
		if response.Session == nil || len(response.Session.Exercises) != 3 {
			t.Fatalf("%d %s", response.status, response.body)
		}
		e := response.Session.Exercises
		if e[0].Video.Status != "withdrawn" || len(e[0].Instructions) != 2 || e[0].SafetyNote == nil {
			t.Errorf("video withdrawal lost guidance: %s", response.body)
		}
		if e[1].Status != "withdrawn" || e[1].Instructions != nil || e[1].SafetyNote != nil || e[1].Video != nil || e[1].Sets != nil {
			t.Errorf("withdrawn exercise shows content: %s", response.body)
		}
		if strings.Contains(response.body, "beta ") || strings.Contains(response.body, "media://") {
			t.Errorf("unsafe content returned: %s", response.body)
		}
		if response.status == 503 {
			t.Error(response.body)
		}
	}
	if got := d.row(id); got != "completed 4 6" {
		t.Errorf("row = %s", got)
	}
}

func TestSessionWaitsForWithdrawalInProgress(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, exercises := d.plan()
	id := d.started(user, version).ID
	for i, request := range []struct{ method, target, body string }{
		{"GET", sessionsPath + "/" + id, ""},
		{"POST", sessionsPath + "/" + id + "/advance", `{"revision":1}`},
	} {
		tx, err := testdb.Connect(t).Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(context.Background(), withdrawExerciseSQL, exercises[i].exercise); err != nil {
			t.Fatal(err)
		}
		done := make(chan sessionResponse, 1)
		go func() { done <- d.call(user, request.method, request.target, request.body) }()
		d.awaitLock()
		if err := tx.Commit(context.Background()); err != nil {
			t.Fatal(err)
		}
		response := <-done
		if response.status != 200 || response.Session.Exercises[i].Status != "withdrawn" {
			t.Errorf("%s after withdrawal: %d %s", request.method, response.status, response.body)
		}
	}
}

// awaitLock returns the backend that is waiting for an advisory lock.
func (d *workoutDB) awaitLock() string {
	d.Helper()
	for range 400 {
		pid := d.id(`SELECT coalesce(max(pid), 0)::text FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
		if pid != "0" {
			return pid
		}
		d.exec(`SELECT pg_sleep(0.005)`)
	}
	d.Fatal("request never waited for the content lock")
	return ""
}

func TestRetiredWorkoutKeepsItsSessions(t *testing.T) {
	d := newWorkoutDB(t)
	user := d.adult(true)
	a, b := d.exercise("alpha"), d.exercise("beta")
	workout, first := d.published("First", "yoga", a, b)
	id := d.started(user, first).ID
	second := d.version(workout, 2, "Second", "yoga", b)
	d.retire(first)
	d.publish(second)

	check := func(response sessionResponse, state string) {
		d.want(response, 200, "", state)
		s := response.Session
		if s.Workout.WorkoutVersionID != first || s.Workout.Title != "First" || !s.Workout.Retired || len(s.Exercises) != 2 || s.Exercises[0].Name != "alpha" {
			t.Errorf("history changed: %s", response.body)
		}
	}
	check(d.call(user, "GET", sessionsPath+"/active", ""), "in_progress 1 1")
	check(d.act(user, id, "advance", 1), "in_progress 2 2")
	check(d.act(user, id, "complete", 2), "completed 3 3")
	check(d.call(user, "GET", sessionsPath+"/"+id, ""), "completed 3 3")
	d.want(d.start(user, first), 404, "workout_not_found", "")
}

func TestSessionInput(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	id := d.started(user, version).ID
	good := startBody(version, requestID(5))
	for _, body := range []string{"", "{", "null", "[]", `{}`, startBody("x", requestID(5)), startBody(version, ""),
		strings.Replace(good, "}", `,"userId":"`+user+`"}`, 1), good + "{}", `{"workoutVersionId":"` + strings.Repeat("a", 2000) + `"}`} {
		d.want(d.call(user, "POST", sessionsPath, body), 400, "invalid_request", "")
	}
	for _, body := range []string{"", "{}", `{"revision":0}`, `{"revision":-1}`, `{"revision":"1"}`, `{"revision":1.5}`,
		`{"revision":1,"currentPosition":3}`, `{"revision":1}{}`, `{"revision":99999999999999999999}`} {
		d.want(d.call(user, "POST", sessionsPath+"/"+id+"/advance", body), 400, "invalid_request", "")
	}
	d.want(d.call(user, "GET", sessionsPath+"/nope", ""), 400, "invalid_session_id", "")
	d.want(d.call(user, "GET", sessionsPath+"/"+unknownID, ""), 404, "session_not_found", "")
	d.want(d.act(user, unknownID, "pause", 1), 404, "session_not_found", "")
	for _, c := range []struct {
		method, target string
		status         int
		code           string
	}{
		{"GET", sessionsPath, 405, "method_not_allowed"},
		{"DELETE", sessionsPath + "/" + id, 405, "method_not_allowed"},
		{"GET", sessionsPath + "/" + id + "/abandon", 405, "method_not_allowed"},
		{"POST", sessionsPath + "/active", 405, "method_not_allowed"},
		{"POST", sessionsPath + "/" + id + "/pause/extra", 404, "not_found"},
		{"POST", sessionsPath + "?id=" + id + "&action=pause&action=abandon", 404, "not_found"},
		{"POST", sessionsPath + "?action=pause", 404, "not_found"},
		{"GET", sessionsPath + "?id=", 404, "not_found"},
	} {
		d.want(d.call(user, c.method, c.target, `{"revision":1}`), c.status, c.code, "")
	}
	if got := d.row(id); got != "in_progress 1 1" {
		t.Errorf("row = %s", got)
	}
	// The query form that vercel.json rewrites to.
	d.want(d.call(user, "GET", sessionsPath+"?id="+id, ""), 200, "", "in_progress 1 1")
	d.want(d.call(user, "GET", sessionsPath+"?id=active", ""), 200, "", "in_progress 1 1")
	d.want(d.call(user, "POST", sessionsPath+"?id="+id+"&action=pause", `{"revision":1}`), 200, "", "paused 1 2")
}

func TestSessionDatabaseFailures(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	id := d.started(user, version).ID
	noContent := func(response sessionResponse, code string) {
		d.want(response, 503, code, "")
		for _, leak := range []string{"alpha", "workout_sessions", "SQLSTATE"} {
			if strings.Contains(response.body, leak) {
				t.Errorf("error leaks %q: %s", leak, response.body)
			}
		}
	}

	d.exec(`ALTER TABLE workout_sessions RENAME TO hidden_sessions`)
	noContent(d.call(user, "GET", sessionsPath+"/"+id, ""), "sessions_unavailable")
	noContent(d.start(user, version), "sessions_unavailable")
	noContent(d.act(user, id, "advance", 1), "sessions_unavailable")
	d.exec(`ALTER TABLE hidden_sessions RENAME TO workout_sessions`)

	d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN adult_confirmed_at TO hidden`)
	noContent(d.act(user, id, "advance", 1), "eligibility_unavailable")
	d.exec(`ALTER TABLE onboarding_profiles RENAME COLUMN hidden TO adult_confirmed_at`)

	// A request that times out or loses its connection changes nothing.
	holder, err := testdb.Connect(t).Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(context.Background(), `SELECT lock_workout_content(true)`); err != nil {
		t.Fatal(err)
	}
	noContent(d.act(user, id, "advance", 1), "sessions_unavailable")
	done := make(chan sessionResponse, 1)
	go func() { done <- d.act(user, id, "abandon", 1) }()
	d.exec(`SELECT pg_terminate_backend($1::int)`, d.awaitLock())
	noContent(<-done, "sessions_unavailable")
	if err := holder.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := d.row(id); got != "in_progress 1 1" {
		t.Errorf("row = %s", got)
	}
	d.want(d.act(user, id, "advance", 1), 200, "", "in_progress 2 2")
}

// Publishing-side changes and session writes run at once. A deadlock or an
// error would show up as a failed request or a failed statement.
func TestSessionsAlongsideWithdrawalAndRetirement(t *testing.T) {
	d := newWorkoutDB(t)
	admin := testdb.Connect(t)
	for round := range 8 {
		user := d.adult(true)
		a, b := d.exercise(fmt.Sprintf("alpha%d", round)), d.exercise(fmt.Sprintf("beta%d", round))
		_, version := d.published("Flow", "yoga", a, b)
		id := d.started(user, version).ID
		other := d.adult(true)

		var wg sync.WaitGroup
		var advanced, startedNow sessionResponse
		wg.Add(3)
		go func() { defer wg.Done(); advanced = d.act(user, id, "advance", 1) }()
		go func() {
			defer wg.Done()
			startedNow = d.call(other, "POST", sessionsPath, startBody(version, requestID(round)))
		}()
		go func() {
			defer wg.Done()
			for _, change := range []struct{ sql, id string }{
				{withdrawVideoSQL, a.version}, {withdrawExerciseSQL, b.exercise},
				{`UPDATE workout_versions SET status = 'retired', retired_at = clock_timestamp() WHERE id = $1`, version},
			} {
				if _, err := admin.Exec(context.Background(), change.sql, change.id); err != nil {
					t.Error(err)
				}
			}
		}()
		wg.Wait()
		d.want(advanced, 200, "", "in_progress 2 2")
		switch startedNow.status {
		case 201, 404, 409:
		default:
			t.Errorf("start: %d %s", startedNow.status, startedNow.body)
		}
		// Once the changes are in, the session never shows what was withdrawn.
		after := d.call(user, "GET", sessionsPath+"/"+id, "")
		if after.status != 200 || after.Session.Exercises[0].Video.Status != "withdrawn" || after.Session.Exercises[1].Instructions != nil {
			t.Errorf("after withdrawal: %d %s", after.status, after.body)
		}
	}
}

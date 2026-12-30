package handler

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/abiramikk/yogaapp/internal/testdb"
	"github.com/abiramikk/yogaapp/pkg/store"
	"github.com/jackc/pgx/v5"
)

// Changes that take away a user's eligibility, and what later requests get.
var eligibilityLosses = []struct {
	name, code string
	apply      func(d *workoutDB, user string)
}{
	{"profile removed", "profile_required", func(d *workoutDB, user string) {
		d.exec(`DELETE FROM onboarding_profiles WHERE user_id = $1`, user)
	}},
	{"confirmation cleared", "adult_confirmation_required", func(d *workoutDB, user string) {
		d.exec(`UPDATE onboarding_profiles SET adult_confirmed_at = NULL WHERE user_id = $1`, user)
	}},
	{"saved as minor", "adults_only", func(d *workoutDB, user string) {
		_, err := store.SaveOnboarding(context.Background(), user, store.OnboardingProfile{
			AgeGroup: "minor", PrimaryGoal: "general_fitness", AdditionalGoals: []string{},
			Experience: "beginner", Preference: "yoga", WorkoutDuration: "20", Equipment: []string{"no_equipment"},
		})
		if err != nil {
			d.Error(err)
		}
	}},
}

type eligibilityCase struct {
	d                              *workoutDB
	user, version, workout, sessID string
}

var protectedRequests = []string{"start", "start retry", "refused start", "active", "get", "advance", "abandon", "catalog list", "catalog detail"}

func (d *workoutDB) eligibilityCase(request string) eligibilityCase {
	d.Helper()
	n := d.next()
	workout, version := d.published(fmt.Sprint("Flow ", n), "yoga",
		d.exercise(fmt.Sprint("one", n)), d.exercise(fmt.Sprint("two", n)))
	c := eligibilityCase{d: d, user: d.adult(true), version: version, workout: workout}
	if request != "start" && !strings.HasPrefix(request, "catalog") {
		response := d.call(c.user, "POST", sessionsPath, startBody(version, requestID(1)))
		d.want(response, 201, "", "in_progress 1 1")
		c.sessID = response.Session.ID
	}
	return c
}

// send returns the status, error code and body. It may run in a goroutine.
func (c eligibilityCase) send(request string) eligibilityResult {
	var r sessionResponse
	switch request {
	case "start", "start retry":
		r = c.d.call(c.user, "POST", sessionsPath, startBody(c.version, requestID(1)))
	case "refused start":
		r = c.d.call(c.user, "POST", sessionsPath, startBody(c.version, requestID(2)))
	case "active":
		r = c.d.call(c.user, "GET", sessionsPath+"/active", "")
	case "get":
		r = c.d.call(c.user, "GET", sessionsPath+"/"+c.sessID, "")
	case "advance", "abandon":
		r = c.d.act(c.user, c.sessID, request, 1)
	default:
		target := "/api/workouts"
		if request == "catalog detail" {
			target += "/" + c.workout
		}
		w := c.d.get(c.user, target)
		return eligibilityResult{w.status, w.Code, w.body}
	}
	return eligibilityResult{r.status, r.Code, r.body}
}

type eligibilityResult struct {
	status     int
	code, body string
}

// refused checks for a 403 with no content and an untouched session.
func (c eligibilityCase) refused(label, request string, got eligibilityResult, codes ...string) {
	c.d.Helper()
	ok := false
	for _, code := range codes {
		ok = ok || got.code == code
	}
	if got.status != 403 || !ok || strings.Contains(got.body, "Flow ") || strings.Contains(got.body, "instructions") {
		c.d.Errorf("%s: got %d %s, want 403 %v", label, got.status, got.body, codes)
	}
	want := "1:in_progress 1 1"
	if request == "start" || strings.HasPrefix(request, "catalog") {
		want = "0:"
	}
	row := c.d.id(`SELECT count(*)::text || ':' || coalesce(max(concat_ws(' ', status, current_position, revision)), '')
		FROM workout_sessions WHERE user_id = $1`, c.user)
	if row != want {
		c.d.Errorf("%s: sessions = %q, want %q", label, row, want)
	}
}

func (d *workoutDB) begin(sql string, args ...any) pgx.Tx {
	d.Helper()
	tx, err := testdb.Connect(d.T).Begin(context.Background())
	if err != nil {
		d.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		d.Fatal(err)
	}
	return tx
}

// awaitBlocked waits until count lock requests of the given kinds are waiting.
func (d *workoutDB) awaitBlocked(count int, locktypes ...string) {
	d.Helper()
	for range 400 {
		if d.id(`SELECT (count(*) >= $1)::text FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
			WHERE NOT l.granted AND l.locktype = ANY($2) AND a.datname = current_database()`, count, locktypes) == "true" {
			return
		}
		d.exec(`SELECT pg_sleep(0.005)`)
	}
	d.Fatalf("nothing waiting on %v", locktypes)
}

// waitThenLose sends the request, waits until it is blocked by holder, takes
// away eligibility, then lets the request continue.
func (c eligibilityCase) waitThenLose(holder pgx.Tx, request string, lose func(*workoutDB, string), locktypes ...string) eligibilityResult {
	c.d.Helper()
	done := make(chan eligibilityResult, 1)
	go func() { done <- c.send(request) }()
	c.d.awaitBlocked(1, locktypes...)
	lose(c.d, c.user) // commits while the request is still waiting
	if err := holder.Rollback(context.Background()); err != nil {
		c.d.Fatal(err)
	}
	return <-done
}

func TestEligibilityLostWhileWaitingForContentLock(t *testing.T) {
	d := newWorkoutDB(t)
	for _, loss := range eligibilityLosses {
		for _, request := range protectedRequests {
			c := d.eligibilityCase(request)
			got := c.waitThenLose(d.begin(`SELECT lock_workout_content(true)`), request, loss.apply, "advisory")
			c.refused(loss.name+"/"+request, request, got, loss.code)
		}
	}
}

func TestEligibilityLostWhileWaitingForSessionLocks(t *testing.T) {
	d := newWorkoutDB(t)
	for _, loss := range eligibilityLosses {
		// Changes wait for the session row.
		for _, request := range []string{"advance", "abandon"} {
			c := d.eligibilityCase(request)
			holder := d.begin(`SELECT 1 FROM workout_sessions WHERE id = $1 FOR UPDATE`, c.sessID)
			got := c.waitThenLose(holder, request, loss.apply, "transactionid", "tuple")
			c.refused(loss.name+"/row/"+request, request, got, loss.code)
		}
		// Starts wait for the user's other starts.
		for _, request := range []string{"start", "start retry", "refused start"} {
			c := d.eligibilityCase(request)
			holder := d.begin(`SELECT pg_advisory_xact_lock(4206004, hashtext($1::uuid::text))`, c.user)
			got := c.waitThenLose(holder, request, loss.apply, "advisory")
			c.refused(loss.name+"/start lock/"+request, request, got, loss.code)
		}
		// Reads do not wait for a locked session row.
		for _, request := range []string{"active", "get", "catalog list", "catalog detail"} {
			c := d.eligibilityCase(request)
			holder := d.begin(`SELECT 1 FROM workout_sessions FOR UPDATE`)
			if got := c.send(request); got.status != 200 {
				t.Errorf("%s with rows locked: %d %s", request, got.status, got.body)
			}
			loss.apply(d, c.user)
			c.refused(loss.name+"/after/"+request, request, c.send(request), loss.code)
			if err := holder.Rollback(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The request arrives while a profile change is still uncommitted.
func TestRequestWaitsForProfileChange(t *testing.T) {
	d := newWorkoutDB(t)
	for _, change := range []string{
		`DELETE FROM onboarding_profiles WHERE user_id = $1`,
		`UPDATE onboarding_profiles SET adult_confirmed_at = NULL WHERE user_id = $1`,
	} {
		code := "profile_required"
		if strings.HasPrefix(change, "UPDATE") {
			code = "adult_confirmation_required"
		}
		for _, request := range protectedRequests {
			c := d.eligibilityCase(request)
			tx := d.begin(change, c.user)
			done := make(chan eligibilityResult, 1)
			go func() { done <- c.send(request) }()
			d.awaitBlocked(1, "transactionid", "tuple")
			if err := tx.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}
			c.refused(change[:6]+"/"+request, request, <-done, code)
		}
	}
}

// Once a request has passed the final check, a profile change waits for it.
func TestProfileChangeWaitsForRequestReadingContent(t *testing.T) {
	d := newWorkoutDB(t)
	for _, loss := range eligibilityLosses {
		for _, request := range protectedRequests {
			c := d.eligibilityCase(request)
			// Stops the request while it reads the exercises.
			holder := d.begin(`LOCK TABLE workout_version_exercises IN ACCESS EXCLUSIVE MODE`)
			done := make(chan eligibilityResult, 1)
			go func() { done <- c.send(request) }()
			d.awaitBlocked(1, "relation")
			changed := make(chan struct{})
			// A connection is not safe to share between goroutines.
			other := &workoutDB{T: t, conn: testdb.Connect(t)}
			go func() { loss.apply(other, c.user); close(changed) }()
			d.awaitBlocked(1, "transactionid", "tuple")
			select {
			case <-changed:
				t.Errorf("%s/%s: eligibility changed during the request", loss.name, request)
			default:
			}
			if err := holder.Rollback(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := <-done
			<-changed
			// The request came first; everything after the change is refused.
			if got.status >= 400 && request != "refused start" {
				t.Errorf("%s/%s: %d %s", loss.name, request, got.status, got.body)
			}
			if next := c.send(request); next.status != 403 || next.code != loss.code {
				t.Errorf("%s/%s afterwards: %d %s", loss.name, request, next.status, next.body)
			}
		}
	}
}

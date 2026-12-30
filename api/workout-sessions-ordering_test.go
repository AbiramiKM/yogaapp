package handler

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/abiramikk/yogaapp/internal/testdb"
)

// sessionRow is everything stored for a session, including which transaction
// last wrote it, so any write shows up.
func (d *workoutDB) sessionRow(id string) string {
	d.Helper()
	return d.id(`SELECT xmin::text || ' ' || to_jsonb(s)::text FROM workout_sessions s WHERE id = $1`, id)
}

func TestConcurrentCompletion(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	const n = 8
	for round := range 5 {
		id := d.started(user, version).ID
		d.act(user, id, "advance", 1)
		d.want(d.act(user, id, "advance", 2), 200, "", "in_progress 3 3")

		// In the first round both requests are known to be waiting for the row
		// before either may continue.
		count := n
		var release func()
		if round == 0 {
			count = 2
			holder := d.begin(`SELECT 1 FROM workout_sessions WHERE id = $1 FOR UPDATE`, id)
			release = func() {
				d.awaitBlocked(count, "transactionid", "tuple")
				if err := holder.Rollback(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
		}
		results := make(chan sessionResponse, count)
		for range count {
			go func() { results <- d.act(user, id, "complete", 3) }()
		}
		if release != nil {
			release()
		}
		won := 0
		for range count {
			switch r := <-results; r.status {
			case http.StatusOK:
				won++
				d.want(r, 200, "", "completed 4 4")
			default:
				// The others see the finished session, not an error.
				d.want(r, 409, "session_finished", "completed 4 4")
			}
		}
		if won != 1 {
			t.Errorf("round %d: %d requests completed the session", round, won)
		}
		if got := d.id(`SELECT concat_ws(' ', status, current_position, revision, ended_at IS NOT NULL)
			FROM workout_sessions WHERE id = $1`, id); got != "completed 4 4 t" {
			t.Errorf("round %d: row = %s", round, got)
		}
		before := d.sessionRow(id)
		d.want(d.act(user, id, "complete", 4), 409, "session_finished", "completed 4 4")
		if after := d.sessionRow(id); after != before {
			t.Errorf("a repeat wrote to the finished session:\n%s\n%s", before, after)
		}
	}
}

func TestStartRetryAfterCompletion(t *testing.T) {
	d := newWorkoutDB(t)
	user, version, _ := d.plan()
	body := startBody(version, requestID(1))
	first := d.call(user, "POST", sessionsPath, body)
	d.want(first, 201, "", "in_progress 1 1")
	id := first.Session.ID
	d.act(user, id, "advance", 1)
	d.act(user, id, "advance", 2)
	d.want(d.act(user, id, "complete", 3), 200, "", "completed 4 4")
	finished := d.sessionRow(id)

	retry := func(label string, sessions int) {
		t.Helper()
		const n = 6
		results := make(chan sessionResponse, n)
		for range n {
			go func() { results <- d.call(user, "POST", sessionsPath, body) }()
		}
		for range n {
			r := <-results
			d.want(r, 200, "", "completed 4 4")
			if r.Session != nil && r.Session.ID != id {
				t.Errorf("%s: retry returned session %s", label, r.Session.ID)
			}
		}
		if got := d.id(`SELECT count(*)::text FROM workout_sessions`); got != fmt.Sprint(sessions) {
			t.Errorf("%s: %s sessions, want %d", label, got, sessions)
		}
		if got := d.sessionRow(id); got != finished {
			t.Errorf("%s: the completed session changed:\n%s\n%s", label, finished, got)
		}
	}
	retry("after completion", 1)

	// A newer unfinished session neither replaces the answer nor is touched.
	second := d.started(user, version).ID
	current := d.sessionRow(second)
	retry("with a newer session", 2)
	if got := d.sessionRow(second); got != current {
		t.Errorf("the newer session changed:\n%s\n%s", current, got)
	}

	// The key stays bound to its workout.
	_, other := d.published("Other", "yoga", d.exercise("delta"))
	d.want(d.call(user, "POST", sessionsPath, startBody(other, requestID(1))), 409, "start_request_reused", "")
}

// Each request is run with both orders of the content lock against a withdrawal
// of the first exercise, or of its video.
func TestContentLockOrderAgainstWithdrawal(t *testing.T) {
	d := newWorkoutDB(t)
	ctx := context.Background()
	admin := testdb.Connect(t)
	n := 0
	for _, kind := range []string{"video", "exercise"} {
		for _, request := range []string{"start", "start retry", "get", "active", "pause", "advance", "complete", "abandon"} {
			for _, order := range []string{"request first", "withdrawal first"} {
				n++
				label := kind + "/" + request + "/" + order
				a, b := d.exercise(fmt.Sprint("first", n)), d.exercise(fmt.Sprint("second", n))
				_, version := d.published(fmt.Sprint("Flow ", n), "yoga", a, b)
				user := d.adult(true)
				body := startBody(version, requestID(n))
				id, revision, before := "", 1, "none"
				if request != "start" {
					id = d.call(user, "POST", sessionsPath, body).Session.ID
					if request == "complete" {
						d.act(user, id, "advance", 1)
						revision = 2
					}
					before = d.row(id)
				}
				send := func() sessionResponse {
					switch request {
					case "start", "start retry":
						return d.call(user, "POST", sessionsPath, body)
					case "get":
						return d.call(user, "GET", sessionsPath+"/"+id, "")
					case "active":
						return d.call(user, "GET", sessionsPath+"/active", "")
					}
					return d.act(user, id, request, revision)
				}
				// The session row each request leaves behind.
				after := map[string]string{"start": "in_progress 1 1", "pause": "paused 1 2", "advance": "in_progress 2 2",
					"complete": "completed 3 3", "abandon": "abandoned 1 2"}[request]
				if after == "" {
					after = before
				}
				status := 200
				if request == "start" {
					status = 201
				}

				sql, target := withdrawVideoSQL, a.version
				if kind == "exercise" {
					sql, target = withdrawExerciseSQL, a.exercise
				}
				withdrawnColumn := kind + "_withdrawn_at"
				withdrawn := func() string {
					return d.id(`SELECT (`+withdrawnColumn+` IS NOT NULL)::text FROM exercise_versions WHERE id = $1`, a.version)
				}
				// Reports whether the response shows the content from before.
				intact := func(r sessionResponse) bool {
					e := r.Session.Exercises[0]
					return e.Status == "available" && len(e.Instructions) > 0 && e.Video != nil && e.Video.Status == "unavailable"
				}
				hidden := func(r sessionResponse) bool {
					e := r.Session.Exercises[0]
					if kind == "video" {
						return e.Status == "available" && len(e.Instructions) > 0 && e.Video.Status == "withdrawn" && e.Video.MimeType == nil
					}
					return e.Status == "withdrawn" && e.Instructions == nil && e.Video == nil && !strings.Contains(r.body, fmt.Sprint("first", n, " "))
				}

				response := make(chan sessionResponse, 1)
				if order == "request first" {
					// Stops the request after it has the content lock.
					holder := d.begin(`LOCK TABLE workout_version_exercises IN ACCESS EXCLUSIVE MODE`)
					go func() { response <- send() }()
					d.awaitBlocked(1, "relation")
					committed := make(chan error, 1)
					go func() {
						_, err := admin.Exec(ctx, sql, target)
						committed <- err
					}()
					d.awaitBlocked(1, "advisory")
					if got := withdrawn(); got != "false" || len(committed) != 0 {
						t.Fatalf("%s: the withdrawal did not wait for the request", label)
					}
					if err := holder.Rollback(ctx); err != nil {
						t.Fatal(err)
					}
					r := <-response
					if err := <-committed; err != nil {
						t.Fatalf("%s: %v", label, err)
					}
					if r.status != status || r.Session == nil || !intact(r) {
						t.Errorf("%s: %d %s", label, r.status, r.body)
						continue
					}
					id = r.Session.ID
				} else {
					tx := d.begin(sql, target)
					go func() { response <- send() }()
					d.awaitBlocked(1, "advisory")
					if len(response) != 0 {
						t.Fatalf("%s: the request did not wait for the withdrawal", label)
					}
					if err := tx.Commit(ctx); err != nil {
						t.Fatal(err)
					}
					r := <-response
					if request == "start" {
						d.want(r, 409, "workout_unavailable", "")
						if got := d.id(`SELECT count(*)::text FROM workout_sessions WHERE user_id = $1`, user); got != "0" {
							t.Errorf("%s: %s sessions stored", label, got)
						}
						continue
					}
					if r.status != status || r.Session == nil || !hidden(r) {
						t.Errorf("%s: %d %s", label, r.status, r.body)
						continue
					}
				}

				if got := withdrawn(); got != "true" {
					t.Errorf("%s: withdrawal not stored", label)
				}
				if got := d.row(id); got != after {
					t.Errorf("%s: row = %s, want %s", label, got, after)
				}
				// Whatever the order, later reads hide it.
				if r := d.call(user, "GET", sessionsPath+"/"+id, ""); r.status != 200 || !hidden(r) {
					t.Errorf("%s, next read: %d %s", label, r.status, r.body)
				}
			}
		}
	}
}

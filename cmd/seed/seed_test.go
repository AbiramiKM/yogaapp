package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/abiramikk/yogaapp/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

const seedDir = "../../seed"

// db is an empty catalog. Tests share one database, so they run in turn.
type db struct {
	*testing.T
	conn *pgx.Conn
}

func newDB(t *testing.T) db {
	t.Helper()
	d := db{t, testdb.Connect(t)}
	d.exec(`TRUNCATE workouts, exercises CASCADE`)
	return d
}

func (d db) exec(sql string, args ...any) {
	d.Helper()
	if _, err := d.conn.Exec(context.Background(), sql, args...); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
}

func (d db) text(sql string, args ...any) string {
	d.Helper()
	var value string
	if err := d.conn.QueryRow(context.Background(), sql, args...).Scan(&value); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
	return value
}

func (d db) counts() string {
	d.Helper()
	return d.text(`SELECT concat_ws(' ', (SELECT count(*) FROM exercises), (SELECT count(*) FROM exercise_versions),
		(SELECT count(*) FROM workouts), (SELECT count(*) FROM workout_versions), (SELECT count(*) FROM workout_version_exercises))`)
}

// snapshot changes if any catalog row changes in any way, including a rewrite
// with the same values.
func (d db) snapshot() string {
	d.Helper()
	return d.text(`SELECT coalesce(string_agg(row, E'\n' ORDER BY row), '') FROM (
		SELECT xmin::text || to_jsonb(t)::text AS row FROM exercises t
		UNION ALL SELECT xmin::text || to_jsonb(t)::text FROM exercise_versions t
		UNION ALL SELECT xmin::text || to_jsonb(t)::text FROM workouts t
		UNION ALL SELECT xmin::text || to_jsonb(t)::text FROM workout_versions t
		UNION ALL SELECT xmin::text || to_jsonb(t)::text FROM workout_version_exercises t) rows`)
}

func (d db) seed(dir string) string {
	d.Helper()
	var out strings.Builder
	if err := run(context.Background(), os.Getenv("DATABASE_URL"), dir, &out); err != nil {
		d.Fatal(err)
	}
	return out.String()
}

func TestFirstRunCreatesOnlyUnreviewedDrafts(t *testing.T) {
	d := newDB(t)
	if out := d.seed(seedDir); !strings.Contains(out, "created 6 draft exercises and 2 draft workouts") {
		t.Fatal(out)
	}
	if got := d.counts(); got != "6 6 2 2 6" {
		t.Fatalf("counts = %s", got)
	}
	for what, sql := range map[string]string{
		"published or retired": `SELECT count(*)::text FROM (SELECT status, published_at FROM exercise_versions
			UNION ALL SELECT status, published_at FROM workout_versions) v WHERE status <> 'draft' OR published_at IS NOT NULL`,
		"video reference": `SELECT count(*)::text FROM exercise_versions WHERE num_nonnulls(video_uri, video_source_type,
			video_rights_reference, video_mime_type, video_duration_ms, video_checksum) > 0`,
		"review": `SELECT count(*)::text FROM exercise_versions WHERE num_nonnulls(instructions_reviewed_by,
			instructions_reviewed_at, instructions_review_fingerprint, video_reviewed_by, video_reviewed_at, video_review_fingerprint) > 0`,
		"invented guidance": `SELECT count(*)::text FROM exercise_versions
			WHERE num_nonnulls(instructions, breathing_guidance, common_mistakes, easier_modification, safety_note) > 0`,
		"missing review marker": `SELECT count(*)::text FROM (SELECT purpose AS marker FROM exercise_versions
			UNION ALL SELECT description FROM workout_versions) t WHERE marker NOT LIKE '%Needs qualified human review%'`,
	} {
		if got := d.text(sql); got != "0" {
			t.Errorf("%s: %s rows", what, got)
		}
	}
	if got := d.text(`SELECT string_agg(category, ' ' ORDER BY category) FROM workout_versions`); got != "strength yoga" {
		t.Errorf("categories = %s", got)
	}
}

func TestRepeatedAndConcurrentRunsAddNothing(t *testing.T) {
	d := newDB(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = run(context.Background(), os.Getenv("DATABASE_URL"), seedDir, io.Discard)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	before := d.snapshot()
	out := d.seed(seedDir)
	if !strings.Contains(out, "created 0 draft exercises and 0 draft workouts") || !strings.Contains(out, "dev-yoga-starter") {
		t.Error(out)
	}
	if d.counts() != "6 6 2 2 6" || d.snapshot() != before {
		t.Errorf("rerun changed the catalog: %s", d.counts())
	}
}

const (
	completeDraft = `UPDATE exercise_versions SET name = 'Edited by hand', instructions = '{Test step}', common_mistakes = 'Test',
		easier_modification = 'Test', safety_note = 'Test fixture', equipment = '{no_equipment}',
		video_uri = 'media://test/fixture', video_source_type = 'self_created', video_mime_type = 'video/mp4',
		video_duration_ms = 1000, video_checksum = repeat('0', 64)`
	reviewInstructions = `UPDATE exercise_versions v SET instructions_reviewed_by = 'rev_test', instructions_reviewed_at = clock_timestamp(),
		instructions_review_fingerprint = exercise_version_instructions_fingerprint(v)`
	reviewVideo = `UPDATE exercise_versions v SET video_reviewed_by = 'rev_test', video_reviewed_at = clock_timestamp(),
		video_review_fingerprint = exercise_version_video_fingerprint(v)`
	publishExercise = `UPDATE exercise_versions SET status = 'published', published_at = clock_timestamp()`
	publishWorkout  = `UPDATE workout_versions SET status = 'published', published_at = clock_timestamp()`
)

func TestEditedReviewedAndPublishedContentIsKept(t *testing.T) {
	d := newDB(t)
	d.seed(seedDir)
	// Test fixtures only: publish the yoga workout, review one strength
	// exercise, and edit the strength workout by hand.
	const yoga = ` WHERE exercise_id IN (SELECT id FROM exercises WHERE slug IN ('dev-mountain-pose','dev-childs-pose','dev-cobra-pose'))`
	const squat = ` WHERE exercise_id = (SELECT id FROM exercises WHERE slug = 'dev-bodyweight-squat')`
	d.exec(completeDraft + yoga)
	d.exec(reviewInstructions + yoga)
	d.exec(reviewVideo + yoga)
	d.exec(publishExercise + yoga)
	d.exec(publishWorkout + ` WHERE category = 'yoga'`)
	d.exec(completeDraft + squat)
	d.exec(reviewInstructions + squat)
	d.exec(`UPDATE workout_versions SET title = 'Edited by hand' WHERE category = 'strength'`)
	before := d.snapshot()
	d.seed(seedDir)
	if d.snapshot() != before {
		t.Error("seeding changed existing content")
	}
}

func TestSeededDraftsCannotBePublished(t *testing.T) {
	d := newDB(t)
	d.seed(seedDir)
	for _, sql := range []string{publishExercise, publishWorkout} {
		if _, err := d.conn.Exec(context.Background(), sql); err == nil {
			t.Errorf("publishing unreviewed seed content succeeded: %s", sql)
		}
	}
}

func TestFailureRollsEverythingBack(t *testing.T) {
	d := newDB(t)
	d.exec(`INSERT INTO exercises (slug) VALUES ('dev-glute-bridge')`)
	err := run(context.Background(), os.Getenv("DATABASE_URL"), seedDir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "has no version") {
		t.Fatalf("err = %v", err)
	}
	if got := d.counts(); got != "1 0 0 0 0" {
		t.Errorf("counts = %s", got)
	}
}

const valid = `{"dataset":"development","needsQualifiedReview":true,"category":"yoga",
	"exercises":[{"slug":"dev-a","name":"A"}],
	"workouts":[{"slug":"dev-w","title":"W","description":"D","level":"beginner","plannedMinutes":5,
		"steps":[{"exercise":"dev-a","durationSeconds":10,"sets":1,"restSeconds":0}]}]}`

func writeSeed(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSeedFileValidation(t *testing.T) {
	if _, err := loadSeed(writeSeed(t, valid)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSeed(seedDir); err != nil {
		t.Fatalf("committed seed files: %v", err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"category":          {`"yoga"`, `"pilates"`, `category "pilates"`},
		"no category":       {`"category":"yoga",`, ``, "category"},
		"not development":   {`"development"`, `"production"`, "dataset"},
		"review marker":     {`"needsQualifiedReview":true`, `"needsQualifiedReview":false`, "needsQualifiedReview"},
		"exercise slug":     {`"slug":"dev-a",`, ``, "slug must"},
		"slug without dev-": {`"dev-w"`, `"w"`, "slug must"},
		"name":              {`,"name":"A"`, ``, "name is required"},
		"blank text":        {`"name":"A"`, `"name":"A","safetyNote":" "`, "safetyNote"},
		"title":             {`"title":"W",`, ``, "title"},
		"description":       {`"description":"D",`, ``, "description"},
		"level":             {`"level":"beginner",`, ``, "level"},
		"minutes":           {`"plannedMinutes":5,`, ``, "plannedMinutes"},
		"no target":         {`"durationSeconds":10,`, ``, "exactly one"},
		"two targets":       {`"durationSeconds":10,`, `"durationSeconds":10,"repetitions":1,`, "exactly one"},
		"sets":              {`"sets":1,`, ``, "sets"},
		"rest":              {`,"restSeconds":0`, ``, "restSeconds"},
		"unknown exercise":  {`"exercise":"dev-a"`, `"exercise":"dev-b"`, "not defined"},
		"duplicate":         {`{"slug":"dev-a","name":"A"}`, `{"slug":"dev-a","name":"A"},{"slug":"dev-a","name":"B"}`, "used twice"},
		"equipment":         {`"name":"A"`, `"name":"A","equipment":["mat"]`, "equipment"},
		"video":             {`"name":"A"`, `"name":"A","videoUri":"media://x/y"`, "unknown field"},
		"status":            {`"title":"W"`, `"title":"W","status":"published"`, "unknown field"},
		"reviewer":          {`"name":"A"`, `"name":"A","instructionsReviewedBy":"rev_abcd"`, "unknown field"},
		"trailing content":  {`"restSeconds":0}]}]}`, `"restSeconds":0}]}]} {}`, "after the first"},
	} {
		t.Run(name, func(t *testing.T) {
			content := strings.Replace(valid, c.old, c.new, 1)
			if content == valid {
				t.Fatal("case did not change the file")
			}
			_, err := loadSeed(writeSeed(t, content))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
	if _, err := loadSeed(t.TempDir()); err == nil {
		t.Error("an empty directory was accepted")
	}
}

func TestInvalidFileLeavesTheDatabaseAlone(t *testing.T) {
	d := newDB(t)
	dir := writeSeed(t, valid)
	if err := os.WriteFile(filepath.Join(dir, "z.json"), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), os.Getenv("DATABASE_URL"), dir, io.Discard); err == nil {
		t.Fatal("an invalid file was accepted")
	}
	if got := d.counts(); got != "0 0 0 0 0" {
		t.Errorf("counts = %s", got)
	}
}

func TestConnectionProblems(t *testing.T) {
	for name, c := range map[string]struct{ url, want string }{
		"missing":        {"", "DATABASE_URL is required"},
		"unparseable":    {"postgres://u:secretpw@[", "not valid"},
		"unreachable":    {"postgres://u:secretpw@127.0.0.1:1/x", "connect to database"},
		"hosted":         {"postgres://u:secretpw@db.example.com/x", "refusing to seed"},
		"host override":  {"postgres://u:secretpw@127.0.0.1/x?host=db.example.com", "refusing to seed"},
		"hosted standby": {"postgres://u:secretpw@127.0.0.1,db.example.com/x", "refusing to seed"},
	} {
		t.Run(name, func(t *testing.T) {
			err := run(context.Background(), c.url, seedDir, io.Discard)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "secretpw") {
				t.Error("error shows the password")
			}
		})
	}
}

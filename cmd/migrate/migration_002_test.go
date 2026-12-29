package main

// Database tests for migrations/002_workout_schema.sql.
//
// They need TEST_DATABASE_URL to point at a disposable local PostgreSQL server
// whose user may create databases. Every test gets its own database, which is
// dropped afterwards. Without the variable the tests are skipped.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	migrationFile    = "002_workout_schema.sql"
	migrationVersion = "002_workout_schema"

	// Computed independently of the database functions.
	goldenInstructions = "v1:9c3ee442ef824736e773a11b0e9c3688ce676ee36809c6f85989f55e24b948d1"
	goldenVideo        = "v1:ddee86dbed8e260ea1a833ff6859dcd900d1c297a62abaa24eb5f0b67f8522f1"
)

var (
	adminURL     string
	templateName = fmt.Sprintf("dayoga_test_template_%d", os.Getpid())
	databaseID   atomic.Int64
)

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	adminURL = os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		return m.Run()
	}
	if err := checkTestURL(adminURL, os.Getenv("DATABASE_URL")); err != nil {
		fmt.Fprintln(os.Stderr, "refusing to run database tests:", err)
		return 1
	}
	// The runner reads ./migrations, so run from the repository root.
	if err := os.Chdir(filepath.Join("..", "..")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	ctx := context.Background()
	if err := adminExec(ctx, "CREATE DATABASE "+templateName); err != nil {
		fmt.Fprintln(os.Stderr, "create template:", err)
		return 1
	}
	defer func() { _ = adminExec(ctx, "DROP DATABASE IF EXISTS "+templateName+" WITH (FORCE)") }()
	conn, err := connect(ctx, templateName)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	err = apply(ctx, conn)
	_ = conn.Close(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "apply migrations:", err)
		return 1
	}
	return m.Run()
}

// checkTestURL refuses anything but a local server that is not the app database.
func checkTestURL(testURL, appURL string) error {
	config, err := pgx.ParseConfig(testURL)
	if err != nil {
		return errors.New("TEST_DATABASE_URL is not valid")
	}
	hosts := []string{config.Host}
	for _, fallback := range config.Fallbacks {
		hosts = append(hosts, fallback.Host)
	}
	for _, host := range hosts {
		ip := net.ParseIP(host)
		if !strings.HasPrefix(host, "/") && host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("TEST_DATABASE_URL must be a local address")
		}
	}
	if appURL == "" {
		return nil
	}
	app, err := pgx.ParseConfig(appURL)
	if testURL == appURL || (err == nil && app.Host == config.Host && app.Port == config.Port && app.Database == config.Database) {
		return errors.New("TEST_DATABASE_URL matches DATABASE_URL")
	}
	return nil
}

func connect(ctx context.Context, database string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig(adminURL)
	if err != nil {
		return nil, err
	}
	if database != "" {
		config.Database = database
	}
	return pgx.ConnectConfig(ctx, config)
}

func adminExec(ctx context.Context, sql string) error {
	conn, err := connect(ctx, "")
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

type database struct {
	*testing.T
	ctx  context.Context
	name string
	conn *pgx.Conn
}

// newDatabase creates a database from the template, or an empty one.
func newDatabase(t *testing.T, migrated bool) *database {
	t.Helper()
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	name := fmt.Sprintf("dayoga_test_%d_%d", os.Getpid(), databaseID.Add(1))
	source := "template0"
	if migrated {
		source = templateName
	}
	if err := adminExec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+source); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := adminExec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	d := &database{T: t, ctx: ctx, name: name}
	d.conn = d.connect()
	return d
}

func migrated(t *testing.T) *database {
	t.Helper()
	t.Parallel()
	return newDatabase(t, true)
}

func (d *database) connect() *pgx.Conn {
	d.Helper()
	conn, err := connect(d.ctx, d.name)
	if err != nil {
		d.Fatal(err)
	}
	d.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func (d *database) exec(sql string, args ...any) {
	d.Helper()
	if _, err := d.conn.Exec(d.ctx, sql, args...); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
}

// fails expects an error whose constraint name or message contains want.
func (d *database) fails(want, sql string, args ...any) {
	d.Helper()
	_, err := d.conn.Exec(d.ctx, sql, args...)
	d.wantError(err, want, sql)
}

func (d *database) wantError(err error, want, label string) {
	d.Helper()
	var pgErr *pgconn.PgError
	switch {
	case err == nil:
		d.Errorf("succeeded, want error %q\nSQL: %s", want, label)
	case !errors.As(err, &pgErr):
		d.Errorf("got %v, want database error %q", err, want)
	case pgErr.ConstraintName != want && !strings.Contains(pgErr.Message, want):
		d.Errorf("got %q (constraint %q), want %q\nSQL: %s", pgErr.Message, pgErr.ConstraintName, want, label)
	}
}

func value[T any](d *database, sql string, args ...any) T {
	d.Helper()
	var result T
	if err := d.conn.QueryRow(d.ctx, sql, args...).Scan(&result); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
	return result
}

func (d *database) isTrue(what, sql string, args ...any) {
	d.Helper()
	if !value[bool](d, sql, args...) {
		d.Errorf("not true: %s", what)
	}
}

func (d *database) user(name string) string {
	d.Helper()
	return value[string](d, `INSERT INTO app_users (email) VALUES ($1) RETURNING id::text`, name+"@example.test")
}

func (d *database) exercise(slug string) string {
	d.Helper()
	return value[string](d, `INSERT INTO exercises (slug) VALUES ($1) RETURNING id::text`, slug)
}

// draft inserts a complete, unreviewed version matching the golden fingerprints.
func (d *database) draft(exerciseID string, version int) string {
	d.Helper()
	return value[string](d, `INSERT INTO exercise_versions (
			exercise_id, version, name, purpose, instructions, common_mistakes, easier_modification,
			safety_note, equipment, video_uri, video_source_type, video_mime_type, video_duration_ms, video_checksum
		) VALUES ($1, $2, 'Arm raise', 'Warm up – shoulders', ARRAY['Stand tall', 'Raise both arms'], 'Rushing',
			'Raise one arm', 'Stop if you feel pain', ARRAY['no_equipment'], 'media://exercises/arm-raise/v1/demo',
			'self_created', 'video/mp4', 12000, repeat('0', 64)) RETURNING id::text`, exerciseID, version)
}

const (
	reviewInstructionsSQL = `UPDATE exercise_versions v SET instructions_reviewed_by = 'rev_k7m2',
		instructions_reviewed_at = clock_timestamp(),
		instructions_review_fingerprint = exercise_version_instructions_fingerprint(v) WHERE id = $1`
	reviewVideoSQL = `UPDATE exercise_versions v SET video_reviewed_by = 'rev_k7m2',
		video_reviewed_at = clock_timestamp(),
		video_review_fingerprint = exercise_version_video_fingerprint(v) WHERE id = $1`
	publishExerciseSQL = `UPDATE exercise_versions SET status = 'published', published_at = clock_timestamp() WHERE id = $1`
	reuseReviewSQL     = `UPDATE exercise_versions v SET instructions_reviewed_by = s.instructions_reviewed_by,
		instructions_reviewed_at = s.instructions_reviewed_at,
		instructions_review_fingerprint = s.instructions_review_fingerprint,
		instructions_review_source_version_id = s.id
		FROM exercise_versions s WHERE v.id = $1 AND s.id = $2`
	withdrawVideoSQL  = `SELECT withdraw_video($1, 'rights')`
	publishWorkoutSQL = `UPDATE workout_versions SET status = 'published', published_at = clock_timestamp() WHERE id = $1`
	retireWorkoutSQL  = `UPDATE workout_versions SET status = 'retired', retired_at = clock_timestamp() WHERE id = $1`
	startSessionSQL   = `INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id)
		SELECT $1, id, step_count, gen_random_uuid() FROM workout_versions WHERE id = $2 RETURNING id::text`
)

func (d *database) review(id string) {
	d.Helper()
	d.exec(reviewInstructionsSQL, id)
	d.exec(reviewVideoSQL, id)
}

func (d *database) published(exerciseID string, version int) string {
	d.Helper()
	id := d.draft(exerciseID, version)
	d.review(id)
	d.exec(publishExerciseSQL, id)
	return id
}

func (d *database) workout(slug string) string {
	d.Helper()
	return value[string](d, `INSERT INTO workouts (slug) VALUES ($1) RETURNING id::text`, slug)
}

func (d *database) workoutDraft(workoutID string, version int, exerciseVersions ...string) string {
	d.Helper()
	id := value[string](d, `INSERT INTO workout_versions
		(workout_id, version, title, description, category, level, planned_minutes, step_count)
		VALUES ($1, $2, 'Title', 'Description', 'strength', 'beginner', 20, greatest($3::int, 1)) RETURNING id::text`,
		workoutID, version, len(exerciseVersions))
	for i, exerciseVersion := range exerciseVersions {
		d.addExercise(id, i+1, exerciseVersion)
	}
	return id
}

func (d *database) addExercise(workoutVersion string, position int, exerciseVersion string) {
	d.Helper()
	d.exec(`INSERT INTO workout_version_exercises
		(workout_version_id, position, exercise_version_id, duration_seconds, sets, rest_seconds)
		VALUES ($1, $2, $3, 40, 2, 20)`, workoutVersion, position, exerciseVersion)
}

func (d *database) start(userID, workoutVersion string) string {
	d.Helper()
	return value[string](d, startSessionSQL, userID, workoutVersion)
}

// step updates a session as the API will: next revision, current time.
func stepSQL(set string) string {
	return `UPDATE workout_sessions SET revision = revision + 1, last_activity_at = clock_timestamp(), ` + set + ` WHERE id = $1`
}

const (
	advance  = `current_position = current_position + 1`
	pause    = `status = 'paused'`
	resume   = `status = 'in_progress'`
	complete = `status = 'completed', current_position = step_count + 1, ended_at = clock_timestamp()`
	abandon  = `status = 'abandoned', ended_at = clock_timestamp()`
)

// catalog is a published workout with three exercises and one user.
type catalog struct {
	user, exercise, exerciseVersion, workout, workoutVersion string
}

func (d *database) catalog(steps int) catalog {
	d.Helper()
	c := catalog{user: d.user("one"), exercise: d.exercise("arm-raise"), workout: d.workout("first")}
	c.exerciseVersion = d.published(c.exercise, 1)
	list := make([]string, steps)
	for i := range list {
		list[i] = c.exerciseVersion
	}
	c.workoutVersion = d.workoutDraft(c.workout, 1, list...)
	d.exec(publishWorkoutSQL, c.workoutVersion)
	return c
}

// schema describes every object a migration can add, for before/after checks.
func (d *database) schema() string {
	d.Helper()
	return value[string](d, `SELECT coalesce(string_agg(item, E'\n' ORDER BY item), '') FROM (
		SELECT 'relation ' || relname || ' ' || relkind::text FROM pg_class WHERE relnamespace = 'public'::regnamespace
		UNION ALL SELECT 'column ' || table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable
			FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT 'constraint ' || conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid)
			FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL SELECT 'trigger ' || pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal
		UNION ALL SELECT 'function ' || pg_get_functiondef(oid) FROM pg_proc WHERE pronamespace = 'public'::regnamespace
	) AS objects(item)`)
}

// ---------------------------------------------------------------------------
// Migration behaviour. These change directory, so they are not parallel.
// ---------------------------------------------------------------------------

// useMigrations runs the test in a temporary directory with the given files.
func useMigrations(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "migrations"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, "migrations", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

func readMigration(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("migrations", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

const profileData = `SELECT string_agg((to_jsonb(p) - 'adult_confirmed_at')::text, E'\n' ORDER BY user_id) FROM onboarding_profiles p`

// upgradeFixture applies only migration 001 and adds a minor and an adult.
func upgradeFixture(t *testing.T) (d *database, first, second string) {
	t.Helper()
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	first, second = readMigration(t, "001_initial_schema.sql"), readMigration(t, migrationFile)
	useMigrations(t, map[string]string{"001_initial_schema.sql": first})
	d = newDatabase(t, false)
	if err := apply(d.ctx, d.conn); err != nil {
		t.Fatal(err)
	}
	d.exec(`INSERT INTO onboarding_profiles (user_id, age_group, primary_goal, experience, preference, workout_duration, equipment)
		VALUES ($1, 'minor', 'general_fitness', 'beginner', 'both', '20', '{no_equipment}')`, d.user("minor"))
	d.exec(`INSERT INTO onboarding_profiles (user_id, age_group, age_range, height_cm, weight_kg, bmi, primary_goal,
			experience, preference, workout_duration, equipment)
		VALUES ($1, 'adult', '25–34', 170, 65, 22.5, 'general_fitness', 'beginner', 'yoga', '20', '{no_equipment}')`, d.user("adult"))
	return d, first, second
}

func TestUpgradePreservesProfiles(t *testing.T) {
	d, first, second := upgradeFixture(t)
	before := value[string](d, profileData)
	useMigrations(t, map[string]string{"001_initial_schema.sql": first, migrationFile: second})
	if err := apply(d.ctx, d.conn); err != nil {
		t.Fatal(err)
	}
	if after := value[string](d, profileData); after != before {
		t.Errorf("profiles changed:\n%s\n%s", before, after)
	}
	d.isTrue("all profiles start unconfirmed", `SELECT count(*) = 2 AND count(adult_confirmed_at) = 0 FROM onboarding_profiles`)
	d.exec(`UPDATE onboarding_profiles SET adult_confirmed_at = now() WHERE age_group = 'adult'`)
	d.fails("onboarding_adult_confirmation_valid", `UPDATE onboarding_profiles SET adult_confirmed_at = now() WHERE age_group = 'minor'`)
	d.fails("onboarding_adult_confirmation_valid", `UPDATE onboarding_profiles SET age_group = 'minor', age_range = NULL,
		height_cm = NULL, weight_kg = NULL, bmi = NULL WHERE age_group = 'adult'`)
}

func TestRunnerSkipsAppliedMigration(t *testing.T) {
	d := newDatabase(t, true)
	schema := d.schema()
	d.exec(`INSERT INTO workouts (slug) VALUES ('kept')`)
	appliedAt := value[time.Time](d, `SELECT applied_at FROM schema_migrations WHERE version = $1`, migrationVersion)
	if err := apply(d.ctx, d.conn); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !value[time.Time](d, `SELECT applied_at FROM schema_migrations WHERE version = $1`, migrationVersion).Equal(appliedAt) {
		t.Error("migration record was rewritten")
	}
	d.isTrue("one record per migration", `SELECT count(*) = 2 FROM schema_migrations`)
	d.isTrue("data is kept", `SELECT count(*) = 1 FROM workouts`)
	if d.schema() != schema {
		t.Error("schema changed on the second run")
	}
}

func TestDirectRerunFails(t *testing.T) {
	d := newDatabase(t, true)
	schema := d.schema()
	d.exec(`INSERT INTO workouts (slug) VALUES ('kept')`)
	tx, err := d.conn.Begin(d.ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(d.ctx, readMigration(t, migrationFile))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42P07" || pgErr.Message != `relation "workouts" already exists` {
		t.Errorf("got %v, want 42P07 for workouts", err)
	}
	if err := tx.Rollback(d.ctx); err != nil {
		t.Fatal(err)
	}
	if d.schema() != schema {
		t.Error("schema changed")
	}
	d.isTrue("data is kept", `SELECT count(*) = 1 FROM workouts`)
}

func TestFailedMigrationRollsBack(t *testing.T) {
	cases := []struct{ name, setup, suffix, want, cleanup string }{
		{"partway", `CREATE TABLE workout_sessions (marker INTEGER)`, "", `relation "workout_sessions" already exists`, `DROP TABLE workout_sessions`},
		{"at the end", "", "\nSELECT 1 / 0;\n", "division by zero", ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			d, first, second := upgradeFixture(t)
			if test.setup != "" {
				d.exec(test.setup)
			}
			schema, profiles := d.schema(), value[string](d, profileData)

			useMigrations(t, map[string]string{"001_initial_schema.sql": first, migrationFile: second + test.suffix})
			err := apply(d.ctx, d.conn)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "apply "+migrationVersion) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
			if d.schema() != schema {
				t.Error("failed migration left objects behind")
			}
			if value[string](d, profileData) != profiles {
				t.Error("failed migration changed profiles")
			}
			d.isTrue("only 001 is recorded", `SELECT array_agg(version) = '{001_initial_schema}' FROM schema_migrations`)

			if test.cleanup != "" {
				d.exec(test.cleanup)
			}
			useMigrations(t, map[string]string{"001_initial_schema.sql": first, migrationFile: second})
			if err := apply(d.ctx, d.conn); err != nil {
				t.Errorf("retry after removing the cause: %v", err)
			}
		})
	}
}

func TestMigrationFileStatements(t *testing.T) {
	if adminURL == "" {
		t.Chdir(filepath.Join("..", ".."))
	}
	sql := regexp.MustCompile(`(?m)--.*$`).ReplaceAllString(readMigration(t, migrationFile), "")
	for _, pattern := range []string{
		`IF\s+NOT\s+EXISTS\s+(public\.|[a-z_]+\s*\()`, `(TABLE|INDEX|COLUMN|FUNCTION|TRIGGER)\s+IF\b`, `OR\s+REPLACE`,
		`\bCOMMIT\b`, `\bROLLBACK\b`, `\bBEGIN\s*(;|TRANSACTION|WORK|ISOLATION)`, `START\s+TRANSACTION`, `CONCURRENTLY`,
	} {
		if found := regexp.MustCompile(`(?i)` + pattern).FindString(sql); found != "" {
			t.Errorf("migration contains %q", found)
		}
	}
}

func TestDatabaseURLGuard(t *testing.T) {
	const local = "postgres://postgres@127.0.0.1:5432/test"
	for _, test := range []struct {
		name, testURL, appURL string
		ok                    bool
	}{
		{"local", local, "", true},
		{"local with remote app", local, "postgres://u@db.example.com/app", true},
		{"remote", "postgres://u@db.example.com/test", "", false},
		{"remote fallback", "postgres://u@127.0.0.1,db.example.com/test", "", false},
		{"identical", local, local, false},
		{"same database, different text", local, "postgres://other:pw@127.0.0.1:5432/test?sslmode=disable", false},
	} {
		if err := checkTestURL(test.testURL, test.appURL); (err == nil) != test.ok {
			t.Errorf("%s: got %v", test.name, err)
		}
	}
}

// ---------------------------------------------------------------------------
// Constraints
// ---------------------------------------------------------------------------

func TestIdentityAndWorkoutConstraints(t *testing.T) {
	d := migrated(t)
	for _, slug := range []string{"", "Upper", "has space", "-lead", "trail-", "double--dash"} {
		d.fails("workouts_slug_format", `INSERT INTO workouts (slug) VALUES ($1)`, slug)
		d.fails("exercises_slug_format", `INSERT INTO exercises (slug) VALUES ($1)`, slug)
	}
	workout, exercise := d.workout("first"), d.exercise("arm-raise")
	d.fails("workouts_slug_unique", `INSERT INTO workouts (slug) VALUES ('first')`)
	d.fails("exercises_slug_unique", `INSERT INTO exercises (slug) VALUES ('arm-raise')`)

	version := d.published(exercise, 1)
	id := d.workoutDraft(workout, 1, version)
	for want, set := range map[string]string{
		"workout_versions_version_positive":         `version = 0`,
		"workout_versions_title_present":            `title = ' '`,
		"workout_versions_description_present":      `description = ''`,
		"workout_versions_level_valid":              `level = 'expert'`,
		"workout_versions_planned_minutes_positive": `planned_minutes = 0`,
		"workout_versions_step_count_valid":         `step_count = 0`,
	} {
		if want == "workout_versions_version_positive" {
			d.fails(want, `INSERT INTO workout_versions (workout_id, version, title, description, category, level, planned_minutes)
				VALUES ($1, 0, 'T', 'D', 'yoga', 'beginner', 1)`, workout)
			continue
		}
		d.fails(want, `UPDATE workout_versions SET `+set+` WHERE id = $1`, id)
	}
	d.fails("workout version identity cannot change", `UPDATE workout_versions SET version = 2 WHERE id = $1`, id)
	d.fails("workout version identity cannot change", `UPDATE workout_versions SET workout_id = $2 WHERE id = $1`, id, d.workout("elsewhere"))
	for _, category := range []string{"both", "not_sure", "combined", ""} {
		d.fails("workout_versions_category_valid", `UPDATE workout_versions SET category = $2 WHERE id = $1`, id, category)
	}
	for _, level := range []string{"beginner", "some_experience", "advanced"} {
		d.exec(`UPDATE workout_versions SET level = $2, category = 'yoga' WHERE id = $1`, id, level)
	}
	d.fails("workout_versions_version_unique", `INSERT INTO workout_versions
		(workout_id, version, title, description, category, level, planned_minutes) VALUES ($1, 1, 'T', 'D', 'yoga', 'beginner', 1)`, workout)
	d.fails("workout_versions_dates_match_status", `UPDATE workout_versions SET published_at = now() WHERE id = $1`, id)
	d.fails("workout_versions_dates_match_status", `UPDATE workout_versions SET status = 'published' WHERE id = $1`, id)

	d.exec(`UPDATE workout_versions SET step_count = 2 WHERE id = $1`, id)
	insert := `INSERT INTO workout_version_exercises
		(workout_version_id, position, exercise_version_id, duration_seconds, repetitions, sets, rest_seconds) VALUES ($1, `
	for _, test := range []struct{ values, want string }{
		{`0, $2, 40, NULL, 1, 0)`, "workout_version_exercises_position_positive"},
		{`1, $2, 40, NULL, 1, 0)`, "workout_version_exercises_pkey"},
		{`2, $2, 40, 10, 1, 0)`, "workout_version_exercises_one_target"},
		{`2, $2, NULL, NULL, 1, 0)`, "workout_version_exercises_one_target"},
		{`2, $2, 0, NULL, 1, 0)`, "workout_version_exercises_target_positive"},
		{`2, $2, NULL, 0, 1, 0)`, "workout_version_exercises_target_positive"},
		{`2, $2, 40, NULL, 0, 0)`, "workout_version_exercises_sets_positive"},
		{`2, $2, 40, NULL, 1, -1)`, "workout_version_exercises_rest_valid"},
	} {
		d.fails(test.want, insert+test.values, id, version)
	}
	d.exec(insert+`2, $2, NULL, 10, 1, 0)`, id, version)
	d.fails("workout_version_exercises_exercise_version_id_fkey", insert+`3, $2, 40, NULL, 1, 0)`, id, workout)

	d.fails("exercise_versions_exercise_id_fkey", `DELETE FROM exercises WHERE id = $1`, exercise)
	d.fails("workout_versions_workout_id_fkey", `DELETE FROM workouts WHERE id = $1`, workout)
}

func TestExerciseConstraints(t *testing.T) {
	d := migrated(t)
	id := d.draft(d.exercise("arm-raise"), 1)
	update := func(set string) string { return `UPDATE exercise_versions SET ` + set + ` WHERE id = $1` }

	for column, constraint := range map[string]string{
		"name": "name", "purpose": "purpose", "breathing_guidance": "breathing", "common_mistakes": "mistakes",
		"easier_modification": "modification", "safety_note": "safety_note", "video_rights_reference": "rights",
	} {
		for _, bad := range []string{`''`, `' '`, `' lead'`, `'trail '`, `E'line\n'`, `E'carriage\rreturn'`, `E'a\r\nb'`} {
			d.fails("exercise_versions_"+constraint+"_clean", update(column+` = `+bad), id)
		}
		d.exec(update(column+` = E'two  spaces\nand = a: line'`), id)
	}
	for _, bad := range []string{`'{}'`, `'{{a,b},{c,d}}'`} {
		d.fails("exercise_versions_instructions_valid", update(`instructions = `+bad), id)
	}
	for _, bad := range []string{`ARRAY['a', NULL]`, `ARRAY['a', '']`, `ARRAY[' a']`, `ARRAY[E'a\r']`} {
		d.fails("instruction steps must be non-blank", update(`instructions = `+bad), id)
	}
	for _, bad := range []string{`'{}'`, `'{unknown}'`, `'{no_equipment,chair_or_wall}'`, `'{light_weights,light_weights}'`,
		`'{chair_or_wall,NULL}'`, `'{NULL}'`, `'{{chair_or_wall},{light_weights}}'`} {
		d.fails("exercise_versions_equipment_valid", update(`equipment = `+bad), id)
	}
	d.exec(update(`equipment = '{chair_or_wall,resistance_band,light_weights}'`), id)

	for _, test := range []struct{ set, want string }{
		{`video_uri = 'https://example.test/a.mp4'`, "exercise_versions_video_uri_format"},
		{`video_uri = 'media://a?token=1'`, "exercise_versions_video_uri_format"},
		{`video_source_type = 'stock'`, "exercise_versions_video_source_valid"},
		{`video_source_type = 'licensed', video_rights_reference = NULL`, "exercise_versions_video_licence_has_rights"},
		{`video_mime_type = 'image/png'`, "exercise_versions_video_mime_format"},
		{`video_duration_ms = 0`, "exercise_versions_video_duration_positive"},
		{`video_checksum = 'abc'`, "exercise_versions_video_checksum_format"},
		{`video_checksum = NULL`, "exercise_versions_video_complete"},
		{`video_uri = NULL, video_source_type = NULL, video_mime_type = NULL, video_duration_ms = NULL, video_checksum = NULL,
			video_rights_reference = 'kept'`, "exercise_versions_video_complete"},
		{`instructions_reviewed_by = 'rev_k7m2'`, "instructions review does not match"},
		{`published_at = now()`, "exercise_versions_date_matches_status"},
		// Also breaks the date rule; PostgreSQL reports one of the two.
		{`status = 'retired'`, "violates check constraint"},
		{`video_withdrawn_at = now(), video_withdrawal_reason = 'rights'`, "exercise_versions_video_withdrawal_valid"},
		{`exercise_withdrawn_at = now(), exercise_withdrawal_reason = 'unsafe'`, "exercise_versions_exercise_withdrawal_valid"},
		{`version = 2`, "identity cannot change"},
	} {
		d.fails(test.want, update(test.set), id)
	}
	d.fails("exercise_versions_version_unique", `INSERT INTO exercise_versions (exercise_id, version, name)
		SELECT exercise_id, version, 'Copy' FROM exercise_versions WHERE id = $1`, id)
	d.fails("exercise_versions_version_positive", `INSERT INTO exercise_versions (exercise_id, version, name)
		SELECT exercise_id, 0, 'Copy' FROM exercise_versions WHERE id = $1`, id)

	// Constraints the triggers would otherwise reach first.
	d.exec(`ALTER TABLE exercise_versions DISABLE TRIGGER USER`)
	for _, test := range []struct{ set, want string }{
		{`instructions_reviewed_by = 'rev_k7m2'`, "exercise_versions_instructions_review_complete"},
		{`video_reviewed_by = 'rev_k7m2'`, "exercise_versions_video_review_complete"},
		{`instructions_reviewed_by = 'Jane', instructions_reviewed_at = now(), instructions_review_fingerprint = 'v1:' || repeat('0', 64)`,
			"exercise_versions_reviewer_format"},
		{`instructions_reviewed_by = 'rev_k7m2', instructions_reviewed_at = now(), instructions_review_fingerprint = 'v2:' || repeat('0', 64)`,
			"exercise_versions_fingerprint_format"},
		{`instructions_review_source_version_id = id`, "exercise_versions_review_source_valid"},
	} {
		d.fails(test.want, update(test.set), id)
	}
	other := d.draft(d.exercise("other"), 1)
	d.fails("exercise_versions_review_source_fkey", `UPDATE exercise_versions SET instructions_reviewed_by = 'rev_k7m2',
		instructions_reviewed_at = now(), instructions_review_fingerprint = 'v1:' || repeat('0', 64),
		instructions_review_source_version_id = $2 WHERE id = $1`, id, other)
}

// ---------------------------------------------------------------------------
// Fingerprints and reviews
// ---------------------------------------------------------------------------

const fingerprintsSQL = `SELECT exercise_version_instructions_fingerprint(v) || ' ' || exercise_version_video_fingerprint(v)
	FROM public.exercise_versions v WHERE id = $1`

func TestFingerprintValues(t *testing.T) {
	d := migrated(t)
	id := d.draft(d.exercise("arm-raise"), 1)
	want := goldenInstructions + " " + goldenVideo
	if got := value[string](d, fingerprintsSQL, id); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	size := value[int](d, `SELECT octet_length(convert_to(exercise_instructions_canonical(name, purpose, instructions,
		breathing_guidance, common_mistakes, easier_modification, safety_note, equipment), 'UTF8')) FROM exercise_versions WHERE id = $1`, id)
	if size != 288 {
		t.Errorf("canonical instructions are %d bytes, want 288", size)
	}

	other := &database{T: t, ctx: d.ctx, conn: d.connect()}
	for _, setting := range []string{`SET search_path = pg_catalog`, `SET DateStyle = 'German'`, `SET bytea_output = 'escape'`,
		`SET standard_conforming_strings = off`, `SET TimeZone = 'Asia/Kolkata'`, `SET client_encoding = 'LATIN1'`} {
		other.exec(setting)
		got := value[string](other, `SELECT public.exercise_version_instructions_fingerprint(v) || ' ' ||
			public.exercise_version_video_fingerprint(v) FROM public.exercise_versions v WHERE id = $1`, id)
		if got != want {
			t.Errorf("fingerprint changed after %s", setting)
		}
	}

	for _, test := range []struct{ sql, want string }{
		{`fingerprint_encode_text(NULL)`, "N"},
		{`fingerprint_encode_text('')`, "T0:"},
		{`fingerprint_encode_text('Rushing')`, "T7:Rushing"},
		{`fingerprint_encode_text('é')`, "T2:é"},
		{`fingerprint_encode_text_array(NULL)`, "N"},
		{`fingerprint_encode_text_array('{}')`, "A0:"},
		{`fingerprint_encode_text_array(ARRAY['ab', 'c'])`, "A2:T2:abT1:c"},
		{`fingerprint_encode_text_array(ARRAY['a', 'bc'])`, "A2:T1:aT2:bc"},
		{`fingerprint_encode_text_array(ARRAY[NULL]::text[])`, "A1:N"},
		{`fingerprint_encode_integer(12000)`, "I12000"},
		{`fingerprint_encode_integer(NULL)`, "N"},
	} {
		if got := value[string](d, `SELECT `+test.sql); got != test.want {
			t.Errorf("%s = %q, want %q", test.sql, got, test.want)
		}
	}
	d.isTrue("no video, no video fingerprint", `SELECT exercise_version_video_fingerprint(v) IS NULL FROM (
		SELECT (jsonb_populate_record(e, '{"video_uri": null}')).* FROM exercise_versions e WHERE id = $1) AS v`, id)
}

type contentChange struct{ column, set string }

var instructionChanges = []contentChange{
	{"name", `name = 'Arm raises'`},
	{"purpose", `purpose = 'Warm up'`},
	{"instructions", `instructions = ARRAY['Raise both arms', 'Stand tall']`},
	{"breathing_guidance", `breathing_guidance = 'Breathe in'`},
	{"common_mistakes", `common_mistakes = 'Rushing it'`},
	{"easier_modification", `easier_modification = 'Sit down'`},
	{"safety_note", `safety_note = 'Stop'`},
	{"equipment", `equipment = '{chair_or_wall}'`},
}

var videoChanges = []contentChange{
	{"video_uri", `video_uri = 'media://exercises/arm-raise/v2/demo'`},
	{"video_source_type", `video_source_type = 'ai_generated'`},
	{"video_rights_reference", `video_rights_reference = 'licence-1'`},
	{"video_mime_type", `video_mime_type = 'video/webm'`},
	{"video_duration_ms", `video_duration_ms = 12001`},
	{"video_checksum", `video_checksum = repeat('1', 64)`},
}

// Columns that are deliberately outside both fingerprints.
var uncoveredColumns = []string{
	"id", "exercise_id", "version", "status", "published_at", "created_at",
	"instructions_reviewed_by", "instructions_reviewed_at", "instructions_review_fingerprint", "instructions_review_source_version_id",
	"video_reviewed_by", "video_reviewed_at", "video_review_fingerprint",
	"video_withdrawn_at", "video_withdrawal_reason", "exercise_withdrawn_at", "exercise_withdrawal_reason",
}

func TestEveryExerciseColumnIsClassified(t *testing.T) {
	d := migrated(t)
	classified := append([]string{}, uncoveredColumns...)
	for _, change := range append(append([]contentChange{}, instructionChanges...), videoChanges...) {
		classified = append(classified, change.column)
	}
	sort.Strings(classified)
	actual := value[[]string](d, `SELECT array_agg(column_name::text ORDER BY column_name::text COLLATE "C")
		FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'exercise_versions'`)
	if strings.Join(actual, ",") != strings.Join(classified, ",") {
		t.Errorf("columns\n%v\nclassified\n%v", actual, classified)
	}
}

func TestContentChangesInvalidateReviews(t *testing.T) {
	check := func(change contentChange, instructionsChange bool) {
		t.Run(change.column, func(t *testing.T) {
			d := migrated(t)
			id := d.draft(d.exercise("arm-raise"), 1)
			d.review(id)
			before := strings.Fields(value[string](d, fingerprintsSQL, id))

			d.exec(`UPDATE exercise_versions SET `+change.set+` WHERE id = $1`, id)
			after := strings.Fields(value[string](d, fingerprintsSQL, id))
			if (before[0] != after[0]) != instructionsChange || before[1] == after[1] {
				t.Errorf("unexpected fingerprint change: %v -> %v", before, after)
			}
			d.isTrue("video review is cleared", `SELECT num_nonnulls(video_reviewed_by, video_reviewed_at, video_review_fingerprint) = 0
				FROM exercise_versions WHERE id = $1`, id)
			kept := value[bool](d, `SELECT num_nonnulls(instructions_reviewed_by, instructions_reviewed_at, instructions_review_fingerprint) = 3
				FROM exercise_versions WHERE id = $1`, id)
			if kept == instructionsChange {
				t.Errorf("instructions review kept = %v", kept)
			}

			d.fails("publishing requires instructions and video reviews", publishExerciseSQL, id)
			if instructionsChange {
				d.fails("instructions review does not match", `UPDATE exercise_versions SET instructions_reviewed_by = 'rev_k7m2',
					instructions_reviewed_at = clock_timestamp(), instructions_review_fingerprint = $2 WHERE id = $1`, id, before[0])
				d.exec(reviewInstructionsSQL, id)
			}
			d.fails("video review does not match", `UPDATE exercise_versions SET video_reviewed_by = 'rev_k7m2',
				video_reviewed_at = clock_timestamp(), video_review_fingerprint = $2 WHERE id = $1`, id, before[1])
			d.exec(reviewVideoSQL, id)
			d.exec(publishExerciseSQL, id)
		})
	}
	for _, change := range instructionChanges {
		check(change, true)
	}
	for _, change := range videoChanges {
		check(change, false)
	}
}

func TestReviewGuards(t *testing.T) {
	d := migrated(t)
	exercise := d.exercise("arm-raise")
	id := d.draft(exercise, 1)
	reviews := `SELECT num_nonnulls(instructions_reviewed_by, video_reviewed_by) = 2 FROM exercise_versions WHERE id = $1`

	d.fails("reviews must be recorded after the draft is saved", `INSERT INTO exercise_versions
		(exercise_id, version, name, instructions_reviewed_by) VALUES ($1, 2, 'New', 'rev_k7m2')`, exercise)
	d.fails("instructions review date is in the future", `UPDATE exercise_versions v SET instructions_reviewed_by = 'rev_k7m2',
		instructions_reviewed_at = now() + interval '1 day',
		instructions_review_fingerprint = exercise_version_instructions_fingerprint(v) WHERE id = $1`, id)
	d.fails("video review date is in the future", `UPDATE exercise_versions v SET video_reviewed_by = 'rev_k7m2',
		video_reviewed_at = now() + interval '1 day', video_review_fingerprint = exercise_version_video_fingerprint(v) WHERE id = $1`, id)

	d.review(id)
	d.exec(`UPDATE exercise_versions SET name = name, video_uri = video_uri, instructions = instructions WHERE id = $1`, id)
	d.isTrue("an unchanged update keeps both reviews", reviews, id)
	d.fails("content and reviews cannot change in the same update", `UPDATE exercise_versions SET name = 'Other',
		instructions_reviewed_at = clock_timestamp() WHERE id = $1`, id)
	d.fails("content and reviews cannot change in the same update", `UPDATE exercise_versions SET video_duration_ms = 5,
		video_reviewed_at = clock_timestamp() WHERE id = $1`, id)
	d.isTrue("rejected updates keep both reviews", reviews, id)

	// Back to NULL is a change too.
	for _, set := range []string{`breathing_guidance = 'In'`, `breathing_guidance = NULL`, `video_rights_reference = 'x'`, `video_rights_reference = NULL`} {
		d.exec(`UPDATE exercise_versions SET `+set+` WHERE id = $1`, id)
		d.isTrue("video review is cleared by "+set, `SELECT video_reviewed_by IS NULL FROM exercise_versions WHERE id = $1`, id)
		d.review(id)
	}

	// The fingerprint alone must stop publication when nothing clears reviews.
	d.exec(`ALTER TABLE exercise_versions DISABLE TRIGGER exercise_versions_b_reviews`)
	d.exec(`UPDATE exercise_versions SET video_duration_ms = 5 WHERE id = $1`, id)
	d.isTrue("stale reviews are still present", reviews, id)
	d.fails("video review does not match", publishExerciseSQL, id)
	d.exec(`UPDATE exercise_versions SET video_duration_ms = 12000, name = 'Other' WHERE id = $1`, id)
	d.fails("instructions review does not match", publishExerciseSQL, id)
}

func TestReviewReuse(t *testing.T) {
	reuse := func(name string, run func(d *database, exercise, first, second string)) {
		t.Run(name, func(t *testing.T) {
			d := migrated(t)
			exercise := d.exercise("arm-raise")
			run(d, exercise, d.published(exercise, 1), d.draft(exercise, 2))
		})
	}
	sameProvenance := `SELECT v.instructions_reviewed_by = s.instructions_reviewed_by AND v.instructions_reviewed_at = s.instructions_reviewed_at
		AND v.instructions_review_fingerprint = s.instructions_review_fingerprint AND v.instructions_review_source_version_id = s.id
		AND v.status = 'published' AND v.video_reviewed_at > s.video_reviewed_at
		FROM exercise_versions v, exercise_versions s WHERE v.id = $1 AND s.id = $2`

	reuse("after a video withdrawal", func(d *database, exercise, first, second string) {
		d.exec(withdrawVideoSQL, first)
		d.exec(`UPDATE exercise_versions SET video_uri = 'media://exercises/arm-raise/v2/demo' WHERE id = $1`, second)
		d.exec(reuseReviewSQL, second, first)
		d.fails("publishing requires instructions and video reviews", publishExerciseSQL, second)
		d.exec(reviewVideoSQL, second)
		d.exec(publishExerciseSQL, second)
		d.isTrue("original reviewer, date and source are kept", sameProvenance, second, first)

		third := d.draft(exercise, 3)
		d.fails("review source must hold the original review", reuseReviewSQL, third, second)
		d.exec(reuseReviewSQL, third, first)
		d.exec(reviewVideoSQL, third)
		d.exec(publishExerciseSQL, third)
		d.isTrue("later versions point at the original", sameProvenance, third, first)
	})
	for _, reason := range []string{"unsafe", "incorrect", "other"} {
		reuse("blocked after withdrawal as "+reason, func(d *database, exercise, first, second string) {
			d.exec(`SELECT withdraw_exercise($1, $2)`, exercise, reason)
			d.fails("instructions review predates an exercise withdrawal", reuseReviewSQL, second, first)
			d.review(second)
			d.exec(publishExerciseSQL, second)
		})
	}
	reuse("blocked by withdrawal before publishing", func(d *database, exercise, first, second string) {
		d.exec(reuseReviewSQL, second, first)
		d.exec(reviewVideoSQL, second)
		d.exec(`SELECT withdraw_exercise($1, 'unsafe')`, exercise)
		d.fails("instructions review predates an exercise withdrawal", publishExerciseSQL, second)
		d.exec(`UPDATE exercise_versions SET instructions_review_source_version_id = NULL, instructions_reviewed_by = NULL,
			instructions_reviewed_at = NULL, instructions_review_fingerprint = NULL WHERE id = $1`, second)
		d.exec(reviewInstructionsSQL, second)
		d.fails("video needs a fresh review", publishExerciseSQL, second)
		d.exec(reviewVideoSQL, second)
		d.exec(publishExerciseSQL, second)
	})
	reuse("invalid sources", func(d *database, exercise, first, second string) {
		third := d.draft(exercise, 3)
		d.exec(reviewInstructionsSQL, third)
		d.fails("review source must be published", reuseReviewSQL, second, third)
		d.fails("review source must be a version of the same exercise", reuseReviewSQL, second, d.published(d.exercise("other"), 1))

		copyReview := func(by, at, source string) string {
			return `UPDATE exercise_versions v SET instructions_reviewed_by = ` + by + `, instructions_reviewed_at = ` + at + `,
				instructions_review_fingerprint = s.instructions_review_fingerprint, instructions_review_source_version_id = ` + source + `
				FROM exercise_versions s WHERE v.id = $1 AND s.id = $2`
		}
		const by, at = `s.instructions_reviewed_by`, `s.instructions_reviewed_at`
		d.fails("must keep the original reviewer", copyReview(`'rev_other'`, at, `s.id`), second, first)
		d.fails("must keep the original reviewer", copyReview(by, `clock_timestamp()`, `s.id`), second, first)
		d.fails("must name its source version", copyReview(by, at, `NULL`), second, first)
	})
	reuse("changed content", func(d *database, exercise, first, second string) {
		for _, change := range instructionChanges {
			tx, err := d.conn.Begin(d.ctx)
			if err != nil {
				d.Fatal(err)
			}
			if _, err := tx.Exec(d.ctx, `UPDATE exercise_versions SET `+change.set+` WHERE id = $1`, second); err != nil {
				d.Fatal(err)
			}
			_, err = tx.Exec(d.ctx, reuseReviewSQL, second, first)
			d.wantError(err, "instructions review does not match", change.column)
			_ = tx.Rollback(d.ctx)
		}
		d.exec(reuseReviewSQL, second, first)
		d.exec(`UPDATE exercise_versions SET name = 'Other' WHERE id = $1`, second)
		d.isTrue("changing text clears the review and its source", `SELECT num_nonnulls(instructions_reviewed_by, instructions_reviewed_at,
			instructions_review_fingerprint, instructions_review_source_version_id) = 0 FROM exercise_versions WHERE id = $1`, second)
	})
	reuse("video review cannot be reused", func(d *database, exercise, first, second string) {
		d.exec(reuseReviewSQL, second, first)
		for _, at := range []string{`s.video_reviewed_at`, `s.video_reviewed_at - interval '1 day'`} {
			d.fails("video needs a fresh review", `UPDATE exercise_versions v SET video_reviewed_by = s.video_reviewed_by,
				video_reviewed_at = `+at+`, video_review_fingerprint = s.video_review_fingerprint
				FROM exercise_versions s WHERE v.id = $1 AND s.id = $2`, second, first)
		}
	})
}

// ---------------------------------------------------------------------------
// Publishing, protection and withdrawal
// ---------------------------------------------------------------------------

func TestExercisePublishing(t *testing.T) {
	d := migrated(t)
	exercise := d.exercise("arm-raise")
	version := 0
	for _, column := range []string{"purpose", "instructions", "common_mistakes", "easier_modification", "safety_note", "equipment"} {
		version++
		id := d.draft(exercise, version)
		d.exec(`UPDATE exercise_versions SET `+column+` = NULL WHERE id = $1`, id)
		d.review(id)
		d.fails("exercise_versions_published_complete", publishExerciseSQL, id)
	}

	version++
	noVideo := d.draft(exercise, version)
	d.exec(`UPDATE exercise_versions SET video_uri = NULL, video_source_type = NULL, video_mime_type = NULL,
		video_duration_ms = NULL, video_checksum = NULL WHERE id = $1`, noVideo)
	d.exec(reviewInstructionsSQL, noVideo)
	d.fails("publishing requires instructions and video reviews", publishExerciseSQL, noVideo)
	d.fails("exercise_versions_video_review_complete", `UPDATE exercise_versions SET video_reviewed_by = 'rev_k7m2',
		video_reviewed_at = clock_timestamp() WHERE id = $1`, noVideo)

	version++
	id := d.draft(exercise, version)
	d.fails("publishing requires instructions and video reviews", publishExerciseSQL, id)
	d.exec(reviewInstructionsSQL, id)
	d.fails("publishing requires instructions and video reviews", publishExerciseSQL, id)
	d.exec(reviewVideoSQL, id)
	d.fails("exercise_versions_reviewed_before_published", `UPDATE exercise_versions SET status = 'published',
		published_at = now() - interval '1 day' WHERE id = $1`, id)
	d.fails("publishing cannot change exercise content", `UPDATE exercise_versions SET status = 'published',
		published_at = clock_timestamp(), name = 'Other' WHERE id = $1`, id)
	d.isTrue("breathing guidance is empty", `SELECT breathing_guidance IS NULL FROM exercise_versions WHERE id = $1`, id)
	d.exec(publishExerciseSQL, id)

	version++
	licensed := d.draft(exercise, version)
	d.exec(`UPDATE exercise_versions SET video_source_type = 'licensed', video_rights_reference = 'licence-1' WHERE id = $1`, licensed)
	d.review(licensed)
	d.exec(publishExerciseSQL, licensed)

	d.fails("must start as drafts", `INSERT INTO exercise_versions (exercise_id, version, name, status, published_at)
		VALUES ($1, 99, 'New', 'published', now())`, exercise)
}

func TestWorkoutPublishing(t *testing.T) {
	d := migrated(t)
	exercise := d.exercise("arm-raise")
	good, unpublished := d.published(exercise, 1), d.draft(exercise, 2)
	workout := d.workout("first")
	const badPositions = "positions must run from 1 to step_count"

	d.fails(badPositions, publishWorkoutSQL, d.workoutDraft(workout, 1))
	gap := d.workoutDraft(workout, 2, good)
	d.addExercise(gap, 3, good)
	d.exec(`UPDATE workout_versions SET step_count = 2 WHERE id = $1`, gap)
	d.fails(badPositions, publishWorkoutSQL, gap)
	late := d.workoutDraft(workout, 3)
	d.addExercise(late, 2, good)
	d.fails(badPositions, publishWorkoutSQL, late)
	wrong := d.workoutDraft(workout, 4, good, good)
	d.exec(`UPDATE workout_versions SET step_count = 3 WHERE id = $1`, wrong)
	d.fails(badPositions, publishWorkoutSQL, wrong)
	d.exec(`UPDATE workout_versions SET step_count = NULL WHERE id = $1`, wrong)
	d.fails(badPositions, publishWorkoutSQL, wrong)

	const badExercise = "unpublished or withdrawn exercise"
	d.fails(badExercise, publishWorkoutSQL, d.workoutDraft(workout, 5, good, unpublished))
	d.fails("must start as drafts", `INSERT INTO workout_versions (workout_id, version, title, description, category, level,
		planned_minutes, step_count, status, published_at) VALUES ($1, 90, 'T', 'D', 'yoga', 'beginner', 1, 1, 'published', now())`, workout)

	first, second := d.workoutDraft(workout, 6, good), d.workoutDraft(workout, 7, good, good)
	d.fails("can only be published", retireWorkoutSQL, first)
	d.exec(publishWorkoutSQL, first)
	d.fails("workout_versions_one_published_idx", publishWorkoutSQL, second)
	d.exec(retireWorkoutSQL, first)
	d.exec(publishWorkoutSQL, second)

	withdrawnVideo := d.published(d.exercise("video"), 1)
	d.exec(withdrawVideoSQL, withdrawnVideo)
	d.fails(badExercise, publishWorkoutSQL, d.workoutDraft(workout, 8, withdrawnVideo))
	unsafe := d.exercise("unsafe")
	withdrawn := d.published(unsafe, 1)
	d.exec(`SELECT withdraw_exercise($1, 'unsafe')`, unsafe)
	d.fails(badExercise, publishWorkoutSQL, d.workoutDraft(workout, 9, withdrawn))
}

func TestPublishedContentIsProtected(t *testing.T) {
	d := migrated(t)
	c := d.catalog(2)
	for _, change := range append(append([]contentChange{}, instructionChanges...), videoChanges...) {
		d.fails("published exercise versions cannot be edited", `UPDATE exercise_versions SET `+change.set+` WHERE id = $1`, c.exerciseVersion)
	}
	for _, set := range []string{`status = 'draft', published_at = NULL`, `instructions_reviewed_by = 'rev_other'`, `video_reviewed_at = now()`, `created_at = now()`} {
		d.fails("published exercise versions cannot be edited", `UPDATE exercise_versions SET `+set+` WHERE id = $1`, c.exerciseVersion)
	}
	d.fails("cannot be deleted", `DELETE FROM exercise_versions WHERE id = $1`, c.exerciseVersion)

	for _, set := range []string{`title = 'Other'`, `category = 'yoga'`, `planned_minutes = 5`, `step_count = 1`, `status = 'draft', published_at = NULL`} {
		d.fails("can only be retired", `UPDATE workout_versions SET `+set+` WHERE id = $1`, c.workoutVersion)
	}
	d.fails("can only be retired", `UPDATE workout_versions SET status = 'retired', retired_at = clock_timestamp(), title = 'Other' WHERE id = $1`, c.workoutVersion)
	d.fails("cannot be deleted", `DELETE FROM workout_versions WHERE id = $1`, c.workoutVersion)

	const list = "exercise list can only change while the workout is a draft"
	d.fails(list, `INSERT INTO workout_version_exercises VALUES ($1, 3, $2, 40, NULL, 1, 0)`, c.workoutVersion, c.exerciseVersion)
	d.fails(list, `UPDATE workout_version_exercises SET sets = 9 WHERE workout_version_id = $1`, c.workoutVersion)
	d.fails(list, `DELETE FROM workout_version_exercises WHERE workout_version_id = $1`, c.workoutVersion)
	draft := d.workoutDraft(c.workout, 2, c.exerciseVersion)
	d.fails(list, `UPDATE workout_version_exercises SET workout_version_id = $2, position = 9 WHERE workout_version_id = $1`, draft, c.workoutVersion)

	d.exec(retireWorkoutSQL, c.workoutVersion)
	d.fails("can only be retired", `UPDATE workout_versions SET status = 'published', retired_at = NULL WHERE id = $1`, c.workoutVersion)
	d.fails(list, `DELETE FROM workout_version_exercises WHERE workout_version_id = $1`, c.workoutVersion)

	// Drafts stay editable and removable.
	d.exec(`DELETE FROM workout_version_exercises WHERE workout_version_id = $1`, draft)
	d.exec(`DELETE FROM workout_versions WHERE id = $1`, draft)
	d.exec(`DELETE FROM exercise_versions WHERE id = $1`, d.draft(c.exercise, 2))
}

func TestWithdrawal(t *testing.T) {
	d := migrated(t)
	exercise, other := d.exercise("arm-raise"), d.exercise("other")
	first, second := d.published(exercise, 1), d.published(exercise, 2)
	draft, unrelated := d.draft(exercise, 3), d.published(other, 1)
	partial := `UPDATE exercise_versions SET exercise_withdrawn_at = clock_timestamp(), exercise_withdrawal_reason = 'unsafe' WHERE id = $1`

	d.fails("must be withdrawn together", partial, first)
	d.fails("exercise_versions_exercise_withdrawal_valid", `SELECT withdraw_exercise($1, 'boring')`, exercise)
	const onlyFunction = "only be withdrawn through withdraw_video"
	for _, set := range []string{`video_withdrawn_at = clock_timestamp(), video_withdrawal_reason = 'rights'`,
		`video_withdrawn_at = clock_timestamp()`, `video_withdrawal_reason = 'rights'`} {
		d.fails(onlyFunction, `UPDATE exercise_versions SET `+set+` WHERE id = $1`, first)
	}
	d.fails("exercise_versions_video_withdrawal_valid", `SELECT withdraw_video($1, 'boring')`, first)
	d.fails("exercise_versions_video_withdrawal_valid", `SELECT withdraw_video($1, NULL)`, first)
	d.fails("no published exercise version", `SELECT withdraw_video($1, 'rights')`, draft)
	d.fails("no published exercise version", `SELECT withdraw_video($1, 'rights')`, exercise)
	d.fails("withdrawal date is in the future", `UPDATE exercise_versions SET exercise_withdrawn_at = now() + interval '1 day',
		exercise_withdrawal_reason = 'unsafe' WHERE exercise_id = $1 AND status = 'published'`, exercise)
	d.fails("no published versions", `SELECT withdraw_exercise($1, 'unsafe')`, d.exercise("empty"))
	d.isTrue("rejected withdrawals change nothing", `SELECT count(exercise_withdrawn_at) + count(video_withdrawn_at) = 0 FROM exercise_versions`)

	// The permission withdraw_video gives itself does not extend to other rows.
	tx, err := d.conn.Begin(d.ctx)
	if err != nil {
		t.Fatal(err)
	}
	d.in(tx, withdrawVideoSQL, first)
	_, err = tx.Exec(d.ctx, `UPDATE exercise_versions SET video_withdrawn_at = clock_timestamp(),
		video_withdrawal_reason = 'rights' WHERE id = $1`, second)
	d.wantError(err, onlyFunction, "direct update after withdraw_video")
	_ = tx.Rollback(d.ctx)

	if count := value[int](d, withdrawVideoSQL, first); count != 1 {
		t.Errorf("withdrew %d videos, want 1", count)
	}
	withdrawnAt := value[time.Time](d, `SELECT video_withdrawn_at FROM exercise_versions WHERE id = $1`, first)
	if count := value[int](d, `SELECT withdraw_video($1, 'other')`, first); count != 0 {
		t.Errorf("repeat withdrew %d videos, want 0", count)
	}
	d.isTrue("repeating keeps the first time and reason", `SELECT video_withdrawn_at = $2 AND video_withdrawal_reason = 'rights'
		FROM exercise_versions WHERE id = $1`, first, withdrawnAt)
	d.isTrue("video withdrawal affects one version only", `SELECT count(video_withdrawn_at) = 1 AND count(exercise_withdrawn_at) = 0 FROM exercise_versions`)
	if count := value[int](d, `SELECT withdraw_exercise($1, 'unsafe')`, exercise); count != 2 {
		t.Errorf("withdrew %d versions, want 2", count)
	}
	d.isTrue("both published versions share one time and reason", `SELECT count(*) = 2 AND count(DISTINCT exercise_withdrawn_at) = 1
		AND min(exercise_withdrawal_reason) = 'unsafe' AND max(exercise_withdrawal_reason) = 'unsafe'
		FROM exercise_versions WHERE id IN ($1, $2) AND exercise_withdrawn_at IS NOT NULL`, first, second)
	d.isTrue("the draft and other exercises are untouched", `SELECT count(exercise_withdrawn_at) = 0 FROM exercise_versions WHERE id IN ($1, $2)`, draft, unrelated)
	d.isTrue("references are kept", `SELECT count(video_uri) = 2 AND count(instructions) = 2 FROM exercise_versions WHERE id IN ($1, $2)`, first, second)
	if count := value[int](d, `SELECT withdraw_exercise($1, 'unsafe')`, exercise); count != 0 {
		t.Errorf("repeat withdrew %d versions, want 0", count)
	}
	for _, set := range []string{`exercise_withdrawn_at = NULL, exercise_withdrawal_reason = NULL`, `exercise_withdrawal_reason = 'other'`,
		`video_withdrawn_at = NULL, video_withdrawal_reason = NULL`} {
		d.fails("withdrawals cannot be changed or undone", `UPDATE exercise_versions SET `+set+` WHERE id = $1`, first)
	}

	d.review(draft)
	d.exec(publishExerciseSQL, draft)
	d.isTrue("a corrected version is usable", `SELECT exercise_withdrawn_at IS NULL FROM exercise_versions WHERE id = $1`, draft)
	if count := value[int](d, `SELECT withdraw_exercise($1, 'incorrect')`, exercise); count != 1 {
		t.Errorf("second withdrawal affected %d versions, want 1", count)
	}

	tx, err = d.conn.BeginTx(d.ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(d.ctx, `SELECT withdraw_exercise($1, 'unsafe')`, other)
	d.wantError(err, "READ COMMITTED", "withdraw at repeatable read")
	_ = tx.Rollback(d.ctx)

	// The table itself still rejects a withdrawal dated before publication.
	d.exec(`ALTER TABLE exercise_versions DISABLE TRIGGER USER`)
	d.fails("exercise_versions_video_withdrawal_valid", `UPDATE exercise_versions SET video_withdrawn_at = published_at - interval '1 day',
		video_withdrawal_reason = 'rights' WHERE id = $1`, unrelated)
}

func TestFuturePublicationDatesAreRejected(t *testing.T) {
	d := migrated(t)
	exercise := d.exercise("arm-raise")
	const future = "publication date is in the future"
	publish := func(table, at string) string {
		return `UPDATE ` + table + ` SET status = 'published', published_at = ` + at + ` WHERE id = $1`
	}
	stillDraft := func(table, id string) {
		d.isTrue("still a draft", `SELECT status = 'draft' AND published_at IS NULL FROM `+table+` WHERE id = $1`, id)
	}

	first := d.draft(exercise, 1)
	d.review(first)
	for _, at := range []string{`clock_timestamp() + interval '1 minute'`, `now() + interval '1 year'`, `'infinity'`} {
		d.fails(future, publish("exercise_versions", at), first)
	}
	stillDraft("exercise_versions", first)
	// The earliest valid date is the later of the two reviews.
	d.exec(publish("exercise_versions", `greatest(instructions_reviewed_at, video_reviewed_at)`), first)
	second := d.draft(exercise, 2)
	d.review(second)
	d.exec(publish("exercise_versions", `clock_timestamp()`), second)

	workout := d.workout("first")
	version := d.workoutDraft(workout, 1, first)
	for _, at := range []string{`clock_timestamp() + interval '1 minute'`, `'infinity'`} {
		d.fails(future, publish("workout_versions", at), version)
	}
	stillDraft("workout_versions", version)
	d.exec(publish("workout_versions", `now() - interval '1 day'`), version)
	d.exec(publish("workout_versions", `clock_timestamp()`), d.workoutDraft(d.workout("second"), 1, second))

	// Everything published can be withdrawn and retired straight away.
	d.exec(withdrawVideoSQL, second)
	d.exec(withdrawSQL, exercise)
	d.exec(retireWorkoutSQL, version)
}

func TestRequiredIndexes(t *testing.T) {
	d := migrated(t)
	for name, definition := range map[string]string{
		"workout_sessions_history_idx":           "public.workout_sessions USING btree (user_id, ended_at)",
		"workout_version_exercises_exercise_idx": "public.workout_version_exercises USING btree (exercise_version_id)",
	} {
		got := value[string](d, `SELECT coalesce(max(indexdef), 'missing') FROM pg_indexes WHERE schemaname = 'public' AND indexname = $1`, name)
		if want := "CREATE INDEX " + name + " ON " + definition; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

func TestSessionTransitions(t *testing.T) {
	d := migrated(t)
	c := d.catalog(3)
	states := []string{"in_progress", "paused", "completed", "abandoned"}
	allowed := map[string]bool{ // from/position/to/position on a three-step workout
		"in_progress/1/paused/1": true, "in_progress/2/paused/2": true, "in_progress/3/paused/3": true,
		"paused/1/in_progress/1": true, "paused/2/in_progress/2": true, "paused/3/in_progress/3": true,
		"in_progress/1/in_progress/2": true, "in_progress/2/in_progress/3": true,
		"in_progress/3/completed/4": true, // paused sessions must resume first
		"in_progress/1/abandoned/1": true, "in_progress/2/abandoned/2": true, "in_progress/3/abandoned/3": true,
		"paused/1/abandoned/1": true, "paused/2/abandoned/2": true, "paused/3/abandoned/3": true,
		// Activity without movement is harmless.
		"in_progress/1/in_progress/1": true, "in_progress/2/in_progress/2": true, "in_progress/3/in_progress/3": true,
		"paused/1/paused/1": true, "paused/2/paused/2": true, "paused/3/paused/3": true,
	}
	tried := 0
	for _, from := range states {
		for fromPosition := 1; fromPosition <= 4; fromPosition++ {
			if (from == "completed") != (fromPosition == 4) {
				continue
			}
			for _, to := range states {
				for toPosition := 0; toPosition <= 5; toPosition++ {
					tried++
					func() {
						tx, err := d.conn.Begin(d.ctx)
						if err != nil {
							t.Fatal(err)
						}
						defer tx.Rollback(d.ctx)
						var id string
						if err := tx.QueryRow(d.ctx, startSessionSQL, c.user, c.workoutVersion).Scan(&id); err != nil {
							t.Fatal(err)
						}
						var steps []string
						for i := 1; i < min(fromPosition, 3); i++ {
							steps = append(steps, advance)
						}
						switch from {
						case "paused":
							steps = append(steps, pause)
						case "completed":
							steps = append(steps, complete)
						case "abandoned":
							steps = append(steps, abandon)
						}
						for _, step := range steps {
							if _, err := tx.Exec(d.ctx, stepSQL(step), id); err != nil {
								t.Fatal(err)
							}
						}
						_, err = tx.Exec(d.ctx, `UPDATE workout_sessions SET revision = revision + 1, last_activity_at = clock_timestamp(),
							status = $2::text, current_position = $3,
							ended_at = CASE WHEN $2::text IN ('completed', 'abandoned') THEN clock_timestamp() END WHERE id = $1`, id, to, toPosition)
						key := fmt.Sprintf("%s/%d/%s/%d", from, fromPosition, to, toPosition)
						if (err == nil) != allowed[key] {
							t.Errorf("%s: allowed = %v, want %v (%v)", key, err == nil, allowed[key], err)
						}
					}()
				}
			}
		}
	}
	if tried != 240 {
		t.Errorf("tried %d combinations, want 240", tried)
	}
}

func TestPausedSessionMustResumeToComplete(t *testing.T) {
	d := migrated(t)
	c := d.catalog(3)
	id := d.start(c.user, c.workoutVersion)
	for _, step := range []string{advance, advance, pause} {
		d.exec(stepSQL(step), id)
	}
	session := `SELECT to_jsonb(s)::text FROM workout_sessions s WHERE id = $1`
	before := value[string](d, session, id)
	d.fails("sessions can only be completed while in progress", stepSQL(complete), id)
	if after := value[string](d, session, id); after != before {
		t.Errorf("rejected completion changed the session:\n%s\n%s", before, after)
	}
	d.isTrue("still paused at the final exercise", `SELECT status = 'paused' AND current_position = step_count
		AND ended_at IS NULL FROM workout_sessions WHERE id = $1`, id)

	d.exec(stepSQL(resume), id)
	d.exec(stepSQL(complete), id)
	d.isTrue("completed after resuming", `SELECT status = 'completed' AND current_position = step_count + 1
		AND ended_at IS NOT NULL FROM workout_sessions WHERE id = $1`, id)

	// Abandoning does not require resuming.
	id = d.start(c.user, c.workoutVersion)
	d.exec(stepSQL(pause), id)
	d.exec(stepSQL(abandon), id)
	d.isTrue("abandoned while paused", `SELECT status = 'abandoned' AND ended_at IS NOT NULL FROM workout_sessions WHERE id = $1`, id)
}

func TestSessionRules(t *testing.T) {
	d := migrated(t)
	c := d.catalog(3)
	id := d.start(c.user, c.workoutVersion)
	d.isTrue("sessions start at the first exercise", `SELECT status = 'in_progress' AND current_position = 1 AND revision = 1
		AND ended_at IS NULL FROM workout_sessions WHERE id = $1`, id)

	d.fails("revision must increase by one", `UPDATE workout_sessions SET current_position = 2 WHERE id = $1`, id)
	d.fails("revision must increase by one", `UPDATE workout_sessions SET current_position = 2, revision = 3 WHERE id = $1`, id)
	d.fails("activity cannot move backward", `UPDATE workout_sessions SET revision = 2, last_activity_at = last_activity_at - interval '1 second' WHERE id = $1`, id)
	d.fails("sessions_ended_at_matches_status", stepSQL(`ended_at = clock_timestamp()`), id)
	d.fails("sessions_ended_at_matches_status", stepSQL(`status = 'abandoned'`), id)
	second := d.user("two")
	for _, set := range []string{`user_id = '` + second + `'`, `started_at = started_at - interval '1 day'`, `start_request_id = gen_random_uuid()`, `step_count = 2`} {
		d.fails("session identity cannot change", stepSQL(set), id)
	}

	start := func(userID string) error {
		_, err := d.conn.Exec(d.ctx, startSessionSQL, userID, c.workoutVersion)
		return err
	}
	d.wantError(start(c.user), "workout_sessions_one_active_idx", "second session while in progress")
	d.exec(stepSQL(pause), id)
	d.wantError(start(c.user), "workout_sessions_one_active_idx", "second session while paused")
	if err := start(second); err != nil {
		t.Errorf("another user could not start: %v", err)
	}
	d.exec(stepSQL(abandon), id)
	d.fails("finished sessions cannot change", stepSQL(`status = 'abandoned'`), id)
	d.fails("workout_sessions_start_request_unique", `INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id)
		SELECT user_id, workout_version_id, step_count, start_request_id FROM workout_sessions WHERE id = $1`, id)
	if err := start(c.user); err != nil {
		t.Errorf("a finished session should allow a new one: %v", err)
	}

	d.exec(`DELETE FROM app_users WHERE id = $1`, c.user)
	d.isTrue("deleting a user removes only their sessions", `SELECT count(*) = 1 AND min(user_id::text) = $1 FROM workout_sessions`, second)
}

func TestSessionStartRules(t *testing.T) {
	d := migrated(t)
	c := d.catalog(1)
	insert := `INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id, status, current_position, revision, ended_at)
		VALUES ($1, $2, $3, gen_random_uuid(), `
	const first = "must start in progress at the first exercise"
	d.fails(first, insert+`'paused', 1, 1, NULL)`, c.user, c.workoutVersion, 1)
	d.fails(first, insert+`'completed', 2, 1, now())`, c.user, c.workoutVersion, 1)
	d.fails(first, insert+`'in_progress', 2, 1, NULL)`, c.user, c.workoutVersion, 3)
	d.fails(first, insert+`'in_progress', 1, 2, NULL)`, c.user, c.workoutVersion, 1)
	d.fails("workout_sessions_version_fkey", insert+`'in_progress', 1, 1, NULL)`, c.user, c.workoutVersion, 2)
	d.fails("workout_sessions_version_fkey", insert+`'in_progress', 1, 1, NULL)`, c.user, c.workout, 1)

	const unpublished = "only start from a published workout version"
	d.fails(unpublished, startSessionSQL, c.user, d.workoutDraft(c.workout, 2, c.exerciseVersion))

	id := d.start(c.user, c.workoutVersion)
	d.fails("sessions can only advance while in progress", stepSQL(`status = 'paused', current_position = 2`), id)
	d.exec(stepSQL(complete), id)
	d.isTrue("a one-exercise workout completes at position two", `SELECT status = 'completed' AND current_position = 2 FROM workout_sessions WHERE id = $1`, id)

	d.exec(retireWorkoutSQL, c.workoutVersion)
	d.fails(unpublished, startSessionSQL, c.user, c.workoutVersion)

	for i, withdraw := range []string{withdrawVideoSQL, `SELECT withdraw_exercise((SELECT exercise_id FROM exercise_versions WHERE id = $1), 'unsafe')`} {
		exercise := d.published(d.exercise(fmt.Sprintf("withdrawn-%d", i)), 1)
		workout := d.workoutDraft(d.workout(fmt.Sprintf("withdrawn-%d", i)), 1, c.exerciseVersion, exercise)
		d.exec(publishWorkoutSQL, workout)
		active := d.start(c.user, workout)
		d.exec(withdraw, exercise)
		d.fails("workout contains withdrawn content", startSessionSQL, d.user(fmt.Sprintf("late-%d", i)), workout)
		// Sessions that already started can continue past the withdrawn exercise.
		d.exec(stepSQL(advance), active)
		d.exec(stepSQL(complete), active)
	}
}

func TestSessionTableChecks(t *testing.T) {
	d := migrated(t)
	c := d.catalog(3)
	d.exec(`ALTER TABLE workout_sessions DISABLE TRIGGER USER`)
	for _, test := range []struct {
		status, position, revision, started, activity, ended, want string
	}{
		{"in_progress", "0", "1", "now()", "now()", "NULL", "workout_sessions_position_valid"},
		{"in_progress", "4", "1", "now()", "now()", "NULL", "workout_sessions_position_valid"},
		{"paused", "4", "1", "now()", "now()", "NULL", "workout_sessions_position_valid"},
		{"abandoned", "4", "1", "now()", "now()", "now()", "workout_sessions_position_valid"},
		{"completed", "3", "1", "now()", "now()", "now()", "workout_sessions_position_valid"},
		{"completed", "5", "1", "now()", "now()", "now()", "workout_sessions_position_valid"},
		{"done", "1", "1", "now()", "now()", "NULL", "workout_sessions_status_valid"},
		{"in_progress", "1", "0", "now()", "now()", "NULL", "workout_sessions_revision_positive"},
		{"in_progress", "1", "1", "now()", "now()", "now()", "sessions_ended_at_matches_status"},
		{"paused", "1", "1", "now()", "now()", "now()", "sessions_ended_at_matches_status"},
		{"completed", "4", "1", "now()", "now()", "NULL", "sessions_ended_at_matches_status"},
		{"abandoned", "1", "1", "now()", "now()", "NULL", "sessions_ended_at_matches_status"},
		{"in_progress", "1", "1", "now()", "now() - interval '1 second'", "NULL", "sessions_activity_after_start"},
		{"abandoned", "1", "1", "now()", "now()", "now() - interval '1 second'", "sessions_end_after_start"},
	} {
		sql := fmt.Sprintf(`INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id, status,
			current_position, revision, started_at, last_activity_at, ended_at)
			VALUES ($1, $2, 3, gen_random_uuid(), '%s', %s, %s, %s, %s, %s)`,
			test.status, test.position, test.revision, test.started, test.activity, test.ended)
		_, err := d.conn.Exec(d.ctx, sql, c.user, c.workoutVersion)
		// An unknown status breaks several checks; PostgreSQL reports one of them.
		if test.status == "done" {
			if err == nil {
				t.Error("unknown status was accepted")
			}
			continue
		}
		d.wantError(err, test.want, sql)
	}
}

func TestHistoryKeepsExactContent(t *testing.T) {
	d := migrated(t)
	c := d.catalog(2)
	id := d.start(c.user, c.workoutVersion)
	history := `SELECT string_agg(e.position || ' ' || v.id || ' ' || v.version || ' ' || v.video_uri || ' ' || v.name, E'\n' ORDER BY e.position)
		FROM workout_sessions s JOIN workout_version_exercises e USING (workout_version_id)
		JOIN exercise_versions v ON v.id = e.exercise_version_id WHERE s.id = $1`
	before := value[string](d, history, id)

	replacement := d.draft(c.exercise, 2)
	d.exec(`UPDATE exercise_versions SET name = 'New name', video_uri = 'media://exercises/arm-raise/v2/demo' WHERE id = $1`, replacement)
	d.review(replacement)
	d.exec(publishExerciseSQL, replacement)
	next := d.workoutDraft(c.workout, 2, replacement)
	d.exec(retireWorkoutSQL, c.workoutVersion)
	d.exec(publishWorkoutSQL, next)

	if after := value[string](d, history, id); after != before || !strings.Contains(before, "media://exercises/arm-raise/v1/demo") {
		t.Errorf("history changed:\n%s\n%s", before, after)
	}
	d.exec(stepSQL(advance), id)
	d.exec(stepSQL(complete), id)
	d.exec(withdrawVideoSQL, c.exerciseVersion)
	if value[string](d, history, id) != before {
		t.Error("withdrawal changed the stored references")
	}
	fresh := d.start(c.user, next)
	if got := value[string](d, history, fresh); !strings.Contains(got, "v2/demo") {
		t.Errorf("new session uses %s", got)
	}
}

// ---------------------------------------------------------------------------
// Concurrency
// ---------------------------------------------------------------------------

// blocked runs sql on its own connection and waits until it is blocked.
func (d *database) blocked(sql string, args ...any) <-chan error {
	d.Helper()
	conn := d.connect()
	pid := conn.PgConn().PID()
	done := make(chan error, 1)
	go func() {
		_, err := conn.Exec(d.ctx, sql, args...)
		done <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if value[bool](d, `SELECT cardinality(pg_blocking_pids($1)) > 0`, int32(pid)) {
			return done
		}
		select {
		case err := <-done:
			d.Fatalf("finished without waiting (%v): %s", err, sql)
		default:
		}
	}
	d.Fatalf("never blocked: %s", sql)
	return nil
}

func (d *database) begin() pgx.Tx {
	d.Helper()
	tx, err := d.connect().Begin(d.ctx)
	if err != nil {
		d.Fatal(err)
	}
	return tx
}

func (d *database) in(tx pgx.Tx, sql string, args ...any) {
	d.Helper()
	if _, err := tx.Exec(d.ctx, sql, args...); err != nil {
		d.Fatalf("%v\nSQL: %s", err, sql)
	}
}

func (d *database) commit(tx pgx.Tx) {
	d.Helper()
	if err := tx.Commit(d.ctx); err != nil {
		d.Fatal(err)
	}
}

func (d *database) finishes(done <-chan error) {
	d.Helper()
	if err := <-done; err != nil {
		d.Errorf("waiting statement failed: %v", err)
	}
}

const withdrawSQL = `SELECT withdraw_exercise($1, 'unsafe')`

func TestSimultaneousStarts(t *testing.T) {
	d := migrated(t)
	c := d.catalog(3)
	const workers = 12
	for name, request := range map[string]string{"different requests": "gen_random_uuid()", "same request": "'00000000-0000-4000-8000-000000000001'"} {
		user := d.user(strings.ReplaceAll(name, " ", "-"))
		conns := make([]*pgx.Conn, workers)
		for i := range conns {
			conns[i] = d.connect()
		}
		var wg sync.WaitGroup
		gate, results := make(chan struct{}), make([]error, workers)
		for i, conn := range conns {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-gate
				_, results[i] = conn.Exec(d.ctx, `INSERT INTO workout_sessions (user_id, workout_version_id, step_count, start_request_id)
					VALUES ($1, $2, 3, `+request+`)`, user, c.workoutVersion)
			}()
		}
		close(gate)
		wg.Wait()
		started := 0
		for _, err := range results {
			var pgErr *pgconn.PgError
			if err == nil {
				started++
			} else if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
				t.Errorf("%s: unexpected error %v", name, err)
			}
		}
		if started != 1 {
			t.Errorf("%s: %d sessions started, want 1", name, started)
		}
		d.isTrue(name+" stores one session", `SELECT count(*) = 1 FROM workout_sessions WHERE user_id = $1`, user)
	}
}

func TestWithdrawalDuringRead(t *testing.T) {
	d := migrated(t)
	c := d.catalog(1)
	state := `SELECT exercise_withdrawn_at IS NOT NULL FROM exercise_versions WHERE id = $1`
	read := func(tx pgx.Tx) (withdrawn bool) {
		if err := tx.QueryRow(d.ctx, state, c.exerciseVersion).Scan(&withdrawn); err != nil {
			t.Fatal(err)
		}
		return withdrawn
	}

	early := d.begin()
	d.in(early, `SELECT lock_workout_content(false)`)
	if read(early) {
		t.Error("withdrawn too early")
	}
	withdrawal := d.blocked(withdrawSQL, c.exercise)

	// A later read queues behind the waiting withdrawal and must see its result.
	late := d.begin()
	latePID := late.Conn().PgConn().PID()
	seen := make(chan bool, 1)
	go func() {
		var withdrawn bool
		if _, err := late.Exec(d.ctx, `SELECT lock_workout_content(false)`); err == nil {
			_ = late.QueryRow(d.ctx, state, c.exerciseVersion).Scan(&withdrawn)
		}
		seen <- withdrawn
	}()
	for !value[bool](d, `SELECT cardinality(pg_blocking_pids($1)) > 0`, int32(latePID)) {
		time.Sleep(5 * time.Millisecond)
	}
	if read(early) {
		t.Error("withdrawal committed while a read held the lock")
	}
	d.commit(early)
	d.finishes(withdrawal)
	if !<-seen {
		t.Error("a read after the withdrawal saw the old content")
	}
	d.commit(late)
}

func TestWithdrawalTimeoutChangesNothing(t *testing.T) {
	d := migrated(t)
	c := d.catalog(1)
	reader := d.begin()
	d.in(reader, `SELECT lock_workout_content(false)`)
	d.exec(`SET lock_timeout = '50ms'`)
	d.fails("lock timeout", withdrawSQL, c.exercise)
	d.isTrue("nothing is withdrawn", `SELECT count(exercise_withdrawn_at) = 0 FROM exercise_versions`)
	d.commit(reader)
	d.exec(withdrawSQL, c.exercise)
}

func TestContentChangeDuringSessionStart(t *testing.T) {
	for name, change := range map[string]struct {
		sql  string
		id   func(catalog) string
		want string
	}{
		"exercise withdrawal": {withdrawSQL, func(c catalog) string { return c.exercise }, "workout contains withdrawn content"},
		"video withdrawal":    {withdrawVideoSQL, func(c catalog) string { return c.exerciseVersion }, "workout contains withdrawn content"},
		"retirement":          {retireWorkoutSQL, func(c catalog) string { return c.workoutVersion }, "only start from a published workout version"},
	} {
		t.Run(name+" waits for a start", func(t *testing.T) {
			d := migrated(t)
			c := d.catalog(1)
			start := d.begin()
			d.in(start, startSessionSQL, c.user, c.workoutVersion)
			waiting := d.blocked(change.sql, change.id(c))
			d.commit(start)
			d.finishes(waiting)
			d.isTrue("the earlier session exists", `SELECT count(*) = 1 FROM workout_sessions`)
		})
		t.Run(name+" rejects a waiting start", func(t *testing.T) {
			d := migrated(t)
			c := d.catalog(1)
			first := d.begin()
			d.in(first, change.sql, change.id(c))
			waiting := d.blocked(startSessionSQL, c.user, c.workoutVersion)
			d.commit(first)
			d.wantError(<-waiting, change.want, "start")
			d.isTrue("no session is stored", `SELECT count(*) = 0 FROM workout_sessions`)
		})
	}
}

func TestWithdrawalDuringPublish(t *testing.T) {
	t.Run("new version published first is withdrawn too", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		second := d.draft(c.exercise, 2)
		d.review(second)
		publish := d.begin()
		d.in(publish, publishExerciseSQL, second)
		withdrawal := d.blocked(withdrawSQL, c.exercise)
		d.commit(publish)
		d.finishes(withdrawal)
		d.isTrue("both versions are withdrawn", `SELECT count(exercise_withdrawn_at) = 2 FROM exercise_versions`)
	})
	t.Run("old draft cannot publish after withdrawal", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		second := d.draft(c.exercise, 2)
		d.review(second)
		withdrawal := d.begin()
		d.in(withdrawal, withdrawSQL, c.exercise)
		publish := d.blocked(publishExerciseSQL, second)
		d.commit(withdrawal)
		d.wantError(<-publish, "instructions review predates an exercise withdrawal", "publish")
	})
	t.Run("direct partial withdrawal misses a new version", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		second := d.draft(c.exercise, 2)
		d.review(second)
		publish := d.begin()
		d.in(publish, publishExerciseSQL, second)
		direct := d.blocked(`UPDATE exercise_versions SET exercise_withdrawn_at = clock_timestamp(),
			exercise_withdrawal_reason = 'unsafe' WHERE id = $1`, c.exerciseVersion)
		d.commit(publish)
		d.wantError(<-direct, "must be withdrawn together", "direct update")
	})
	t.Run("workout publish sees the withdrawal", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		workout := d.workoutDraft(d.workout("second"), 1, c.exerciseVersion)
		withdrawal := d.begin()
		d.in(withdrawal, withdrawSQL, c.exercise)
		publish := d.blocked(publishWorkoutSQL, workout)
		d.commit(withdrawal)
		d.wantError(<-publish, "unpublished or withdrawn exercise", "publish workout")
	})
}

// rows describes all workout data, for before/after checks.
func (d *database) rows() string {
	d.Helper()
	return value[string](d, `SELECT coalesce(string_agg(item, E'\n' ORDER BY item), '') FROM (
		SELECT 'workout ' || to_jsonb(t)::text FROM workouts t
		UNION ALL SELECT 'exercise ' || to_jsonb(t)::text FROM exercises t
		UNION ALL SELECT 'workout version ' || to_jsonb(t)::text FROM workout_versions t
		UNION ALL SELECT 'exercise version ' || to_jsonb(t)::text FROM exercise_versions t
		UNION ALL SELECT 'workout exercise ' || to_jsonb(t)::text FROM workout_version_exercises t
		UNION ALL SELECT 'session ' || to_jsonb(t)::text FROM workout_sessions t
	) AS data(item)`)
}

// Stricter levels keep a snapshot from before the content lock was granted, so
// every operation that relies on the lock must refuse to run at them.
func TestProtectedOperationsRequireReadCommitted(t *testing.T) {
	type fixture struct {
		catalog
		exerciseDraft, workoutDraft string
	}
	operations := []struct {
		name, sql string
		args      func(fixture) []any
		done      string // true once the operation took effect; $1 is the first argument
	}{
		{"publish exercise", publishExerciseSQL, func(f fixture) []any { return []any{f.exerciseDraft} },
			`SELECT status = 'published' FROM exercise_versions WHERE id = $1`},
		{"publish workout", publishWorkoutSQL, func(f fixture) []any { return []any{f.workoutDraft} },
			`SELECT status = 'published' FROM workout_versions WHERE id = $1`},
		{"retire workout", retireWorkoutSQL, func(f fixture) []any { return []any{f.workoutVersion} },
			`SELECT status = 'retired' FROM workout_versions WHERE id = $1`},
		{"withdraw video", withdrawVideoSQL, func(f fixture) []any { return []any{f.exerciseVersion} },
			`SELECT video_withdrawn_at IS NOT NULL FROM exercise_versions WHERE id = $1`},
		{"withdraw exercise", withdrawSQL, func(f fixture) []any { return []any{f.exercise} },
			`SELECT count(exercise_withdrawn_at) = 1 FROM exercise_versions WHERE exercise_id = $1`},
		{"start session", startSessionSQL, func(f fixture) []any { return []any{f.user, f.workoutVersion} },
			`SELECT count(*) = 1 FROM workout_sessions WHERE user_id = $1`},
	}
	levels := []struct {
		level   pgx.TxIsoLevel
		allowed bool
	}{{pgx.ReadCommitted, true}, {pgx.RepeatableRead, false}, {pgx.Serializable, false}}

	for _, operation := range operations {
		for _, test := range levels {
			t.Run(operation.name+" at "+string(test.level), func(t *testing.T) {
				d := migrated(t)
				f := fixture{catalog: d.catalog(1)}
				f.exerciseDraft = d.draft(f.exercise, 2)
				d.review(f.exerciseDraft)
				f.workoutDraft = d.workoutDraft(d.workout("second"), 1, f.exerciseVersion)
				args := operation.args(f)
				d.isTrue("the operation has not happened yet", `SELECT NOT (`+operation.done+`)`, args[0])
				before := d.rows()

				tx, err := d.connect().BeginTx(d.ctx, pgx.TxOptions{IsoLevel: test.level})
				if err != nil {
					t.Fatal(err)
				}
				var level string
				if err := tx.QueryRow(d.ctx, `SHOW transaction_isolation`).Scan(&level); err != nil || level != string(test.level) {
					t.Fatalf("transaction runs at %q (%v), want %q", level, err, test.level)
				}
				_, err = tx.Exec(d.ctx, operation.sql, args...)
				if test.allowed {
					if err != nil {
						t.Fatal(err)
					}
					d.commit(tx)
					d.isTrue("the operation took effect", operation.done, args[0])
					return
				}

				d.wantError(err, "must be accessed at READ COMMITTED isolation", operation.sql)
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code != "25000" {
					t.Errorf("SQLSTATE %s, want 25000", pgErr.Code)
				}
				// Committing on purpose: the failure alone must discard everything.
				if err := tx.Commit(d.ctx); !errors.Is(err, pgx.ErrTxCommitRollback) {
					t.Errorf("commit after rejection returned %v, want a rollback", err)
				}
				if d.rows() != before {
					t.Error("rejected operation changed stored data")
				}
			})
		}
	}
}

func TestExerciseListChangeDuringPublish(t *testing.T) {
	insert := `INSERT INTO workout_version_exercises VALUES ($1, 2, $2, 40, NULL, 1, 0)`
	t.Run("publish checks the finished list", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		workout := d.workoutDraft(d.workout("second"), 1, c.exerciseVersion)
		edit := d.begin()
		d.in(edit, insert, workout, c.exerciseVersion)
		publish := d.blocked(publishWorkoutSQL, workout)
		d.commit(edit)
		d.wantError(<-publish, "positions must run from 1 to step_count", "publish")
	})
	t.Run("late edit is rejected", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		workout := d.workoutDraft(d.workout("second"), 1, c.exerciseVersion)
		publish := d.begin()
		d.in(publish, publishWorkoutSQL, workout)
		edit := d.blocked(insert, workout, c.exerciseVersion)
		d.commit(publish)
		d.wantError(<-edit, "only change while the workout is a draft", "edit")
	})
}

func TestVideoAndExerciseWithdrawalTogether(t *testing.T) {
	bothRecorded := `SELECT video_withdrawn_at IS NOT NULL AND exercise_withdrawn_at IS NOT NULL FROM exercise_versions WHERE id = $1`
	for name, order := range map[string]bool{"video first": true, "exercise first": false} {
		t.Run(name, func(t *testing.T) {
			d := migrated(t)
			c := d.catalog(1)
			firstSQL, firstID, secondSQL, secondID := withdrawSQL, c.exercise, withdrawVideoSQL, c.exerciseVersion
			if order {
				firstSQL, firstID, secondSQL, secondID = withdrawVideoSQL, c.exerciseVersion, withdrawSQL, c.exercise
			}
			first := d.begin()
			d.in(first, firstSQL, firstID)
			second := d.blocked(secondSQL, secondID)
			d.commit(first)
			d.finishes(second)
			d.isTrue("both withdrawals are recorded", bothRecorded, c.exerciseVersion)
		})
	}

	t.Run("video waits for readers before locking the row", func(t *testing.T) {
		d := migrated(t)
		c := d.catalog(1)
		reader := d.begin()
		d.in(reader, `SELECT lock_workout_content(false)`)
		video := d.blocked(withdrawVideoSQL, c.exerciseVersion)
		d.exec(`SELECT id FROM exercise_versions WHERE id = $1 FOR UPDATE NOWAIT`, c.exerciseVersion)
		d.commit(reader)
		d.finishes(video)
	})

	// An exercise withdrawal that holds the content lock but has not updated the
	// row yet, overlapping a direct update of the same row. Locking the row first
	// would deadlock the two.
	for _, test := range []struct{ name, set, want string }{
		{"direct video update", `video_withdrawn_at = clock_timestamp(), video_withdrawal_reason = 'rights'`,
			"only be withdrawn through withdraw_video"},
		{"direct exercise update", `exercise_withdrawn_at = clock_timestamp(), exercise_withdrawal_reason = 'other'`,
			"withdrawals cannot be changed or undone"},
	} {
		t.Run(test.name+" does not deadlock", func(t *testing.T) {
			d := migrated(t)
			c := d.catalog(1)
			withdrawal := d.begin()
			d.in(withdrawal, `SELECT lock_workout_content(true)`)
			direct := d.blocked(`UPDATE exercise_versions SET `+test.set+` WHERE id = $1`, c.exerciseVersion)
			d.in(withdrawal, withdrawSQL, c.exercise)
			d.commit(withdrawal)
			d.wantError(<-direct, test.want, "direct update")
			d.isTrue("the exercise is withdrawn and the video is not",
				`SELECT exercise_withdrawal_reason = 'unsafe' AND video_withdrawn_at IS NULL FROM exercise_versions WHERE id = $1`, c.exerciseVersion)
		})
	}
}

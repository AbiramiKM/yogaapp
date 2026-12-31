// Command seed adds the development workout content in ./seed to a local
// database as unreviewed drafts.
//
// It only inserts. An exercise or workout whose slug already exists is left
// exactly as it is, so running it again cannot duplicate or overwrite anything.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func main() {
	log.SetFlags(0)
	dir := flag.String("dir", "seed", "directory holding the seed files")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, os.Getenv("DATABASE_URL"), *dir, os.Stdout); err != nil {
		log.Fatalf("seed failed, nothing was changed:\n%v", err)
	}
}

func run(ctx context.Context, url, dir string, out io.Writer) error {
	// Validate before connecting, so a bad file never reaches the database.
	files, err := loadSeed(dir)
	if err != nil {
		return err
	}
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	config, err := pgx.ParseConfig(url)
	if err != nil {
		// The parse error can quote the URL, which holds the password.
		return errors.New("DATABASE_URL is not valid")
	}
	if err := requireLocal(config); err != nil {
		return err
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer conn.Close(context.Background())

	result, err := seed(ctx, conn, files)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "database %s: created %d draft exercises and %d draft workouts\n",
		config.Database, result.exercises, result.workouts)
	if len(result.skipped) > 0 {
		fmt.Fprintf(out, "left unchanged because they already exist: %s\n", strings.Join(result.skipped, ", "))
	}
	fmt.Fprintln(out, "Drafts are unreviewed and not visible to users.")
	return nil
}

// requireLocal keeps development content out of hosted databases.
func requireLocal(config *pgx.ConnConfig) error {
	hosts := []string{config.Host}
	for _, fallback := range config.Fallbacks {
		hosts = append(hosts, fallback.Host)
	}
	for _, host := range hosts {
		ip := net.ParseIP(host)
		if host != "localhost" && !strings.HasPrefix(host, "/") && (ip == nil || !ip.IsLoopback()) {
			return errors.New("refusing to seed: DATABASE_URL does not point to a database on this machine")
		}
	}
	return nil
}

type result struct {
	exercises, workouts int
	skipped             []string
}

// seed writes everything in one transaction.
func seed(ctx context.Context, conn *pgx.Conn, files []seedFile) (result, error) {
	var done result
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return done, err
	}
	defer tx.Rollback(context.Background())
	// Makes concurrent runs take turns, so the second one sees the first's rows.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(4206003)`); err != nil {
		return done, err
	}
	for _, file := range files {
		if err := seedCategory(ctx, tx, file, &done); err != nil {
			return result{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return result{}, err
	}
	return done, nil
}

// insertSlug returns the new ID, or "" when the slug is already taken.
func insertSlug(ctx context.Context, tx pgx.Tx, sql, slug string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, sql, slug).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func seedCategory(ctx context.Context, tx pgx.Tx, file seedFile, done *result) error {
	for _, e := range file.Exercises {
		id, err := insertSlug(ctx, tx, `INSERT INTO exercises (slug) VALUES ($1) ON CONFLICT (slug) DO NOTHING RETURNING id::text`, e.Slug)
		if err != nil {
			return fmt.Errorf("exercise %s: %w", e.Slug, err)
		}
		if id == "" {
			done.skipped = append(done.skipped, e.Slug)
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO exercise_versions (exercise_id, version, name, purpose, instructions,
				breathing_guidance, common_mistakes, easier_modification, safety_note, equipment)
			VALUES ($1::uuid, 1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, e.Name, e.Purpose, e.Instructions, e.BreathingGuidance, e.CommonMistakes,
			e.EasierModification, e.SafetyNote, e.Equipment); err != nil {
			return fmt.Errorf("exercise %s: %w", e.Slug, err)
		}
		done.exercises++
	}
	for _, w := range file.Workouts {
		id, err := insertSlug(ctx, tx, `INSERT INTO workouts (slug) VALUES ($1) ON CONFLICT (slug) DO NOTHING RETURNING id::text`, w.Slug)
		if err != nil {
			return fmt.Errorf("workout %s: %w", w.Slug, err)
		}
		if id == "" {
			done.skipped = append(done.skipped, w.Slug)
			continue
		}
		var versionID string
		if err := tx.QueryRow(ctx, `INSERT INTO workout_versions (workout_id, version, title, description, category, level,
				planned_minutes, step_count)
			VALUES ($1::uuid, 1, $2, $3, $4, $5, $6, $7) RETURNING id::text`,
			id, w.Title, w.Description, file.Category, w.Level, w.PlannedMinutes, len(w.Steps)).Scan(&versionID); err != nil {
			return fmt.Errorf("workout %s: %w", w.Slug, err)
		}
		for i, s := range w.Steps {
			tag, err := tx.Exec(ctx, `INSERT INTO workout_version_exercises (workout_version_id, position, exercise_version_id,
					duration_seconds, repetitions, sets, rest_seconds)
				SELECT $1::uuid, $2, v.id, $4, $5, $6, $7
				FROM exercise_versions v JOIN exercises e ON e.id = v.exercise_id
				WHERE e.slug = $3 ORDER BY v.version DESC LIMIT 1`,
				versionID, i+1, s.Exercise, s.DurationSeconds, s.Repetitions, s.Sets, s.RestSeconds)
			if err != nil {
				return fmt.Errorf("workout %s step %d: %w", w.Slug, i+1, err)
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("workout %s step %d: exercise %s exists but has no version", w.Slug, i+1, s.Exercise)
			}
		}
		done.workouts++
	}
	return nil
}

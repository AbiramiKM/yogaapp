package store

import (
	"context"
	"os"
	"testing"

	"github.com/abiramikk/yogaapp/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }

// A connection lost while reading may have released the content lock early, so
// what was read must not be used even though reading itself succeeded.
func TestReadWorkoutContentFailsWhenConnectionIsLost(t *testing.T) {
	ctx := context.Background()
	conn := testdb.Connect(t)
	var user string
	if err := conn.QueryRow(ctx, `INSERT INTO app_users (email) VALUES ('store@example.test') RETURNING id::text`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO onboarding_profiles (user_id, age_group, age_range, height_cm, weight_kg, bmi,
		primary_goal, experience, preference, workout_duration, equipment, adult_confirmed_at)
		VALUES ($1, 'adult', '25–34', 170, 65, 22.5, 'general_fitness', 'beginner', 'yoga', '20', '{no_equipment}', now())`, user); err != nil {
		t.Fatal(err)
	}
	read := func(lose bool) error {
		return readWorkoutContent(ctx, user, func(tx pgx.Tx) error {
			var isolation, readOnly string
			var shared bool
			if err := tx.QueryRow(ctx, `SELECT current_setting('transaction_isolation'), current_setting('transaction_read_only'),
				EXISTS (SELECT 1 FROM pg_locks WHERE pid = pg_backend_pid() AND locktype = 'advisory' AND mode = 'ShareLock' AND granted)`).
				Scan(&isolation, &readOnly, &shared); err != nil {
				return err
			}
			if isolation != "read committed" || readOnly != "on" || !shared {
				t.Errorf("isolation %q, read only %q, shared lock %v", isolation, readOnly, shared)
			}
			if lose {
				if _, err := conn.Exec(ctx, `SELECT pg_terminate_backend($1, 5000)`, int32(tx.Conn().PgConn().PID())); err != nil {
					t.Fatal(err)
				}
			}
			return nil
		})
	}
	if err := read(false); err != nil {
		t.Fatalf("normal read: %v", err)
	}
	if err := read(true); err == nil {
		t.Error("a read whose connection was lost before commit succeeded")
	}
}

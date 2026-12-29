// Package testdb gives a test package its own temporary PostgreSQL database.
package testdb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Main runs a package's tests with DATABASE_URL pointing at a new, migrated
// database on the local server named by TEST_DATABASE_URL, and drops it
// afterwards. Without that variable DATABASE_URL is cleared, so tests can never
// reach the app's own database, and tests that call Connect are skipped.
func Main(m *testing.M) int {
	adminURL, appURL := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DATABASE_URL")
	if err := os.Unsetenv("DATABASE_URL"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if adminURL == "" {
		return m.Run()
	}
	drop, err := create(adminURL, appURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "prepare test database:", err)
		return 1
	}
	code := m.Run()
	if err := drop(); err != nil {
		fmt.Fprintln(os.Stderr, "drop test database:", err)
		return 1
	}
	return code
}

// Connect opens a connection to the temporary database, or skips the test.
func Connect(t *testing.T) *pgx.Conn {
	t.Helper()
	target := os.Getenv("DATABASE_URL")
	if target == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func create(adminURL, appURL string) (drop func() error, err error) {
	if adminURL == appURL {
		return nil, errors.New("TEST_DATABASE_URL matches DATABASE_URL")
	}
	target, err := url.Parse(adminURL)
	if err != nil {
		return nil, errors.New("TEST_DATABASE_URL is not valid")
	}
	// Query parameters could override the host checked here.
	if ip := net.ParseIP(target.Hostname()); target.RawQuery != "" || ip == nil || !ip.IsLoopback() {
		return nil, errors.New("TEST_DATABASE_URL must be postgres://user@127.0.0.1:port/database")
	}
	name := fmt.Sprintf("dayoga_test_app_%d", os.Getpid())
	if err := exec(adminURL, "CREATE DATABASE "+name); err != nil {
		return nil, err
	}
	drop = func() error { return exec(adminURL, "DROP DATABASE "+name+" WITH (FORCE)") }
	target.Path = "/" + name
	if err := migrate(target.String()); err != nil {
		return nil, errors.Join(err, drop())
	}
	return drop, os.Setenv("DATABASE_URL", target.String())
}

func migrate(target string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		if root == filepath.Dir(root) {
			return errors.New("go.mod not found")
		}
		root = filepath.Dir(root)
	}
	files, err := filepath.Glob(filepath.Join(root, "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		return errors.Join(errors.New("no migrations found"), err)
	}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := exec(target, string(sql)); err != nil {
			return fmt.Errorf("%s: %w", strings.TrimSuffix(filepath.Base(file), ".sql"), err)
		}
	}
	return nil
}

func exec(target, sql string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, target)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

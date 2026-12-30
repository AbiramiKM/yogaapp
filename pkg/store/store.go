package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/abiramikk/yogaapp/pkg/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	poolOnce sync.Once
	pool     *pgxpool.Pool
	poolErr  error
)

func Pool(ctx context.Context) (*pgxpool.Pool, error) {
	poolOnce.Do(func() {
		url := os.Getenv("DATABASE_URL")
		if url == "" {
			poolErr = errors.New("DATABASE_URL is not configured")
			return
		}
		config, err := pgxpool.ParseConfig(url)
		if err != nil {
			poolErr = err
			return
		}
		config.MaxConns = 5
		config.MinConns = 0
		config.MaxConnLifetime = 30 * time.Minute
		pool, poolErr = pgxpool.NewWithConfig(ctx, config)
	})
	return pool, poolErr
}

func UpsertGoogleUser(ctx context.Context, user auth.User) (auth.User, error) {
	user.Email = strings.ToLower(strings.TrimSpace(user.Email))
	user.Name = strings.TrimSpace(user.Name)
	db, err := Pool(ctx)
	if err != nil {
		return auth.User{}, err
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return auth.User{}, err
	}
	defer tx.Rollback(ctx)

	var id string
	err = tx.QueryRow(ctx, `SELECT u.id::text FROM app_users u
		JOIN oauth_accounts a ON a.user_id = u.id
		WHERE a.provider = 'google' AND a.provider_subject = $1`, user.Subject).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO app_users (email, display_name, avatar_url)
			VALUES ($1, $2, NULLIF($3, ''))
			ON CONFLICT (email) DO UPDATE SET display_name = EXCLUDED.display_name,
			avatar_url = EXCLUDED.avatar_url, updated_at = now()
			RETURNING id::text`, user.Email, user.Name, user.Picture).Scan(&id)
	}
	if err != nil {
		return auth.User{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO oauth_accounts (user_id, provider, provider_subject)
		VALUES ($1::uuid, 'google', $2)
		ON CONFLICT (provider, provider_subject) DO UPDATE SET user_id = EXCLUDED.user_id`, id, user.Subject)
	if err != nil {
		return auth.User{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return auth.User{}, err
	}
	user.ID = id
	return user, nil
}

package postgres

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/config"
)

func Open(ctx context.Context, cfg config.Config) (
	*pgxpool.Pool, error,
) {
	// Do not let an unintended PostgreSQL service configuration
	// override the application's explicit connection settings.
	if os.Getenv("PGSERVICE") != "" {
		return nil, errors.New(
			"PGSERVICE must not be set for the application",
		)
	}

	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, errors.New(
			"invalid PostgreSQL connection configuration",
		)
	}

	poolConfig.MaxConns = cfg.DBMaxConns
	poolConfig.MinConns = 0
	poolConfig.MinIdleConns = 0
	poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second

	if cfg.AppEnv == "hosted" {
		tlsConfig := poolConfig.ConnConfig.TLSConfig

		if tlsConfig == nil ||
			tlsConfig.InsecureSkipVerify ||
			len(poolConfig.ConnConfig.Fallbacks) != 0 {
			return nil, errors.New(
				"hosted PostgreSQL connection requires verified TLS",
			)
		}
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, errors.New(
			"could not initialize PostgreSQL connection pool",
		)
	}

	// NewWithConfig alone does not prove that PostgreSQL
	// is reachable or that authentication succeeds.
	if err := pool.Ping(ctx); err != nil {
		pool.Close()

		return nil, errors.New(
			"PostgreSQL connection check failed",
		)
	}

	if err := verifyIdentity(
		ctx,
		pool,
		poolConfig.ConnConfig.Database,
	); err != nil {
		pool.Close()
		return nil, err
	}

	if err := verifySchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}

	return pool, nil
}

func verifyIdentity(
	ctx context.Context,
	pool *pgxpool.Pool,
	expectedDatabase string,
) error {
	var user string
	var database string

	err := pool.QueryRow(
		ctx,
		"SELECT current_user, current_database()",
	).Scan(&user, &database)

	if err != nil {
		return errors.New(
			"could not verify PostgreSQL connection identity",
		)
	}

	if user != "steppilot_app" {
		return errors.New(
			"PostgreSQL connection is not using steppilot_app",
		)
	}

	if database != expectedDatabase {
		return errors.New(
			"PostgreSQL connection is using an unexpected database",
		)
	}

	return nil
}

func verifySchema(
	ctx context.Context,
	pool *pgxpool.Pool,
) error {
	rows, err := pool.Query(ctx, `
		SELECT id, version_id, status, next_event_seq
		FROM steppilot.runs
		LIMIT 0
	`)

	if err != nil {
		return errors.New(
			"required StepPilot schema is missing or inaccessible",
		)
	}

	rows.Close()

	if err := rows.Err(); err != nil {
		return errors.New(
			"StepPilot schema verification failed",
		)
	}

	return nil
}

package postgres

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sujalkyal/step-pilot/backend/internal/config"
)

// OpenAdmin opens a short-lived connection pool for offline
// administrative commands. The runtime must continue using Open.
func OpenAdmin(
	ctx context.Context,
	cfg config.AdminConfig,
) (*pgxpool.Pool, error) {
	if os.Getenv("PGSERVICE") != "" {
		return nil, errors.New(
			"PGSERVICE must not be set for administrative commands",
		)
	}

	poolConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return nil, errors.New(
			"invalid administrator connection configuration",
		)
	}

	if poolConfig.ConnConfig.User == "steppilot_app" {
		return nil, errors.New(
			"administrator connection cannot use the runtime role",
		)
	}

	poolConfig.MaxConns = 1
	poolConfig.MinConns = 0
	poolConfig.MinIdleConns = 0
	poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second

	if cfg.AppEnv == "hosted" {
		tlsConfig := poolConfig.ConnConfig.TLSConfig

		if tlsConfig == nil ||
			tlsConfig.InsecureSkipVerify ||
			len(poolConfig.ConnConfig.Fallbacks) != 0 {
			return nil, errors.New(
				"hosted administrator connection requires verified TLS",
			)
		}
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, errors.New(
			"could not initialize administrator connection",
		)
	}

	var user string
	var database string
	var ownsSchema bool

	err = pool.QueryRow(ctx, `
		SELECT
		    current_user,
		    current_database(),
		    EXISTS (
		        SELECT 1
		        FROM pg_catalog.pg_namespace AS n
		        JOIN pg_catalog.pg_roles AS r
		          ON r.oid = n.nspowner
		        WHERE n.nspname = 'steppilot'
		          AND r.rolname = current_user
		    )
	`).Scan(
		&user,
		&database,
		&ownsSchema,
	)

	if err != nil {
		pool.Close()

		return nil, DBError(
			"verify administrator connection",
			err,
		)
	}

	if user != poolConfig.ConnConfig.User ||
		user == "steppilot_app" ||
		database != poolConfig.ConnConfig.Database ||
		!ownsSchema {
		pool.Close()

		return nil, errors.New(
			"connection is not the expected StepPilot schema owner",
		)
	}

	return pool, nil
}

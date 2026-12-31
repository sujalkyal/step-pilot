package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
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

	expectedUser, err := expectedAdminRole(
		cfg.AppEnv,
		poolConfig.ConnConfig.Host,
		poolConfig.ConnConfig.Port,
		poolConfig.ConnConfig.User,
	)

	if err != nil {
		return nil, err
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

	if user != expectedUser ||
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

// expectedAdminRole determines the actual PostgreSQL role expected
// after authentication. Supabase's shared session pooler requires
// a project-qualified login while PostgreSQL reports the base role.
func expectedAdminRole(
	appEnv string,
	host string,
	port uint16,
	login string,
) (string, error) {
	if login == "" || login == "steppilot_app" {
		return "", errors.New(
			"administrator connection requires a schema-owner role",
		)
	}

	if appEnv != "hosted" ||
		!strings.HasSuffix(
			strings.ToLower(host),
			".pooler.supabase.com",
		) {
		return login, nil
	}

	// StepPilot supports the shared session pooler for hosted
	// administrative work, not transaction pooling.
	if port != 5432 {
		return "", errors.New(
			"Supabase administrator connection requires session pooling on port 5432",
		)
	}

	role, projectRef, found := strings.Cut(login, ".")

	if !found || role != "postgres" || projectRef == "" {
		return "", errors.New(
			"Supabase administrator login must use postgres.PROJECT_REF",
		)
	}

	for _, character := range projectRef {
		if !(character >= 'a' && character <= 'z') &&
			!(character >= '0' && character <= '9') {
			return "", errors.New(
				"Supabase administrator login contains an invalid project reference",
			)
		}
	}

	return role, nil
}

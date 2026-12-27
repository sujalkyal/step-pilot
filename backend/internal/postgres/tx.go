package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WriteTx executes a short database transaction.
// A nil return means that the transaction committed successfully.
func WriteTx(
	ctx context.Context,
	pool *pgxpool.Pool,
	fn func(context.Context, pgx.Tx) error,
) error {
	return withTx(
		ctx,
		pool,
		pgx.TxOptions{
			IsoLevel: pgx.ReadCommitted,
		},
		fn,
	)
}

func ReadTx(
	ctx context.Context,
	pool *pgxpool.Pool,
	fn func(context.Context, pgx.Tx) error,
) error {
	return withTx(
		ctx,
		pool,
		pgx.TxOptions{
			IsoLevel:   pgx.RepeatableRead,
			AccessMode: pgx.ReadOnly,
		},
		fn,
	)
}

func withTx(
	ctx context.Context,
	pool *pgxpool.Pool,
	options pgx.TxOptions,
	fn func(context.Context, pgx.Tx) error,
) error {
	txCtx, cancel := context.WithTimeout(
		ctx,
		5*time.Second,
	)
	defer cancel()

	tx, err := pool.BeginTx(txCtx, options)

	if err != nil {
		return DBError("begin transaction", err)
	}

	defer func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(
			context.WithoutCancel(ctx),
			2*time.Second,
		)
		defer cancelCleanup()

		_ = tx.Rollback(cleanupCtx)
	}()

	if err := fn(txCtx, tx); err != nil {
		return err
	}

	if err := tx.Commit(txCtx); err != nil {
		return DBError("commit transaction", err)
	}

	return nil
}

// DBError produces an operationally useful error without
// exposing raw SQL errors, connection strings or stored values.
func DBError(operation string, err error) error {
	var pgErr *pgconn.PgError

	if errors.As(err, &pgErr) {
		return fmt.Errorf(
			"%s failed (SQLSTATE %s)",
			operation,
			pgErr.Code,
		)
	}

	return fmt.Errorf("%s failed", operation)
}

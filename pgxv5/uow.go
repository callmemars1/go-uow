package pgxv5

import (
	"context"
	"database/sql"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var _ uow.UOW[any] = &pgUOW[any]{}

type pgUOW[TRepoRegistry any] struct {
	tx           pgx.Tx
	repoRegistry TRepoRegistry

	conn                *pgxpool.Conn
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry]
}

func newPgUOW[TRepoRegistry any](conn *pgxpool.Conn, repoRegistryFactory RepoRegistryFactory[TRepoRegistry]) *pgUOW[TRepoRegistry] {
	return &pgUOW[TRepoRegistry]{
		conn:                conn,
		repoRegistryFactory: repoRegistryFactory,
	}
}

func (u *pgUOW[TRepoRegistry]) MustRepoRegistry() TRepoRegistry {
	if u.tx == nil {
		panic("transaction not started")
	}
	return u.repoRegistry
}

func (u *pgUOW[TRepoRegistry]) Begin(ctx context.Context, options *sql.TxOptions) error {
	pgxOptions := mapSQLTxOptionsToPgx(options)

	tx, err := u.conn.BeginTx(ctx, pgxOptions)
	if err != nil {
		return err
	}
	u.tx = tx

	repoRegistry := u.repoRegistryFactory(tx)
	u.repoRegistry = repoRegistry

	return nil
}

func (u *pgUOW[TRepoRegistry]) Commit(ctx context.Context) error {
	if u.tx == nil {
		return uow.ErrTransactionNotStarted
	}

	if err := u.tx.Commit(ctx); err != nil {
		return err
	}
	u.tx = nil

	return nil
}

func (u *pgUOW[TRepoRegistry]) Rollback(ctx context.Context) error {
	if u.tx == nil {
		return uow.ErrTransactionNotStarted
	}

	if err := u.tx.Rollback(ctx); err != nil {
		return err
	}
	u.tx = nil

	return nil
}

func (u *pgUOW[TRepoRegistry]) Close() {
	if u.tx != nil {
		// The request context may already be cancelled by the time cleanup runs,
		// which would make the rollback a no-op — use a fresh context instead.
		_ = u.tx.Rollback(context.Background())
		u.tx = nil
	}

	if u.conn != nil {
		u.conn.Release()
		u.conn = nil
	}
}

func mapSQLTxOptionsToPgx(options *sql.TxOptions) pgx.TxOptions {
	txOptions := pgx.TxOptions{}

	if options == nil {
		return txOptions
	}

	// Map isolation levels from sql to pgx
	switch options.Isolation {
	case sql.LevelReadUncommitted:
		txOptions.IsoLevel = pgx.ReadUncommitted
	case sql.LevelReadCommitted:
		txOptions.IsoLevel = pgx.ReadCommitted
	case sql.LevelRepeatableRead:
		txOptions.IsoLevel = pgx.RepeatableRead
	case sql.LevelSerializable:
		txOptions.IsoLevel = pgx.Serializable
	default:
		// Use default isolation level
		txOptions.IsoLevel = pgx.ReadCommitted
	}

	if options.ReadOnly {
		txOptions.AccessMode = pgx.ReadOnly
	} else {
		txOptions.AccessMode = pgx.ReadWrite
	}

	return txOptions
}

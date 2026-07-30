package pgxv5

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/tracelog"
)

var _ uow.UOW[any] = &pgUOW[any]{}

type pgUOW[TRepoRegistry any] struct {
	tx           pgx.Tx
	repoRegistry TRepoRegistry

	conn                *pgxpool.Conn
	logger              *slog.Logger
	options             *Options
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry]
}

func newPgUOW[TRepoRegistry any](
	conn *pgxpool.Conn,
	logger *slog.Logger,
	options *Options,
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry],
) *pgUOW[TRepoRegistry] {
	return &pgUOW[TRepoRegistry]{
		conn:                conn,
		logger:              logger,
		options:             options,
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
	pgxOptions, err := mapSQLTxOptionsToPgx(options)
	if err != nil {
		return err
	}

	tx, err := u.conn.BeginTx(ctx, pgxOptions)
	if err != nil {
		return err
	}

	if u.options.QueryLogLevel != tracelog.LogLevelNone {
		tx = newTracedTx(tx, &tracelog.TraceLog{
			Logger:   newPgxLogger(u.logger),
			LogLevel: u.options.QueryLogLevel,
		})
	}

	u.tx = tx
	u.repoRegistry = u.repoRegistryFactory(tx)

	u.logger.Debug("transaction started",
		"isolation", pgxOptions.IsoLevel,
		"readonly", pgxOptions.AccessMode == pgx.ReadOnly)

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

	u.logger.Debug("transaction committed")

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

	u.logger.Debug("transaction rolled back")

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

func mapSQLTxOptionsToPgx(options *sql.TxOptions) (pgx.TxOptions, error) {
	txOptions := pgx.TxOptions{}

	if options == nil {
		return txOptions, nil
	}

	switch options.Isolation {
	case sql.LevelDefault:
		// Left empty on purpose: the server picks its configured default.
	case sql.LevelReadUncommitted:
		txOptions.IsoLevel = pgx.ReadUncommitted
	case sql.LevelReadCommitted:
		txOptions.IsoLevel = pgx.ReadCommitted
	case sql.LevelRepeatableRead:
		txOptions.IsoLevel = pgx.RepeatableRead
	case sql.LevelSerializable:
		txOptions.IsoLevel = pgx.Serializable
	default:
		// sql.LevelSnapshot, sql.LevelLinearizable, sql.LevelWriteCommitted and
		// anything unknown: Postgres has no equivalent.
		return pgx.TxOptions{}, fmt.Errorf("pgxv5: %w: %s", ErrUnsupportedIsolationLevel, options.Isolation)
	}

	// Read-write is the Postgres default, so it is left unset to keep
	// sql.LevelDefault mapping to an entirely empty pgx.TxOptions.
	if options.ReadOnly {
		txOptions.AccessMode = pgx.ReadOnly
	}

	return txOptions, nil
}

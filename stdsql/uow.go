package stdsql

import (
	"context"
	"database/sql"

	uow "github.com/callmemars1/go-uow/v2"
)

var _ uow.UOW[any] = &sqlUOW[any]{}

type sqlUOW[TRepoRegistry any] struct {
	tx           *sql.Tx
	repoRegistry TRepoRegistry

	db                  *sql.DB
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry]
}

func newSQLUOW[TRepoRegistry any](db *sql.DB, repoRegistryFactory RepoRegistryFactory[TRepoRegistry]) *sqlUOW[TRepoRegistry] {
	return &sqlUOW[TRepoRegistry]{
		db:                  db,
		repoRegistryFactory: repoRegistryFactory,
	}
}

func (u *sqlUOW[TRepoRegistry]) MustRepoRegistry() TRepoRegistry {
	if u.tx == nil {
		panic("transaction not started")
	}
	return u.repoRegistry
}

func (u *sqlUOW[TRepoRegistry]) Begin(ctx context.Context, options *sql.TxOptions) error {
	// Returned as is: RunTx* already says which stage failed.
	tx, err := u.db.BeginTx(ctx, options)
	if err != nil {
		return err
	}
	u.tx = tx

	repoRegistry := u.repoRegistryFactory(tx)
	u.repoRegistry = repoRegistry

	return nil
}

func (u *sqlUOW[TRepoRegistry]) Commit(_ context.Context) error {
	if u.tx == nil {
		return uow.ErrTransactionNotStarted
	}

	if err := u.tx.Commit(); err != nil {
		return err
	}
	u.tx = nil

	return nil
}

func (u *sqlUOW[TRepoRegistry]) Rollback(_ context.Context) error {
	if u.tx == nil {
		return uow.ErrTransactionNotStarted
	}

	if err := u.tx.Rollback(); err != nil {
		return err
	}
	u.tx = nil

	return nil
}

// Close rolls back a still-open transaction and returns its connection to the
// pool. database/sql owns the connection itself, so there is nothing else to
// release here. Close is idempotent.
func (u *sqlUOW[TRepoRegistry]) Close() {
	if u.tx != nil {
		_ = u.tx.Rollback()
		u.tx = nil
	}
}

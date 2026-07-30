package uow

import (
	"context"
	"database/sql"
)

type UOW[TRepoRegistry any] interface {
	MustRepoRegistry() TRepoRegistry
	Begin(ctx context.Context, options *sql.TxOptions) error
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
	// Close releases every resource the UOW holds. A still-open transaction is
	// rolled back on a background context, so cleanup survives a cancelled
	// request context. Close is idempotent.
	Close()
}

type Factory[TRepoRegistry any] interface {
	NewUOW(ctx context.Context) (UOW[TRepoRegistry], error)
}

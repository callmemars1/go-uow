package stdsql

import (
	"context"
	"database/sql"

	uow "github.com/callmemars1/go-uow/v2"
)

var _ uow.Factory[any] = &Factory[any]{}

type RepoRegistryFactory[TRepoRegistry any] func(tx *sql.Tx) TRepoRegistry

type Factory[TRepoRegistry any] struct {
	db *sql.DB

	repoRegistryFactory RepoRegistryFactory[TRepoRegistry]
}

// NewFactory builds a factory over db. The database handle stays owned by the
// caller — the factory never closes it.
func NewFactory[TRepoRegistry any](
	db *sql.DB,
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry],
) *Factory[TRepoRegistry] {
	return &Factory[TRepoRegistry]{
		db:                  db,
		repoRegistryFactory: repoRegistryFactory,
	}
}

func (f *Factory[TRepoRegistry]) NewUOW(ctx context.Context) (uow.UOW[TRepoRegistry], error) {
	uow := newSQLUOW(f.db, f.repoRegistryFactory)

	return uow, nil
}

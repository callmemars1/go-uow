package pgxv5

import (
	"context"
	"log/slog"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var _ uow.Factory[any] = &Factory[any]{}

type RepoRegistryFactory[TRepoRegistry any] func(tx pgx.Tx) TRepoRegistry

type Factory[TRepoRegistry any] struct {
	pool    *pgxpool.Pool
	logger  *slog.Logger
	options *Options

	repoRegistryFactory RepoRegistryFactory[TRepoRegistry]
}

// NewFactory builds a factory without query logging. The pool stays owned by the
// caller — the factory never closes it.
func NewFactory[TRepoRegistry any](
	pool *pgxpool.Pool,
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry],
) *Factory[TRepoRegistry] {
	return NewFactoryWithOptions(pool, nil, DisableQueryLogging(), repoRegistryFactory)
}

// NewFactoryWithOptions builds a factory that logs queries through logger at
// options.QueryLogLevel. A nil logger discards everything; nil options fall back
// to DefaultOptions.
func NewFactoryWithOptions[TRepoRegistry any](
	pool *pgxpool.Pool,
	logger *slog.Logger,
	options *Options,
	repoRegistryFactory RepoRegistryFactory[TRepoRegistry],
) *Factory[TRepoRegistry] {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if options == nil {
		options = DefaultOptions()
	}

	return &Factory[TRepoRegistry]{
		pool:                pool,
		logger:              logger,
		options:             options,
		repoRegistryFactory: repoRegistryFactory,
	}
}

func (f *Factory[TRepoRegistry]) NewUOW(ctx context.Context) (uow.UOW[TRepoRegistry], error) {
	conn, err := f.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}

	return newPgUOW(conn, f.logger, f.options, f.repoRegistryFactory), nil
}

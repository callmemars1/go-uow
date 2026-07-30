package pgxv5

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/tracelog"
)

// tracedTx logs the queries a transaction runs. Only Exec, Query and QueryRow
// are traced — the paths repositories actually use.
type tracedTx struct {
	pgx.Tx
	tracer *tracelog.TraceLog
}

func newTracedTx(tx pgx.Tx, tracer *tracelog.TraceLog) *tracedTx {
	return &tracedTx{Tx: tx, tracer: tracer}
}

func (t *tracedTx) Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
	ctx = t.tracer.TraceQueryStart(ctx, t.Conn(), pgx.TraceQueryStartData{SQL: sql, Args: arguments})
	tag, err := t.Tx.Exec(ctx, sql, arguments...)
	t.tracer.TraceQueryEnd(ctx, t.Conn(), pgx.TraceQueryEndData{CommandTag: tag, Err: err})

	return tag, err
}

func (t *tracedTx) Query(ctx context.Context, sql string, arguments ...any) (pgx.Rows, error) {
	ctx = t.tracer.TraceQueryStart(ctx, t.Conn(), pgx.TraceQueryStartData{SQL: sql, Args: arguments})
	rows, err := t.Tx.Query(ctx, sql, arguments...)
	t.tracer.TraceQueryEnd(ctx, t.Conn(), pgx.TraceQueryEndData{Err: err})

	return rows, err
}

// QueryRow has no error to report until the row is scanned, so only the start of
// the query is traced.
func (t *tracedTx) QueryRow(ctx context.Context, sql string, arguments ...any) pgx.Row {
	ctx = t.tracer.TraceQueryStart(ctx, t.Conn(), pgx.TraceQueryStartData{SQL: sql, Args: arguments})

	return t.Tx.QueryRow(ctx, sql, arguments...)
}

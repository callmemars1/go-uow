package pgxv5_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"testing"
	"time"

	uow "github.com/callmemars1/go-uow/v2"
	"github.com/callmemars1/go-uow/v2/internal/testsupport"
	"github.com/callmemars1/go-uow/v2/pgxv5"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

var errAction = errors.New("action failed")

// itemsRegistry is the repository registry the tests run their statements
// through — the same shape a real application would define.
type itemsRegistry struct {
	tx pgx.Tx
}

func newItemsRegistry(tx pgx.Tx) itemsRegistry {
	return itemsRegistry{tx: tx}
}

func (r itemsRegistry) insert(ctx context.Context, id string, value int) error {
	_, err := r.tx.Exec(ctx, "INSERT INTO items (id, value) VALUES ($1, $2)", id, value)
	return err
}

func (r itemsRegistry) value(ctx context.Context, id string) (int, error) {
	var value int
	err := r.tx.QueryRow(ctx, "SELECT value FROM items WHERE id = $1", id).Scan(&value)

	return value, err
}

func (r itemsRegistry) update(ctx context.Context, id string, value int) error {
	_, err := r.tx.Exec(ctx, "UPDATE items SET value = $1 WHERE id = $2", value, id)
	return err
}

func (r itemsRegistry) isolationLevel(ctx context.Context) (string, error) {
	var level string
	err := r.tx.QueryRow(ctx, "SELECT current_setting('transaction_isolation')").Scan(&level)

	return level, err
}

func newPool(t *testing.T, maxConns int32) *pgxpool.Pool {
	t.Helper()

	pool := testsupport.NewPool(t, maxConns)
	createItems(t, pool)

	return pool
}

func createItems(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()

	_, err := pool.Exec(context.Background(),
		"CREATE TABLE items (id text PRIMARY KEY, value int NOT NULL)")
	require.NoError(t, err)
}

func itemCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()

	var count int
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT count(*) FROM items").Scan(&count))

	return count
}

func TestRunTx_CommitsAndDataIsVisibleAfterwards(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, 1, itemCount(t, pool))
}

func TestRunTx_ActionError_RollsBackAndPropagatesTheError(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		if err := r.insert(context.Background(), "a", 1); err != nil {
			return err
		}
		return errAction
	}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Zero(t, itemCount(t, pool), "the insert was rolled back")
}

func TestRunTx_Panic_RollsBackAndRepanics(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	require.PanicsWithValue(t, "boom", func() {
		_ = uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
			require.NoError(t, r.insert(context.Background(), "a", 1))
			panic("boom")
		}, uow.DefaultTxOptions())
	})

	require.Zero(t, itemCount(t, pool), "the insert was rolled back")
}

// TestRunTx_FailingBeginReturnsTheConnectionToThePool is the regression test for
// the leak: Begin used to fail after the connection had been acquired, and
// nothing ever released it.
func TestRunTx_FailingBeginReturnsTheConnectionToThePool(t *testing.T) {
	t.Parallel()

	const maxConns = 2
	pool := newPool(t, maxConns)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	unsupported := &sql.TxOptions{Isolation: sql.LevelLinearizable}
	for i := range maxConns * 5 {
		err := uow.RunTx(context.Background(), factory, func(itemsRegistry) error {
			t.Fatal("the action must not run when Begin failed")
			return nil
		}, unsupported)

		require.ErrorIs(t, err, pgxv5.ErrUnsupportedIsolationLevel, "attempt %d", i)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := uow.RunTx(ctx, factory, func(r itemsRegistry) error {
		return r.insert(ctx, "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err, "the pool still hands out connections")
	require.Equal(t, 1, itemCount(t, pool))
}

func TestRunTx_CommitError_IsWrappedAndReleasesTheConnection(t *testing.T) {
	t.Parallel()

	pool := testsupport.NewPool(t, 1)
	_, err := pool.Exec(context.Background(),
		`CREATE TABLE items (
			id text PRIMARY KEY,
			value int NOT NULL,
			CONSTRAINT items_value_key UNIQUE (value) DEFERRABLE INITIALLY DEFERRED
		)`)
	require.NoError(t, err)

	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	err = uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		ctx := context.Background()
		if err := r.insert(ctx, "a", 1); err != nil {
			return err
		}
		// The deferred unique constraint only fires at COMMIT.
		return r.insert(ctx, "b", 1)
	}, uow.DefaultTxOptions())

	require.ErrorContains(t, err, "unitofwork: failed to commit")

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23505", pgErr.Code)

	require.Zero(t, itemCount(t, pool))

	// The pool holds a single connection: this only works if the failed commit
	// gave it back.
	require.NoError(t, uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "c", 3)
	}, uow.DefaultTxOptions()))
}

func TestUOW_CloseIsIdempotent(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 1)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	u, err := factory.NewUOW(ctx)
	require.NoError(t, err)
	require.NoError(t, u.Begin(ctx, uow.DefaultTxOptions()))
	require.NoError(t, u.MustRepoRegistry().insert(ctx, "a", 1))

	require.NotPanics(t, u.Close)
	require.NotPanics(t, u.Close, "the second Close is a no-op")

	require.Zero(t, itemCount(t, pool), "Close rolled the transaction back")
	require.NoError(t, uow.RunTx(ctx, factory, func(r itemsRegistry) error {
		return r.insert(ctx, "b", 2)
	}, uow.DefaultTxOptions()), "the single pooled connection was released once")
}

func TestUOW_CloseWithoutBegin(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 1)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	u, err := factory.NewUOW(ctx)
	require.NoError(t, err)
	require.NotPanics(t, u.Close)

	require.NoError(t, uow.RunTx(ctx, factory, func(r itemsRegistry) error {
		return r.insert(ctx, "a", 1)
	}, uow.DefaultTxOptions()))
}

func TestUOW_CloseRollsBackOnACancelledContext(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 1)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx, cancel := context.WithCancel(context.Background())

	u, err := factory.NewUOW(ctx)
	require.NoError(t, err)
	require.NoError(t, u.Begin(ctx, uow.DefaultTxOptions()))
	require.NoError(t, u.MustRepoRegistry().insert(ctx, "a", 1))

	cancel()
	u.Close()

	require.Zero(t, itemCount(t, pool), "cleanup does not depend on the request context")
}

func TestRunTxWithResult_ReturnsAValue(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	value, err := uow.RunTxWithResult(ctx, factory, func(r itemsRegistry) (int, error) {
		if err := r.insert(ctx, "a", 42); err != nil {
			return 0, err
		}
		return r.value(ctx, "a")
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, 42, value)
}

func TestRunTxWithResult_ReturnsTheZeroValueOnError(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	value, err := uow.RunTxWithResult(ctx, factory, func(r itemsRegistry) (int, error) {
		if err := r.insert(ctx, "a", 42); err != nil {
			return 0, err
		}
		return 42, errAction
	}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Zero(t, value)
	require.Zero(t, itemCount(t, pool))
}

func TestBegin_ReadOnlyTransactionRejectsWrites(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.ReadOnlyTxOptions())

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "25006", pgErr.Code, "read_only_sql_transaction")
	require.Zero(t, itemCount(t, pool))
}

func TestBegin_AppliesTheRequestedIsolationLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		options *sql.TxOptions
		want    string
	}{
		{name: "default options", options: uow.DefaultTxOptions(), want: "read committed"},
		{name: "serializable", options: uow.SerializableTxOptions(), want: "serializable"},
		{name: "read only", options: uow.ReadOnlyTxOptions(), want: "read committed"},
		{name: "repeatable read", options: &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, want: "repeatable read"},
		{name: "read uncommitted", options: &sql.TxOptions{Isolation: sql.LevelReadUncommitted}, want: "read uncommitted"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := newPool(t, 5)
			factory := pgxv5.NewFactory(pool, newItemsRegistry)

			level, err := uow.RunTxWithResult(context.Background(), factory,
				func(r itemsRegistry) (string, error) {
					return r.isolationLevel(context.Background())
				}, tt.options)

			require.NoError(t, err)
			require.Equal(t, tt.want, level)
		})
	}
}

// TestBegin_LevelDefaultLeavesTheChoiceToTheServer is the regression test for
// sql.LevelDefault being silently rewritten to read committed: the server here
// defaults to repeatable read, and that is what the transaction must get.
func TestBegin_LevelDefaultLeavesTheChoiceToTheServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		options *sql.TxOptions
	}{
		{name: "explicit LevelDefault", options: &sql.TxOptions{Isolation: sql.LevelDefault}},
		{name: "nil options", options: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := testsupport.NewPoolWithParams(t, 5, map[string]string{
				"default_transaction_isolation": "repeatable read",
			})
			factory := pgxv5.NewFactory(pool, newItemsRegistry)

			level, err := uow.RunTxWithResult(context.Background(), factory,
				func(r itemsRegistry) (string, error) {
					return r.isolationLevel(context.Background())
				}, tt.options)

			require.NoError(t, err)
			require.Equal(t, "repeatable read", level)
		})
	}
}

func TestBegin_UnsupportedIsolationLevelsFail(t *testing.T) {
	t.Parallel()

	levels := []sql.IsolationLevel{
		sql.LevelSnapshot,
		sql.LevelLinearizable,
		sql.LevelWriteCommitted,
		sql.IsolationLevel(42),
	}

	for _, level := range levels {
		t.Run(level.String(), func(t *testing.T) {
			t.Parallel()

			pool := newPool(t, 5)
			factory := pgxv5.NewFactory(pool, newItemsRegistry)

			err := uow.RunTx(context.Background(), factory, func(itemsRegistry) error {
				t.Fatal("the action must not run on an unsupported isolation level")
				return nil
			}, &sql.TxOptions{Isolation: level})

			require.ErrorIs(t, err, pgxv5.ErrUnsupportedIsolationLevel)
		})
	}
}

// TestRunTxWithRetry_RetriesSerializationFailures forces a real 40001: the first
// attempt takes its snapshot, an outside connection commits over the same row,
// and the attempt's own UPDATE then loses the race.
func TestRunTxWithRetry_RetriesSerializationFailures(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	require.NoError(t, uow.RunTx(ctx, factory, func(r itemsRegistry) error {
		return r.insert(ctx, "a", 1)
	}, uow.DefaultTxOptions()))

	attempts := 0
	value, err := uow.RunTxWithRetry(ctx, factory, func(r itemsRegistry) (int, error) {
		attempts++

		current, err := r.value(ctx, "a")
		if err != nil {
			return 0, err
		}

		if attempts == 1 {
			// A competing transaction commits between our snapshot and our write.
			_, err := pool.Exec(ctx, "UPDATE items SET value = 100 WHERE id = 'a'")
			require.NoError(t, err)
		}

		if err := r.update(ctx, "a", current+1); err != nil {
			return 0, err
		}

		return current + 1, nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, pgxv5.DefaultRetryPolicy())

	require.NoError(t, err)
	require.Equal(t, 2, attempts, "the second attempt runs in a fresh transaction")
	require.Equal(t, 101, value, "the retry re-read the value the competitor committed")

	var stored int
	require.NoError(t, pool.QueryRow(ctx, "SELECT value FROM items WHERE id = 'a'").Scan(&stored))
	require.Equal(t, 101, stored)
}

func TestRunTxWithRetry_DoesNotRetryOtherErrors(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactory(pool, newItemsRegistry)
	ctx := context.Background()

	attempts := 0
	_, err := uow.RunTxWithRetry(ctx, factory, func(r itemsRegistry) (int, error) {
		attempts++
		if err := r.insert(ctx, "a", 1); err != nil {
			return 0, err
		}
		// A duplicate key is a 23505: nothing a retry would fix.
		return 0, r.insert(ctx, "a", 2)
	}, uow.DefaultTxOptions(), pgxv5.DefaultRetryPolicy())

	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "23505", pgErr.Code)
	require.Equal(t, 1, attempts)
}

func TestFactory_LogsQueriesWhenLoggingIsEnabled(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)

	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	factory := pgxv5.NewFactoryWithOptions(pool, logger, pgxv5.DefaultOptions(), newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Contains(t, logs.String(), "INSERT INTO items")
	require.Contains(t, logs.String(), "transaction committed")
}

func TestFactory_QueryLoggingCanBeDisabled(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)

	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	factory := pgxv5.NewFactoryWithOptions(pool, logger, pgxv5.DisableQueryLogging(), newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.NotContains(t, logs.String(), "INSERT INTO items")
	require.Equal(t, 1, itemCount(t, pool), "the statement still ran")
}

func TestFactory_WithoutALoggerStillWorks(t *testing.T) {
	t.Parallel()

	pool := newPool(t, 5)
	factory := pgxv5.NewFactoryWithOptions(pool, nil, nil, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, 1, itemCount(t, pool))
}

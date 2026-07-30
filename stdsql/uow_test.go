package stdsql_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	uow "github.com/callmemars1/go-uow/v2"
	"github.com/callmemars1/go-uow/v2/internal/testsupport"
	"github.com/callmemars1/go-uow/v2/stdsql"

	"github.com/stretchr/testify/require"
)

var errAction = errors.New("action failed")

type itemsRegistry struct {
	tx *sql.Tx
}

func newItemsRegistry(tx *sql.Tx) itemsRegistry {
	return itemsRegistry{tx: tx}
}

func (r itemsRegistry) insert(ctx context.Context, id string, value int) error {
	_, err := r.tx.ExecContext(ctx, "INSERT INTO items (id, value) VALUES ($1, $2)", id, value)
	return err
}

func (r itemsRegistry) value(ctx context.Context, id string) (int, error) {
	var value int
	err := r.tx.QueryRowContext(ctx, "SELECT value FROM items WHERE id = $1", id).Scan(&value)

	return value, err
}

func newDB(t *testing.T, maxOpenConns int) *sql.DB {
	t.Helper()

	db := testsupport.NewDB(t, maxOpenConns)
	_, err := db.ExecContext(context.Background(),
		"CREATE TABLE items (id text PRIMARY KEY, value int NOT NULL)")
	require.NoError(t, err)

	return db
}

func itemCount(t *testing.T, db *sql.DB) int {
	t.Helper()

	var count int
	require.NoError(t, db.QueryRowContext(context.Background(), "SELECT count(*) FROM items").Scan(&count))

	return count
}

func TestRunTx_Commits(t *testing.T) {
	t.Parallel()

	db := newDB(t, 5)
	factory := stdsql.NewFactory(db, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, 1, itemCount(t, db))
}

func TestRunTx_ActionError_RollsBack(t *testing.T) {
	t.Parallel()

	db := newDB(t, 5)
	factory := stdsql.NewFactory(db, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		if err := r.insert(context.Background(), "a", 1); err != nil {
			return err
		}
		return errAction
	}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Zero(t, itemCount(t, db))
}

func TestRunTxWithResult_ReturnsAValue(t *testing.T) {
	t.Parallel()

	db := newDB(t, 5)
	factory := stdsql.NewFactory(db, newItemsRegistry)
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

func TestUOW_CloseIsIdempotent(t *testing.T) {
	t.Parallel()

	db := newDB(t, 1)
	factory := stdsql.NewFactory(db, newItemsRegistry)
	ctx := context.Background()

	u, err := factory.NewUOW(ctx)
	require.NoError(t, err)
	require.NoError(t, u.Begin(ctx, uow.DefaultTxOptions()))
	require.NoError(t, u.MustRepoRegistry().insert(ctx, "a", 1))

	require.NotPanics(t, u.Close)
	require.NotPanics(t, u.Close, "the second Close is a no-op")

	require.Zero(t, itemCount(t, db), "Close rolled the transaction back")
	require.NoError(t, uow.RunTx(ctx, factory, func(r itemsRegistry) error {
		return r.insert(ctx, "b", 2)
	}, uow.DefaultTxOptions()), "the single connection was returned to the pool")
}

func TestBegin_ReadOnlyTransactionRejectsWrites(t *testing.T) {
	t.Parallel()

	db := newDB(t, 5)
	factory := stdsql.NewFactory(db, newItemsRegistry)

	err := uow.RunTx(context.Background(), factory, func(r itemsRegistry) error {
		return r.insert(context.Background(), "a", 1)
	}, uow.ReadOnlyTxOptions())

	require.ErrorContains(t, err, "read-only transaction")
	require.Zero(t, itemCount(t, db))
}

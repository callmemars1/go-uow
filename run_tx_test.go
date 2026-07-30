package uow_test

import (
	"context"
	"errors"
	"testing"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/stretchr/testify/require"
)

var errAction = errors.New("action failed")

func TestRunTxWithResult_CommitsAndReturnsValue(t *testing.T) {
	t.Parallel()

	u := &fakeUOW{registry: repoRegistry{name: "registry"}}

	res, err := uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(r repoRegistry) (string, error) {
			return r.name, nil
		}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, "registry", res)
	require.Equal(t, 1, u.commits)
	require.Zero(t, u.rollbacks)
	require.Equal(t, 1, u.closes)
}

func TestRunTxWithResult_ActionError_RollsBackAndReturnsZeroValue(t *testing.T) {
	t.Parallel()

	u := &fakeUOW{}

	res, err := uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(repoRegistry) (string, error) {
			return "written", errAction
		}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Equal(t, errAction, err, "the action error is returned as is, without wrapping")
	require.Empty(t, res)
	require.Equal(t, 1, u.rollbacks)
	require.Zero(t, u.commits)
	require.Equal(t, 1, u.closes)
}

func TestRunTxWithResult_ActionErrorAndRollbackError_KeepsBoth(t *testing.T) {
	t.Parallel()

	rollbackErr := errors.New("connection reset")
	u := &fakeUOW{rollbackErr: rollbackErr}

	_, err := uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(repoRegistry) (string, error) {
			return "", errAction
		}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Contains(t, err.Error(), "rollback also failed")
	require.Contains(t, err.Error(), rollbackErr.Error())
	require.Equal(t, 1, u.closes)
}

func TestRunTxWithResult_NewUOWError_IsWrapped(t *testing.T) {
	t.Parallel()

	acquireErr := errors.New("pool exhausted")
	factory := newFakeFactory()
	factory.newUOWErr = acquireErr

	_, err := uow.RunTxWithResult(context.Background(), factory,
		func(repoRegistry) (string, error) {
			t.Fatal("action must not run when the UOW could not be created")
			return "", nil
		}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, acquireErr)
	require.Contains(t, err.Error(), "unitofwork: failed to create uow")
}

func TestRunTxWithResult_BeginError_IsWrappedAndClosesUOW(t *testing.T) {
	t.Parallel()

	beginErr := errors.New("unsupported isolation level")
	u := &fakeUOW{beginErr: beginErr}

	_, err := uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(repoRegistry) (string, error) {
			t.Fatal("action must not run when Begin failed")
			return "", nil
		}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, beginErr)
	require.Contains(t, err.Error(), "unitofwork: failed to begin transaction")
	require.Equal(t, 1, u.closes, "the UOW must be closed so its connection goes back to the pool")
}

func TestRunTxWithResult_CommitError_IsWrappedAndReturnsZeroValue(t *testing.T) {
	t.Parallel()

	commitErr := errors.New("deferred constraint violated")
	u := &fakeUOW{commitErr: commitErr}

	res, err := uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(repoRegistry) (string, error) {
			return "written", nil
		}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, commitErr)
	require.Contains(t, err.Error(), "unitofwork: failed to commit")
	require.Empty(t, res)
	require.Equal(t, 1, u.closes)
}

func TestRunTxWithResult_Panic_RollsBackAndRepanics(t *testing.T) {
	t.Parallel()

	u := &fakeUOW{}

	require.PanicsWithValue(t, "boom", func() {
		_, _ = uow.RunTxWithResult(context.Background(), newFakeFactory(u),
			func(repoRegistry) (string, error) {
				panic("boom")
			}, uow.DefaultTxOptions())
	})

	require.Equal(t, 1, u.rollbacks)
	require.Zero(t, u.commits)
	require.Equal(t, 1, u.closes)
}

func TestRunTxWithResult_PanicAndRollbackError_KeepsBothCauses(t *testing.T) {
	t.Parallel()

	rollbackErr := errors.New("connection reset")
	u := &fakeUOW{rollbackErr: rollbackErr}
	panicErr := errors.New("boom")

	defer func() {
		p := recover()
		require.NotNil(t, p)

		err, ok := p.(error)
		require.True(t, ok, "an error panic stays an error")
		require.ErrorIs(t, err, panicErr, "the original panic is still reachable")
		require.Contains(t, err.Error(), rollbackErr.Error())
		require.Equal(t, 1, u.closes)
	}()

	_, _ = uow.RunTxWithResult(context.Background(), newFakeFactory(u),
		func(repoRegistry) (string, error) {
			panic(panicErr)
		}, uow.DefaultTxOptions())
}

func TestRunTx_ReturnsActionErrorAsIs(t *testing.T) {
	t.Parallel()

	u := &fakeUOW{registry: repoRegistry{name: "registry"}}

	var got repoRegistry
	err := uow.RunTx(context.Background(), newFakeFactory(u), func(r repoRegistry) error {
		got = r
		return errAction
	}, uow.DefaultTxOptions())

	require.ErrorIs(t, err, errAction)
	require.Equal(t, "registry", got.name, "the action receives the registry, not the UOW")
	require.Equal(t, 1, u.rollbacks)
}

func TestRunTx_Commits(t *testing.T) {
	t.Parallel()

	u := &fakeUOW{}

	err := uow.RunTx(context.Background(), newFakeFactory(u), func(repoRegistry) error {
		return nil
	}, uow.DefaultTxOptions())

	require.NoError(t, err)
	require.Equal(t, 1, u.commits)
	require.Equal(t, 1, u.closes)
}

package uow

import (
	"context"
	"database/sql"
	"fmt"
)

// TxActionWithResult is the work to run inside a transaction. It receives the
// repository registry bound to that transaction and returns its result.
type TxActionWithResult[TRepoRegistry any, TReturn any] func(TRepoRegistry) (TReturn, error)

// RunTxWithResult runs action in a transaction and returns its result. The
// transaction is committed when action returns nil, and rolled back when it
// returns an error or panics; a panic is re-raised after the rollback. On any
// failure the zero value is returned, and the error is wrapped with the stage it
// failed at while staying inspectable through errors.Is.
func RunTxWithResult[TRepoRegistry any, TReturn any](
	ctx context.Context,
	factory Factory[TRepoRegistry],
	action TxActionWithResult[TRepoRegistry, TReturn],
	options *sql.TxOptions,
) (TReturn, error) {
	var zero TReturn

	u, err := factory.NewUOW(ctx)
	if err != nil {
		return zero, fmt.Errorf("unitofwork: failed to create uow: %w", err)
	}
	defer u.Close()

	if err := u.Begin(ctx, options); err != nil {
		return zero, fmt.Errorf("unitofwork: failed to begin transaction: %w", err)
	}

	defer func() {
		p := recover()
		if p == nil {
			return
		}

		if rbErr := u.Rollback(ctx); rbErr != nil {
			panic(panicWithRollbackError(p, rbErr))
		}

		panic(p)
	}()

	res, err := action(u.MustRepoRegistry())
	if err != nil {
		if rbErr := u.Rollback(ctx); rbErr != nil {
			return zero, fmt.Errorf("unitofwork: action failed (rollback also failed: %w): %w", rbErr, err)
		}

		return zero, err
	}

	if err := u.Commit(ctx); err != nil {
		return zero, fmt.Errorf("unitofwork: failed to commit: %w", err)
	}

	return res, nil
}

// TxAction is TxActionWithResult for work that produces no result.
type TxAction[TRepoRegistry any] func(TRepoRegistry) error

// RunTx runs action in a transaction, discarding its result.
func RunTx[TRepoRegistry any](
	ctx context.Context,
	factory Factory[TRepoRegistry],
	action TxAction[TRepoRegistry],
	options *sql.TxOptions,
) error {
	_, err := RunTxWithResult(ctx, factory, func(repoRegistry TRepoRegistry) (struct{}, error) {
		return struct{}{}, action(repoRegistry)
	}, options)

	return err
}

// panicWithRollbackError keeps the original panic reachable: an error panic stays
// in the chain for errors.Is, anything else is rendered into the message.
func panicWithRollbackError(p any, rollbackErr error) error {
	if pErr, ok := p.(error); ok {
		return fmt.Errorf("unitofwork: panic during transaction (rollback also failed: %w): %w", rollbackErr, pErr)
	}

	return fmt.Errorf("unitofwork: panic during transaction (rollback also failed: %w): %v", rollbackErr, p)
}

package uow

import (
	"context"
	"database/sql"
	"fmt"
)

type TxActionWithResult[TRepoRegistry any, TReturn any] func(TRepoRegistry) (TReturn, error)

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
			return zero, fmt.Errorf("unitofwork: action failed (rollback also failed: %v): %w", rbErr, err)
		}

		return zero, err
	}

	if err := u.Commit(ctx); err != nil {
		return zero, fmt.Errorf("unitofwork: failed to commit: %w", err)
	}

	return res, nil
}

type TxAction[TRepoRegistry any] func(TRepoRegistry) error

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
		return fmt.Errorf("unitofwork: panic during transaction (rollback also failed: %v): %w", rollbackErr, pErr)
	}

	return fmt.Errorf("unitofwork: panic during transaction (rollback also failed: %v): %v", rollbackErr, p)
}

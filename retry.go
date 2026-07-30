package uow

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"time"
)

// RetryPolicy describes how RunTxWithRetry reacts to a failed transaction.
type RetryPolicy struct {
	// MaxAttempts is the total number of transactions to run, not the number of
	// extra tries. Anything below 1 counts as 1.
	MaxAttempts int
	// BaseBackoff is the delay before the second attempt. It doubles with every
	// further attempt, capped by MaxBackoff.
	BaseBackoff time.Duration
	// MaxBackoff caps the delay. Zero means uncapped.
	MaxBackoff time.Duration
	// IsRetryable decides whether an error is worth another transaction. A nil
	// predicate retries nothing. Driver packages ship one — see pgxv5.IsRetryable.
	IsRetryable func(error) bool
}

// DefaultRetryPolicy retries three times with a short, jittered backoff.
func DefaultRetryPolicy(isRetryable func(error) bool) RetryPolicy {
	return RetryPolicy{
		MaxAttempts: 3,
		BaseBackoff: 50 * time.Millisecond,
		MaxBackoff:  time.Second,
		IsRetryable: isRetryable,
	}
}

// BackoffFor returns the delay before the attempt following the given one.
// It is deterministic in rnd, which is expected in [0, 1] and spreads the delay
// over the upper half of the exponential window.
func (p RetryPolicy) BackoffFor(attempt int, rnd float64) time.Duration {
	if p.BaseBackoff <= 0 {
		return 0
	}

	// 2^16 × BaseBackoff is past any sane MaxBackoff, and keeps the shift safe.
	const maxShift = 16

	shift := max(attempt-1, 0)
	shift = min(shift, maxShift)

	delay := p.BaseBackoff << shift
	if p.MaxBackoff > 0 && delay > p.MaxBackoff {
		delay = p.MaxBackoff
	}

	rnd = min(max(rnd, 0), 1)

	return time.Duration(float64(delay) * (0.5 + 0.5*rnd))
}

// RunTxWithRetry runs action in a transaction, retrying the whole transaction —
// a fresh UOW every time — while retry.IsRetryable accepts the error. It is the
// building block for optimistic concurrency: re-read and re-decide on conflict.
func RunTxWithRetry[TRepoRegistry any, TReturn any](
	ctx context.Context,
	factory Factory[TRepoRegistry],
	action TxActionWithResult[TRepoRegistry, TReturn],
	options *sql.TxOptions,
	retry RetryPolicy,
) (TReturn, error) {
	var zero TReturn

	attempts := max(retry.MaxAttempts, 1)

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, fmt.Errorf("unitofwork: retry aborted: %w", err)
		}

		res, err := RunTxWithResult(ctx, factory, action, options)
		if err == nil {
			return res, nil
		}

		if retry.IsRetryable == nil || !retry.IsRetryable(err) {
			return zero, err
		}

		if attempt >= attempts {
			return zero, fmt.Errorf("unitofwork: %w after %d attempts: %w", ErrRetryExhausted, attempts, err)
		}

		if waitErr := wait(ctx, retry.BackoffFor(attempt, rand.Float64())); waitErr != nil {
			return zero, fmt.Errorf("unitofwork: retry aborted (last error: %w): %w", err, waitErr)
		}
	}
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

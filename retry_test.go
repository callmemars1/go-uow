package uow_test

import (
	"context"
	"errors"
	"testing"
	"time"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/stretchr/testify/require"
)

var errRetryable = errors.New("serialization failure")

func retryPolicy(maxAttempts int, baseBackoff time.Duration) uow.RetryPolicy {
	return uow.RetryPolicy{
		MaxAttempts: maxAttempts,
		BaseBackoff: baseBackoff,
		MaxBackoff:  baseBackoff,
		IsRetryable: func(err error) bool { return errors.Is(err, errRetryable) },
	}
}

func TestRunTxWithRetry_RetriesInAFreshTransaction(t *testing.T) {
	t.Parallel()

	uows := []*fakeUOW{{}, {}, {}}
	factory := newFakeFactory(uows...)

	attempts := 0
	res, err := uow.RunTxWithRetry(context.Background(), factory,
		func(repoRegistry) (string, error) {
			attempts++
			if attempts < 3 {
				return "", errRetryable
			}
			return "done", nil
		}, uow.DefaultTxOptions(), retryPolicy(3, time.Millisecond))

	require.NoError(t, err)
	require.Equal(t, "done", res)
	require.Equal(t, 3, attempts)
	require.Equal(t, 3, factory.news, "every attempt runs in its own UOW")

	for i, u := range uows {
		require.Equal(t, 1, u.begins, "UOW %d started exactly one transaction", i)
		require.Equal(t, 1, u.closes, "UOW %d was closed", i)
	}
	require.Equal(t, 1, uows[0].rollbacks)
	require.Equal(t, 1, uows[1].rollbacks)
	require.Equal(t, 1, uows[2].commits)
}

func TestRunTxWithRetry_NonRetryableErrorIsNotRetried(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{})

	attempts := 0
	_, err := uow.RunTxWithRetry(context.Background(), factory,
		func(repoRegistry) (string, error) {
			attempts++
			return "", errAction
		}, uow.DefaultTxOptions(), retryPolicy(3, time.Millisecond))

	require.ErrorIs(t, err, errAction)
	require.NotErrorIs(t, err, uow.ErrRetryExhausted)
	require.Equal(t, 1, attempts)
	require.Equal(t, 1, factory.news)
}

func TestRunTxWithRetry_ExhaustsAttempts(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{}, &fakeUOW{}, &fakeUOW{})

	attempts := 0
	res, err := uow.RunTxWithRetry(context.Background(), factory,
		func(repoRegistry) (string, error) {
			attempts++
			return "written", errRetryable
		}, uow.DefaultTxOptions(), retryPolicy(3, time.Millisecond))

	require.ErrorIs(t, err, uow.ErrRetryExhausted)
	require.ErrorIs(t, err, errRetryable, "the last failure stays reachable")
	require.Empty(t, res)
	require.Equal(t, 3, attempts)
}

func TestRunTxWithRetry_CancelledContextStopsRetriesImmediately(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{}, &fakeUOW{}, &fakeUOW{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	attempts := 0
	start := time.Now()
	_, err := uow.RunTxWithRetry(ctx, factory,
		func(repoRegistry) (string, error) {
			attempts++
			cancel()
			return "", errRetryable
		}, uow.DefaultTxOptions(), retryPolicy(3, 10*time.Second))

	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 1, attempts, "the backoff is abandoned, not waited out")
	require.Less(t, time.Since(start), time.Second)
}

func TestRunTxWithRetry_AlreadyCancelledContextRunsNothing(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := uow.RunTxWithRetry(ctx, factory,
		func(repoRegistry) (string, error) {
			t.Fatal("no transaction may start on a cancelled context")
			return "", nil
		}, uow.DefaultTxOptions(), retryPolicy(3, time.Millisecond))

	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, factory.news)
}

func TestRunTxWithRetry_NilPredicateRetriesNothing(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{})

	attempts := 0
	_, err := uow.RunTxWithRetry(context.Background(), factory,
		func(repoRegistry) (string, error) {
			attempts++
			return "", errRetryable
		}, uow.DefaultTxOptions(), uow.RetryPolicy{MaxAttempts: 3, IsRetryable: nil})

	require.ErrorIs(t, err, errRetryable)
	require.Equal(t, 1, attempts)
}

func TestRunTxWithRetry_NonPositiveMaxAttemptsRunsOnce(t *testing.T) {
	t.Parallel()

	factory := newFakeFactory(&fakeUOW{})

	attempts := 0
	_, err := uow.RunTxWithRetry(context.Background(), factory,
		func(repoRegistry) (string, error) {
			attempts++
			return "", errRetryable
		}, uow.DefaultTxOptions(), retryPolicy(0, time.Millisecond))

	require.ErrorIs(t, err, uow.ErrRetryExhausted)
	require.Equal(t, 1, attempts)
}

func TestRetryPolicy_BackoffFor(t *testing.T) {
	t.Parallel()

	policy := uow.RetryPolicy{BaseBackoff: 100 * time.Millisecond, MaxBackoff: time.Second}

	t.Run("grows exponentially", func(t *testing.T) {
		t.Parallel()

		require.Equal(t, 100*time.Millisecond, policy.BackoffFor(1, 1))
		require.Equal(t, 200*time.Millisecond, policy.BackoffFor(2, 1))
		require.Equal(t, 400*time.Millisecond, policy.BackoffFor(3, 1))
	})

	t.Run("jitter spans the upper half of the window", func(t *testing.T) {
		t.Parallel()

		require.Equal(t, 50*time.Millisecond, policy.BackoffFor(1, 0))
		require.Equal(t, 75*time.Millisecond, policy.BackoffFor(1, 0.5))
		require.Equal(t, 100*time.Millisecond, policy.BackoffFor(1, 1))
	})

	t.Run("never exceeds MaxBackoff", func(t *testing.T) {
		t.Parallel()

		for attempt := 1; attempt <= 64; attempt++ {
			require.LessOrEqual(t, policy.BackoffFor(attempt, 1), time.Second)
		}
	})

	t.Run("out-of-range rnd is clamped", func(t *testing.T) {
		t.Parallel()

		require.Equal(t, policy.BackoffFor(1, 0), policy.BackoffFor(1, -5))
		require.Equal(t, policy.BackoffFor(1, 1), policy.BackoffFor(1, 5))
	})

	t.Run("zero BaseBackoff means no wait", func(t *testing.T) {
		t.Parallel()

		require.Zero(t, uow.RetryPolicy{MaxBackoff: time.Second}.BackoffFor(3, 1))
	})
}

func TestDefaultRetryPolicy(t *testing.T) {
	t.Parallel()

	policy := uow.DefaultRetryPolicy(func(error) bool { return true })

	require.Equal(t, 3, policy.MaxAttempts)
	require.Positive(t, policy.BaseBackoff)
	require.True(t, policy.IsRetryable(errRetryable))
}

package pgxv5_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/callmemars1/go-uow/v2/pgxv5"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestIsRetryable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "serialization failure", err: &pgconn.PgError{Code: "40001"}, want: true},
		{name: "deadlock detected", err: &pgconn.PgError{Code: "40P01"}, want: true},
		{name: "wrapped serialization failure", err: fmt.Errorf("unitofwork: failed to commit: %w", &pgconn.PgError{Code: "40001"}), want: true},
		{name: "unique violation", err: &pgconn.PgError{Code: "23505"}, want: false},
		{name: "read only transaction", err: &pgconn.PgError{Code: "25006"}, want: false},
		{name: "plain error mentioning 40001", err: errors.New("SQLSTATE 40001"), want: false},
		{name: "nil", err: nil, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tt.want, pgxv5.IsRetryable(tt.err))
		})
	}
}

func TestDefaultRetryPolicy(t *testing.T) {
	t.Parallel()

	policy := pgxv5.DefaultRetryPolicy()

	require.Equal(t, 3, policy.MaxAttempts)
	require.True(t, policy.IsRetryable(&pgconn.PgError{Code: "40P01"}))
	require.False(t, policy.IsRetryable(&pgconn.PgError{Code: "23505"}))
}

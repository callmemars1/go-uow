package pgxv5

import (
	"errors"

	uow "github.com/callmemars1/go-uow/v2"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// https://www.postgresql.org/docs/current/errcodes-appendix.html
	serializationFailure = "40001"
	deadlockDetected     = "40P01"
)

// IsRetryable reports whether err is a Postgres concurrency failure that a fresh
// transaction can resolve. Matching is on the SQLSTATE code, never on the message.
func IsRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}

	return pgErr.Code == serializationFailure || pgErr.Code == deadlockDetected
}

// DefaultRetryPolicy is uow.DefaultRetryPolicy wired to IsRetryable.
func DefaultRetryPolicy() uow.RetryPolicy {
	return uow.DefaultRetryPolicy(IsRetryable)
}

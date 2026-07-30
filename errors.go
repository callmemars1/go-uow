package uow

import (
	"errors"
)

var (
	ErrTransactionNotStarted = errors.New("transaction not started")
	// ErrRetryExhausted wraps the last failure once RunTxWithRetry runs out of
	// attempts. That failure stays in the chain for errors.Is.
	ErrRetryExhausted = errors.New("retry attempts exhausted")
)

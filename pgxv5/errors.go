package pgxv5

import "errors"

// ErrUnsupportedIsolationLevel is returned from Begin for database/sql isolation
// levels Postgres has no equivalent for. Degrading them silently would hand the
// caller weaker guarantees than they asked for.
var ErrUnsupportedIsolationLevel = errors.New("unsupported isolation level")

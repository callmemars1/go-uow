package pgxv5

import (
	"log/slog"

	"github.com/jackc/pgx/v5/tracelog"
)

type Options struct {
	// QueryLogLevel controls query logging. At tracelog.LogLevelNone no tracing
	// wrapper is built at all.
	QueryLogLevel tracelog.LogLevel
}

func DefaultOptions() *Options {
	return &Options{
		QueryLogLevel: tracelog.LogLevelDebug,
	}
}

func WithQueryLogLevel(level slog.Level) *Options {
	opts := DefaultOptions()

	switch level {
	case slog.LevelDebug:
		opts.QueryLogLevel = tracelog.LogLevelDebug
	case slog.LevelInfo:
		opts.QueryLogLevel = tracelog.LogLevelInfo
	case slog.LevelWarn:
		opts.QueryLogLevel = tracelog.LogLevelWarn
	case slog.LevelError:
		opts.QueryLogLevel = tracelog.LogLevelError
	default:
		opts.QueryLogLevel = tracelog.LogLevelInfo
	}

	return opts
}

func DisableQueryLogging() *Options {
	return &Options{
		QueryLogLevel: tracelog.LogLevelNone,
	}
}

// Package testsupport gives the test packages a real Postgres to work against.
//
// One container is started per test binary and shared by every test in it;
// isolation comes from a schema per test, not from resetting shared tables, so
// tests can run in parallel.
package testsupport

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

const image = "postgres:17-alpine"

var dsn string

// Main starts the container, runs the package's tests against it and tears it
// down. Call it from TestMain: os.Exit(testsupport.Main(m)).
func Main(m *testing.M) int {
	ctx := context.Background()

	container, err := postgres.Run(ctx, image,
		postgres.WithDatabase("uow"),
		postgres.WithUsername("uow"),
		postgres.WithPassword("uow"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		log.Printf("testsupport: could not start %s: %v", image, err)
		return 1
	}
	defer func() {
		if err := testcontainers.TerminateContainer(container); err != nil {
			log.Printf("testsupport: could not terminate container: %v", err)
		}
	}()

	dsn, err = container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Printf("testsupport: could not build a connection string: %v", err)
		return 1
	}

	return m.Run()
}

// NewPool returns a pgx pool whose connections see a schema dedicated to t.
func NewPool(t *testing.T, maxConns int32) *pgxpool.Pool {
	t.Helper()

	return NewPoolWithParams(t, maxConns, nil)
}

// NewPoolWithParams is NewPool with extra Postgres runtime parameters applied to
// every connection — e.g. a non-standard default_transaction_isolation.
func NewPoolWithParams(t *testing.T, maxConns int32, runtimeParams map[string]string) *pgxpool.Pool {
	t.Helper()

	schema := createSchema(t)

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("testsupport: could not parse the connection string: %v", err)
	}
	config.MaxConns = maxConns
	config.ConnConfig.RuntimeParams["search_path"] = schema
	for k, v := range runtimeParams {
		config.ConnConfig.RuntimeParams[k] = v
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("testsupport: could not open a pool: %v", err)
	}
	t.Cleanup(pool.Close)

	return pool
}

// NewDB returns a database/sql handle over the pgx driver, pointed at a schema
// dedicated to t.
func NewDB(t *testing.T, maxOpenConns int) *sql.DB {
	t.Helper()

	schema := createSchema(t)

	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("testsupport: could not parse the connection string: %v", err)
	}
	config.RuntimeParams["search_path"] = schema

	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(maxOpenConns)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("testsupport: could not close the database handle: %v", err)
		}
	})

	return db
}

func createSchema(t *testing.T) string {
	t.Helper()

	ctx := context.Background()
	schema := schemaName(t.Name())

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("testsupport: could not connect to %s: %v", image, err)
	}
	defer func() { _ = conn.Close(ctx) }()

	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+quoted+" CASCADE"); err != nil {
		t.Fatalf("testsupport: could not drop schema %s: %v", schema, err)
	}
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatalf("testsupport: could not create schema %s: %v", schema, err)
	}

	return schema
}

// schemaName turns a test name into a legal, unique-per-test identifier.
func schemaName(testName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(testName) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}

	name := "t_" + b.String()
	const maxIdentifierLen = 63
	if len(name) > maxIdentifierLen {
		// Keep the tail: it is what distinguishes sibling subtests.
		name = fmt.Sprintf("t_%s", name[len(name)-(maxIdentifierLen-2):])
	}

	return name
}

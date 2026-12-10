package store

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Real-database tests. They need a Postgres server where the user may create databases:
//
//	docker compose -f deploy/compose/docker-compose.yml up -d postgres
//	SUTRA_TEST_DB="host=localhost port=5433 user=sutra password=sutra dbname=sutra sslmode=disable" \
//	  go test -race ./internal/store -run DB
//
// This package gets its own fresh database (sutra_test_store), so packages that run
// in parallel never share one. Without SUTRA_TEST_DB these tests are skipped.

var (
	testDBOnce sync.Once
	testDBURL  string
	testDBErr  error
)

// OpenTestDB returns a migrated, empty database named sutra_test_<name>.
func openTestDB(t *testing.T, name string) *DB {
	t.Helper()
	base := os.Getenv("SUTRA_TEST_DB")
	if base == "" {
		t.Skip("SUTRA_TEST_DB not set")
	}
	ctx := context.Background()
	testDBOnce.Do(func() {
		conn, err := pgx.Connect(ctx, base)
		if err != nil {
			testDBErr = err
			return
		}
		defer conn.Close(ctx)
		db := "sutra_test_" + name
		if _, err := conn.Exec(ctx, `DROP DATABASE IF EXISTS `+db+` WITH (FORCE)`); err != nil {
			testDBErr = err
			return
		}
		if _, err := conn.Exec(ctx, `CREATE DATABASE `+db); err != nil {
			testDBErr = err
			return
		}
		testDBURL = replaceDBName(base, db)
	})
	if testDBErr != nil {
		t.Fatal(testDBErr)
	}
	db, err := Open(ctx, testDBURL, 30, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

// replaceDBName swaps dbname=... in a key=value DSN.
func replaceDBName(dsn, name string) string {
	parts := strings.Fields(dsn)
	found := false
	for i, p := range parts {
		if strings.HasPrefix(p, "dbname=") {
			parts[i], found = "dbname="+name, true
		}
	}
	if !found {
		parts = append(parts, "dbname="+name)
	}
	return strings.Join(parts, " ")
}

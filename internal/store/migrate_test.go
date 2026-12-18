package store

import (
	"strings"
	"testing"

	"github.com/debrajrout/sutra/migrations"
)

func TestSplitStatements(t *testing.T) {
	got := splitStatements("-- sutra:no-transaction\n-- note\n\nCREATE INDEX CONCURRENTLY IF NOT EXISTS a ON t (x);\nCREATE INDEX CONCURRENTLY IF NOT EXISTS b\n  ON t (y) WHERE y IS NOT NULL;\nDROP INDEX CONCURRENTLY IF EXISTS c;\n")
	if len(got) != 3 || !strings.HasSuffix(got[1], "WHERE y IS NOT NULL;") || got[2] != "DROP INDEX CONCURRENTLY IF EXISTS c;" {
		t.Fatalf("got %q", got)
	}
	if m := concurrentIndex.FindStringSubmatch(got[1]); m == nil || m[1] != "b" || m[2] != "t" {
		t.Fatalf("index name: %v", m)
	}
}

// Every no-transaction migration must contain only statements that are safe to run
// outside a transaction and to run again after an interruption.
func TestNoTransactionMigrationsAreRerunnable(t *testing.T) {
	names, _ := migrations.FS.ReadDir(".")
	found := 0
	for _, e := range names {
		b, _ := migrations.FS.ReadFile(e.Name())
		if !strings.HasPrefix(string(b), noTransaction) {
			continue
		}
		found++
		for _, s := range splitStatements(string(b)) {
			u := strings.ToUpper(s)
			ok := strings.HasPrefix(u, "CREATE INDEX CONCURRENTLY IF NOT EXISTS") || strings.HasPrefix(u, "CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS") ||
				strings.HasPrefix(u, "DROP INDEX CONCURRENTLY IF EXISTS")
			if strings.HasPrefix(u, "CREATE ") && !concurrentIndex.MatchString(s) {
				t.Errorf("%s: index recovery cannot parse %s", e.Name(), s)
			}
			if !ok {
				t.Errorf("%s: statement is not rerunnable outside a transaction: %s", e.Name(), s)
			}
		}
	}
	if found == 0 {
		t.Fatal("expected at least one no-transaction migration")
	}
}

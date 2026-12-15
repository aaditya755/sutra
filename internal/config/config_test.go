package config

import (
	"strings"
	"testing"
)

func TestDatabaseConnectionLimits(t *testing.T) {
	t.Setenv("SUTRA_DATABASE_URL", "dbname=sutra")
	for _, tc := range []struct {
		name, primary, locks, badKey string
		wantPrimary, wantLocks       int32
	}{
		{name: "defaults", wantPrimary: 20, wantLocks: 8},
		{name: "independent overrides", primary: "40", locks: "3", wantPrimary: 40, wantLocks: 3},
		{name: "zero primary", primary: "0", badKey: "SUTRA_DB_MAX_CONNS"},
		{name: "zero lock pool", locks: "0", badKey: "SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS"},
		{name: "negative lock pool", locks: "-1", badKey: "SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS"},
		{name: "overflow", locks: "4294967297", badKey: "SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SUTRA_DB_MAX_CONNS", tc.primary)
			t.Setenv("SUTRA_DB_NAMESPACE_LOCK_MAX_CONNS", tc.locks)
			cfg, err := Load()
			if tc.badKey != "" {
				if err == nil || !strings.Contains(err.Error(), tc.badKey) {
					t.Fatalf("want error for %s, got %v", tc.badKey, err)
				}
				return
			}
			if err != nil || cfg.DBMaxConns != tc.wantPrimary || cfg.DBNamespaceLockMaxConns != tc.wantLocks {
				t.Fatalf("primary=%d locks=%d err=%v", cfg.DBMaxConns, cfg.DBNamespaceLockMaxConns, err)
			}
		})
	}
}

func TestBatchNotify(t *testing.T) {
	t.Setenv("SUTRA_DATABASE_URL", "dbname=sutra")
	for _, v := range []string{"", "off", "on", "invalid"} {
		t.Setenv("SUTRA_BATCH_NOTIFY", v)
		cfg, err := Load()
		if (err != nil) != (v == "invalid") || cfg.BatchNotify != (v == "on") {
			t.Fatalf("setting %q enabled=%v err=%v", v, cfg.BatchNotify, err)
		}
	}
}

// Compression is off unless asked for: every replica must read the zstd form before
// any replica writes it.
func TestPayloadCompression(t *testing.T) {
	t.Setenv("SUTRA_DATABASE_URL", "dbname=sutra")
	for _, tc := range []struct {
		v, want string
		bad     bool
	}{{"", "off", false}, {"off", "off", false}, {"zstd", "zstd", false}, {"lz4", "", true}, {"ZSTD", "", true}} {
		t.Setenv("SUTRA_PAYLOAD_COMPRESSION", tc.v)
		cfg, err := Load()
		if (err != nil) != tc.bad || (!tc.bad && cfg.PayloadCompression != tc.want) {
			t.Fatalf("setting %q: got %q err=%v", tc.v, cfg.PayloadCompression, err)
		}
	}
}

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDeletionWindowDB(t *testing.T) {
	db := openTestDB(t, "store")
	ctx := context.Background()
	actor := uuid.New()
	prefix := uuid.NewString()
	for i := range 22 {
		ns := fmt.Sprintf("%s-%d", prefix, i)
		if err := db.EnsureNamespace(ctx, ns); err != nil {
			t.Fatal(err)
		}
		if _, err := db.BeginNamespaceDeletion(ctx, ns, actor); !errors.Is(err, ErrProtected) {
			t.Fatalf("default protection %v", err)
		}
		days := 7
		if i == 21 {
			days = 0
		}
		if err := db.SetDeletionPolicy(ctx, ns, actor, false, days); err != nil {
			t.Fatal(err)
		}
		if _, err := db.BeginNamespaceDeletion(ctx, ns, actor); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if ok, err := db.ClaimNamespacePurge(ctx, ns); err != nil || ok {
				t.Fatalf("early cleanup %v %v", ok, err)
			}
		}
	}
	ns := prefix + "-21"
	pending, err := db.PendingNamespaceDeletions(ctx)
	if err != nil || !slices.Contains(pending, ns) || slices.Contains(pending, prefix+"-0") {
		t.Fatalf("pending %v %v", pending, err)
	}
	var id uuid.UUID
	if err := db.Pool.QueryRow(ctx, "SELECT deletion_id FROM namespaces WHERE name=$1", ns).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.CancelDeletion(ctx, ns, actor, id); !errors.Is(err, ErrPolicyConflict) {
		t.Fatalf("late cancel %v", err)
	}
	if ok, err := db.ClaimNamespacePurge(ctx, ns); err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	// Even if the clock subsequently moves backwards, cleanup may have removed objects.
	if _, err := db.Pool.Exec(ctx, "UPDATE namespaces SET purge_after=now()+interval '1 day' WHERE name=$1", ns); err != nil {
		t.Fatal(err)
	}
	if err := db.CancelDeletion(ctx, ns, actor, id); !errors.Is(err, ErrPolicyConflict) {
		t.Fatalf("cancel after purge started %v", err)
	}
}

func TestAccessPolicyUpgradeDB(t *testing.T) {
	db, upgrade := legacyDB(t, "0031")
	ctx := t.Context()
	actor := uuid.New()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespaces(name,deleting_at) VALUES('legacy',null),('started',now())`); err != nil {
		t.Fatal(err)
	}
	if err := db.EnsureAPIKey(ctx, "legacy", "service", "client", "fixture", []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	upgrade(t)
	upgrade(t)
	k, err := db.KeyByHash(ctx, []byte("fixture"))
	if err != nil || k.NS != "legacy" || k.RevokedAt != nil {
		t.Fatalf("legacy credential %v", err)
	}
	if _, err := db.BeginNamespaceDeletion(ctx, "legacy", actor); !errors.Is(err, ErrProtected) {
		t.Fatalf("legacy namespace %v", err)
	}
	if ok, err := db.ClaimNamespacePurge(ctx, "started"); err != nil || !ok {
		t.Fatalf("legacy cleanup %v %v", ok, err)
	}
	// Force audit inserts to fail in this isolated database only.
	if _, err := db.Pool.Exec(ctx, "ALTER TABLE security_events ADD CONSTRAINT reject_events CHECK(false)"); err != nil {
		t.Fatal(err)
	}
	// Rotation must not leave a replacement behind if its audit write fails.
	replacementID := uuid.New()
	if err := db.PrepareRotation(ctx, "legacy", actor, k.ID, replacementID, "new", []byte("replacement"), time.Now().Add(time.Hour)); err == nil {
		t.Fatal("missing audit should abort rotation")
	}
	var exists bool
	if err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM api_keys WHERE id=$1 OR replaces_id=$2)", replacementID, k.ID).Scan(&exists); err != nil || exists {
		t.Fatalf("replacement persisted after failed audit: %v, error %v", exists, err)
	}
	if err := db.RevokeAPIKey(ctx, "legacy", k.ID, actor); err == nil {
		t.Fatal("missing audit should abort revocation")
	}
	if err := db.SetDeletionPolicy(ctx, "legacy", actor, false, 0); err == nil {
		t.Fatal("missing audit should abort policy change")
	}
	k, err = db.KeyByHash(ctx, []byte("fixture"))
	if err != nil || k.RevokedAt != nil {
		t.Fatalf("revocation not rolled back: %v", err)
	}
	if _, err := db.BeginNamespaceDeletion(ctx, "legacy", actor); !errors.Is(err, ErrProtected) {
		t.Fatalf("unprotected after rollback %v", err)
	}
}

package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestRecordedVersionIsImmutable(t *testing.T) {
	run := &store.RunRow{Versions: map[string]int{"gate": 0}}
	e := &Engine{}
	// Neither an idempotent repeat nor a conflicting write may reach the store.
	cmd := api.Command{Kind: api.CmdSetVersion, Name: "gate", Version: 0}
	if err := e.applyCommand(context.Background(), nil, run, cmd, 2); err != nil {
		t.Fatal(err)
	}
	cmd.Version = 1
	err := e.applyCommand(context.Background(), nil, run, cmd, 2)
	var conflict *Error
	if !errors.As(err, &conflict) || conflict.Code != CodeConflict || run.Versions["gate"] != 0 {
		t.Fatalf("conflicting version accepted: %v %+v", err, run.Versions)
	}
}

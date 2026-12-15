package engine

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/debrajrout/sutra/sdk/api"
)

func stagedCmd(ref string, size int) []api.Command {
	return []api.Command{{Kind: api.CmdScheduleActivity, Seq: 1, Name: "A", InputRef: ref, InputSize: size}}
}

// References are accepted only on /complete-staged (allowRefs). On /complete they are
// refused, so the route an old server also has never carries them.
func TestStagedRefsOnlyOnStagedRoute(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ref := "payloads/ns/2026-12-10/0d7c1f1e-4a7e-4c39-9f0e-6f1d2b3c4d5e"
	if _, err := useStagedRefs("ns", stagedCmd(ref, 5000), now, false, 1<<20); err == nil || !strings.Contains(err.Error(), "complete-staged") {
		t.Fatalf("refs on /complete must be refused, got %v", err)
	}
	cmds := stagedCmd(ref, 5000)
	n, err := useStagedRefs("ns", cmds, now, true, 1<<20)
	if err != nil || n != 5000 || !strings.HasSuffix(string(cmds[0].Input), ref) {
		t.Fatalf("staged route: %d %v %q", n, err, cmds[0].Input)
	}
	for _, size := range []int{0, -1, 2 << 20} {
		if _, err := useStagedRefs("ns", stagedCmd(ref, size), now, true, 1<<20); err == nil {
			t.Fatalf("size %d accepted", size)
		}
	}
	// Inline payloads on /complete still work and count nothing as staged.
	inline := []api.Command{{Kind: api.CmdScheduleActivity, Seq: 1, Name: "A", Input: json.RawMessage(`"x"`), InputSize: 999}}
	if n, err := useStagedRefs("ns", inline, now, false, 1<<20); err != nil || n != 0 || inline[0].InputSize != 3 {
		t.Fatalf("inline: %d %v %d", n, err, inline[0].InputSize)
	}
}

func TestValidStickyID(t *testing.T) {
	for id, ok := range map[string]bool{"": true, "0d7c1f1e-4a7e-4c39-9f0e-6f1d2b3c4d5e": true,
		"cache-A": false, strings.Repeat("a", 9000): false, "{0d7c1f1e-4a7e-4c39-9f0e-6f1d2b3c4d5e}": false} {
		if (ValidStickyID(id) == nil) != ok {
			t.Fatalf("%.40q: want ok=%v", id, ok)
		}
	}
}

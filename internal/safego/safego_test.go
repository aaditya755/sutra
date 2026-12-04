package safego

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRunReturnsPanicAsError(t *testing.T) {
	if pe := Run("ok", func() {}); pe != nil {
		t.Fatalf("got %v for a normal return", pe)
	}
	pe := Run("here", func() { panic("boom") })
	if pe == nil || pe.Where != "here" || pe.Value != "boom" || !strings.Contains(pe.Stack, "safego_test.go") {
		t.Fatalf("got %+v", pe)
	}
	if !strings.Contains(pe.Error(), "panic in here: boom") {
		t.Fatalf("message %q", pe.Error())
	}
	var asErr *PanicError
	if err := Err("x", func() { panic(errors.New("e")) }); !errors.As(err, &asErr) {
		t.Fatalf("Err = %v", err)
	}
	if err := Err("x", func() {}); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

// The process survives, and deferred calls inside fn (wg.Done here) still run.
func TestGoSurvivesPanicAndRunsDefers(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	Go("crash", func() {
		defer wg.Done()
		panic("boom")
	})
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deferred wg.Done did not run")
	}
}

func TestGoWithCallsHandlerAfterDefers(t *testing.T) {
	var mu sync.Mutex
	var order []string
	got := make(chan *PanicError, 1)
	GoWith("w", func() {
		defer func() { mu.Lock(); order = append(order, "defer"); mu.Unlock() }()
		panic("x")
	}, func(pe *PanicError) {
		mu.Lock()
		order = append(order, "handler")
		mu.Unlock()
		got <- pe
	})
	select {
	case pe := <-got:
		if pe.Where != "w" {
			t.Fatalf("where %q", pe.Where)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler not called")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(order, ",") != "defer,handler" {
		t.Fatalf("order %v", order)
	}
}

func TestGoWithHandlerPanicIsCaught(t *testing.T) {
	done := make(chan struct{})
	GoWith("w", func() { panic("first") }, func(*PanicError) {
		defer close(done)
		panic("second")
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not run")
	}
	time.Sleep(20 * time.Millisecond) // the process is still alive if we get here
}

func TestNoHandlerOnNormalReturn(t *testing.T) {
	called := make(chan struct{}, 1)
	finished := make(chan struct{})
	GoWith("w", func() { close(finished) }, func(*PanicError) { called <- struct{}{} })
	<-finished
	select {
	case <-called:
		t.Fatal("handler called without a panic")
	case <-time.After(50 * time.Millisecond):
	}
}

// TestNoBareGoStatements keeps every server goroutine panic-safe: a bare `go`
// statement is allowed only where a line is marked //nolint:safego with a reason.
func TestNoBareGoStatements(t *testing.T) {
	root := "../.."
	bare := regexp.MustCompile(`^\s*go\s+(func\b|[A-Za-z_][\w.]*\()`)
	var found []string
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if bare.MatchString(line) && !strings.Contains(line, "nolint:safego") {
					found = append(found, fmt.Sprintf("%s:%d: %s", path, i+1, strings.TrimSpace(line)))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) > 0 {
		t.Fatalf("start goroutines with safego.Go (a panic must not end the server):\n%s", strings.Join(found, "\n"))
	}
}

// Command sutra-history downloads replay histories from a Sutra server into a folder,
// so a service's CI can replay them against new workflow code (sutra.Replayer).
//
//	go run github.com/debrajrout/sutra/sdk/cmd/sutra-history \
//	    -url https://sutra.internal -ns orders -out testdata/histories -per-type 20 -since 168h
//
// The API key comes from -key or SUTRA_API_KEY (a read-only "worker" or "client" key is enough).
// Files include step inputs (the Replayer's input check); -no-inputs leaves them out.
//
// Compare two saved histories of the same workflow (e.g. one recorded with the old code
// and one with the new), step by step, with JSON-aware input diffs:
//
//	go run github.com/debrajrout/sutra/sdk/cmd/sutra-history -diff old.json new.json [-ignore-inputs]
//
// Exit code 1 when they differ.
//
// Guide: docs/guides/replay-testing.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	sutra "github.com/debrajrout/sutra/sdk"
)

func main() {
	var (
		url       = flag.String("url", envOr("SUTRA_URL", "http://localhost:7233"), "Sutra server URL")
		key       = flag.String("key", os.Getenv("SUTRA_API_KEY"), "API key (default $SUTRA_API_KEY)")
		ns        = flag.String("ns", envOr("SUTRA_NAMESPACE", "default"), "namespace")
		out       = flag.String("out", "testdata/histories", "output folder")
		perType   = flag.Int("per-type", 20, "newest runs to keep per workflow type")
		types     = flag.String("type", "", "only these workflow types (comma list)")
		statuses  = flag.String("status", "", "only these statuses (comma list, e.g. COMPLETED,RUNNING)")
		since     = flag.Duration("since", 0, "only runs created in this window (e.g. 168h); 0 = any age")
		maxScan   = flag.Int("max-scan", 10000, "stop after looking at this many runs")
		overwrite = flag.Bool("overwrite", false, "rewrite files that exist")
		one       = flag.String("workflow", "", "export just this workflow ID (newest run, or -run)")
		runID     = flag.String("run", "", "with -workflow: this run ID (also works for archived runs)")
		timeout   = flag.Duration("timeout", 10*time.Minute, "give up after this long")
		noInputs  = flag.Bool("no-inputs", false, "leave step inputs out of the files")
		diff      = flag.Bool("diff", false, "compare two history files: -diff A.json B.json")
		ignoreIn  = flag.Bool("ignore-inputs", false, "with -diff: compare only step kinds and names")
	)
	flag.Parse()
	if *diff {
		os.Exit(diffFiles(flag.Args(), *ignoreIn))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	c, err := sutra.NewClient(sutra.ClientOptions{URL: *url, APIKey: *key, Namespace: *ns, RetryFor: 30 * time.Second})
	fail(err)

	if *one != "" {
		doc, err := c.ExportHistoryWithOptions(ctx, *one, *runID, sutra.ExportOptions{NoInputs: *noInputs})
		fail(err)
		path := sutra.HistoryPath(*out, doc.Run.WorkflowType, doc.Run.WorkflowID, doc.Run.RunID)
		fail(sutra.SaveHistory(path, doc))
		fmt.Printf("wrote %s (%s, %s, %d steps)\n", path, doc.Run.Status, doc.Source, len(doc.Steps))
		return
	}
	search := sutra.ListOptions{}
	search.Types = split(*types)
	search.Statuses = split(*statuses)
	if *since > 0 {
		search.CreatedAfter = time.Now().Add(-*since)
	}
	res, err := sutra.DownloadHistories(ctx, c, sutra.DownloadOptions{Dir: *out, PerType: *perType, Search: search,
		MaxScan: *maxScan, Overwrite: *overwrite, NoInputs: *noInputs})
	if res != nil {
		for t, n := range res.PerType {
			fmt.Printf("%-40s %d\n", t, n)
		}
		fmt.Printf("scanned %d runs, wrote %d files, kept %d existing, into %s\n", res.Scanned, len(res.Written), res.Kept, *out)
	}
	fail(err)
}

// diffFiles prints the differences between two history files; 0 = same, 1 = differ.
func diffFiles(files []string, ignoreInputs bool) int {
	if len(files) != 2 {
		fmt.Fprintln(os.Stderr, "sutra-history: -diff needs two files: -diff A.json B.json")
		return 2
	}
	a, err := sutra.LoadHistory(files[0])
	fail(err)
	b, err := sutra.LoadHistory(files[1])
	fail(err)
	if !ignoreInputs && (!a.Inputs || !b.Inputs) {
		fmt.Println("note: a file has no step inputs (exported before inputs, or with -no-inputs): inputs are not compared")
	}
	d := sutra.DiffHistories(a, b, sutra.DiffOptions{IgnoreInputs: ignoreInputs})
	if len(d) == 0 {
		fmt.Printf("same: %d and %d steps match\n", len(a.Steps), len(b.Steps))
		return 0
	}
	fmt.Printf("--- %s (history)\n+++ %s (code)\n", files[0], files[1])
	for _, x := range d {
		fmt.Println("  " + x.Message)
	}
	fmt.Printf("%d difference(s)\n", len(d))
	return 1
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "sutra-history:", err)
		os.Exit(1)
	}
}

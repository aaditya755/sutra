package sutra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/debrajrout/sutra/sdk/api"
)

// ExportHistory returns the replay history of one run (runID "" = the newest run of
// the workflow ID): open, closed or archived. Feed it to a Replayer, or save it as a
// CI fixture with SaveHistory. Needs a key with read access to the namespace.
//
// Step inputs are included (doc.Inputs), so the Replayer can also check them; use
// ExportHistoryWithOptions to leave them out (smaller files, e.g. for private data).
func (c *Client) ExportHistory(ctx context.Context, workflowID, runID string) (*api.HistoryDocument, error) {
	return c.ExportHistoryWithOptions(ctx, workflowID, runID, ExportOptions{})
}

// ExportOptions change what ExportHistoryWithOptions returns.
type ExportOptions struct {
	NoInputs bool // leave step inputs out (the Replayer then skips its input check)
}

// ExportHistoryWithOptions is ExportHistory with options.
func (c *Client) ExportHistoryWithOptions(ctx context.Context, workflowID, runID string, o ExportOptions) (*api.HistoryDocument, error) {
	var doc api.HistoryDocument
	q := url.Values{}
	if runID != "" {
		q.Set("run_id", runID)
	}
	if o.NoInputs {
		q.Set("inputs", "false")
	}
	p := c.path("/workflows/%s/history/export", url.PathEscape(workflowID))
	if len(q) > 0 {
		p += "?" + q.Encode()
	}
	if _, err := c.t.do(ctx, http.MethodGet, p, nil, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// SaveHistory writes a history as indented JSON (so fixture diffs are readable).
// The file is written whole or not at all.
func SaveHistory(path string, doc *api.HistoryDocument) error {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".history-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// DownloadOptions choose which histories DownloadHistories saves.
type DownloadOptions struct {
	// Dir is the output folder. Files go to Dir/<workflow type>/<workflow id>_<run id>.json.
	Dir string
	// PerType is how many of the newest matching runs to keep per workflow type. Default 20.
	PerType int
	// Search filters the runs (types, statuses, created after, tags, ...). Default: every run.
	Search ListOptions
	// MaxScan stops after looking at this many runs. Default 10,000.
	MaxScan int
	// Overwrite rewrites files that exist. Default false: an existing file is kept
	// (a closed run's history never changes).
	Overwrite bool
	// NoInputs leaves step inputs out of the files (see ExportOptions).
	NoInputs bool
}

// DownloadResult says what DownloadHistories did.
type DownloadResult struct {
	Written []string       // files written
	Kept    int            // files that existed and were kept
	PerType map[string]int // histories per workflow type (written + kept)
	Scanned int            // runs looked at
}

// DownloadHistories saves the replay histories of the newest PerType runs of each
// workflow type that matches Search: a fixture set for replay tests in CI
// (docs/guides/replay-testing.md). The sutra-history command wraps it.
func DownloadHistories(ctx context.Context, c *Client, o DownloadOptions) (*DownloadResult, error) {
	if o.Dir == "" {
		return nil, fmt.Errorf("sutra: DownloadOptions.Dir is required")
	}
	if o.PerType <= 0 {
		o.PerType = 20
	}
	if o.MaxScan <= 0 {
		o.MaxScan = 10000
	}
	search := o.Search
	search.Order = api.OrderCreatedDesc
	if search.Limit <= 0 {
		search.Limit = 200
	}
	res := &DownloadResult{PerType: map[string]int{}}
	for run, err := range c.Workflows(ctx, search) {
		if err != nil {
			return res, err
		}
		if res.Scanned >= o.MaxScan {
			break
		}
		res.Scanned++
		if res.PerType[run.WorkflowType] >= o.PerType {
			continue
		}
		path := HistoryPath(o.Dir, run.WorkflowType, run.WorkflowID, run.RunID)
		if _, err := os.Stat(path); err == nil && !o.Overwrite {
			res.Kept++
			res.PerType[run.WorkflowType]++
			continue
		}
		doc, err := c.ExportHistoryWithOptions(ctx, run.WorkflowID, run.RunID, ExportOptions{NoInputs: o.NoInputs})
		if IsNotFound(err) {
			continue // archived and deleted meanwhile
		}
		if err != nil {
			return res, fmt.Errorf("export %s run %s: %w", run.WorkflowID, run.RunID, err)
		}
		if err := SaveHistory(path, doc); err != nil {
			return res, err
		}
		res.Written = append(res.Written, path)
		res.PerType[run.WorkflowType]++
	}
	return res, nil
}

// HistoryPath is where DownloadHistories saves a history: dir/<type>/<workflow id>_<run id>.json
// (unsafe characters in names become '_').
func HistoryPath(dir, workflowType, workflowID, runID string) string {
	return filepath.Join(dir, safeFileName(workflowType), safeFileName(workflowID)+"_"+safeFileName(runID)+".json")
}

// safeFileName keeps letters, digits, '-', '_' and '.'; everything else becomes '_'.
func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		}
		return '_'
	}, s)
	s = strings.TrimLeft(s, ".")
	if s == "" {
		s = "_"
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// LoadHistory reads a history file written by SaveHistory (or sutra-history).
func LoadHistory(path string) (*api.HistoryDocument, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc api.HistoryDocument
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &doc, nil
}

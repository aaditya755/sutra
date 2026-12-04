package sutra

import (
	"context"
	"fmt"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

// SearchOptions are the search filters and paging options of ListOptions.
// Empty fields match everything. Reference: docs/reference/http-api.md ("Search workflows").
type SearchOptions struct {
	Statuses       []string // any of these (api.StatusRunning, ..., api.StatusBlocked)
	Types          []string // any of these workflow types
	Queue          string
	IDPrefix       string // workflow IDs starting with this
	RunID          string
	CreatedAfter   time.Time // created_at >= this
	CreatedBefore  time.Time // created_at < this
	ClosedAfter    time.Time
	ClosedBefore   time.Time
	ScheduleID     string
	ParentRunID    string
	ConcurrencyKey string
	HasTaskError   *bool
	Order          string // api.OrderCreatedDesc (default), api.OrderCreatedAsc, api.OrderClosedDesc
	Cursor         string // from the previous page's Next
	Count          bool   // also return the total count (capped at api.SearchCountCap)
}

func (o ListOptions) query() url.Values {
	q := url.Values{}
	statuses := o.Statuses
	if o.Status != "" {
		statuses = append([]string{o.Status}, statuses...)
	}
	types := o.Types
	if o.WorkflowType != "" {
		types = append([]string{o.WorkflowType}, types...)
	}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	setTime := func(k string, t time.Time) {
		if !t.IsZero() {
			q.Set(k, t.UTC().Format(time.RFC3339Nano))
		}
	}
	set("status", strings.Join(statuses, ","))
	set("type", strings.Join(types, ","))
	set("queue", o.Queue)
	set("id_prefix", o.IDPrefix)
	set("run_id", o.RunID)
	set("schedule_id", o.ScheduleID)
	set("parent_run_id", o.ParentRunID)
	set("concurrency_key", o.ConcurrencyKey)
	set("order", o.Order)
	set("cursor", o.Cursor)
	setTime("created_after", o.CreatedAfter)
	setTime("created_before", o.CreatedBefore)
	setTime("closed_after", o.ClosedAfter)
	setTime("closed_before", o.ClosedBefore)
	if o.HasTaskError != nil {
		q.Set("has_task_error", fmt.Sprint(*o.HasTaskError))
	}
	if o.Count {
		q.Set("count", "true")
	}
	if o.Limit > 0 {
		q.Set("limit", fmt.Sprint(o.Limit))
	}
	for k, v := range o.Tags {
		q.Set("tag."+k, v)
	}
	return q
}

// SearchWorkflows returns one page of matching runs, the cursor for the next page
// (resp.Next, "" on the last page) and, with Count, the total.
func (c *Client) SearchWorkflows(ctx context.Context, o ListOptions) (*api.SearchRunsResponse, error) {
	var resp api.SearchRunsResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/workflows")+"?"+o.query().Encode(), nil, &resp)
	return &resp, err
}

// Workflows iterates over every matching run, fetching pages as needed:
//
//	for run, err := range client.Workflows(ctx, sutra.ListOptions{Limit: 500}) {
//		if err != nil { return err }
//		...
//	}
//
// Each run is returned once even while new runs are being created (keyset paging).
func (c *Client) Workflows(ctx context.Context, o ListOptions) iter.Seq2[api.Run, error] {
	return func(yield func(api.Run, error) bool) {
		o.Count = false
		for {
			page, err := c.SearchWorkflows(ctx, o)
			if err != nil {
				yield(api.Run{}, err)
				return
			}
			for _, r := range page.Runs {
				if !yield(r, nil) {
					return
				}
			}
			if page.Next == "" {
				return
			}
			o.Cursor = page.Next
		}
	}
}

// ---- bulk operations (admin key) ----

// PreviewBulkOperation returns how many runs a bulk operation would act on and the first 20. Nothing changes.
func (c *Client) PreviewBulkOperation(ctx context.Context, req api.BulkPreviewRequest) (*api.BulkPreviewResponse, error) {
	var out api.BulkPreviewResponse
	_, err := c.t.do(ctx, http.MethodPost, c.path("/bulk-operations/preview"), req, &out)
	return &out, err
}

// StartBulkOperation creates a bulk cancel, terminate or signal. Set RequestID to make
// retries safe (a random one is used if empty) and ExpectedCount to the previewed count.
func (c *Client) StartBulkOperation(ctx context.Context, req api.CreateBulkOperationRequest) (*api.CreateBulkOperationResponse, error) {
	if req.RequestID == "" {
		req.RequestID = uuid.NewString()
	}
	var out api.CreateBulkOperationResponse
	_, err := c.t.do(ctx, http.MethodPost, c.path("/bulk-operations"), req, &out)
	return &out, err
}

// GetBulkOperation returns an operation with its progress counts.
func (c *Client) GetBulkOperation(ctx context.Context, id string) (*api.BulkOperation, error) {
	var out api.BulkOperation
	_, err := c.t.do(ctx, http.MethodGet, c.path("/bulk-operations/%s", url.PathEscape(id)), nil, &out)
	return &out, err
}

// CancelBulkOperation stops an operation; runs not yet acted on are SKIPPED.
func (c *Client) CancelBulkOperation(ctx context.Context, id string) (*api.BulkOperation, error) {
	var out api.BulkOperation
	_, err := c.t.do(ctx, http.MethodPost, c.path("/bulk-operations/%s/cancel", url.PathEscape(id)), struct{}{}, &out)
	return &out, err
}

// ListBulkOperations returns one page of operations, newest first.
func (c *Client) ListBulkOperations(ctx context.Context, cursor string, limit int) (*api.BulkOperationsResponse, error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	var out api.BulkOperationsResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/bulk-operations")+"?"+q.Encode(), nil, &out)
	return &out, err
}

// ListBulkItems returns one page of an operation's runs and their results
// (status "" = all, or api.BulkItemSkipped etc.).
func (c *Client) ListBulkItems(ctx context.Context, id, status, cursor string, limit int) (*api.BulkItemsResponse, error) {
	q := url.Values{}
	for k, v := range map[string]string{"status": status, "cursor": cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	var out api.BulkItemsResponse
	_, err := c.t.do(ctx, http.MethodGet, c.path("/bulk-operations/%s/items", url.PathEscape(id))+"?"+q.Encode(), nil, &out)
	return &out, err
}

// Namespace returns the namespace this client works in.
func (c *Client) Namespace() string { return c.ns }

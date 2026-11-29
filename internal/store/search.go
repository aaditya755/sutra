package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/sdk/api"
)

// ---- cursors ----

// Cursor is a keyset position: the sort key and run ID of the last row of a page.
// It is sent to clients as an opaque string (see EncodeCursor).
type Cursor struct {
	Order string    `json:"o"`
	At    int64     `json:"t"` // sort time in Unix microseconds (Postgres precision)
	ID    uuid.UUID `json:"r"`
}

// ErrBadCursor is returned for a cursor that can't be decoded or was made for another order.
var ErrBadCursor = errors.New("bad cursor")

func EncodeCursor(c Cursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeCursor reads a cursor and checks it belongs to the given order.
func DecodeCursor(s, order string) (*Cursor, error) {
	if s == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadCursor
	}
	var c Cursor
	if json.Unmarshal(b, &c) != nil || c.ID == uuid.Nil || c.Order != order {
		return nil, ErrBadCursor
	}
	return &c, nil
}

func (c Cursor) time() time.Time { return time.UnixMicro(c.At).UTC() }

// ---- filters ----

// query builds a WHERE clause with numbered arguments.
type query struct {
	where []string
	args  []any
}

func (q *query) arg(v any) string {
	q.args = append(q.args, v)
	return fmt.Sprintf("$%d", len(q.args))
}

func (q *query) add(format string, vals ...any) {
	names := make([]any, len(vals))
	for i, v := range vals {
		names[i] = q.arg(v)
	}
	q.where = append(q.where, fmt.Sprintf(format, names...))
}

func (q *query) sql() string { return strings.Join(q.where, " AND ") }

// openStatuses are the statuses of runs that can still change.
var openStatuses = []string{api.StatusRunning, api.StatusQueued}

// filterQuery turns a RunFilter into SQL. The filter must already be validated
// (see api package); bad UUIDs here are an error.
func filterQuery(ns string, f *api.RunFilter) (*query, error) {
	return filterQueryFrom(&query{}, ns, f)
}

// filterQueryFrom adds the filter's conditions to q (whose arguments may already be in use).
func filterQueryFrom(q *query, ns string, f *api.RunFilter) (*query, error) {
	q.add("ns = %s", ns)
	if f == nil {
		return q, nil
	}
	if len(f.Statuses) > 0 {
		var plain []string
		blocked := false
		for _, s := range f.Statuses {
			if s == api.StatusBlocked {
				blocked = true
			} else {
				plain = append(plain, s)
			}
		}
		var parts []string
		if len(plain) == 1 {
			parts = append(parts, "status = "+q.arg(plain[0]))
		} else if len(plain) > 1 {
			parts = append(parts, "status = ANY("+q.arg(plain)+")")
		}
		if blocked {
			parts = append(parts, "(status IN ('RUNNING', 'QUEUED') AND task_error->>'type' = 'NonDeterminism')")
		}
		q.where = append(q.where, "("+strings.Join(parts, " OR ")+")")
	}
	switch len(f.Types) {
	case 0:
	case 1:
		q.add("workflow_type = %s", f.Types[0])
	default:
		q.add("workflow_type = ANY(%s)", f.Types)
	}
	if f.Queue != "" {
		q.add("queue = %s", f.Queue)
	}
	if f.IDPrefix != "" {
		// A byte-wise range (uses runs_search_wid_prefix under any collation and with
		// generic plans), then starts_with for the exact answer.
		q.add("workflow_id ~>=~ %s AND workflow_id ~<~ %s AND starts_with(workflow_id, %s)",
			f.IDPrefix, prefixUpper(f.IDPrefix), f.IDPrefix)
	}
	if f.RunID != "" {
		id, err := uuid.Parse(f.RunID)
		if err != nil {
			return nil, fmt.Errorf("bad run_id")
		}
		q.add("run_id = %s", id)
	}
	if len(f.Tags) > 0 {
		b, _ := json.Marshal(f.Tags)
		q.add("tags @> %s::jsonb", b)
	}
	if f.CreatedAfter != nil {
		q.add("created_at >= %s", *f.CreatedAfter)
	}
	if f.CreatedBefore != nil {
		q.add("created_at < %s", *f.CreatedBefore)
	}
	if f.ClosedAfter != nil {
		q.add("closed_at >= %s", *f.ClosedAfter)
	}
	if f.ClosedBefore != nil {
		q.add("closed_at < %s", *f.ClosedBefore)
	}
	if f.ScheduleID != "" {
		q.add("schedule_id = %s", f.ScheduleID)
	}
	if f.ParentRunID != "" {
		id, err := uuid.Parse(f.ParentRunID)
		if err != nil {
			return nil, fmt.Errorf("bad parent_run_id")
		}
		q.add("parent_run_id = %s", id)
	}
	if f.ConcurrencyKey != "" {
		q.add("concurrency_key = %s", f.ConcurrencyKey)
	}
	if f.HasTaskError != nil {
		if *f.HasTaskError {
			q.where = append(q.where, "task_error IS NOT NULL")
		} else {
			q.where = append(q.where, "task_error IS NULL")
		}
	}
	return q, nil
}

// prefixUpper returns a string greater (byte-wise) than every string starting with p.
// For an ASCII last character it is exact (last byte + 1); otherwise p + U+10FFFF,
// which only misses IDs that continue with U+10FFFF (a non-character).
func prefixUpper(p string) string {
	if last := p[len(p)-1]; last < 0x7f {
		return p[:len(p)-1] + string(rune(last+1))
	}
	return p + "\U0010FFFF"
}

// orderSQL returns the sort column and direction for an order.
func orderSQL(order string) (col string, desc bool) {
	switch order {
	case api.OrderCreatedAsc:
		return "created_at", false
	case api.OrderClosedDesc:
		return "closed_at", true
	default:
		return "created_at", true
	}
}

// maxBranches limits how many single-value branches a multi-value filter is split into.
const maxBranches = 32

// branches splits a filter with several statuses or types into filters with one of
// each. Each branch is a single ordered index scan (e.g. runs_search_status), and
// Postgres merges them (Merge Append), so "status=CANCELED,TIMED_OUT" stays fast even
// when those statuses are rare. With one value (or too many combinations) f is returned as is.
func branches(f *api.RunFilter) []*api.RunFilter {
	if f == nil || (len(f.Statuses) <= 1 && len(f.Types) <= 1) {
		return []*api.RunFilter{f}
	}
	statuses, types := f.Statuses, f.Types
	if len(statuses) == 0 {
		statuses = []string{""}
	}
	if len(types) == 0 {
		types = []string{""}
	}
	if len(statuses)*len(types) > maxBranches {
		return []*api.RunFilter{f}
	}
	// BLOCKED runs are also RUNNING or QUEUED: separate branches would return them twice.
	blocked, open := false, false
	for _, st := range statuses {
		blocked = blocked || st == api.StatusBlocked
		open = open || st == api.StatusRunning || st == api.StatusQueued
	}
	if blocked && open {
		return []*api.RunFilter{f}
	}
	seen := map[[2]string]bool{}
	var out []*api.RunFilter
	for _, st := range statuses {
		for _, ty := range types {
			if seen[[2]string{st, ty}] {
				continue
			}
			seen[[2]string{st, ty}] = true
			g := *f
			g.Statuses, g.Types = nil, nil
			if st != "" {
				g.Statuses = []string{st}
			}
			if ty != "" {
				g.Types = []string{ty}
			}
			out = append(out, &g)
		}
	}
	return out
}

// SearchRuns returns one page of runs matching f, in the given order, after cursor.
// next is nil when there are no more rows.
func (db *DB) SearchRuns(ctx context.Context, ns string, f *api.RunFilter, order string, after *Cursor, limit int) (rows []RunRow, next *Cursor, err error) {
	if order == "" {
		order = api.OrderCreatedDesc
	}
	col, desc := orderSQL(order)
	cmp, dir := ">", "ASC"
	if desc {
		cmp, dir = "<", "DESC"
	}
	orderBy := ` ORDER BY ` + col + ` ` + dir + `, run_id ` + dir + ` LIMIT `
	all := &query{}
	var parts []string
	for _, b := range branches(f) {
		q, err := filterQueryFrom(&query{args: all.args}, ns, b) // numbering continues across branches
		if err != nil {
			return nil, nil, err
		}
		if col == "closed_at" {
			q.where = append(q.where, "closed_at IS NOT NULL")
		}
		if after != nil {
			q.add("("+col+", run_id) "+cmp+" (%s, %s)", after.time(), after.ID)
		}
		parts = append(parts, `SELECT `+searchRunCols+` FROM runs WHERE `+q.sql()+orderBy+q.arg(limit+1))
		all.args = q.args
	}
	sql := parts[0]
	if len(parts) > 1 {
		sql = `SELECT ` + searchRunCols + ` FROM ((` + strings.Join(parts, `) UNION ALL (`) + `)) u` + orderBy + all.arg(limit+1)
	}
	rows, err = scanRuns(db.Pool.Query(ctx, sql, all.args...))
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		at := last.CreatedAt
		if col == "closed_at" {
			at = *last.ClosedAt
		}
		next = &Cursor{Order: order, At: at.UnixMicro(), ID: last.RunID}
	}
	return rows, next, nil
}

// CountRuns counts runs matching f (in the given order's set: closed_desc counts
// closed runs only), stopping at limit+1 so a huge result stays cheap.
func (db *DB) CountRuns(ctx context.Context, ns string, f *api.RunFilter, order string, limit int) (n int, capped bool, err error) {
	all := &query{}
	var parts []string
	for _, b := range branches(f) {
		q, err := filterQueryFrom(&query{args: all.args}, ns, b)
		if err != nil {
			return 0, false, err
		}
		if order == api.OrderClosedDesc {
			q.where = append(q.where, "closed_at IS NOT NULL")
		}
		parts = append(parts, `SELECT 1 FROM runs WHERE `+q.sql()+` LIMIT `+q.arg(limit+1))
		all.args = q.args
	}
	err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM ((`+strings.Join(parts, `) UNION ALL (`)+`)) s`, all.args...).Scan(&n)
	if n > limit {
		return limit, true, err
	}
	return n, false, err
}

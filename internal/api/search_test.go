package api

import (
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debrajrout/sutra/internal/engine"
	"github.com/debrajrout/sutra/internal/store"
	"github.com/debrajrout/sutra/sdk/api"
)

func TestParseSearchDefaults(t *testing.T) {
	s, err := parseSearch(url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Order != api.OrderCreatedDesc || s.Limit != 100 || s.Cursor != nil || s.Count {
		t.Fatalf("defaults: %+v", s)
	}
}

func TestParseSearchAllFilters(t *testing.T) {
	parent := uuid.NewString()
	cur := store.EncodeCursor(store.Cursor{Order: api.OrderClosedDesc, At: 5, ID: uuid.New()})
	q, _ := url.ParseQuery("status=running,blocked&status=FAILED&type=A,B&queue=q&id_prefix=ord-&run_id=" + parent +
		"&tag.org=acme&tag.sutra.backfill=b1&created_after=2026-11-01T00:00:00Z&created_before=2026-11-02T00:00:00.5Z" +
		"&closed_after=2026-11-01T00:00:00Z&closed_before=2026-11-03T00:00:00Z&schedule_id=s&parent_run_id=" + parent +
		"&concurrency_key=k&has_task_error=true&order=closed_desc&limit=1000&count=true&cursor=" + cur)
	s, err := parseSearch(q)
	if err != nil {
		t.Fatal(err)
	}
	f := s.Filter
	if len(f.Statuses) != 3 || f.Statuses[0] != "RUNNING" || f.Statuses[1] != "BLOCKED" || f.Statuses[2] != "FAILED" {
		t.Errorf("statuses %v", f.Statuses)
	}
	if len(f.Types) != 2 || f.Queue != "q" || f.IDPrefix != "ord-" || f.RunID != parent || f.ParentRunID != parent {
		t.Errorf("filter %+v", f)
	}
	if f.Tags["org"] != "acme" || f.Tags["sutra.backfill"] != "b1" {
		t.Errorf("tags %v", f.Tags)
	}
	if !f.CreatedBefore.Equal(time.Date(2026, 11, 2, 0, 0, 0, 5e8, time.UTC)) || f.ClosedAfter == nil || f.ClosedBefore == nil {
		t.Errorf("times %+v", f)
	}
	if f.HasTaskError == nil || !*f.HasTaskError || f.ScheduleID != "s" || f.ConcurrencyKey != "k" {
		t.Errorf("filter %+v", f)
	}
	if s.Order != api.OrderClosedDesc || s.Limit != 1000 || !s.Count || s.Cursor == nil || s.Cursor.At != 5 {
		t.Errorf("paging %+v", s)
	}
}

func TestParseSearchErrors(t *testing.T) {
	wrongOrder := store.EncodeCursor(store.Cursor{Order: api.OrderCreatedAsc, At: 1, ID: uuid.New()})
	for _, raw := range []string{
		"status=NOPE", "limit=0", "limit=1001", "limit=x", "order=random", "created_after=yesterday",
		"has_task_error=maybe", "run_id=abc", "parent_run_id=abc", "count=perhaps", "cursor=@@",
		"cursor=" + wrongOrder, // a cursor from another order
		"created_after=2026-11-02T00:00:00Z&created_before=2026-11-01T00:00:00Z",
	} {
		q, _ := url.ParseQuery(raw)
		_, err := parseSearch(q)
		var ee *engine.Error
		if !errors.As(err, &ee) || ee.Code != engine.CodeBadRequest {
			t.Errorf("%s: want BAD_REQUEST, got %v", raw, err)
		}
	}
}

func TestParseSearchOldParams(t *testing.T) {
	// The parameters the console and older SDKs send keep working.
	q, _ := url.ParseQuery("status=RUNNING&type=Charge&id_prefix=order-&tag.org=acme&limit=50")
	s, err := parseSearch(q)
	if err != nil || s.Filter.Statuses[0] != "RUNNING" || s.Filter.Types[0] != "Charge" || s.Limit != 50 || s.Filter.Tags["org"] != "acme" {
		t.Fatalf("%+v %v", s, err)
	}
}

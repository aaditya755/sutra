package sutra

import (
	"context"
	"net/http"

	"github.com/debrajrout/sutra/sdk/api"
)

// NamespaceLimits returns this client's namespace limits and current use
// (docs/concepts/namespace-limits.md).
func (c *Client) NamespaceLimits(ctx context.Context) (*api.NamespaceLimitsStatus, error) {
	var out api.NamespaceLimitsStatus
	_, err := c.t.do(ctx, http.MethodGet, c.path("/limits"), nil, &out)
	return &out, err
}

// SetNamespaceLimits replaces this namespace's limits; nil fields mean no limit.
// Needs a global admin key (namespace "*").
func (c *Client) SetNamespaceLimits(ctx context.Context, l api.NamespaceLimits) (*api.NamespaceLimitsStatus, error) {
	var out api.NamespaceLimitsStatus
	_, err := c.t.do(ctx, http.MethodPut, c.path("/limits"), l, &out)
	return &out, err
}

// RecountOpenRuns rebuilds the namespace's open-run counter from the runs table.
// Needs a global admin key. Only needed if the drift alert fires.
func (c *Client) RecountOpenRuns(ctx context.Context) (*api.RecountOpenRunsResponse, error) {
	var out api.RecountOpenRunsResponse
	_, err := c.t.do(ctx, http.MethodPost, c.path("/limits/recount"), struct{}{}, &out)
	return &out, err
}

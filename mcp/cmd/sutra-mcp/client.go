package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

type client struct {
	base, ns, key, role string
	http                *http.Client
	slots               chan struct{}
}

func segment(s string) bool {
	return s != "" && len(s) <= 256 && s != "." && s != ".." && !strings.ContainsAny(s, "/\\%?#*") && strings.IndexFunc(s, unicode.IsControl) < 0
}

func connect(ctx context.Context, base, ns, key string) (*client, error) {
	if base == "" && ns == "" && key == "" {
		return nil, nil
	}
	if !segment(ns) || key == "" || strings.IndexFunc(key, unicode.IsSpace) >= 0 || strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return nil, errors.New("set SUTRA_MCP_URL, SUTRA_MCP_NAMESPACE and SUTRA_MCP_API_KEY together, or omit all three for offline use")
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("use the Sutra origin without credentials, a path, query or fragment")
	}
	host := u.Hostname()
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())) {
		return nil, errors.New("use HTTPS for Sutra, or HTTP on loopback only")
	}
	c := &client{
		base:  strings.TrimSuffix(base, "/") + "/api/v1",
		ns:    ns,
		key:   key,
		slots: make(chan struct{}, 4),
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	c.role, err = c.identity(ctx)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (c *client) identity(ctx context.Context) (string, error) {
	var who struct {
		Namespace string `json:"namespace"`
		Role      string `json:"role"`
		Off       bool   `json:"auth_off"`
	}
	if err := c.get(ctx, "/whoami", nil, &who); err != nil {
		return "", err
	}
	if who.Off || who.Namespace != c.ns || (who.Role != "reader" && who.Role != "viewer") {
		return "", errors.New("use a viewer or reader key scoped to the configured namespace with authentication enabled")
	}
	return who.Role, nil
}

func (c *client) read(ctx context.Context, path string, q url.Values, out any) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	default:
		return errors.New("too many concurrent reads, retry shortly")
	}
	role, err := c.identity(ctx)
	if err != nil {
		return err
	}
	if role != c.role {
		return errors.New("key permissions changed, restart sutra-mcp")
	}
	return c.get(ctx, "/namespaces/"+url.PathEscape(c.ns)+path, q, out)
}

// Do not forward upstream bodies, URLs or transport errors to the model.
func (c *client) get(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return errors.New("invalid Sutra request")
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Authorization", "Bearer "+c.key)
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("cannot reach Sutra, check the origin, TLS and timeout")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case 400:
		return errors.New("invalid Sutra filters, cursor or run ID")
	case 401, 403:
		return errors.New("access denied, check the scoped key and permissions")
	case 404:
		return errors.New("not found, check the workflow and namespace")
	case 429:
		return errors.New("Sutra rate limit reached, retry later")
	default:
		return errors.New("unexpected response from Sutra, check server health and version")
	}
	const maxBytes = 2 << 20
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil || len(b) > maxBytes {
		return errors.New("incomplete or oversized Sutra response (2 MiB maximum)")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) || json.Unmarshal(b, out) != nil {
		return errors.New("invalid Sutra response, check the server version")
	}
	return nil
}

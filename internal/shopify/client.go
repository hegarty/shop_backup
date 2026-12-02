// Package shopify is a minimal, read-only GraphQL Admin API client for the
// backup: it sends queries, respects Shopify's cost-based rate limit, and
// maps results into internal/catalog.
//
// Field names follow Shopify's GraphQL Admin API reference for APIVersion
// (checked 2026-12-01).
package shopify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

// APIVersion is the Admin API version the queries were written against.
const APIVersion = "2026-10"

// maxAttempts bounds retries of one query after throttling or transient
// server errors.
const maxAttempts = 6

var shopPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.myshopify\.com$`)

// Client sends GraphQL queries to one shop.
type Client struct {
	endpoint string
	token    string
	http     *http.Client
	// sleep is swappable so tests don't wait.
	sleep func(context.Context, time.Duration) error
}

// New returns a client for shop (e.g. "example.myshopify.com"). The token is
// an Admin API access token with read_products, read_inventory and
// read_locations; it is never logged.
func New(shop, token string, hc *http.Client) (*Client, error) {
	if !shopPattern.MatchString(shop) {
		return nil, fmt.Errorf("shopify: invalid shop domain %q", shop)
	}
	if token == "" {
		return nil, errors.New("shopify: empty access token")
	}
	return newWithEndpoint(fmt.Sprintf("https://%s/admin/api/%s/graphql.json", shop, APIVersion), token, hc), nil
}

func newWithEndpoint(endpoint, token string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{endpoint: endpoint, token: token, http: hc, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type gqlError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

type throttleStatus struct {
	MaximumAvailable   float64 `json:"maximumAvailable"`
	CurrentlyAvailable float64 `json:"currentlyAvailable"`
	RestoreRate        float64 `json:"restoreRate"`
}

type gqlResponse struct {
	Data       json.RawMessage `json:"data"`
	Errors     []gqlError      `json:"errors"`
	Extensions struct {
		Cost struct {
			RequestedQueryCost float64        `json:"requestedQueryCost"`
			ActualQueryCost    float64        `json:"actualQueryCost"`
			ThrottleStatus     throttleStatus `json:"throttleStatus"`
		} `json:"cost"`
	} `json:"extensions"`
}

// Query runs a query and decodes its "data" into out. It waits out
// throttling (using Shopify's reported restore rate) and retries transient
// 5xx/429 responses; GraphQL errors other than throttling are returned.
func (c *Client) Query(ctx context.Context, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(gqlRequest{Query: query, Variables: vars})
	if err != nil {
		return err
	}
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		resp, retry, wait, err := c.do(ctx, body)
		if err == nil {
			if err := json.Unmarshal(resp.Data, out); err != nil {
				return fmt.Errorf("shopify: decoding data: %w", err)
			}
			return nil
		}
		if !retry || attempt >= maxAttempts {
			return err
		}
		if wait <= 0 {
			wait = backoff
			backoff *= 2
		}
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// do sends one request. It reports whether the failure is retryable and,
// for throttling, how long to wait.
func (c *Client) do(ctx context.Context, body []byte) (*gqlResponse, bool, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Shopify-Access-Token", c.token)

	res, err := c.http.Do(req)
	if err != nil {
		return nil, true, 0, fmt.Errorf("shopify: request: %w", err)
	}
	defer func() { _ = res.Body.Close() }() // read-only body; a close error changes nothing
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, true, 0, fmt.Errorf("shopify: reading response: %w", err)
	}
	switch {
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return nil, true, 0, fmt.Errorf("shopify: HTTP %d", res.StatusCode)
	case res.StatusCode != http.StatusOK:
		// 401/403/404: wrong token, missing scope or wrong shop. Never echo
		// the body; it can't contain the token, but keep errors terse.
		return nil, false, 0, fmt.Errorf("shopify: HTTP %d", res.StatusCode)
	}

	var gr gqlResponse
	if err := json.Unmarshal(raw, &gr); err != nil {
		return nil, false, 0, fmt.Errorf("shopify: decoding response: %w", err)
	}
	if len(gr.Errors) > 0 {
		for _, e := range gr.Errors {
			if e.Extensions.Code == "THROTTLED" {
				return nil, true, throttleWait(gr), errors.New("shopify: throttled")
			}
		}
		return nil, false, 0, fmt.Errorf("shopify: GraphQL error: %s", gr.Errors[0].Message)
	}
	if len(gr.Data) == 0 || string(gr.Data) == "null" {
		return nil, false, 0, errors.New("shopify: response has no data")
	}
	return &gr, false, 0, nil
}

// throttleWait is how long until the bucket holds enough points to retry the
// query, from the response's own cost and throttle status. Zero means "use
// the default backoff".
func throttleWait(gr gqlResponse) time.Duration {
	cost := gr.Extensions.Cost
	ts := cost.ThrottleStatus
	if ts.RestoreRate <= 0 || cost.RequestedQueryCost <= 0 {
		return 0
	}
	missing := cost.RequestedQueryCost - ts.CurrentlyAvailable
	if missing <= 0 {
		return time.Second
	}
	return time.Duration(missing/ts.RestoreRate*float64(time.Second)) + 500*time.Millisecond
}

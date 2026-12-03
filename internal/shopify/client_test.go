package shopify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewValidatesInput(t *testing.T) {
	for _, shop := range []string{"", "example.com", "https://x.myshopify.com", "../x.myshopify.com", "X.myshopify.com"} {
		if _, err := New(shop, "tok", nil); err == nil {
			t.Errorf("New(%q) accepted an invalid shop", shop)
		}
	}
	if _, err := New("example.myshopify.com", "", nil); err == nil {
		t.Error("New accepted an empty token")
	}
	c, err := New("example.myshopify.com", "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://example.myshopify.com/admin/api/" + APIVersion + "/graphql.json"; c.endpoint != want {
		t.Errorf("endpoint = %q, want %q", c.endpoint, want)
	}
}

func testClient(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := newWithEndpoint(srv.URL, "test-token", srv.Client())
	var slept []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return c, &slept
}

func TestQuerySendsTokenAndDecodes(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Shopify-Access-Token"); got != "test-token" {
			t.Errorf("token header = %q", got)
		}
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !strings.Contains(req.Query, "shop") {
			t.Errorf("query not sent: %q", req.Query)
		}
		_, _ = io.WriteString(w, `{"data":{"shop":{"name":"Example"}}}`)
	})
	var out struct {
		Shop struct{ Name string }
	}
	if err := c.Query(context.Background(), "{ shop { name } }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.Shop.Name != "Example" {
		t.Fatalf("decoded %+v", out)
	}
}

func TestQueryWaitsOutThrottling(t *testing.T) {
	var calls atomic.Int32
	c, slept := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			// Needs 500 points, 100 available, restores 100/s: wait ~4s.
			_, _ = io.WriteString(w, `{"errors":[{"message":"Throttled","extensions":{"code":"THROTTLED"}}],
				"extensions":{"cost":{"requestedQueryCost":500,"actualQueryCost":null,
				"throttleStatus":{"maximumAvailable":2000,"currentlyAvailable":100,"restoreRate":100}}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"ok":true}}`)
	})
	var out map[string]any
	if err := c.Query(context.Background(), "{ ok }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if len(*slept) != 1 || (*slept)[0] < 4*time.Second || (*slept)[0] > 5*time.Second {
		t.Fatalf("slept %v, want one wait of ~4.5s", *slept)
	}
}

func TestQueryRetriesServerErrorsThenGivesUp(t *testing.T) {
	var calls atomic.Int32
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	err := c.Query(context.Background(), "{ x }", nil, &map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != maxAttempts {
		t.Fatalf("calls = %d, want %d", calls.Load(), maxAttempts)
	}
}

func TestQueryDoesNotRetryAuthOrGraphQLErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"unauthorized", http.StatusUnauthorized, `{"errors":"[API] Invalid API key or access token"}`, "HTTP 401"},
		{"graphql error", http.StatusOK, `{"errors":[{"message":"Field 'nope' doesn't exist"}]}`, "Field 'nope'"},
		{"no data", http.StatusOK, `{"data":null}`, "no data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			err := c.Query(context.Background(), "{ x }", nil, &map[string]any{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "test-token") {
				t.Fatal("error leaks the access token")
			}
			if calls.Load() != 1 {
				t.Fatalf("calls = %d, want 1 (no retry)", calls.Load())
			}
		})
	}
}

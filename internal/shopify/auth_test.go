package shopify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	testClientID     = "client-123"
	testClientSecret = "shpss_super_secret_value"
	testAccessToken  = "shpat_issued_token_value"
)

func tokenServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
			t.Errorf("content type = %q", ct)
		}
		raw, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(raw))
		if form.Get("grant_type") != "client_credentials" || form.Get("client_id") != testClientID ||
			form.Get("client_secret") != testClientSecret {
			t.Errorf("form = %v", form)
		}
		if form.Has("scope") {
			t.Error("scope must not be sent; Shopify ignores it")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestExchangeClientCredentials(t *testing.T) {
	srv := tokenServer(t, http.StatusOK,
		`{"access_token":"`+testAccessToken+`","scope":"read_inventory,read_locations,read_products,read_metaobjects","expires_in":86399}`)
	tok, err := exchangeAt(context.Background(), srv.URL, testClientID, testClientSecret, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if tok != testAccessToken {
		t.Fatalf("token = %q", tok)
	}
}

func TestExchangeClientCredentialsFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"not same org", http.StatusBadRequest, `{"error":"shop_not_permitted","error_description":"Client credentials cannot be performed on this shop."}`, "same Dev Dashboard organization"},
		{"not installed", http.StatusBadRequest, `{"error":"app_not_installed"}`, "install the app on this store"},
		{"bad credentials", http.StatusUnauthorized, `{"error":"invalid_client"}`, "HTTP 401: invalid_client"},
		{"html error page", http.StatusBadGateway, `<html>bad gateway</html>`, "HTTP 502"},
		{"missing scope", http.StatusOK, `{"access_token":"` + testAccessToken + `","scope":"read_products","expires_in":86399}`, "lacks scopes [read_inventory read_locations read_metaobjects]"},
		{"no token", http.StatusOK, `{"scope":"read_products"}`, "HTTP 200"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := tokenServer(t, tt.status, tt.body)
			_, err := exchangeAt(context.Background(), srv.URL, testClientID, testClientSecret, srv.Client())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), testClientSecret) || strings.Contains(err.Error(), testAccessToken) {
				t.Fatal("error leaks a credential")
			}
		})
	}
}

func TestExchangeClientCredentialsValidatesInput(t *testing.T) {
	if _, err := ExchangeClientCredentials(context.Background(), "evil.example.com", "a", "b", nil); err == nil {
		t.Error("accepted a non-myshopify domain")
	}
	if _, err := exchangeAt(context.Background(), "http://unused", "", "b", nil); err == nil {
		t.Error("accepted an empty client ID")
	}
	if _, err := exchangeAt(context.Background(), "http://unused", "a", "", nil); err == nil {
		t.Error("accepted an empty client secret")
	}
}

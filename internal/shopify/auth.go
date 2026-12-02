package shopify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RequiredScopes are the read-only scopes the backup needs. The token
// exchange fails if the installed app wasn't granted all of them.
// read_metaobjects is needed because taxonomy metafields (color, material,
// ...) reference metaobjects; without it their values come back empty.
var RequiredScopes = []string{"read_products", "read_inventory", "read_locations", "read_metaobjects"}

// ExchangeClientCredentials obtains an Admin API access token with the
// client credentials grant, for a Dev Dashboard app installed on a store in
// the same organization. The token expires after 24 hours and there is no
// refresh token: each backup run exchanges afresh.
//
// Neither the client secret nor the token ever appears in an error.
func ExchangeClientCredentials(ctx context.Context, shop, clientID, clientSecret string, hc *http.Client) (string, error) {
	if !shopPattern.MatchString(shop) {
		return "", fmt.Errorf("shopify: invalid shop domain %q", shop)
	}
	return exchangeAt(ctx, fmt.Sprintf("https://%s/admin/oauth/access_token", shop), clientID, clientSecret, hc)
}

func exchangeAt(ctx context.Context, endpoint, clientID, clientSecret string, hc *http.Client) (string, error) {
	if clientID == "" || clientSecret == "" {
		return "", errors.New("shopify: empty client ID or secret")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	res, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("shopify: token exchange request: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("shopify: reading token response: %w", err)
	}

	var body struct {
		AccessToken string `json:"access_token"`
		Scope       string `json:"scope"`
		ExpiresIn   int    `json:"expires_in"`
		// Error responses, e.g. {"error":"shop_not_permitted", ...}.
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &body) // a non-JSON body is reported via the status below

	if res.StatusCode != http.StatusOK || body.AccessToken == "" {
		msg := fmt.Sprintf("shopify: token exchange failed: HTTP %d", res.StatusCode)
		if body.Error != "" {
			msg += ": " + body.Error
			switch body.Error {
			case "shop_not_permitted":
				msg += " (the app and the store must be in the same Dev Dashboard organization)"
			case "app_not_installed":
				msg += " (release an app version, then install the app on this store from the Dev Dashboard)"
			}
		}
		return "", errors.New(msg)
	}

	granted := map[string]bool{}
	for _, s := range strings.Split(body.Scope, ",") {
		granted[strings.TrimSpace(s)] = true
	}
	var missing []string
	for _, s := range RequiredScopes {
		if !granted[s] {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("shopify: the installed app lacks scopes %v (granted: %q); release a version with them and approve it in the store", missing, body.Scope)
	}
	return body.AccessToken, nil
}

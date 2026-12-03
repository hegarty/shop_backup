package shopify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/hegarty/shop_backup/internal/catalog"
)

// Synthetic responses shaped like the 2026-10 Admin API. Each query is
// served in two pages to exercise pagination.
var fakePages = map[string][2]string{
	"Definitions": {
		`{"metafieldDefinitions":{"nodes":[{"name":"Color","namespace":"shopify","key":"color-pattern","type":{"name":"list.metaobject_reference"}}],"pageInfo":{"hasNextPage":true,"endCursor":"d1"}}}`,
		`{"metafieldDefinitions":{"nodes":[{"name":"Care notes","namespace":"custom","key":"care_notes","type":{"name":"multi_line_text_field"}},
			{"name":"Product rating","namespace":"reviews","key":"rating","type":{"name":"rating"}}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`,
	},
	// Returned in name order; Shopify's export orders by creation (ID).
	"Locations": {
		`{"locations":{"nodes":[
			{"id":"gid://shopify/Location/30","legacyResourceId":"30","name":"A Partner via Shopify Collective"},
			{"id":"gid://shopify/Location/90","legacyResourceId":"90","name":"Main Warehouse"}],
			"pageInfo":{"hasNextPage":true,"endCursor":"l1"}}}`,
		`{"locations":{"nodes":[
			{"id":"gid://shopify/Location/10","legacyResourceId":"10","name":"Old Basement"}],
			"pageInfo":{"hasNextPage":false,"endCursor":null}}}`,
	},
	"Products": {
		`{"products":{"nodes":[{
			"id":"gid://shopify/Product/1","handle":"example-cover","title":"Example Cover",
			"descriptionHtml":"<p>Hi</p>","vendor":"ExampleCo","productType":"","tags":["a","b"],
			"status":"ACTIVE","isGiftCard":false,"onlineStoreUrl":"https://example.test/products/example-cover",
			"seo":{"title":null,"description":null},"category":{"fullName":"Vehicles & Parts > Parts"},
			"options":[{"name":"Color"}],
			"media":{"nodes":[
				{"mediaContentType":"IMAGE","alt":"front","image":{"url":"https://cdn.test/1.jpg"}},
				{"mediaContentType":"VIDEO"},
				{"mediaContentType":"IMAGE","alt":null,"image":{"url":"https://cdn.test/2.jpg"}}],
				"pageInfo":{"hasNextPage":false}},
			"metafields":{"nodes":[
				{"namespace":"shopify","key":"color-pattern","type":"list.metaobject_reference",
				 "value":"[\"gid://shopify/Metaobject/1\",\"gid://shopify/Metaobject/2\"]","reference":null,
				 "references":{"nodes":[{"handle":"silver"},{"handle":"black"}],"pageInfo":{"hasNextPage":false}}}],
				"pageInfo":{"hasNextPage":false}}
		}],"pageInfo":{"hasNextPage":true,"endCursor":"p1"}}}`,
		`{"products":{"nodes":[{
			"id":"gid://shopify/Product/2","handle":"example-bolt","title":"Example Bolt",
			"descriptionHtml":"","vendor":"ExampleCo","productType":"","tags":[],
			"status":"DRAFT","isGiftCard":false,"onlineStoreUrl":null,
			"seo":{"title":"Bolt","description":null},"category":null,
			"options":[{"name":"Title"}],
			"media":{"nodes":[],"pageInfo":{"hasNextPage":false}},
			"metafields":{"nodes":[],"pageInfo":{"hasNextPage":false}}
		}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`,
	},
	// Variants arrive out of position order and interleaved across products.
	"Variants": {
		`{"productVariants":{"nodes":[
			{"id":"gid://shopify/ProductVariant/12","position":2,"product":{"id":"gid://shopify/Product/1"},
			 "selectedOptions":[{"name":"Color","value":"Silver"}],"sku":"EX-SV","price":"23.99","compareAtPrice":"29.99",
			 "taxable":true,"inventoryPolicy":"DENY","barcodes":{"nodes":[{"type":"GTIN","value":"00012345678905"}]},
			 "media":{"nodes":[]},"unitPriceMeasurement":null,
			 "inventoryItem":{"tracked":true,"requiresShipping":true,"harmonizedSystemCode":"731815","countryCodeOfOrigin":"CN",
			  "unitCost":{"amount":"9.5"},"measurement":{"weight":{"value":0,"unit":"POUNDS"}},
			  "inventoryLevels":{"nodes":[{"location":{"id":"gid://shopify/Location/90"},"quantities":[
				{"name":"on_hand","quantity":12},{"name":"available","quantity":10},{"name":"committed","quantity":2}]}],
				"pageInfo":{"hasNextPage":false}}}},
			{"id":"gid://shopify/ProductVariant/21","position":1,"product":{"id":"gid://shopify/Product/2"},
			 "selectedOptions":[{"name":"Title","value":"Default Title"}],"sku":"EX-BOLT","price":"0.00","compareAtPrice":null,
			 "taxable":false,"inventoryPolicy":"CONTINUE","barcodes":{"nodes":[]},"media":{"nodes":[]},
			 "unitPriceMeasurement":{"quantityValue":0,"quantityUnit":null,"referenceValue":0,"referenceUnit":null},
			 "inventoryItem":{"tracked":false,"requiresShipping":true,"harmonizedSystemCode":null,"countryCodeOfOrigin":null,
			  "unitCost":null,"measurement":{"weight":{"value":1,"unit":"POUNDS"}},
			  "inventoryLevels":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}],
			"pageInfo":{"hasNextPage":true,"endCursor":"v1"}}}`,
		`{"productVariants":{"nodes":[
			{"id":"gid://shopify/ProductVariant/11","position":1,"product":{"id":"gid://shopify/Product/1"},
			 "selectedOptions":[{"name":"Color","value":"Black"}],"sku":"EX-BK","price":"23.99","compareAtPrice":null,
			 "taxable":true,"inventoryPolicy":"DENY","barcodes":{"nodes":[]},
			 "media":{"nodes":[{"image":{"url":"https://cdn.test/black.jpg"}}]},"unitPriceMeasurement":null,
			 "inventoryItem":{"tracked":true,"requiresShipping":true,"harmonizedSystemCode":null,"countryCodeOfOrigin":null,
			  "unitCost":null,"measurement":{"weight":{"value":0.001,"unit":"POUNDS"}},
			  "inventoryLevels":{"nodes":[
				{"location":{"id":"gid://shopify/Location/10"},"quantities":[{"name":"on_hand","quantity":5},{"name":"available","quantity":5}]},
				{"location":{"id":"gid://shopify/Location/90"},"quantities":[{"name":"on_hand","quantity":7},{"name":"available","quantity":6},{"name":"reserved","quantity":1}]}],
				"pageInfo":{"hasNextPage":false}}}}],
			"pageInfo":{"hasNextPage":false,"endCursor":null}}}`,
	},
}

func fakeShopify(t *testing.T, override map[string][2]string) *Client {
	t.Helper()
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		op := strings.Fields(strings.TrimPrefix(req.Query, "query "))[0]
		op = strings.SplitN(op, "(", 2)[0]
		pages, ok := override[op]
		if !ok {
			pages, ok = fakePages[op]
		}
		if !ok {
			t.Fatalf("unexpected query %q", op)
		}
		page := pages[0]
		if req.Variables["after"] != nil {
			page = pages[1]
		}
		_, _ = io.WriteString(w, `{"data":`+page+`}`)
	})
	return c
}

func TestFetch(t *testing.T) {
	ex, err := fakeShopify(t, nil).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if len(ex.Definitions) != 2 || ex.Definitions[1].Key != "care_notes" {
		t.Fatalf("definitions = %+v", ex.Definitions)
	}
	if len(ex.Products) != 2 {
		t.Fatalf("products = %d, want 2", len(ex.Products))
	}

	p := ex.Products[0]
	if p.Handle != "example-cover" || !p.Published || p.Status != "active" || p.Category != "Vehicles & Parts > Parts" {
		t.Errorf("product fields = %+v", p)
	}
	if len(p.Images) != 2 || p.Images[1].URL != "https://cdn.test/2.jpg" || p.Images[0].AltText != "front" {
		t.Errorf("images (video skipped) = %+v", p.Images)
	}
	if got := p.Metafields["shopify.color-pattern"].ReferenceHandles; strings.Join(got, ",") != "silver,black" {
		t.Errorf("reference handles = %v", got)
	}
	// Variants re-ordered by position, options mapped by name.
	if len(p.Variants) != 2 || p.Variants[0].SKU != "EX-BK" || p.Variants[1].SKU != "EX-SV" {
		t.Fatalf("variant order = %+v", p.Variants)
	}
	v0, v1 := p.Variants[0], p.Variants[1]
	if v0.OptionValues[0] != "Black" || v0.ImageURL != "https://cdn.test/black.jpg" || v0.InventoryPolicy != "deny" {
		t.Errorf("variant 0 = %+v", v0)
	}
	if v1.CompareAtPrice != "29.99" || v1.Barcode != "gtin:00012345678905" || v1.InventoryItem.UnitCost != "9.5" ||
		v1.InventoryItem.HarmonizedSystemCode != "731815" || v1.FulfillmentService != "manual" {
		t.Errorf("variant 1 = %+v", v1)
	}
	if w := v0.InventoryItem.Weight; w == nil || w.Value != 0.001 || w.Unit != catalog.Pounds {
		t.Errorf("weight = %+v", w)
	}

	if len(ex.Definitions) != 2 {
		t.Errorf("rating definition should be skipped (no CSV column): %+v", ex.Definitions)
	}

	bolt := ex.Products[1]
	if bolt.Variants[0].UnitPrice != nil {
		t.Errorf("all-zero unit price with no units should be unset, got %+v", bolt.Variants[0].UnitPrice)
	}
	if bolt.Published || bolt.Status != "draft" || bolt.SEOTitle != "Bolt" || bolt.Variants[0].InventoryPolicy != "continue" {
		t.Errorf("bolt = %+v", bolt)
	}

	// Inventory: 3 variants x 3 locations, every location, creation order.
	if len(ex.Levels) != 9 {
		t.Fatalf("levels = %d, want 9", len(ex.Levels))
	}
	wantLocs := []string{"Old Basement", "A Partner via Shopify Collective", "Main Warehouse"}
	for i, l := range ex.Levels[:3] {
		if l.SKU != "EX-BK" || l.Location != wantLocs[i] {
			t.Errorf("level %d = %s @ %s, want EX-BK @ %s", i, l.SKU, l.Location, wantLocs[i])
		}
	}
	if l := ex.Levels[0]; !l.Stocked || l.Quantities["on_hand"] != 5 {
		t.Errorf("basement level = %+v", l)
	}
	if l := ex.Levels[1]; l.Stocked {
		t.Errorf("collective location should be not stocked: %+v", l)
	}
	if l := ex.Levels[2]; !l.Stocked || l.Quantities["reserved"] != 1 || l.OptionNames[0] != "Color" {
		t.Errorf("main warehouse level = %+v", l)
	}
	for _, l := range ex.Levels[6:] {
		if l.SKU != "EX-BOLT" || l.Stocked {
			t.Errorf("untracked bolt level = %+v", l)
		}
	}

	// Full-fidelity lines keep the raw API JSON, variants included.
	if len(ex.RawProducts) != 2 {
		t.Fatalf("raw lines = %d", len(ex.RawProducts))
	}
	var line struct {
		Product  map[string]any   `json:"product"`
		Variants []map[string]any `json:"variants"`
	}
	if err := json.Unmarshal(ex.RawProducts[0], &line); err != nil {
		t.Fatal(err)
	}
	if line.Product["handle"] != "example-cover" || len(line.Variants) != 2 {
		t.Errorf("raw line = %+v", line)
	}
}

func TestFetchFailsInsteadOfTruncating(t *testing.T) {
	truncated := strings.Replace(fakePages["Products"][0],
		`"pageInfo":{"hasNextPage":false}},
			"metafields"`, `"pageInfo":{"hasNextPage":true}},
			"metafields"`, 1)
	if truncated == fakePages["Products"][0] {
		t.Fatal("fixture replace didn't apply")
	}
	_, err := fakeShopify(t, map[string][2]string{"Products": {truncated, fakePages["Products"][1]}}).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "more than 25 media") {
		t.Fatalf("err = %v, want a truncation error", err)
	}
}

func TestFetchFailsOnUnreadableReference(t *testing.T) {
	// Without read_metaobjects Shopify returns null reference nodes.
	nullRefs := strings.Replace(fakePages["Products"][0],
		`"references":{"nodes":[{"handle":"silver"},{"handle":"black"}]`,
		`"references":{"nodes":[null,null]`, 1)
	if nullRefs == fakePages["Products"][0] {
		t.Fatal("fixture replace didn't apply")
	}
	_, err := fakeShopify(t, map[string][2]string{"Products": {nullRefs, fakePages["Products"][1]}}).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "read_metaobjects") {
		t.Fatalf("err = %v, want a read_metaobjects error instead of blank values", err)
	}
}

func TestFetchRejectsUnknownStockedLocation(t *testing.T) {
	locs := [2]string{
		`{"locations":{"nodes":[{"id":"gid://shopify/Location/10","legacyResourceId":"10","name":"Old Basement"}],"pageInfo":{"hasNextPage":false,"endCursor":null}}}`,
		``,
	}
	_, err := fakeShopify(t, map[string][2]string{"Locations": locs}).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "didn't return") {
		t.Fatalf("err = %v, want an unknown-location error", err)
	}
}

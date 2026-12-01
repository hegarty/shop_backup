package csvexport

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/hegarty/shop_backup/internal/catalog"
)

// Synthetic fixtures only — never a real store export (this repo is public).
var testDefs = []catalog.MetafieldDefinition{
	{Name: "Color", Namespace: "shopify", Key: "color-pattern", Type: "list.metaobject_reference"},
	{Name: "Care notes", Namespace: "custom", Key: "care_notes", Type: "multi_line_text_field"},
	{Name: "Sizes", Namespace: "custom", Key: "sizes", Type: "list.single_line_text_field"},
}

func twoVariantProduct() catalog.Product {
	return catalog.Product{
		Handle:          "example-ignition-cover",
		Title:           "Example Ignition Cover",
		DescriptionHTML: "<p>Aluminium, \"anodised\", fits model A, B</p>",
		Vendor:          "ExampleCo",
		Category:        "Vehicles & Parts > Vehicle Parts & Accessories",
		Tags:            []string{"cover", "ignition"},
		Published:       true,
		Status:          "active",
		Options:         []catalog.Option{{Name: "Color"}},
		Variants: []catalog.Variant{
			{
				OptionValues: []string{"Black"}, SKU: "EX-IGN-BK", Price: "23.99", Taxable: true,
				InventoryPolicy: "deny", FulfillmentService: "manual", ImageURL: "https://cdn.example/black.jpg",
				InventoryItem: catalog.InventoryItem{Tracked: true, RequiresShipping: true,
					Weight: &catalog.Weight{Value: 0.001, Unit: catalog.Pounds}},
			},
			{
				OptionValues: []string{"Silver"}, SKU: "EX-IGN-SV", Price: "23.99", CompareAtPrice: "29.99",
				Taxable: true, InventoryPolicy: "deny", FulfillmentService: "manual",
				InventoryItem: catalog.InventoryItem{Tracked: true, RequiresShipping: true, UnitCost: "9.50",
					Weight: &catalog.Weight{Value: 0, Unit: catalog.Pounds}},
			},
		},
		Images: []catalog.Image{
			{URL: "https://cdn.example/1.jpg", AltText: "front"},
			{URL: "https://cdn.example/2.jpg"},
			{URL: "https://cdn.example/3.jpg"},
		},
		Metafields: map[string]catalog.Metafield{
			"shopify.color-pattern": {Type: "list.metaobject_reference",
				Value:            `["gid://shopify/Metaobject/1","gid://shopify/Metaobject/2"]`,
				ReferenceHandles: []string{"silver", "black"}},
			"custom.sizes": {Type: "list.single_line_text_field", Value: `["S","M"]`},
		},
	}
}

func simpleDraftProduct() catalog.Product {
	return catalog.Product{
		Handle: "example-bolt", Title: "Example Bolt", Vendor: "ExampleCo", Status: "draft",
		Options: []catalog.Option{{Name: "Title"}},
		Variants: []catalog.Variant{{
			OptionValues: []string{"Default Title"}, SKU: "EX-BOLT", Price: "0.00",
			InventoryPolicy: "deny", FulfillmentService: "manual",
			InventoryItem: catalog.InventoryItem{RequiresShipping: true,
				Weight: &catalog.Weight{Value: 1, Unit: catalog.Pounds}},
		}},
		Metafields: map[string]catalog.Metafield{
			"custom.care_notes": {Type: "multi_line_text_field", Value: "line one\nline two"},
		},
	}
}

func TestProductColumnsOrder(t *testing.T) {
	cols := ProductColumns(testDefs)
	// Metafield columns sit between "SEO Description" and "Variant Image",
	// sorted by namespace then key.
	want := []string{
		"SEO Description",
		"Care notes (product.metafields.custom.care_notes)",
		"Sizes (product.metafields.custom.sizes)",
		"Color (product.metafields.shopify.color-pattern)",
		"Variant Image",
	}
	start := indexOf(cols, "SEO Description")
	if start < 0 {
		t.Fatal("no SEO Description column")
	}
	for i, w := range want {
		if cols[start+i] != w {
			t.Fatalf("column %d = %q, want %q (cols: %v)", start+i, cols[start+i], w, cols)
		}
	}
	if cols[0] != "Handle" || cols[len(cols)-1] != "Variant Packed Dimension Unit" {
		t.Fatalf("unexpected first/last column: %q / %q", cols[0], cols[len(cols)-1])
	}
	if got, wantLen := len(cols), len(productColumnsBeforeMetafields)+len(testDefs)+len(productColumnsAfterMetafields); got != wantLen {
		t.Fatalf("len = %d, want %d", got, wantLen)
	}
}

func TestWriteProducts(t *testing.T) {
	var buf bytes.Buffer
	cols, n, err := WriteProducts(&buf, testDefs, []catalog.Product{twoVariantProduct(), simpleDraftProduct()})
	if err != nil {
		t.Fatal(err)
	}
	// 3 rows (2 variants overlaid with 3 images) + 1 row.
	if n != 4 {
		t.Fatalf("rows = %d, want 4", n)
	}
	recs, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatalf("output is not valid CSV: %v", err)
	}
	if len(recs) != 5 {
		t.Fatalf("records incl. header = %d, want 5", len(recs))
	}
	get := func(row int, col string) string {
		t.Helper()
		i := indexOf(cols, col)
		if i < 0 {
			t.Fatalf("no column %q", col)
		}
		return recs[row][i]
	}

	tests := []struct {
		row  int
		col  string
		want string
	}{
		// First row: product fields + variant 1 + image 1.
		{1, "Handle", "example-ignition-cover"},
		{1, "Title", "Example Ignition Cover"},
		{1, "Body (HTML)", "<p>Aluminium, \"anodised\", fits model A, B</p>"},
		{1, "Tags", "cover, ignition"},
		{1, "Published", "true"},
		{1, "Status", "active"},
		{1, "Gift Card", "false"},
		{1, "Option1 Name", "Color"},
		{1, "Option1 Value", "Black"},
		{1, "Variant SKU", "EX-IGN-BK"},
		{1, "Variant Grams", "0.45359237"},
		{1, "Variant Inventory Tracker", "shopify"},
		{1, "Variant Weight Unit", "lb"},
		{1, "Variant Image", "https://cdn.example/black.jpg"},
		{1, "Image Src", "https://cdn.example/1.jpg"},
		{1, "Image Position", "1"},
		{1, "Image Alt Text", "front"},
		{1, "Color (product.metafields.shopify.color-pattern)", "silver; black"},
		{1, "Sizes (product.metafields.custom.sizes)", "S; M"},
		{1, "Care notes (product.metafields.custom.care_notes)", ""},
		// Second row: handle + variant 2 + image 2, no product fields.
		{2, "Handle", "example-ignition-cover"},
		{2, "Title", ""},
		{2, "Option1 Name", ""},
		{2, "Option1 Value", "Silver"},
		{2, "Variant Compare At Price", "29.99"},
		{2, "Cost per item", "9.50"},
		{2, "Variant Grams", "0.0"},
		{2, "Image Position", "2"},
		{2, "Status", ""},
		// Third row: image only.
		{3, "Handle", "example-ignition-cover"},
		{3, "Variant SKU", ""},
		{3, "Variant Grams", ""},
		{3, "Image Src", "https://cdn.example/3.jpg"},
		{3, "Image Position", "3"},
		// Simple draft product, no images, untracked.
		{4, "Handle", "example-bolt"},
		{4, "Published", "false"},
		{4, "Status", "draft"},
		{4, "Option1 Name", "Title"},
		{4, "Option1 Value", "Default Title"},
		{4, "Variant Inventory Tracker", ""},
		{4, "Variant Grams", "453.59237"},
		{4, "Image Src", ""},
		{4, "Care notes (product.metafields.custom.care_notes)", "line one\nline two"},
	}
	for _, tt := range tests {
		if got := get(tt.row, tt.col); got != tt.want {
			t.Errorf("row %d %q = %q, want %q", tt.row, tt.col, got, tt.want)
		}
	}
}

func TestWriteProductsRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		p    catalog.Product
		want string
	}{
		{"no handle", catalog.Product{Title: "x"}, "no handle"},
		{"too many options", catalog.Product{Handle: "x", Options: make([]catalog.Option, 4)}, "max 3"},
		{"bad list value", catalog.Product{Handle: "x", Metafields: map[string]catalog.Metafield{
			"custom.sizes": {Type: "list.single_line_text_field", Value: "not json"}}}, "JSON array"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := WriteProducts(&bytes.Buffer{}, testDefs, []catalog.Product{tt.p})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestGrams(t *testing.T) {
	tests := []struct {
		w    *catalog.Weight
		want string
	}{
		{nil, "0.0"},
		{&catalog.Weight{Value: 0, Unit: catalog.Grams}, "0.0"},
		{&catalog.Weight{Value: 250, Unit: catalog.Grams}, "250.0"},
		{&catalog.Weight{Value: 1.5, Unit: catalog.Kilograms}, "1500.0"},
		{&catalog.Weight{Value: 0.001, Unit: catalog.Pounds}, "0.45359237"},
		{&catalog.Weight{Value: 2, Unit: catalog.Ounces}, "56.69904625"},
	}
	for _, tt := range tests {
		if got := grams(tt.w); got != tt.want {
			t.Errorf("grams(%+v) = %q, want %q", tt.w, got, tt.want)
		}
	}
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

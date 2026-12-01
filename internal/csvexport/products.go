// Package csvexport writes the re-importable CSVs of a backup snapshot from
// the catalog model.
//
// Values are written exactly as the store holds them, with no spreadsheet
// formula escaping: these files exist to be re-imported into Shopify, and
// escaping would change the data on import. Don't open them in a
// spreadsheet that evaluates formulas.
package csvexport

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/hegarty/shop_backup/internal/catalog"
)

// The product CSV columns, in the order Shopify's own export wrote them for
// this store (checked against a real export, 2026-11-30). Shopify's current
// help page shows renamed headers ("URL handle", "Description", ...); this
// writer matches the store's own export, which Shopify produced and imports.
// Product metafield columns are inserted after "SEO Description".
var (
	productColumnsBeforeMetafields = []string{
		"Handle", "Title", "Body (HTML)", "Vendor", "Product Category", "Type", "Tags", "Published",
		"Option1 Name", "Option1 Value", "Option1 Linked To",
		"Option2 Name", "Option2 Value", "Option2 Linked To",
		"Option3 Name", "Option3 Value", "Option3 Linked To",
		"Variant SKU", "Variant Grams", "Variant Inventory Tracker", "Variant Inventory Policy",
		"Variant Fulfillment Service", "Variant Price", "Variant Compare At Price",
		"Variant Requires Shipping", "Variant Taxable",
		"Unit Price Total Measure", "Unit Price Total Measure Unit",
		"Unit Price Base Measure", "Unit Price Base Measure Unit",
		"Variant Barcodes", "Image Src", "Image Position", "Image Alt Text", "Gift Card",
		"SEO Title", "SEO Description",
	}
	productColumnsAfterMetafields = []string{
		"Variant Image", "Variant Weight Unit", "Variant Tax Code", "Cost per item", "Status",
		"Variant Packed Length", "Variant Packed Width", "Variant Packed Height",
		"Variant Packed Dimension Unit",
	}
)

const maxOptions = 3

// ProductColumns returns the full product CSV header for a store's product
// metafield definitions: one "<Name> (product.metafields.<ns>.<key>)" column
// per definition, sorted by namespace then key (as Shopify's export does).
func ProductColumns(defs []catalog.MetafieldDefinition) []string {
	sorted := append([]catalog.MetafieldDefinition(nil), defs...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Namespace != sorted[j].Namespace {
			return sorted[i].Namespace < sorted[j].Namespace
		}
		return sorted[i].Key < sorted[j].Key
	})
	cols := append([]string(nil), productColumnsBeforeMetafields...)
	for _, d := range sorted {
		cols = append(cols, metafieldColumn(d))
	}
	return append(cols, productColumnsAfterMetafields...)
}

func metafieldColumn(d catalog.MetafieldDefinition) string {
	return fmt.Sprintf("%s (product.metafields.%s.%s)", d.Name, d.Namespace, d.Key)
}

// WriteProducts writes the product CSV and returns the header it used and the
// number of data rows written.
//
// Row layout, matching Shopify's export: one row per variant and one row per
// image, overlaid — row i carries variant i (if any) and image i (if any).
// Product-level fields appear only on a product's first row.
func WriteProducts(w io.Writer, defs []catalog.MetafieldDefinition, products []catalog.Product) ([]string, int64, error) {
	cols := ProductColumns(defs)
	index := make(map[string]int, len(cols))
	for i, c := range cols {
		index[c] = i
	}
	byColumn := make(map[string]catalog.MetafieldDefinition, len(defs))
	for _, d := range defs {
		byColumn[metafieldColumn(d)] = d
	}

	cw := csv.NewWriter(w)
	if err := cw.Write(cols); err != nil {
		return nil, 0, err
	}
	var rows int64
	for _, p := range products {
		if p.Handle == "" {
			return nil, rows, fmt.Errorf("csvexport: product %q has no handle", p.Title)
		}
		if len(p.Options) > maxOptions {
			return nil, rows, fmt.Errorf("csvexport: product %q has %d options, max %d", p.Handle, len(p.Options), maxOptions)
		}
		n := max(len(p.Variants), len(p.Images), 1)
		for i := 0; i < n; i++ {
			row := make([]string, len(cols))
			set := func(col, v string) { row[index[col]] = v }

			set("Handle", p.Handle)
			if i == 0 {
				if err := setProductFields(set, p, byColumn); err != nil {
					return nil, rows, err
				}
			}
			if i < len(p.Variants) {
				setVariantFields(set, p.Variants[i])
			}
			if i < len(p.Images) {
				set("Image Src", p.Images[i].URL)
				set("Image Position", strconv.Itoa(i+1))
				set("Image Alt Text", p.Images[i].AltText)
			}
			if err := cw.Write(row); err != nil {
				return nil, rows, err
			}
			rows++
		}
	}
	cw.Flush()
	return cols, rows, cw.Error()
}

func setProductFields(set func(string, string), p catalog.Product, byColumn map[string]catalog.MetafieldDefinition) error {
	set("Title", p.Title)
	set("Body (HTML)", p.DescriptionHTML)
	set("Vendor", p.Vendor)
	set("Product Category", p.Category)
	set("Type", p.ProductType)
	set("Tags", strings.Join(p.Tags, ", "))
	set("Published", boolString(p.Published))
	for i, o := range p.Options {
		set(fmt.Sprintf("Option%d Name", i+1), o.Name)
		set(fmt.Sprintf("Option%d Linked To", i+1), o.LinkedTo)
	}
	set("Gift Card", boolString(p.IsGiftCard))
	set("SEO Title", p.SEOTitle)
	set("SEO Description", p.SEODescription)
	set("Status", p.Status)
	for col, d := range byColumn {
		mf, ok := p.Metafields[d.Namespace+"."+d.Key]
		if !ok {
			continue
		}
		v, err := metafieldCSVValue(mf)
		if err != nil {
			return fmt.Errorf("csvexport: product %q metafield %s.%s: %w", p.Handle, d.Namespace, d.Key, err)
		}
		set(col, v)
	}
	return nil
}

func setVariantFields(set func(string, string), v catalog.Variant) {
	for i, val := range v.OptionValues {
		if i < maxOptions {
			set(fmt.Sprintf("Option%d Value", i+1), val)
		}
	}
	inv := v.InventoryItem
	set("Variant SKU", v.SKU)
	set("Variant Grams", grams(inv.Weight))
	if inv.Tracked {
		set("Variant Inventory Tracker", "shopify")
	}
	set("Variant Inventory Policy", v.InventoryPolicy)
	set("Variant Fulfillment Service", v.FulfillmentService)
	set("Variant Price", v.Price)
	set("Variant Compare At Price", v.CompareAtPrice)
	set("Variant Requires Shipping", boolString(inv.RequiresShipping))
	set("Variant Taxable", boolString(v.Taxable))
	if u := v.UnitPrice; u != nil {
		set("Unit Price Total Measure", u.TotalMeasure)
		set("Unit Price Total Measure Unit", u.TotalMeasureUnit)
		set("Unit Price Base Measure", u.BaseMeasure)
		set("Unit Price Base Measure Unit", u.BaseMeasureUnit)
	}
	set("Variant Barcodes", v.Barcode)
	set("Variant Image", v.ImageURL)
	if inv.Weight != nil {
		set("Variant Weight Unit", weightUnitCSV[inv.Weight.Unit])
	}
	set("Variant Tax Code", v.TaxCode)
	set("Cost per item", inv.UnitCost)
	if pk := inv.Packed; pk != nil {
		set("Variant Packed Length", pk.Length)
		set("Variant Packed Width", pk.Width)
		set("Variant Packed Height", pk.Height)
		set("Variant Packed Dimension Unit", pk.Unit)
	}
}

func boolString(b bool) string { return strconv.FormatBool(b) }

var weightUnitCSV = map[catalog.WeightUnit]string{
	catalog.Grams: "g", catalog.Kilograms: "kg", catalog.Ounces: "oz", catalog.Pounds: "lb",
}

var gramsPer = map[catalog.WeightUnit]float64{
	catalog.Grams: 1, catalog.Kilograms: 1000, catalog.Ounces: 28.349523125, catalog.Pounds: 453.59237,
}

// grams converts a weight to the "Variant Grams" value. Shopify's export
// writes e.g. "0.45359237" for 0.001 lb and "0.0" for zero.
func grams(w *catalog.Weight) string {
	if w == nil {
		return "0.0"
	}
	g := math.Round(w.Value*gramsPer[w.Unit]*1e8) / 1e8
	s := strconv.FormatFloat(g, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// metafieldCSVValue renders a metafield the way the product CSV expects:
// reference types as handles, list types joined with "; ", others raw.
func metafieldCSVValue(mf catalog.Metafield) (string, error) {
	if strings.HasSuffix(mf.Type, "_reference") {
		return strings.Join(mf.ReferenceHandles, "; "), nil
	}
	if strings.HasPrefix(mf.Type, "list.") {
		var items []any
		if err := json.Unmarshal([]byte(mf.Value), &items); err != nil {
			return "", fmt.Errorf("list value is not a JSON array: %w", err)
		}
		parts := make([]string, len(items))
		for i, it := range items {
			switch t := it.(type) {
			case string:
				parts[i] = t
			default:
				b, _ := json.Marshal(t)
				parts[i] = string(b)
			}
		}
		return strings.Join(parts, "; "), nil
	}
	return mf.Value, nil
}

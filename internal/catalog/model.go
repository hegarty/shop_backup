// Package catalog is the backup's in-memory model of a store's products and
// inventory. It is deliberately independent of Shopify's GraphQL shapes: the
// Shopify client maps API responses into it, and the CSV writers read only
// from it, so either side can change without the other.
package catalog

// Product is one product with everything the product CSV can carry.
type Product struct {
	Handle          string
	Title           string
	DescriptionHTML string
	Vendor          string
	// Category is the Standard Product Taxonomy breadcrumb, e.g.
	// "Vehicles & Parts > Vehicle Parts & Accessories > ...".
	Category    string
	ProductType string
	Tags        []string
	// Published is true when the product is published to the Online Store.
	Published bool
	// Status is "active", "draft" or "archived".
	Status         string
	IsGiftCard     bool
	SEOTitle       string
	SEODescription string
	// Options are in position order (at most 3). A product without real
	// options has one option named "Title" with value "Default Title".
	Options  []Option
	Variants []Variant
	// Images are in position order.
	Images []Image
	// Metafields keyed by "namespace.key".
	Metafields map[string]Metafield
}

// Option is a product option.
type Option struct {
	Name string
	// LinkedTo is the metafield an option is linked to, e.g.
	// "product.metafields.shopify.color-pattern"; empty if not linked.
	LinkedTo string
}

// Variant is one sellable variant.
type Variant struct {
	// OptionValues are in the product's option order.
	OptionValues []string
	SKU          string
	Barcode      string
	// Price and CompareAtPrice are decimal strings without currency, as the
	// API returns them ("23.99"). CompareAtPrice is empty when unset.
	Price          string
	CompareAtPrice string
	Taxable        bool
	TaxCode        string
	// InventoryPolicy is "deny" or "continue".
	InventoryPolicy    string
	FulfillmentService string
	ImageURL           string
	UnitPrice          *UnitPriceMeasurement

	InventoryItem InventoryItem
}

// InventoryItem holds the variant's inventory-side attributes.
type InventoryItem struct {
	Tracked          bool
	RequiresShipping bool
	// UnitCost is a decimal string; empty when unset.
	UnitCost             string
	Weight               *Weight
	HarmonizedSystemCode string
	CountryCodeOfOrigin  string
	Packed               *PackedDimensions
}

// WeightUnit is Shopify's WeightUnit enum.
type WeightUnit string

const (
	Grams     WeightUnit = "GRAMS"
	Kilograms WeightUnit = "KILOGRAMS"
	Ounces    WeightUnit = "OUNCES"
	Pounds    WeightUnit = "POUNDS"
)

// Weight is a variant weight in the unit the merchant chose for display.
type Weight struct {
	Value float64
	Unit  WeightUnit
}

// PackedDimensions are all set or not at all (Shopify rejects partial sets).
type PackedDimensions struct {
	Length, Width, Height string
	// Unit is "cm" or "in".
	Unit string
}

// UnitPriceMeasurement maps the four "Unit Price ..." CSV columns.
type UnitPriceMeasurement struct {
	TotalMeasure     string
	TotalMeasureUnit string
	BaseMeasure      string
	BaseMeasureUnit  string
}

// Image is a product image by URL (files are not backed up — ADR-0015).
type Image struct {
	URL     string
	AltText string
}

// Metafield is one product metafield value.
type Metafield struct {
	Type string
	// Value is the raw API value (JSON text for list and reference types).
	Value string
	// ReferenceHandles are the handles of referenced metaobjects/products,
	// in order, for reference types. The CSV uses handles, not GIDs.
	ReferenceHandles []string
}

// MetafieldDefinition is a product metafield definition; each becomes one
// product CSV column.
type MetafieldDefinition struct {
	Name      string
	Namespace string
	Key       string
	Type      string
}

// InventoryLevel is one variant's stock at one location.
type InventoryLevel struct {
	ProductHandle string
	ProductTitle  string
	// OptionNames and OptionValues are in option order.
	OptionNames  []string
	OptionValues []string
	SKU          string
	HSCode       string
	COO          string
	Location     string
	// Stocked is false when the variant isn't stocked at this location.
	// Shopify's export still writes a row for it ("not stocked"), and so
	// does the backup: one row per variant per location, every location.
	Stocked bool
	// Quantities by Shopify quantity name: "available", "on_hand",
	// "committed", "incoming", "reserved", "damaged", "safety_stock",
	// "quality_control".
	Quantities map[string]int
}

// Package snapshot defines the on-S3 contract of a daily backup: where each
// file goes and what the manifest records. Restores and the RDS loader read
// this contract, so changing it is a breaking change - bump ManifestVersion.
package snapshot

import (
	"fmt"
	"regexp"
	"time"
)

// ManifestVersion is the version of the layout and manifest format below.
const ManifestVersion = 1

// File is one artifact in a snapshot.
type File string

const (
	// ProductsCSV is the Shopify product import format (re-importable).
	ProductsCSV File = "products.csv"
	// InventoryCSV is the Shopify inventory import format, per location
	// (re-importable). Product CSVs carry no quantities.
	InventoryCSV File = "inventory.csv"
	// ProductsJSONL is the full-fidelity export, the source of truth: it
	// keeps what the CSV can't (collections, variant metafields, media,
	// translations).
	ProductsJSONL  File = "products.jsonl"
	CustomersJSONL File = "customers.jsonl"
	OrdersJSONL    File = "orders.jsonl"
	// Manifest is written last; a snapshot without one is incomplete.
	Manifest File = "manifest.json"
)

// DataFiles are written before the manifest, in this order.
var DataFiles = []File{ProductsJSONL, ProductsCSV, InventoryCSV, CustomersJSONL, OrdersJSONL}

// tenantPattern matches tenant IDs that are safe as an S3 key segment.
var tenantPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// Key returns the S3 key of a file in the snapshot taken for tenant on day
// (UTC date): "<tenant>/<YYYY-MM-DD>/<file>". Dated prefixes, not S3 object
// versions, make any day browsable and restorable on its own.
func Key(tenant string, day time.Time, f File) (string, error) {
	if !tenantPattern.MatchString(tenant) {
		return "", fmt.Errorf("snapshot: invalid tenant id %q", tenant)
	}
	return fmt.Sprintf("%s/%s/%s", tenant, day.UTC().Format(time.DateOnly), f), nil
}

// FileEntry describes one written file.
type FileEntry struct {
	Name   File   `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	// Records is the row/line count (CSV rows exclude the header).
	Records int64 `json:"records"`
}

// ManifestDoc is manifest.json. Its presence marks a snapshot complete.
type ManifestDoc struct {
	Version    int       `json:"version"`
	Tenant     string    `json:"tenant"`
	Shop       string    `json:"shop"`
	APIVersion string    `json:"shopify_api_version"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	// ProductCSVColumns is the exact header written to products.csv. It
	// varies with the store's metafield definitions, so it is recorded
	// per snapshot.
	ProductCSVColumns []string    `json:"product_csv_columns"`
	Files             []FileEntry `json:"files"`
}

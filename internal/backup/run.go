// Package backup runs one snapshot: fetch the catalog from Shopify, build
// every file in memory, write the data files, and write the manifest last.
package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hegarty/shop_backup/internal/csvexport"
	"github.com/hegarty/shop_backup/internal/shopify"
	"github.com/hegarty/shop_backup/internal/snapshot"
)

// Store writes one object. Implementations: S3 (production), a local
// directory (verification runs), memory (tests).
type Store interface {
	Put(ctx context.Context, key string, body []byte, contentType string) error
}

// Fetcher reads the catalog; *shopify.Client implements it.
type Fetcher interface {
	Fetch(ctx context.Context) (*shopify.Export, error)
}

// Config identifies the store being backed up.
type Config struct {
	Tenant string // e.g. "devmoto"; the S3 key prefix
	Shop   string // e.g. "devmoto.myshopify.com"
	// Now is swappable for tests; defaults to time.Now.
	Now func() time.Time
}

// ErrEmptyCatalog is returned when Shopify returns no products. A
// "complete" empty snapshot is far more likely a wrong token or store than a
// real empty catalog, and would look like a valid restore point.
var ErrEmptyCatalog = errors.New("backup: Shopify returned no products; refusing to write an empty snapshot")

type file struct {
	name        snapshot.File
	contentType string
	body        []byte
	records     int64
}

// Run takes one snapshot and returns its manifest. Nothing is written unless
// the fetch and every file build succeed; the manifest is written only after
// every data file, so a snapshot without one is incomplete by definition.
func Run(ctx context.Context, cfg Config, f Fetcher, st Store) (*snapshot.ManifestDoc, error) {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	started := now().UTC()

	ex, err := f.Fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("backup: fetching catalog: %w", err)
	}
	if len(ex.Products) == 0 {
		return nil, ErrEmptyCatalog
	}

	files, columns, err := build(ex)
	if err != nil {
		return nil, err
	}

	m := &snapshot.ManifestDoc{
		Version:           snapshot.ManifestVersion,
		Tenant:            cfg.Tenant,
		Shop:              cfg.Shop,
		APIVersion:        shopify.APIVersion,
		StartedAt:         started,
		ProductCSVColumns: columns,
	}
	for _, fl := range files {
		key, err := snapshot.Key(cfg.Tenant, started, fl.name)
		if err != nil {
			return nil, err
		}
		if err := st.Put(ctx, key, fl.body, fl.contentType); err != nil {
			return nil, fmt.Errorf("backup: writing %s: %w", key, err)
		}
		sum := sha256.Sum256(fl.body)
		m.Files = append(m.Files, snapshot.FileEntry{
			Name: fl.name, Bytes: int64(len(fl.body)), SHA256: hex.EncodeToString(sum[:]), Records: fl.records,
		})
	}

	m.FinishedAt = now().UTC()
	body, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	key, err := snapshot.Key(cfg.Tenant, started, snapshot.Manifest)
	if err != nil {
		return nil, err
	}
	if err := st.Put(ctx, key, append(body, '\n'), "application/json"); err != nil {
		return nil, fmt.Errorf("backup: writing manifest %s: %w", key, err)
	}
	return m, nil
}

// build renders every data file, in snapshot.DataFiles order.
func build(ex *shopify.Export) ([]file, []string, error) {
	var jsonl bytes.Buffer
	for _, line := range ex.RawProducts {
		jsonl.Write(line)
		jsonl.WriteByte('\n')
	}

	var products bytes.Buffer
	columns, productRows, err := csvexport.WriteProducts(&products, ex.Definitions, ex.Products)
	if err != nil {
		return nil, nil, fmt.Errorf("backup: building products.csv: %w", err)
	}

	var inventory bytes.Buffer
	inventoryRows, err := csvexport.WriteInventory(&inventory, ex.Levels)
	if err != nil {
		return nil, nil, fmt.Errorf("backup: building inventory.csv: %w", err)
	}

	byName := map[snapshot.File]file{
		snapshot.ProductsJSONL: {snapshot.ProductsJSONL, "application/x-ndjson", jsonl.Bytes(), int64(len(ex.RawProducts))},
		snapshot.ProductsCSV:   {snapshot.ProductsCSV, "text/csv; charset=utf-8", products.Bytes(), productRows},
		snapshot.InventoryCSV:  {snapshot.InventoryCSV, "text/csv; charset=utf-8", inventory.Bytes(), inventoryRows},
	}
	out := make([]file, 0, len(snapshot.DataFiles))
	for _, n := range snapshot.DataFiles {
		fl, ok := byName[n]
		if !ok {
			return nil, nil, fmt.Errorf("backup: no builder for %s", n)
		}
		out = append(out, fl)
	}
	return out, columns, nil
}

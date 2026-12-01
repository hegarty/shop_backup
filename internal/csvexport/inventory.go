package csvexport

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"github.com/hegarty/shop_backup/internal/catalog"
)

// InventoryColumns is the inventory CSV header, matching this store's own
// inventory export (checked 2026-12-01; Shopify's help page wrongly shows
// "Option 1 Name" with a space).
//
// Deliberately omitted, compared with Shopify's export: "Bin name" and the
// four "Variant Packed ..." columns. On import, a blank value in those clears
// the stored data, and the backup doesn't capture them; leaving the columns
// out leaves them unchanged. Verify with a test import before relying on a
// restore.
//
// Shopify's export also writes a row for every location, with "not stocked"
// where the variant isn't stocked. The backup writes only the levels it is
// given: the Shopify client passes only locations this store manages, never
// Shopify Collective partner locations.
var InventoryColumns = []string{
	"Handle", "Title",
	"Option1 Name", "Option1 Value", "Option2 Name", "Option2 Value", "Option3 Name", "Option3 Value",
	"SKU", "HS Code", "COO", "Location",
	"Incoming (not editable)", "Unavailable (not editable)", "Committed (not editable)",
	"Available (not editable)", "On hand (current)", "On hand (new)",
}

// unavailableStates sum to Shopify's "Unavailable" inventory state.
var unavailableStates = []string{"damaged", "quality_control", "reserved", "safety_stock"}

// WriteInventory writes one row per variant per location and returns the row
// count.
//
// Restore semantics: "On hand (new)" carries the snapshot's on-hand quantity,
// which is what an import sets. "On hand (current)" is left blank on purpose:
// Shopify uses it to reject rows whose live stock changed since export, and
// during a restore live stock always differs from the snapshot. The
// "(not editable)" columns record the snapshot's states for reference; an
// import ignores them.
func WriteInventory(w io.Writer, levels []catalog.InventoryLevel) (int64, error) {
	cw := csv.NewWriter(w)
	if err := cw.Write(InventoryColumns); err != nil {
		return 0, err
	}
	var rows int64
	for _, l := range levels {
		if l.ProductHandle == "" || l.Location == "" {
			return rows, fmt.Errorf("csvexport: inventory level for SKU %q needs a handle and a location", l.SKU)
		}
		if len(l.OptionNames) > maxOptions || len(l.OptionValues) > maxOptions {
			return rows, fmt.Errorf("csvexport: inventory level for %q has more than %d options", l.ProductHandle, maxOptions)
		}
		row := make([]string, 0, len(InventoryColumns))
		row = append(row, l.ProductHandle, l.ProductTitle)
		for i := 0; i < maxOptions; i++ {
			row = append(row, at(l.OptionNames, i), at(l.OptionValues, i))
		}
		unavailable := 0
		for _, s := range unavailableStates {
			unavailable += l.Quantities[s]
		}
		row = append(row,
			l.SKU, l.HSCode, l.COO, l.Location,
			strconv.Itoa(l.Quantities["incoming"]),
			strconv.Itoa(unavailable),
			strconv.Itoa(l.Quantities["committed"]),
			strconv.Itoa(l.Quantities["available"]),
			"", // On hand (current): blank on purpose, see above
			strconv.Itoa(l.Quantities["on_hand"]),
		)
		if err := cw.Write(row); err != nil {
			return rows, err
		}
		rows++
	}
	cw.Flush()
	return rows, cw.Error()
}

func at(s []string, i int) string {
	if i < len(s) {
		return s[i]
	}
	return ""
}

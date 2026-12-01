package csvexport

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/hegarty/shop_backup/internal/catalog"
)

func TestWriteInventory(t *testing.T) {
	levels := []catalog.InventoryLevel{
		{
			ProductHandle: "example-ignition-cover", ProductTitle: "Example Ignition Cover",
			OptionNames: []string{"Color"}, OptionValues: []string{"Black"},
			SKU: "EX-IGN-BK", HSCode: "8714.10", COO: "US", Location: "Main Warehouse",
			Quantities: map[string]int{
				"available": 7, "on_hand": 10, "committed": 2, "incoming": 5,
				"reserved": 1, "damaged": 0, "safety_stock": 0, "quality_control": 0,
			},
		},
		{
			ProductHandle: "example-ignition-cover", ProductTitle: "Example Ignition Cover",
			OptionNames: []string{"Color"}, OptionValues: []string{"Black"},
			SKU: "EX-IGN-BK", Location: "Pop-up Shop",
			Quantities: map[string]int{"available": 0, "on_hand": 0},
		},
	}
	var buf bytes.Buffer
	n, err := WriteInventory(&buf, levels)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
	recs, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(recs[0], "|") != strings.Join(InventoryColumns, "|") {
		t.Fatalf("header = %v", recs[0])
	}
	col := func(name string) int { return indexOf(InventoryColumns, name) }

	r := recs[1]
	checks := map[string]string{
		"Handle": "example-ignition-cover", "Option1 Name": "Color", "Option1 Value": "Black",
		"Option2 Name": "", "SKU": "EX-IGN-BK", "HS Code": "8714.10", "COO": "US",
		"Location": "Main Warehouse", "Incoming (not editable)": "5", "Unavailable (not editable)": "1",
		"Committed (not editable)": "2", "Available (not editable)": "7",
		"On hand (current)": "", "On hand (new)": "10",
	}
	for c, want := range checks {
		if got := r[col(c)]; got != want {
			t.Errorf("%q = %q, want %q", c, got, want)
		}
	}
	if got := recs[2][col("Location")]; got != "Pop-up Shop" {
		t.Errorf("second row location = %q", got)
	}
	if got := recs[2][col("On hand (new)")]; got != "0" {
		t.Errorf("second row on hand (new) = %q, want 0", got)
	}
}

func TestWriteInventoryRejectsBadInput(t *testing.T) {
	for _, l := range []catalog.InventoryLevel{
		{Location: "x"},
		{ProductHandle: "x"},
		{ProductHandle: "x", Location: "y", OptionNames: make([]string, 4)},
	} {
		if _, err := WriteInventory(&bytes.Buffer{}, []catalog.InventoryLevel{l}); err == nil {
			t.Errorf("expected error for %+v", l)
		}
	}
}

func TestInventoryOmitsColumnsThatWouldClearData(t *testing.T) {
	for _, c := range []string{"Bin name", "Variant Packed Length", "Variant Packed Width",
		"Variant Packed Height", "Variant Packed Dimension Unit"} {
		if indexOf(InventoryColumns, c) >= 0 {
			t.Errorf("column %q must be omitted: a blank value clears stored data on import", c)
		}
	}
}

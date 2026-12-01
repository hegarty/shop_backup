package snapshot

import (
	"testing"
	"time"
)

func TestKey(t *testing.T) {
	// 2026-11-30 23:30 in New York is already 2026-12-01 in UTC: the
	// snapshot day is always the UTC date.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	late := time.Date(2026, 11, 30, 23, 30, 0, 0, ny)

	tests := []struct {
		name    string
		tenant  string
		day     time.Time
		file    File
		want    string
		wantErr bool
	}{
		{"products csv", "devmoto", time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC), ProductsCSV, "devmoto/2026-11-30/products.csv", false},
		{"manifest", "devmoto", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Manifest, "devmoto/2026-01-02/manifest.json", false},
		{"utc date, not local", "devmoto", late, InventoryCSV, "devmoto/2026-12-01/inventory.csv", false},
		{"empty tenant", "", time.Now(), ProductsCSV, "", true},
		{"path traversal", "../other", time.Now(), ProductsCSV, "", true},
		{"slash", "a/b", time.Now(), ProductsCSV, "", true},
		{"uppercase", "DevMoto", time.Now(), ProductsCSV, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Key(tt.tenant, tt.day, tt.file)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("Key() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestManifestWrittenLast(t *testing.T) {
	for _, f := range DataFiles {
		if f == Manifest {
			t.Fatal("manifest must not be a data file: its presence marks a snapshot complete")
		}
	}
}

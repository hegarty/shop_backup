package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/hegarty/shop_backup/internal/catalog"
	"github.com/hegarty/shop_backup/internal/shopify"
	"github.com/hegarty/shop_backup/internal/snapshot"
)

type fakeFetcher struct {
	ex  *shopify.Export
	err error
}

func (f fakeFetcher) Fetch(context.Context) (*shopify.Export, error) { return f.ex, f.err }

type put struct {
	key, contentType string
	body             []byte
}

type memStore struct {
	puts   []put
	failOn string // fail the Put whose key ends with this
}

func (m *memStore) Put(_ context.Context, key string, body []byte, ct string) error {
	if m.failOn != "" && strings.HasSuffix(key, m.failOn) {
		return errors.New("disk full")
	}
	m.puts = append(m.puts, put{key, ct, append([]byte(nil), body...)})
	return nil
}

func sampleExport() *shopify.Export {
	p := catalog.Product{
		Handle: "example-bolt", Title: "Example Bolt", Status: "active", Published: true,
		Options: []catalog.Option{{Name: "Title"}},
		Variants: []catalog.Variant{{OptionValues: []string{"Default Title"}, SKU: "EX-BOLT", Price: "1.00",
			InventoryPolicy: "deny", FulfillmentService: "manual"}},
	}
	return &shopify.Export{
		Products: []catalog.Product{p},
		Levels: []catalog.InventoryLevel{
			{ProductHandle: "example-bolt", ProductTitle: "Example Bolt", SKU: "EX-BOLT", Location: "Main",
				Stocked: true, Quantities: map[string]int{"on_hand": 4, "available": 4}},
			{ProductHandle: "example-bolt", ProductTitle: "Example Bolt", SKU: "EX-BOLT", Location: "Partner via Shopify Collective"},
		},
		RawProducts: []json.RawMessage{json.RawMessage(`{"product":{"handle":"example-bolt"},"variants":[]}`)},
	}
}

var fixedNow = func() time.Time { return time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC) }

func TestRunWritesDataFilesThenManifest(t *testing.T) {
	st := &memStore{}
	m, err := Run(context.Background(), Config{Tenant: "devmoto", Shop: "example.myshopify.com", Now: fixedNow},
		fakeFetcher{ex: sampleExport()}, st)
	if err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{
		"devmoto/2026-12-02/products.jsonl",
		"devmoto/2026-12-02/products.csv",
		"devmoto/2026-12-02/inventory.csv",
		"devmoto/2026-12-02/manifest.json",
	}
	if len(st.puts) != len(wantKeys) {
		t.Fatalf("puts = %d, want %d", len(st.puts), len(wantKeys))
	}
	for i, k := range wantKeys {
		if st.puts[i].key != k {
			t.Fatalf("put %d = %q, want %q (manifest must be last)", i, st.puts[i].key, k)
		}
	}

	// The manifest describes exactly what was written.
	var doc snapshot.ManifestDoc
	if err := json.Unmarshal(st.puts[3].body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != snapshot.ManifestVersion || doc.Tenant != "devmoto" || doc.APIVersion != shopify.APIVersion {
		t.Errorf("manifest header = %+v", doc)
	}
	if len(doc.ProductCSVColumns) == 0 || doc.ProductCSVColumns[0] != "Handle" {
		t.Errorf("columns = %v", doc.ProductCSVColumns)
	}
	wantRecords := map[snapshot.File]int64{snapshot.ProductsJSONL: 1, snapshot.ProductsCSV: 1, snapshot.InventoryCSV: 2}
	for i, f := range doc.Files {
		sum := sha256.Sum256(st.puts[i].body)
		if f.SHA256 != hex.EncodeToString(sum[:]) || f.Bytes != int64(len(st.puts[i].body)) {
			t.Errorf("%s: checksum/size don't match what was written", f.Name)
		}
		if f.Records != wantRecords[f.Name] {
			t.Errorf("%s: records = %d, want %d", f.Name, f.Records, wantRecords[f.Name])
		}
	}
	if m.FinishedAt.Before(m.StartedAt) {
		t.Error("finished before started")
	}
	if !strings.Contains(string(st.puts[2].body), "not stocked") {
		t.Error("inventory.csv should include the not-stocked row")
	}
	if st.puts[1].contentType != "text/csv; charset=utf-8" {
		t.Errorf("content type = %q", st.puts[1].contentType)
	}
}

func TestRunWritesNothingOnFailureBeforeWrites(t *testing.T) {
	badCSV := sampleExport()
	badCSV.Products[0].Handle = ""
	tests := []struct {
		name string
		f    fakeFetcher
		want string
	}{
		{"fetch fails", fakeFetcher{err: errors.New("HTTP 401")}, "HTTP 401"},
		{"empty catalog", fakeFetcher{ex: &shopify.Export{}}, "no products"},
		{"csv build fails", fakeFetcher{ex: badCSV}, "products.csv"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &memStore{}
			_, err := Run(context.Background(), Config{Tenant: "devmoto", Now: fixedNow}, tt.f, st)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if len(st.puts) != 0 {
				t.Fatalf("wrote %d files; nothing may be written when the run can't complete", len(st.puts))
			}
		})
	}
}

func TestRunNoManifestIfAnyDataFileFails(t *testing.T) {
	st := &memStore{failOn: "inventory.csv"}
	_, err := Run(context.Background(), Config{Tenant: "devmoto", Now: fixedNow}, fakeFetcher{ex: sampleExport()}, st)
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, p := range st.puts {
		if strings.HasSuffix(p.key, "manifest.json") {
			t.Fatal("manifest written although a data file failed: the snapshot would look complete")
		}
	}
}

type fakeS3 struct{ in *s3.PutObjectInput }

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.in = in
	return &s3.PutObjectOutput{}, nil
}

func TestS3StoreSetsChecksumAndType(t *testing.T) {
	f := &fakeS3{}
	if err := (S3Store{Client: f, Bucket: "b"}).Put(context.Background(), "t/2026-12-02/products.csv", []byte("x"), "text/csv"); err != nil {
		t.Fatal(err)
	}
	if *f.in.Bucket != "b" || *f.in.Key != "t/2026-12-02/products.csv" || *f.in.ContentType != "text/csv" ||
		f.in.ChecksumAlgorithm != types.ChecksumAlgorithmSha256 || *f.in.ContentLength != 1 {
		t.Fatalf("PutObjectInput = %+v", f.in)
	}
	if f.in.ServerSideEncryption != "" || f.in.ObjectLockMode != "" {
		t.Error("the store must not override bucket encryption or Object Lock settings")
	}
}

func TestDirStore(t *testing.T) {
	root := t.TempDir()
	d := DirStore{Root: root}
	if err := d.Put(context.Background(), "devmoto/2026-12-02/products.csv", []byte("a,b\n"), "text/csv"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "devmoto", "2026-12-02", "products.csv")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", info.Mode().Perm())
	}
	for _, bad := range []string{"", "../escape.csv", "/abs.csv", "a/../../b.csv"} {
		if err := d.Put(context.Background(), bad, nil, ""); err == nil {
			t.Errorf("DirStore accepted unsafe key %q", bad)
		}
	}
}

type fakeSecrets struct {
	value *string
	err   error
}

func (f fakeSecrets) GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return &secretsmanager.GetSecretValueOutput{SecretString: f.value}, f.err
}

func TestShopifyCredentials(t *testing.T) {
	str := func(s string) *string { return &s }
	c, err := ShopifyCredentials(context.Background(),
		fakeSecrets{value: str(`{"client_id":"cid","client_secret":"shpss_secret_value"}`)}, "id")
	if err != nil || c.ClientID != "cid" || c.ClientSecret != "shpss_secret_value" {
		t.Fatalf("creds = %+v, err = %v", c, err)
	}
	tests := []struct {
		name string
		f    fakeSecrets
		want string
	}{
		{"unpopulated", fakeSecrets{}, "no string value"},
		{"not json", fakeSecrets{value: str("shpss_secret_not_json")}, "not valid JSON"},
		{"missing secret", fakeSecrets{value: str(`{"client_id":"cid"}`)}, "client_secret"},
		{"old token format", fakeSecrets{value: str(`{"admin_api_token":"shpat_secret_old"}`)}, "client_id"},
		{"api error", fakeSecrets{err: errors.New("AccessDenied")}, "AccessDenied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ShopifyCredentials(context.Background(), tt.f, "id")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "_secret") && strings.Contains(err.Error(), "shp") {
				t.Fatal("error leaks the secret value")
			}
		})
	}
}

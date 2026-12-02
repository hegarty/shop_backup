# shop_backup

Daily backup of a Shopify store's **products and inventory**, in the CSV formats Shopify
can re-import. Part of the `commerce-intel` platform — see
[`shop_docs`](https://github.com/hegarty/shop_docs) for the architecture and
[ADR-0015](https://github.com/hegarty/shop_docs/blob/main/docs/adr/0015-daily-shopify-backups.md)
for why it's built this way.

This is a **backup**, not live tracking: it answers "what did the catalog look like on day
X, and can I put it back?" Current stock, orders and customers are ingested in real time
by `shop_ingestor` ([ADR-0016](https://github.com/hegarty/shop_docs/blob/main/docs/adr/0016-real-time-catalog-inventory-and-customer-ingestion.md)).
This service never reads or writes the platform's database or event bus.

**Status: in progress.** The snapshot layout and both CSV writers are built and tested;
the Shopify client, Lambda handler and AWS resources are not (build order below).

## How it runs

```
EventBridge Scheduler (daily, store time zone) ──► Lambda (Go, arm64, outside any VPC)
    client ID/secret from Secrets Manager → 24-hour token (client credentials grant)
    paginated GraphQL Admin API: metafield definitions, products + variants, inventory levels
    ──► s3://<backup-bucket>/<tenant>/<YYYY-MM-DD>/   (manifest written last)
```

No cluster, no VPC, no NAT: backups continue while `eks-prod` is torn down. At this
catalog size a run takes seconds; the exporter sits behind an interface so the Bulk
Operations API can replace paginated queries if the catalog grows into the thousands.

## What a snapshot contains

| File | Purpose |
|---|---|
| `products.jsonl` | Full-fidelity export — the source of truth (keeps what the CSV can't: collections, variant metafields, non-image media) |
| `products.csv` | Shopify product import format — re-importable |
| `inventory.csv` | Shopify inventory import format, one row per variant per location — re-importable |
| `manifest.json` | Written last: counts, SHA-256s, API version, the exact CSV header. No manifest = incomplete snapshot |

### `products.csv`
- **Headers match this store's own Shopify export** (`Handle`, `Body (HTML)`,
  `Variant SKU`, …), verified column for column against a real export. Shopify's current
  help page shows renamed headers (`URL handle`, `Description`, …); the store's own
  export is what Shopify produced and imports.
- One column per product metafield definition, named
  `<Name> (product.metafields.<namespace>.<key>)`, sorted by namespace then key and placed
  after `SEO Description`. The header is recorded per snapshot in the manifest.
- Row layout as Shopify exports it: row *i* carries variant *i* and image *i*; product
  fields only on the first row; extra images on image-only rows.
- Reference metafields are written as handles, list metafields joined with `; `.
- Product image files are not copied; `Image Src` keeps Shopify CDN URLs.

### `inventory.csv`
- Columns match this store's own inventory export, in order (checked 2026-12-01; the
  help page wrongly shows `Option 1 Name` with a space).
- **The CSVs mirror the store**: every product Shopify holds, including Shopify
  Collective products (typically `sku_…` SKUs), and every variant at every location,
  Collective locations included, with `not stocked` where Shopify's export writes it.
  Checked by rebuilding a real 1,000-row inventory export through the writer: identical
  apart from the two `On hand` columns below.
- Not-stocked rows have a blank `On hand (new)`, so an import changes nothing there.
- `On hand (new)` holds the snapshot's on-hand quantity (what an import sets).
  `On hand (current)` is left blank on purpose: Shopify uses it to reject rows whose live
  stock changed since export, which is always true during a restore.
- `Bin name` and the `Variant Packed …` columns are left out: a blank value would clear
  stored data on import, and the backup doesn't capture them.

### Restoring
Import `products.csv` (with "Overwrite products with matching handles"), then
`inventory.csv`, from the chosen day's snapshot. A runbook will be tested once against a
development store.

## Build order

1. `internal/snapshot` — S3 layout + manifest contract ✅
2. `internal/csvexport` — product and inventory CSV writers ✅
3. `internal/shopify` — paginated GraphQL client mapping into `internal/catalog`; fields
   checked against Shopify's API reference (2026-10), tested against `httptest` ✅ —
   **not yet run against the real store** (needs the backup token)
4. Lambda handler (`cmd/backup`, `internal/backup`): fetch → build every file in memory →
   write the data files → manifest last. Nothing is written if the fetch or any file
   build fails; no manifest if any data file fails; an empty catalog is refused ✅
5. AWS (in `eks-prod`, retained): bucket (versioning, Object Lock), Lambda, IAM,
   EventBridge Scheduler, CloudWatch alarm
6. Check both CSVs against a same-day Shopify export, then a test restore

## Development

```bash
make ci        # fmt-check, vet, build, test
make lint      # golangci-lint
make package   # bin/backup.zip — Lambda artifact (provided.al2023, arm64)
```

### Verification run against the real store (local, no S3)

Outside Lambda, `backup` writes the snapshot to a local directory. It reads the app's
client credentials from Secrets Manager with your AWS credentials and exchanges them for a
24-hour token, exactly as the Lambda does:

```bash
export BACKUP_TENANT=devmoto SHOPIFY_SHOP=<store>.myshopify.com \
       SHOPIFY_CREDENTIALS_SECRET_ID=commerce-intel/shopify/devmoto-backup AWS_PROFILE=tsh-eks-prod
go run ./cmd/backup -out /tmp/backup-check   # outside this repo: the output is real store data
```

Never commit a real store export — this repo is public. `.gitignore` blocks `*.csv` and
`*.jsonl` outside `testdata/`, and fixtures must be synthetic.

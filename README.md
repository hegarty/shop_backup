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

**Status: live since 2026-12-03** (eks-prod#28): Lambda `shop-backup-devmoto`, daily at 03:00 America/New_York; one run a day with no errors and a snapshot every day (checked 2026-12-30); alarms `shop-backup-devmoto-errors` and `-no-snapshot`.
A full run against the live store (2026-12-02: 211 products, 661 product CSV rows, 11,680
inventory rows, ~90 s) produced CSVs identical to Shopify's own exports — see
[Verification](#verification-against-the-real-store) below.

## How it runs

```
EventBridge Scheduler (daily, store time zone) ──► Lambda (Go, arm64, outside any VPC)
    client ID/secret from Secrets Manager → 24-hour token (client credentials grant)
    paginated GraphQL Admin API 2026-10: metafield definitions, locations, products +
    variants, inventory levels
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
   checked against Shopify's API reference (2026-10), tested against `httptest` and run
   against the real store ✅
4. Lambda handler (`cmd/backup`, `internal/backup`): fetch → build every file in memory →
   write the data files → manifest last. Nothing is written if the fetch or any file
   build fails; no manifest if any data file fails; an empty catalog is refused ✅
5. Check both CSVs against the store's own Shopify exports ✅ (2026-12-02)
6. AWS (in `eks-prod`, retained across `eks-lifecycle down`): bucket (versioning, Object
   Lock), Lambda, IAM, EventBridge Scheduler, CloudWatch alarms — applied (eks-prod#28)
7. Test restore into a development store, then the restore runbook

## Shopify app and access

The backup authenticates as a **Dev Dashboard app** (`DevMoto-BackUps`) installed on the
store, using the **client credentials grant**: each run exchanges the app's client ID and
secret (Secrets Manager `commerce-intel/shopify/devmoto-backup`, JSON
`{"client_id": "...", "client_secret": "..."}`) for an Admin API token that lasts 24 hours.
There is no long-lived token to store or rotate. The app and the store must be in the same
Dev Dashboard organization.

The app needs four read-only scopes, and a run fails before fetching anything if any is
missing:

| Scope | Why |
|---|---|
| `read_products` | products, variants, media, metafields and their definitions |
| `read_inventory` | inventory items and per-location quantities |
| `read_locations` | location names, including Shopify Collective locations |
| `read_metaobjects` | taxonomy metafields (color, material, …) reference metaobjects; without it they come back empty |

**Changing scopes:** releasing an app version with a new scope does not grant it — the
store's installation keeps its old scopes. Uninstall the app in the store admin and
install it again from the Dev Dashboard (**Test app**) to approve the new set. The run's
error lists the scopes the store actually granted.

## Verification against the real store

On 2026-12-02 a local run was compared with the store's own exports (Products → Export,
and Products → Inventory → Export):

- **`products.csv`**: same 66-column header in the same order; for every product in the
  export, the same rows and all 3,432 cells identical.
- **`inventory.csv`**: same columns (minus the deliberate omissions above), the same 20
  locations in the same order, every exported row found by SKU and location; 8 of 18,000
  cells differed, all one unit of stock on four SKUs that sold between the export and the
  run.

Three differences found on the first run were fixed before this one: empty metaobject
values (the missing `read_metaobjects` scope), an extra column for a `rating` metafield
(Shopify's export leaves rating metafields out), and `0` instead of a blank unit price.

## Development

```bash
make ci        # fmt-check, vet, build, test
make lint      # golangci-lint
make package   # bin/backup.zip — Lambda artifact (provided.al2023, arm64)
make publish ARTIFACT_BUCKET=<bucket>   # upload it as shop_backup/<git sha>/backup.zip
```

`make publish` refuses a dirty tree and never overwrites an existing key, so every
artifact is immutable and named by the commit it was built from. Deploying is a reviewed
change in `eks-prod`: point the function's `artifact_key` at the new key.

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

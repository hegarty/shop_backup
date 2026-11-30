# shop_backup

Daily backup of a Shopify store's **products, inventory, customers and orders**, in formats
that can be re-imported into Shopify where Shopify supports it. Part of the
`commerce-intel` platform — see [`shop_docs`](https://github.com/hegarty/shop_docs) for
the architecture and [ADR-0015](https://github.com/hegarty/shop_docs/blob/main/docs/adr/0015-daily-shopify-backups.md)
for why it's built this way.

**Status: scaffold.** The S3 layout/manifest contract (`internal/snapshot`) is defined and
tested; the Shopify export, CSV writers and AWS wiring are not built yet (build order
below).

## What a snapshot contains

```
s3://<backup-bucket>/<tenant>/<YYYY-MM-DD>/      (UTC date of the run)
  products.jsonl   full-fidelity product export (Bulk Operations API) — the source of truth
  products.csv     Shopify product import format — re-importable
  inventory.csv    Shopify inventory import format, per location — re-importable
  customers.jsonl  full customer export
  orders.jsonl     full order export
  manifest.json    written LAST: counts, SHA-256s, API version, the exact CSV header
```

- **Why both JSONL and CSV:** Shopify's product CSV is what you'd re-import, but it can't
  hold everything (collections, variant metafields, non-image media, translations). The
  JSONL keeps all of it, so a better CSV can always be regenerated from an old snapshot.
- **The product CSV header is not fixed.** Besides Shopify's standard columns, it has one
  column per product metafield definition (e.g.
  `Color (product.metafields.shopify.color-pattern)`), so the writer builds the header from
  the store's definitions at backup time and records it in the manifest.
- **Inventory needs its own file:** the product CSV carries no quantities. Restore order is
  products first, then inventory.
- **Images are not copied.** `Image Src` keeps Shopify CDN URLs, so restoring a deleted
  product relies on those URLs still resolving. That was a deliberate choice.
- **A snapshot without `manifest.json` is incomplete** and must not be restored from or
  loaded.

## Where the data lives

| Data | S3 (this service) | RDS (loaded from S3 by the platform) |
|---|---|---|
| Products, variants, inventory | Every daily snapshot, kept | **Latest only** — replaced on each load |
| Customers | Every daily snapshot | **Kept indefinitely**, upserted by Shopify ID, never deleted |
| Orders | Every daily snapshot | Kept indefinitely (the `orders` table `shop_ingestor` already maintains) |

RDS itself is protected by snapshots exported to S3 (see ADR-0015).

## How it runs

Outside EKS, on purpose: backups must keep happening while `eks-prod` and its NAT gateway
are torn down.

```
EventBridge Scheduler (daily) → Lambda: start Shopify bulk operations
Shopify bulk_operations/finish webhook → EventBridge (ADR-0014) → Lambda: download JSONL,
  write CSVs, write manifest → S3
```

It needs only Shopify's API (public internet) and S3, so no VPC and no NAT. The RDS load
happens inside the platform when the cluster is up, reading the newest complete snapshot.

## Build order

1. `internal/snapshot` — S3 layout + manifest contract ✅
2. Shopify bulk-operation client (start, poll/finish, download) — GraphQL Admin API,
   field names verified against Shopify's live schema, tested against `httptest`
3. `products.csv` writer — standard columns + metafield columns, one row per variant plus
   image rows; tested against synthetic fixtures shaped like a real export
4. `inventory.csv` writer — per location
5. Lambda handlers + manifest writing
6. AWS: S3 bucket (versioning + Object Lock), Lambda, Scheduler, IAM — in `eks-prod`'s
   `workloads/commerce-intel/`, retained across `down`
7. RDS loader (latest products/inventory; upsert customers)

## Development

```bash
make ci     # fmt-check, vet, build, test
make lint   # golangci-lint
```

Never commit a real store export — this repo is public. `.gitignore` blocks `*.csv` and
`*.jsonl` outside `testdata/`, and test fixtures there must be synthetic.

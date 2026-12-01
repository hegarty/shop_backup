# Security Policy

This repository backs up a real Shopify business's product catalog and inventory. It holds
no customer or order data (those are ingested elsewhere — shop_docs ADR-0016). Please
report suspected vulnerabilities privately.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting for this repository (Security tab -> "Report
a vulnerability"), or email me@terencehegarty.com if that isn't available. Include a
description, reproduction steps or a proof of concept, and the commit/version tested.

## Scope

Particularly interested in:

- Anything that could expose a backup (S3 object) to a party other than the platform's
  own roles
- Anything that would let one tenant's backup be written to, or read from, another
  tenant's prefix
- Injection via any Shopify-controlled field (titles, tags, metafields) into logs or
  downstream systems. CSV values are written unescaped on purpose, for faithful re-import
  into Shopify (see `internal/csvexport`)
- A partial or corrupted snapshot being treated as complete

## Secrets and data handling

- No Shopify token or AWS credential is ever committed here. The Shopify token is read
  from AWS Secrets Manager at runtime; AWS access comes from the function's IAM role.
- No real store export is ever committed (this repo is public): `.gitignore` blocks `*.csv`
  and `*.jsonl` outside `testdata/`, and fixtures there must be synthetic.

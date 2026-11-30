# Security Policy

This repository backs up a real Shopify business's data, including customer personal data
(names, emails, addresses) and orders. Please report suspected vulnerabilities privately.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting for this repository (Security tab -> "Report
a vulnerability"), or email me@terencehegarty.com if that isn't available. Include a
description, reproduction steps or a proof of concept, and the commit/version tested.

## Scope

Particularly interested in:

- Anything that could expose a backup (S3 object or RDS data) to a party other than the
  platform's own roles
- Anything that would let one tenant's backup be written to, or read from, another
  tenant's prefix
- Injection via any Shopify-controlled field (titles, tags, metafields, customer fields)
  into CSV output (formula injection), logs, SQL, or downstream systems
- A partial or corrupted snapshot being treated as complete

## Secrets and data handling

- No Shopify token or AWS credential is ever committed here. The Shopify token is read
  from AWS Secrets Manager at runtime; AWS access comes from the function's IAM role.
- No real store export is ever committed (this repo is public): `.gitignore` blocks `*.csv`
  and `*.jsonl` outside `testdata/`, and fixtures there must be synthetic.
- Customer data is never logged.

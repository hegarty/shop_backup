# Contributing

See [shop_platform/CONTRIBUTING.md](https://github.com/hegarty/shop_platform/blob/main/CONTRIBUTING.md)
for the general workflow (PRs required, signed commits, required checks) — it applies
identically here.

## Local development

```bash
make ci     # fmt-check, vet, build, test
make lint   # golangci-lint run
```

## Testing conventions

- Writers (CSV, manifest) are pure functions over decoded export records, tested
  table-driven against synthetic fixtures in `testdata/`.
- The Shopify client is tested against an `httptest.Server`, never the real Shopify API.
- S3 access goes through a small interface, faked in tests — no real AWS in `make test`.
- Never add a real export as a fixture, even trimmed: this repo is public.

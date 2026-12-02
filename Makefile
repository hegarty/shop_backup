.PHONY: build test vet lint fmt fmt-check tidy ci package publish

# Lambda artifact for the provided.al2023 runtime on arm64 (Graviton):
# a static binary named "bootstrap", zipped.
package:
	mkdir -p bin
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -tags lambda.norpc -o bin/bootstrap ./cmd/backup
	cd bin && rm -f backup.zip && zip -q -X backup.zip bootstrap

# Upload the artifact as shop_backup/<commit>/backup.zip. Refuses a dirty tree
# (the key must name exactly what was built) and never overwrites an existing
# key (--if-none-match), so artifacts are immutable. Deploying is a separate,
# reviewed change: set artifact_key in eks-prod's shop_backup unit.
ARTIFACT_BUCKET ?=
publish:
	@if [ -z "$(ARTIFACT_BUCKET)" ]; then echo "Usage: make publish ARTIFACT_BUCKET=<bucket>"; exit 1; fi
	@if [ -n "$$(git status --porcelain)" ]; then echo "Working tree is dirty; commit first."; exit 1; fi
	$(MAKE) package
	@KEY="shop_backup/$$(git rev-parse --short=12 HEAD)/backup.zip"; \
	aws s3api put-object --bucket "$(ARTIFACT_BUCKET)" --key "$$KEY" --body bin/backup.zip \
		--if-none-match '*' --checksum-algorithm SHA256 >/dev/null && \
	echo "Published s3://$(ARTIFACT_BUCKET)/$$KEY"

build:
	go build ./...

test:
	go test ./... -race -count=1

vet:
	go vet ./...

lint:
	golangci-lint run ./...

fmt:
	gofmt -w .

fmt-check:
	@if [ -n "$$(gofmt -l .)" ]; then \
		echo "The following files are not gofmt'd:"; \
		gofmt -l .; \
		exit 1; \
	fi

tidy:
	go mod tidy

ci: fmt-check vet build test

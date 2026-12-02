.PHONY: build test vet lint fmt fmt-check tidy ci package

# Lambda artifact for the provided.al2023 runtime on arm64 (Graviton):
# a static binary named "bootstrap", zipped.
package:
	mkdir -p bin
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -tags lambda.norpc -o bin/bootstrap ./cmd/backup
	cd bin && rm -f backup.zip && zip -q -X backup.zip bootstrap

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

.PHONY: all build test lint generate download-spec fix-spec regenerate run tidy

SPEC_URL ?= https://api.theporndb.net/specs?openapi.json
ORIGINAL_SPEC := specs/porndb/porndb-specs.original.json
FIXED_SPEC := specs/porndb/porndb-specs.fixed.json

all: build

build:
	go build ./...

test:
	go test ./...

# Run golangci-lint (standard linters + nlreturn, cyclop, gocognit)
lint:
	go tool golangci-lint run ./...

tidy:
	go mod tidy

# Download the public upstream OpenAPI spec (no auth required).
download-spec:
	curl -fsSL '$(SPEC_URL)' -o $(ORIGINAL_SPEC)

# Download and repair the upstream spec into the gitignored fixed file.
fix-spec: download-spec
	go run ./scripts/fixporndbspec $(ORIGINAL_SPEC) $(FIXED_SPEC)

# Regenerate the ogen client from the repaired spec.
generate:
	go tool ogen -clean -package porndb -target internal/provider/porndb $(FIXED_SPEC)

# Download, repair, and regenerate the client in one step.
regenerate: fix-spec generate

run:
	go run ./cmd/server

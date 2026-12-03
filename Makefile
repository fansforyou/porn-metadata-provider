.PHONY: all build test lint generate download-spec fix-spec regenerate verify-generated run tidy

SPEC_URL ?= https://api.theporndb.net/specs?openapi.json
ORIGINAL_SPEC := specs/porndb/porndb-specs.original.json
FIXED_SPEC := specs/porndb/porndb-specs.fixed.json
SPEC_DIR := specs/porndb
GEN_DIR := internal/provider/porndb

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

# Download the public upstream OpenAPI spec (no auth required). Download to a
# temporary file first so a failed transfer never leaves a truncated spec.
download-spec:
	@mkdir -p $(SPEC_DIR)
	@tmp=$$(mktemp '$(SPEC_DIR)/.download.XXXXXX'); \
	trap 'rm -f "$$tmp"' EXIT HUP INT TERM; \
	curl -fsSL '$(SPEC_URL)' -o "$$tmp"; \
	mv "$$tmp" $(ORIGINAL_SPEC)

# Download and repair the upstream spec into the gitignored fixed file.
fix-spec: download-spec
	go run ./scripts/fixporndbspec $(ORIGINAL_SPEC) $(FIXED_SPEC)

# Regenerate the ogen client from the repaired spec.
generate:
	go tool ogen -clean -package porndb -target $(GEN_DIR) $(FIXED_SPEC)

# Download, repair, and regenerate the client in one step. The recipe (rather
# than prerequisites) enforces ordering so this is safe under `make -j`.
regenerate:
	$(MAKE) fix-spec
	$(MAKE) generate

# Verify committed generated code matches the repaired spec. Generates into a
# temporary directory and diffs the generated files, ignoring hand-written ones.
verify-generated: fix-spec
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT HUP INT TERM; \
	cp $(FIXED_SPEC) "$$tmp/spec.json"; \
	go tool ogen -package porndb -target "$$tmp/out" "$$tmp/spec.json"; \
	diff -ru -x 'source.go' -x 'source_test.go' -x 'doc.go' -x 'porndb_suite_test.go' \
		$(GEN_DIR) "$$tmp/out" \
		|| (echo "generated code is out of date; run 'make regenerate'" >&2; exit 1)

run:
	go run ./cmd/server

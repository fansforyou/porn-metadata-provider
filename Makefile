.PHONY: all build test lint generate download-spec fix-spec regenerate verify-generated run tidy

SPEC_URL ?= https://api.theporndb.net/specs?openapi.json
ORIGINAL_SPEC := specs/porndb/porndb-specs.original.json
FIXED_SPEC := specs/porndb/porndb-specs.fixed.json
SPEC_DIR := specs/porndb
GEN_DIR := internal/provider/porndb/openapi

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
	curl -fsSL -A 'fansforyou-porn-metadata-provider' '$(SPEC_URL)' -o "$$tmp"; \
	mv "$$tmp" $(ORIGINAL_SPEC)

# Download and repair the upstream spec into the gitignored fixed file.
fix-spec: download-spec
	go run ./scripts/fixporndbspec $(ORIGINAL_SPEC) $(FIXED_SPEC)

# Regenerate the ogen client from the repaired spec.
generate:
	go tool ogen -clean -package openapi -target $(GEN_DIR) -config ogen.yml $(FIXED_SPEC)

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
	go tool ogen -package openapi -target "$$tmp/out" -config ogen.yml "$$tmp/spec.json"; \
	diff -ru --exclude=cache $(GEN_DIR) "$$tmp/out" \
		|| (echo "generated code is out of date; run 'make regenerate'" >&2; exit 1)

run:
	git fetch origin
	@set -e; \
	latest_tag=$$(git tag --sort=-v:refname | head -n 1); \
	latest_tag=$${latest_tag:-v0.0.0}; \
	base_version=$${latest_tag#v}; \
	major=$${base_version%%.*}; \
	rest=$${base_version#*.}; \
	minor=$${rest%%.*}; \
	patch=$${rest#*.}; \
	patch=$${patch%%.*}; \
	patch=$${patch%%[!0-9]*}; \
	patch=$$((patch + 1)); \
	base_version="$$major.$$minor.$$patch"; \
	timestamp=$$(date -u +%Y%m%d%H%M%S); \
	provider_version="$$base_version-$$timestamp"; \
	echo "ProviderVersion=$$provider_version"; \
	FANSFORYOU_DEV_MODE=true go run -ldflags "-X github.com/fansforyou/porn-metadata-provider/internal/provider.ProviderVersion=$$provider_version" ./cmd/server

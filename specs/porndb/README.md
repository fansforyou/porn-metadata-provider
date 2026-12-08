# The PornDB OpenAPI spec

The upstream spec is large and is not committed to this repository. It is
downloaded automatically when you regenerate the API client; no authentication
is required.

- `porndb-specs.original.json` — the upstream spec, downloaded unmodified by
  `make download-spec` (gitignored).
- `porndb-specs.fixed.json` — the repaired spec used for code generation,
  produced by `scripts/fixporndbspec` (gitignored).

## Download and fix

Fetch the public upstream spec and repair it in one step:

```bash
make fix-spec
```

This downloads <https://api.theporndb.net/specs?openapi.json> into
`specs/porndb/porndb-specs.original.json`, then runs `scripts/fixporndbspec` to
produce `specs/porndb/porndb-specs.fixed.json`. To use a different source, pass
the override to the full command, e.g. `make fix-spec SPEC_URL=...` or
`make regenerate SPEC_URL=...`; `make download-spec SPEC_URL=...` on its own is
overwritten the next time `fix-spec` runs.

## Regenerate

Download and repair the spec, then regenerate the `ogen` client:

```bash
make regenerate
```

`make regenerate` runs `fix-spec` (which downloads and repairs the spec)
followed by `generate`.

To check that committed generated code still matches the repaired spec,
run `make verify-generated`; it regenerates into a temporary directory and
diffs the result.

Generated client code (`internal/provider/porndb/openapi/oas_*_gen.go`) is committed;
the downloaded and fixed specs are not.

## What's broken upstream

The upstream `porndb-specs.json` is not consumable by OpenAPI 3.0 tooling
(notably `ogen`). `scripts/fixporndbspec` repairs it:

1. **Duplicate query parameter.** `GET /performers` lists `age_operation`
   twice (the `PerformerSearchRequestAgeOperation` `$ref` is repeated).
   OpenAPI requires unique `(name, in)` pairs per operation → `duplicate
   parameter: "age_operation" in "query"`. The duplicate is removed.
2. **Un-inferable `oneOf` union.** `SceneCardResponse.background` is
   `oneOf: [MediaResponse, {type: object, nullable: true, enum: [null]}]`, but
   `MediaResponse` has no `type` (accepts anything), so no discriminator can be
   inferred (`Feature "discriminator inference" is not implemented`). Since
   `MediaResponse` is unconstrained, this is semantically a plain nullable
   field → rewritten as `{ "nullable": true }`.
3. **Go field-name collision.** `SceneResource`, `PerformerResource`, and
   `PerformerSiteResource` define both `id` and `_id`; `ogen` maps both to Go
   field `ID`. The `x-ogen-properties` extension renames `_id` to `NumericID`.
4. **Non-standard nullability marker.** `SceneResource.duration`, `trailer`,
   `format`, and `sku` use `"format": "nullable"` instead of
   `"nullable": true`. Generators treat those fields as required and fail to
   decode API responses where they are `null`. The marker is rewritten to the
   standard `nullable` keyword.
5. **Wrong `links` shape.** `SceneResource.links` is declared as an object, but
   the API returns an array (usually `[]`). The field is unused here, so it is
   made free-form to accept either shape.
6. **Null self-references.** `SiteResource.network` and `SiteResource.parent`
   reference `SiteResource`, but the API returns `null` for them. They are
   unused here, so they are made free-form to accept either an object or null.
7. **Empty deepObject parameters.** The `performers` and `tags` query parameters
   are `deepObject` maps declared as empty objects. `ogen` emits a fieldless
   struct whose URI decoder contains unreachable code (flagged by `go vet`), so
   they are declared as string-valued maps, matching the spec's examples.

Everything else (all `$ref`s resolve; no other duplicate parameters) validates.
(The upstream file itself is valid JSON; only its OpenAPI semantics are broken.)

## Manual commands

```bash
curl -fsSL -A 'fansforyou-porn-metadata-provider' 'https://api.theporndb.net/specs?openapi.json' -o specs/porndb/porndb-specs.original.json
go run ./scripts/fixporndbspec specs/porndb/porndb-specs.original.json specs/porndb/porndb-specs.fixed.json
go tool ogen -clean -package openapi -target internal/provider/porndb/openapi specs/porndb/porndb-specs.fixed.json
```

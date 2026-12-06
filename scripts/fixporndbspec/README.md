# fixporndbspec

Repairs the **upstream [The PornDB](https://api.theporndb.net) OpenAPI 3.0
spec** into a form that OpenAPI tooling — notably
[`ogen`](https://github.com/ogen-go/ogen) — can consume, so the PornDB API
client in `internal/provider/porndb/openapi` can be generated.

The upstream spec (downloaded unmodified from
`https://api.theporndb.net/specs?openapi.json`, no auth required) has several
defects. This tool reads the original JSON, applies the ordered fixes below,
and writes a repaired JSON document. It is a plain JSON transformation: it
does not validate against OpenAPI itself, but it **fails if it detects one of
the known defects it cannot repair**, rather than silently leaving a broken
spec behind. Unknown extra fields are left untouched.

See also [`specs/porndb/README.md`](../../specs/porndb/README.md) for the
overall spec download/repair/regenerate workflow, and `ogen.yml` for the
client-generation config.

## What it does

```
go run ./scripts/fixporndbspec <input.json> <output.json>
```

- `<input.json>` — original (broken) upstream spec.
- `<output.json>` — repaired spec to feed to `ogen`. Parent directories must
  already exist.

Each fix prints `fixed <name>` when it changes something; finally it prints
`wrote <output.json>`. Nothing is printed for fixes that don't apply.

## How to run

Standalone (against the locally downloaded original):

```bash
go run ./scripts/fixporndbspec \
  specs/porndb/porndb-specs.original.json \
  specs/porndb/porndb-specs.fixed.json
```

Normally you don't run it by hand; use the `Makefile` targets, which download
the upstream spec first and then regenerate the client. The downloaded and
fixed specs are gitignored; only the generated `oas_*_gen.go` are committed.

```bash
make fix-spec          # download upstream -> specs/porndb/porndb-specs.original.json,
                       # then repair -> specs/porndb/porndb-specs.fixed.json
make generate          # ogen -> internal/provider/porndb/openapi from the fixed spec
make regenerate        # fix-spec + generate
make verify-generated  # regenerate to a temp dir and diff against committed code

# Optional overrides:
make regenerate SPEC_URL=https://...     # alternate upstream spec URL
```

`go test ./scripts/fixporndbspec` runs this package's tests.

## Fixes applied (in order)

1. **Duplicate query parameter.** `GET /performers` lists `age_operation`
   twice (the `PerformerSearchRequestAgeOperation` `$ref` is repeated).
   OpenAPI requires unique `(name, in)` pairs per operation; the duplicate is
   removed (keeps the first). Fails if a duplicate remains.
2. **Un-inferable `oneOf` union.** `SceneCardResponse.background` is
   `oneOf: [MediaResponse, {type: object, nullable: true, enum: [null]}]`, but
   `MediaResponse` has no `type` (accepts anything), so no discriminator can
   be inferred. Since `MediaResponse` is unconstrained, it is semantically a
   plain nullable field; rewritten as `{ "nullable": true }`. Fails if the
   `oneOf` can't be replaced.
3. **Go field-name collision.** Schemas defining both `id` and `_id` map both
   to Go field `ID`. Adds the ogen `x-ogen-properties` extension renaming
   `_id`'s generated field to `NumericID`. Applies to `SceneResource`,
   `PerformerResource`, `PerformerSiteResource`, etc. Fails if the rename
   can't be applied.
4. **Non-standard nullable marker.** `"format": "nullable"` (instead of
   OpenAPI `"nullable": true`) is rewritten; `format` is removed and
   `"nullable": true` is set. Applies recursively across the whole document.
5. **`SceneResource.links` shape.** Declared `object`, but the API returns an
   array (often `[]`). Made free-form (`jx.Raw`) to accept either shape; it is
   unused by this client.
6. **`SiteResource` self-references.** `SiteResource.network` and `parent`
   reference `SiteResource`, but the API returns `null`. Made free-form
   (`nullable`, `jx.Raw`); they are unused here.
7. **`deepObject` query parameters.** `performers` and `tags` are declared as
   empty objects, which makes ogen emit unreachable decoding code. Declared
   as `additionalProperties: { type: string }` maps, matching the examples.
   Fails if `additionalProperties` can't be added.
8. **Nullable performer properties.** Several non-required performer
   properties are declared non-nullable but the API returns `null`. Marked
   `nullable`. Notably:
   - `PerformerResource.disambiguation` (breaks `GET /performers/{identifier}`),
   - `PerformerSiteResource.bio`,
   - all `PerformerExtraDataObject` properties (`astrology`, `birthday`,
     `birthplace`, `birthplace_code`, `cupsize`, `ethnicity`, `eye_colour`,
     `fakeboobs`, `gender`, `haircolor`, `height`, `measurements`,
     `nationality`, `piercings`, `tattoos`, `weight`, ...).
9. **`SceneResource.description` nullable.** Declared non-nullable, but the
   API returns `null` for scenes without a description, breaking
   `GET /scenes`. Marked `nullable`.
10. **`PerformerResource.extras.links` free-form.** Declared a nullable
    string map, but the API returns `[]` for performers without links,
    breaking `GET /performers/{identifier}`. Made free-form (`nullable`,
    `jx.Raw`); it is unused by this client.

## Code

- `main.go` — the fixer (`fixers`, one `apply func(map[string]any) (bool, error)`
  per defect; helpers `walkMaps`, `makeFreeForm`, `componentSchemas`,
  `operationObject`, ...). The package doc comment at the top of `main.go`
  mirrors the list above.

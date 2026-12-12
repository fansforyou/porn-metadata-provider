# Troubleshooting

This guide shows how to run the agent and exercise it with `curl`, including the
checks used to debug **performer pictures not resolving**.

The agent ("provider") is a Plex-compatible custom metadata provider. By
default it mounts at `/porndb`, listens on `PORT` (default `3000`), and calls
The PornDB at `PORNDB_BASE_URL` (default `https://api.theporndb.net`). Keep
secrets out of shells/logs: examples read the token from `$PORNDB_API_TOKEN`.

## 1. Start the agent with debug logging

```bash
# loads .env if present; .env is gitignored and may contain PORNDB_API_TOKEN
FANSFORYOU_DEBUG=true go run cmd/server/main.go
```

- `FANSFORYOU_DEBUG=true` (or `1`/`yes`/`on`) → `slog.LevelDebug`. Without it,
  only `info`+ is shown, and the performer-picture diagnostics are hidden.
- `FANSFORYOU_DEV_MODE=true` → development identity: provider identifier gains
  `.development`, title gains ` (Development)`. See `.env.example`.
- `PORNDB_API_TOKEN` → PornDB Bearer token (no token = unauthenticated
  requests to PornDB, which logs a warning).
- `PORNDB_BASE_URL`, `PORT`. Incoming requests are logged (method, URI,
  status); sensitive query params (e.g. `X-Plex-Token`, `token`, `api_key`)
  are redacted; request bodies are logged at debug.

Set a scene id once for convenience:

```bash
export PROVIDER=http://127.0.0.1:3000/porndb
export PORNDB_BASE_URL=https://api.theporndb.net
# scene id used throughout these examples:
export SCENE=8d1cb031-56d5-46c7-8ba7-df8b1a92c1e2
```

## 2. Sanity checks

```bash
# liveness (shared, no provider prefix)
curl -sS -w '\nHTTP %{http_code}\n' "$PROVIDER/health"

# provider root is really http://127.0.0.1:3000 (not $PROVIDER) at /porndb:
curl -sS -w '\nHTTP %{http_code}\n' http://127.0.0.1:3000/porndb
# GET /porndb/ (trailing slash) also works; prints MediaProvider JSON:
#   identifier, title, version, Types[{type:1,Scheme}], Feature[metadata+match]
```

Load `.env` (secrets stay in env; don't echo them) before PornDB calls:

```bash
set -a; . ./.env; set +a     # note: does NOT override already-set env vars
```

## 3. Exercise match

`POST $PROVIDER/library/metadata/matches`, JSON body, `Content-Type:
application/json`. `type:1` = movie. Optional `title`, `year`, `filename`,
`manual`, `guid`. `guid` only short-circuits to a direct scene lookup when it
is this provider's own `{identifier}://movie/{id}`; otherwise it's a hint.
Paging via `X-Plex-Container-Start` / `X-Plex-Container-Size` headers (1-based
start; default size 20; max 25).

```bash
# automatic match (best single result)
curl -sS -X POST "$PROVIDER/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -w '\nHTTP %{http_code}\n' \
  -d '{"type":1,"title":"Smokin Hot Brunette"}'

# manual match (ranked list) + paging
curl -sS -X POST "$PROVIDER/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -H 'X-Plex-Container-Start: 1' -H 'X-Plex-Container-Size: 20' \
  -w '\nHTTP %{http_code}\n' \
  -d '{"type":1,"title":"Silvia","manual":1}'

# match by this provider's own GUID (direct scene lookup)
curl -sS -X POST "$PROVIDER/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -w '\nHTTP %{http_code}\n' \
  -d "{\"type\":1,\"guid\":\"tv.plex.agents.custom.fansforyou.porndb://movie/$SCENE\"}"

# match by filename fallback
curl -sS -X POST "$PROVIDER/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -w '\nHTTP %{http_code}\n' \
  -d '{"type":1,"filename":"/Movies/Smokin Hot Brunette (2021).mp4"}'

# match by year
curl -sS -X POST "$PROVIDER/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -w '\nHTTP %{http_code}\n' \
  -d '{"type":1,"title":"Smokin Hot Brunette","year":2021}'
```

## 4. Exercise metadata + images

```bash
# full movie metadata for a scene (ratingKey = PornDB scene UUID)
curl -sS -w '\nHTTP %{http_code}\n' \
  "$PROVIDER/library/metadata/$SCENE"

# all image assets
curl -sS -w '\nHTTP %{http_code}\n' \
  "$PROVIDER/library/metadata/$SCENE/images"

# movies have no children
curl -sS -w '\nHTTP %{http_code}\n' "$PROVIDER/library/metadata/$SCENE/children"
curl -sS -w '\nHTTP %{http_code}\n' "$PROVIDER/library/metadata/$SCENE/grandchildren"

# 404 when the scene can't be resolved (not an error payload to Plex)
curl -sS -w '\nHTTP %{http_code}\n' "$PROVIDER/library/metadata/does-not-exist"

# inspect which cast pictures my provider emits (needs jq, or use python3)
curl -sS "$PROVIDER/library/metadata/$SCENE" \
  | jq '.MediaContainer.Metadata[0].Role[] | {tag, thumb}'
```

## 5. Performer pictures not resolving

### What my provider sends

Cast is emitted as `Role[]` on the movie metadata; `Role[].thumb` is the cast
picture. `Role[].role` carries the site-credited shortened name when it differs
from the canonical performer name (for example, `Abella Danger` as `Abella`).
`thumb` is chosen in order **`face` → `thumbnail` → `image`** (and a `posters`
entry is used for `image` when no explicit image is set). `thumb` is empty when
no usable picture survived. Scene-embedded `posters` on performers are
considered. Invalid/unresolvable picture URLs are dropped (logged) and not
emitted.

```bash
# is Role[].thumb populated, and is there an "as" role?
curl -sS "$PROVIDER/library/metadata/$SCENE" \
  | jq '.MediaContainer.Metadata[0].Role[] | {tag, role, thumb}'
```

### Debug log lines (require `FANSFORYOU_DEBUG=true`)

*PornDB source (`internal/provider/porndb/source.go`):*

- `porndb: performer received` — `name`, `name_set`, `full_name`, `id`,
  `id_set`, `slug`, `slug_set`, `numeric_id`, and for `face`/`image`/
  `thumbnail` the raw value + `*_set`/`*_null`, plus `posters_set`/
  `posters_null`/`posters_count`/`posters`. Tells "field absent" vs `null`
  vs empty.
- `porndb: dropping performer with no name; picture lost` — a performer with
  no `name`/`full_name` can't render a cast entry; any picture on it is lost.
- `porndb: dropping performer picture URL` (`field`, `raw`, `reason`) — a
  non-empty URL was dropped: `not_absolute_url` (no scheme/host) or
  `parse_error`.
- `porndb: performer picture missing in scene; performing performer lookup` —
  no usable picture in the scene; `GET /performers/{identifier}`.
- `porndb: trying performer identifier` — candidate identifiers tried.
- `porndb: performer lookup attempt found nothing; trying next identifier` /
  `... errored; trying next identifier`.
- `porndb: performer lookup found nothing; keeping performer without picture`.
- `porndb: performer lookup completed` — `has_picture`, `face`, `image`,
  `thumbnail`.
- `porndb: performer has no usable picture URL`.
- `porndb: performer has no picture and no identifier to look up`.
- `porndb: recovered panic while mapping performer; dropping performer`
  (`index`, `panic`, `stack`) — a panic in one performer doesn't crash; that
  performer is dropped, siblings kept.
- `porndb: performer lookup non-OK response` / `... has no data` /
  `... request error` — `GET /performers/{id}` details.
- `porndb: dropping scene with missing id` — scene dropped (not
  picture-specific).

*Provider mapping (`internal/provider/mapper.go`):*

- `provider: performer picture mapped` — `name`, `face`, `thumbnail`, `image`,
  `thumb_source` (`face`/`thumbnail`/`image`/`none`), `thumb`, `has_picture`.
- `provider: performer has no picture; no face/thumbnail/image URL survived
  mapping`.
- `provider: performer has no name; cast entry will render without a tag`.

### Performer lookup fallback (`GET /performers/{id}`)

When a scene-embedded performer has **no usable picture**, my provider calls
The PornDB `GET /performers/{identifier}` and backfills missing `face`/
`image`/`thumbnail`/`posters` (never overwrites a usable scene value; missing
names can't be looked up). Performers are mapped concurrently, order
preserved, with panic recovery. Candidate identifiers tried in order:
`id`, `slug`, `slug` with a leading `^\d+-` stripped, numeric `_id`.
Scene-embedded ids/slugs are scene-specific and don't always resolve; e.g.
`3374-kristen-scott` → `kristen-scott`.

### Check The PornDB directly (upstream truth)

```bash
# scene + embedded performers (look at .data[].performers[] face/image/thumbnail/posters)
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  "${PORNDB_BASE_URL}/scenes/$SCENE" \
  | jq '.data.performers[] | {name, id, slug, face, image, thumbnail, posters}'

# performer lookup used by my fallback (identifier = slug, id, or uuid; NOT scene `_id`/`3374-...` slug)
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  -w '\nHTTP %{http_code}\n' \
  "${PORNDB_BASE_URL}/performers/kristen-scott"

# scene-embedded slug with numeric prefix -> 404; stripped slug -> 200
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  -w '\nHTTP %{http_code}\n' "${PORNDB_BASE_URL}/performers/3374-kristen-scott"
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  -w '\nHTTP %{http_code}\n' "${PORNDB_BASE_URL}/performers/kristen-scott"

# which picture fields does a full performer return?
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  "${PORNDB_BASE_URL}/performers/kristen-scott" \
  | jq '.data | {id, slug, name, face, image, thumbnail, posters}'

# search performers by name (GET /performers?q=...)
curl -sS -H "Authorization: Bearer $PORNDB_API_TOKEN" \
  "${PORNDB_BASE_URL}/performers?q=kristen%20scott&per_page=5" \
  | jq '.data[] | {slug, name, face, image, thumbnail}'
```

### Could Plex be caching?

**My provider has no cache**; it re-queries PornDB and returns `thumb`. But
**Plex Media Server caches provider match + metadata responses.** If Plex
already fetched a scene while `thumb` was empty, it may keep serving its
cached copy and not re-query. My provider can't clear Plex's cache. On Plex,
**re-match / refresh metadata / clear cached metadata** for the library (or
use a fresh Plex), then re-check. Confirm my provider output first with the
`jq` command above; I can't inspect Plex's cache.

### OpenAPI spec note

The generated `oas_*_gen.go` come from `specs/porndb/porndb-specs.fixed.json`
(repaired upstream spec) via `go tool ogen`. Regenerate with `make regenerate`
(or `make fix-spec` + `make generate`); `make verify-generated`. Don't hand-edit `oas_*_gen.go`. Spec repairs live in `scripts/fixporndbspec`.

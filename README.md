# FansForYou Porn Plex Metadata Provider

A Golang-based, Plex-compatible **custom metadata provider** for porn scenes,
exposing metadata to Plex as **movies**.

Scene sources include [The PornDB](https://theporndb.net),
[PMVHaven](https://pmvhaven.com), and [OnlyFans API](https://docs.onlyfansapi.io/introduction).
PMVHaven support uses PMVHaven's **undocumented, read-only JSON API** under
`/api/videos`; it is not an official PMVHaven API and can change without notice.
No PMVHaven API key is required. OnlyFans API requires `ONLYFANS_API_KEY`, and
public-only matching synthesizes scene data when a post is hidden or unavailable.

Scene search is served through the Plex Media Provider **match** feature; full
scene details through the **metadata** feature; images through the recommended
**images** endpoint.

## Features

Each provider is mounted under its source name, so the PornDB provider lives at
`/porndb`, the PMVHaven provider lives at `/pmvhaven`, and the OnlyFans provider
lives at `/onlyfans`. Each individual provider remains available and decides to
return no match for a file it does not support. A combined provider is also
mounted at `/all`, keeping the individual providers intact while exposing one
Plex-facing provider that routes each file to exactly one source.

- strict `OnlyFans - <account> - <date> - <postID> - <title>` filename/title → OnlyFans;
- file inside a `PMV` or `PMVs` folder → PMVHaven;
- everything else → PornDB.

The source that claims a file is the only one asked; a miss is not retried on
another provider. Within the PornDB provider, a PornDB miss is retried by a
parsed-scene fallthrough (see below); it is not retried on another provider.
Combined rating keys are prefixed with the source name
(`onlyfans-...`, `pmvhaven-...`, `porndb-...`) so metadata refresh requests are
routed back to the same source. The paths below show the `/porndb` prefix; use
`/pmvhaven`, `/onlyfans`, `/all`, or a provider mounted at the root would omit
it.

- `GET /porndb` — MediaProvider definition (`movie` type 1, `metadata` + `match`, plus `collection` only on providers that serve collections — PornDB and combined `/all`)
- `POST /porndb/library/metadata/matches` — match feature: search PornDB scenes by title (falling back to filename) and optional year; the `guid` hint is used for a direct lookup only when it is this provider's own `{scheme}://movie/{id}` GUID, and otherwise falls back to the title search; `manual=1` returns a ranked list, otherwise the best match; paging via `X-Plex-Container-Start` / `X-Plex-Container-Size`; when PornDB has no match, a synthesized scene parsed from the search is returned (see "PornDB match fallthrough" below)
- `GET /porndb/library/metadata/{ratingKey}` — full movie metadata for a PornDB scene (ratingKey = PornDB scene UUID, or a synthesized `parsed-...` key from the match fallthrough)
- `GET /porndb/library/metadata/{ratingKey}/images` — all image assets
- `GET /porndb/library/metadata/{ratingKey}/children` and `/grandchildren` — empty paged responses (movies have no children)
- `POST /all/library/metadata/matches` — combined match using the routing rules above
- `GET /porndb/library/collections/{guid}/children` (and `/all/...`) — members of a `Collection`, returned for scenes that belong to one; unknown collections return an empty page
- `GET /health` — liveness check shared by all providers

Multiple providers can share one listener. Each provider's identifier, title,
and base path are configured on the service (derived from its slug); see
`cmd/server/main.go`.

### Metadata mapping

PornDB scene → Plex movie:

| PornDB | Plex |
|---|---|
| `id` | `ratingKey`, `key`, `guid` (`{scheme}://movie/{id}`), `Guid` |
| `title` | `title` |
| `description` | `summary` |
| `date` | `originallyAvailableAt`, `year` |
| `duration` (s) | `duration` (ms) |
| `poster_image` / `poster` / `image` / `background` | `thumb`, `Image[coverPoster]` |
| `background.*` / `back_image` / `image` | `art`, `Image[background]` |
| `site.name` | `studio`, `Studio` |
| `tags[].name` | `Genre` |
| `performers[]` | `Role` (+ `thumb`, `role`) |
| `directors[].name` | `Director` |
| `external_id` | `Guid` (`porndb://external/...`) |
| — | `isAdult: true` |
| — | `contentRating: XXX` |

## Plex metadata provider

The PornDB provider identifier / GUID scheme is
`tv.plex.agents.custom.fansforyou.porndb`. The service derives it from the
provider slug with `provider.ProviderIdentifier("porndb", false)`, which
returns `(string, error)`. With dev mode enabled, the identifier gains a
`.development` suffix.

### PornDB match fallthrough

The PornDB provider tries The PornDB first. When PornDB returns no match for
an ordinary scene search, a fallthrough source —
`parsedscene.ParsedSceneSource` (`internal/provider/parsedscene`, a
`provider.SceneSource` not tied to any one backend; it only borrows the
PornDB performer resolver) — synthesizes a scene from the given search
itself instead of returning no match. It still returns no match for
non-ordinary searches (OnlyFans/PMV classifications) and for an empty search.

The parsed scene carries the **date**, **actors**, **studio**, and **title**
extracted from the raw search. Raw `filename` is preferred, then the raw
title, then the normalized query title; directory and file extension are
stripped; results from all available strings are merged. Canonical layout
(segments separated by ` - `, en-dash/em-dash `–`/`—`, or `|`; date
`YYYY-MM-DD` in any segment, also `YYYYMMDD`, `YYYY.MM.DD`, `YYYY/MM/DD`,
`YYYY MM DD`, or `(YYYY-MM-DD)`; a `year` match field is used when no date
is in the text):

```
Studio - Actors - Date - Title
```

Examples that match:

```
Brazzers - Kristen Scott - 2024-01-15 - Scene Title
Brazzers - Kristen Scott, Riley Reid - 2024-01-15 - Scene Title
Brazzers - 2024-01-15 - Kristen Scott - Scene Title
Brazzers - Kristen Scott - Scene Title - 2024-01-15
/path/to/Brazzers - Kristen Scott - 2024-01-15 - Scene Title.mp4
```

Details:

- **Studio** is the first segment, **title** the last; everything in between
  is **actors**; with fewer segments, fields are filled gracefully
  (`Studio - Title`, or title only).
- **Actors** are comma-, semicolon-, `&`-, `+`-, or ` and `-separated within
  their segment; order is preserved. When a non-final segment is a
  **comma-, `;`-, or ` and `-separated actor list** (`actor1, actor2`), it is
  taken as the actor slot and everything after it is the **title, rejoined
  with ` - `**, so a title that itself contains ` - ` survives (e.g.
  `Studio - Date - actor1, actor2 - Part One - Scene 3` → title
  `Part One - Scene 3`; a stray non-list segment after the actor list is not
  swallowed into cast). The final segment is always the title, so a comma
  there stays in the title (e.g. `Studio - Date - Actor - Title, Part Two`).
- The strict `Studio - YYYY-MM-DD - actor1, actor2 - Title` ordering is
  simply a special case of the above (ISO `YYYY-MM-DD`, comma actors); other
  orderings, separators, and date positions still parse.
- A segment can instead carry an explicit label — `Studio:`, `Site:`,
  `Actors:`, `Performer:`, `Performers:`, `Cast:`, `Title:`, `Date:` — which
  takes precedence over position.
- A scene-release style `Studio.2024.01.15.Title` (dots, no dashes) is
  recognized too.
- **Actors** are looked up through the **PornDB performer resolver**
  (`porndb.PerformerResolver`, backed by `GET /performers/{identifier}` with
  the slugified name and caching), concurrently, order-preserving; a match
  carries performer pictures (`face`/`thumbnail`/`image`), and an actor that
  cannot be resolved is kept by name without pictures.
- The synthesized scene's `studio` comes from the parsed studio, its
  `originallyAvailableAt`/`year` from the parsed date, its `title` from the
  parsed title, and `Role` from the resolved actors. No artwork, description,
  or tags are synthesized.
- **Collection**: synthesized scenes are placed in a **`Matched by Filename`**
  collection. The scene carries a Plex `Collection` membership
  `{guid, key, tag: "Matched by Filename"}` (`tag` is the collection name;
  `key` is `/library/collections/collection-matched-by-filename/children`),
  and the provider advertises the Plex **`collection`** feature
  (`/library/collections`); `collection` is advertised **only** for providers
  that serve it (PornDB + combined `/all`, `provider.WithCollections(true)`),
  not OnlyFans/PMVHaven. `GET {base}/library/collections/collection-matched-by-filename/children`
  returns the members seen so far (tracked per provider in memory). Scenes
  that come from PornDB itself are not in this collection.
- **Rating key**: `parsed-<16 hex chars>`, a stable hash of the parsed
  fields (title, studio, actors, date), rating-key-safe. Synthesized scenes
  are cached in memory and returned by `GET .../library/metadata/{ratingKey}`;
  unknown ids are not found.

The PMVHaven provider identifier / GUID scheme is
`tv.plex.agents.custom.fansforyou.pmvhaven` (`.development` appended in dev
mode), titled `The FansForYou PMVHaven Provider`. Its root URL is
`http://<host>:<PORT>/pmvhaven`.

The OnlyFans provider identifier / GUID scheme is
`tv.plex.agents.custom.fansforyou.onlyfans` (`.development` appended in dev
mode), titled `The FansForYou OnlyFans Provider`. Its root URL is
`http://<host>:<PORT>/onlyfans`. OnlyFans filenames matching
`OnlyFans - <OnlyFans account ID> - <YYYY-MM-DD> - <post ID> - <title>.mp4`
are parsed. Public creator profile and post data are used when available; hidden
posts are synthesized with `ONLYFANS_API_KEY`, `ONLYFANS_BASE_URL`, and optional
`ONLYFANS_ACCOUNT_ID`. Scene rating keys are `<account>-<postID>-d<YYYYMMDD>`;
the date suffix lets metadata lookups keep the release date after a restart.
Legacy `<account>-<postID>` keys continue to resolve.

The combined provider identifier / GUID scheme is
`tv.plex.agents.custom.fansforyou.all` (`.development` appended in dev mode),
titled `The FansForYou Combined Provider`. Its root URL is
`http://<host>:<PORT>/all`. It exposes the same match/metadata features, but
routes to one source and prefixes rating keys with `onlyfans-`, `pmvhaven-`, or
`porndb-`.

PMV files must be stored under a directory named `PMV` or `PMVs`
(case-insensitive); a title or filename that merely contains "PMV" is not
enough. A strict OnlyFans file is handled by OnlyFans even if it is inside a
PMV folder. PornDB opts out of OnlyFans files and PMV-folder files. This
provider-level opt-out does not override Plex's agent selection: Plex uses one
primary provider per agent, so choose the correct provider for each match.

Add the provider in Plex Media Server pointing at the provider **root** URL,
including the `/all`, `/porndb`, `/pmvhaven`, or `/onlyfans` prefix, and choose
it for a **movie** library:

```
http://<host>:<PORT>/all
```

```
http://<host>:<PORT>/porndb
```

```
http://<host>:<PORT>/pmvhaven
```

```
http://<host>:<PORT>/onlyfans
```

Important:

- Enter the root URL (`/porndb`), **not** the match endpoint
  (`/porndb/library/metadata/matches`). Plex `GET`s the URL to read the
  MediaProvider definition; the match endpoint accepts `POST` only and returns
  `404` to a `GET`, which Plex reports as "an unknown network error occurred".
- The feature keys in the provider definition are relative
  (`/library/metadata...`). Plex resolves them against the URL you entered, so
  the final paths are `/porndb/library/...`. Do not put the prefix in the
  feature keys as well, or requests become `/porndb/porndb/...` and return
  `404`. If your debug log shows a doubled prefix, remove and re-add the
  provider in Plex so it re-reads the definition.
- Include the scheme. A URL such as `ttp://...` is not valid and Plex cannot
  use it.
- Verify the URL before adding it. It should return the MediaProvider JSON:

  ```bash
  curl http://<host>:<PORT>/porndb
  ```

- If Plex runs in Docker and the provider runs on the host, `localhost` inside
  the Plex container is not your host. Use the host's LAN IP (for example
  `http://192.168.1.50:3000/porndb`), `http://host.docker.internal:3000/porndb`
  on Docker Desktop, or run Plex with host networking.

### Using the provider in Plex

Adding the provider URL only registers it. Plex also needs a **metadata agent**
that uses it, and the library must be switched to that agent:

1. Go to **Settings → Metadata Agents → Add Provider** and enter the root URL
   for each provider you want to use (`/all`, `/porndb`, `/pmvhaven`,
   `/onlyfans`).
2. Click **Add Agent**, give it a name (for example "FansForYou"), and choose
   the provider that should perform matching as the *Primary* metadata
   provider. Optionally add **Plex Local Media** as an additional provider.
   Save the agent. For a mixed library, choose `The FansForYou Combined
   Provider` (`/all`). Choose `The FansForYou OnlyFans Provider`,
   `The FansForYou PMVHaven Provider`, or `The FansForYou PornDB Provider`
   when you want only one source.
3. Edit the movie library (or create a new one), open **Advanced**, set
   **Agent** to the agent you just created, and save.
4. If the new agent does not appear in the dropdown, hard-refresh Plex Web
   (`Ctrl+Shift+R`); the list is cached in the browser.

**Plex matches only with the agent's primary provider.** Additional providers
in the same agent only augment metadata after the primary provider has matched,
and there is no fall-through: if the primary returns no match, Plex does not
then try an additional provider. A provider returning no results for a file it
does not support does not make Plex try another provider. The combined `/all`
provider solves this inside one provider; with separate providers, create a
separate agent for each.

**Provider-level opt-out rules:** OnlyFans returns no match for a file that is
not a strict `OnlyFans - <account> - <date> - <postID> - <title>`; PMVHaven
returns no match unless the file is inside a `PMV` or `PMVs` folder; PornDB
returns no match for OnlyFans files or PMV-folder files. PMV files must be in
a `PMV`/`PMVs` folder; a title containing "PMV" is not enough. The combined
provider applies these rules before calling a source.

The provider logs show the incoming request URI, so you can confirm which
provider Plex is calling: `/all/library/metadata/matches`,
`/porndb/library/metadata/matches`, `/pmvhaven/library/metadata/matches`, or
`/onlyfans/library/metadata/matches`.

Matching then works through Plex's own match flow:

- **New or unmatched files:** run **Scan Library Files** on the library.
- **Existing items:** open the item, choose **Fix Match** (or **Match** when it
  is unmatched), open **Search Options**, select the correct custom agent, and
  search.
- Changing the library agent does **not** re-match items that are already
  matched. Use **Fix Match** on those items. **Refresh Metadata** updates an
  existing match but does not switch it to another agent.

Each provider implements only the `metadata` and `match` features. They do not
provide a content catalog or the global `search` feature, so Plex's main search
box will not return provider scenes; use Fix Match/Match to find them.

See the
[Plex Metadata Providers documentation](https://developer.plex.tv/pms/#section/API-Info/Metadata-Providers)
for the Plex Media Provider specification this implements.

## The PornDB client

The PornDB API client is generated with [`ogen`](https://github.com/ogen-go/ogen)
from an OpenAPI 3.0 spec. The upstream spec is **broken** and is not committed;
see [specs/porndb/README.md](specs/porndb/README.md) for the defects and their
fixes.

To regenerate after an upstream spec change:

1. `make fix-spec` downloads the public upstream spec
   (<https://api.theporndb.net/specs?openapi.json>, no auth required) and
   repairs it into the gitignored `specs/porndb/porndb-specs.fixed.json`.
2. `make generate` regenerates the `ogen` client from that fixed file.

`make regenerate` runs both steps together. Generated code lives in
`internal/provider/porndb/openapi` (`oas_*_gen.go`) and is committed. Run
`make verify-generated` to check that the committed code still matches the
repaired spec.

### Architecture

- `internal/scene` — provider-agnostic scene domain model
- `internal/provider` — **`SceneSource` interface** (not-found first class:
  `(result, found, error)`), Plex match/metadata mapping, HTTP handlers
- `internal/provider/porndb` — PornDB-specific code: `Source` plus the
  generated The PornDB API client in `internal/provider/porndb/openapi`
- `internal/provider/pmvhaven` — PMVHaven-specific code: `Source` for the
  undocumented read-only JSON API
- `internal/provider/onlyfans` — OnlyFans API `Source`, public profile matching,
  optional List Posts matching, and hidden-post scene synthesis
- `internal/provider/router` — combined `Source` that uses `CanMatch` to pick
  one source and prefixes rating keys with the owner
- `internal/plex` — Plex Media Provider data model
- `cmd/server` — entrypoint

## Build & run

```bash
cp .env.example .env      # then edit PORNDB_API_TOKEN
go mod tidy
go build ./...
go run ./cmd/server       # or: make run
```

```bash
make test
```

## Releases

Publishing a GitHub release (drafts do not count) triggers
`.github/workflows/release.yml`. The workflow runs the tests, cross-compiles
the server for Linux, macOS and Windows on `amd64` and `arm64`, and attaches
these assets to the release:

- `porn-metadata-provider_<tag>_<os>_<arch>.tar.gz` / `.zip` for Windows,
  containing the binary, `README.md` and `LICENSE`
- `checksums.txt` with SHA-256 checksums for every archive

The workflow uses the release tag as the version in the asset names. It needs
no extra secrets: the built-in `GITHUB_TOKEN` uploads the assets with
`contents: write` permission.

## Configuration

At startup the server loads `.env` from the current working directory. The
file is gitignored; `.env.example` documents the supported variables. Variables
already present in the process environment take precedence over `.env`, and a
missing `.env` is allowed (useful when running in a container).

| Variable | Default | Description |
|---|---|---|
| `PORNDB_API_TOKEN` | _(none)_ | The PornDB API token (`Authorization: Bearer ...`). |
| `PORNDB_BASE_URL` | `https://api.theporndb.net` | PornDB API root. |
| `PORNDB_FILE_MATCHING_ENABLED` | `false` | Whether or not filename-based matching should be used as a fallback when matching with PornDB. |
| `PMVHAVEN_BASE_URL` | `https://pmvhaven.com` | PMVHaven origin; undocumented `/api/videos` endpoints are appended. No API key is required. |
| `ONLYFANS_BASE_URL` | `https://v1.onlyfansapi.io` | OnlyFans API base URL. |
| `ONLYFANS_API_KEY` | _(none)_ | OnlyFans API key sent as `x-api-key`. |
| `ONLYFANS_ACCOUNT_ID` | _(none)_ | Optional connected OnlyFans account ID returned by account authentication; enables exact post and List Posts lookups. |
| `PORT` | `3000` | HTTP listen port. |
| `FANSFORYOU_DEBUG` | `false` | Enable verbose debug logging. Logs incoming Plex match requests (including request bodies) and provider match queries/results. Only `true` and `false` are supported. |
| `FANSFORYOU_DEV_MODE` | `false` | Runs the provider as a development instance so that a single Plex instance can point to both the released provider and a development instance |
| `FANSFORYOU_PROVIDERS` | _(none)_ | A comma-delimited list of providers that controls what providers are active; an empty value or no value being provided enables all providers. Valid values are `porndb`, `pmvhaven`, and `onlyfans` |

## Try it

```bash
# provider definition
curl http://localhost:3000/porndb

# scene search (Plex match)
curl -X POST http://localhost:3000/porndb/library/metadata/matches \
  -H 'Content-Type: application/json' \
  -d '{"type":1,"title":"Silvia","manual":1}'

# full metadata
curl http://localhost:3000/porndb/library/metadata/<scene-uuid>

# images
curl http://localhost:3000/porndb/library/metadata/<scene-uuid>/images
```

## Troubleshooting

See [docs/troubleshooting.md](docs/troubleshooting.md) for running the agent with debug logging, `curl` examples to exercise match/metadata/images, diagnosing performer pictures not resolving, PornDB checks, Plex caching, and OpenAPI regeneration.

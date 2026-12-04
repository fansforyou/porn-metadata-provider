# FansForYou Porn Plex Metadata Provider

A Golang-based, Plex-compatible **custom metadata provider** for porn scenes,
exposing metadata to Plex as **movies**.

Scene sources include [The PornDB](https://theporndb.net) and
[PMVHaven](https://pmvhaven.com). PMVHaven support uses PMVHaven's **undocumented,
read-only JSON API** under `/api/videos`; it is not an official PMVHaven API and
can change without notice. No PMVHaven API key is required.

Scene search is served through the Plex Media Provider **match** feature; full
scene details through the **metadata** feature; images through the recommended
**images** endpoint.

## Features

Each provider is mounted under its source name, so the PornDB provider lives at
`/porndb` and the PMVHaven provider lives at `/pmvhaven`. The paths below show
the `/porndb` prefix; use `/pmvhaven` for PMVHaven, or a provider mounted at the
root would omit it.

- `GET /porndb` — MediaProvider definition (`movie` type 1, `metadata` + `match` features)
- `POST /porndb/library/metadata/matches` — match feature: search PornDB scenes by title (falling back to filename) and optional year; the `guid` hint is used for a direct lookup only when it is this provider's own `{scheme}://movie/{id}` GUID, and otherwise falls back to the title search; `manual=1` returns a ranked list, otherwise the best match; paging via `X-Plex-Container-Start` / `X-Plex-Container-Size`
- `GET /porndb/library/metadata/{ratingKey}` — full movie metadata for a PornDB scene (ratingKey = PornDB scene UUID)
- `GET /porndb/library/metadata/{ratingKey}/images` — all image assets
- `GET /porndb/library/metadata/{ratingKey}/children` and `/grandchildren` — empty paged responses (movies have no children)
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
| `performers[]` | `Role` (+ `thumb`) |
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

The PMVHaven provider identifier / GUID scheme is
`tv.plex.agents.custom.fansforyou.pmvhaven` (`.development` appended in dev
mode), titled `The FansForYou PMVHaven Provider`. Its root URL is
`http://<host>:<PORT>/pmvhaven`.

Add the provider in Plex Media Server pointing at the provider **root** URL,
including the `/porndb` or `/pmvhaven` prefix, and choose it for a **movie**
library:

```
http://<host>:<PORT>/porndb
```

```
http://<host>:<PORT>/pmvhaven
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
   above.
2. On the same screen click **Add Agent**, give it a name (for example
   "FansForYou PornDB"), and choose **The FansForYou PornDB Provider** as the
   *Primary* metadata provider. Optionally add **Plex Local Media** as an
   additional provider. Save the agent.
3. Edit the movie library (or create a new one), open **Advanced**, set
   **Agent** to the agent you just created, and save.
4. If the new agent does not appear in the dropdown, hard-refresh Plex Web
   (`Ctrl+Shift+R`); the list is cached in the browser.

Matching then works through Plex's own match flow:

- **New or unmatched files:** run **Scan Library Files** on the library.
- **Existing items:** open the item, choose **Fix Match** (or **Match** when it
  is unmatched), open **Search Options**, select your custom agent, and search.
- Changing the library agent does **not** re-match items that are already
  matched. Use **Fix Match** on those items. **Refresh Metadata** updates an
  existing match but does not switch it to another agent.

This provider implements only the `metadata` and `match` features. It does not
provide a content catalog or the global `search` feature, so Plex's main search
box will not return PornDB scenes; use Fix Match/Match to find them.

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
| `PMVHAVEN_BASE_URL` | `https://pmvhaven.com` | PMVHaven origin; undocumented `/api/videos` endpoints are appended. No API key is required. |
| `PORT` | `3000` | HTTP listen port. |
| `FANSFORYOU_DEBUG` | `false` | Enable verbose debug logging. Logs incoming Plex match requests (including request bodies) and PornDB search queries/results. Set to `true`, `1`, `yes`, or `on`. |
| `FANSFORYOU_DEV_MODE` | `false` | Runs the provider as a development instance so that a single Plex instance can point to both the released provider and a development instance |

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

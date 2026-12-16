---
name: local-combinatory-search
description: Start this repo's porn-metadata-provider locally and send a search string to the running combined /all/library/metadata/matches endpoint for quick manual verification.
---

# Local Combinatory Search

Use this skill to reproduce or debug how a search string is routed by the combined provider (`/all`) and what Plex-style match result it returns.

## What it does

- Starts `go run ./cmd/server` locally if no healthy server is already listening.
- Posts a Plex match request to `POST /all/library/metadata/matches`.
- Prints a compact `MATCH:` summary, then the full JSON response.

The combined provider is the right endpoint for "what would Plex get?" because it applies the same routing rules as the real service:
- strict `OnlyFans - <account> - <date> - <postID> - <title>` -> OnlyFans
- file inside a `PMV`/`PMVs` folder -> PMVHaven
- everything else -> PornDB (with parsed-scene fallthrough on PornDB miss)

## Command

Run from the repo root:

```bash
bash skills/local-combinatory-search/scripts/search.sh "<search string>"
```

Examples:

```bash
bash skills/local-combinatory-search/scripts/search.sh \
  "Malena and Her Friend Abella Are Fucking a Hard Cock Together"

bash skills/local-combinatory-search/scripts/search.sh \
  "M:\\Porn\\Blacked Raw\\Blacked Raw - 2024-09-16 - Subgirl, Richard Mann, Chocolate Rod - Surprise Double Penetration for Curvy Blonde Subgirl.mkv"
```

## Options

- `--port PORT` - port for the local server (default: `3300`, or `$PORT`).
- `--manual 0|1` - manual match mode (default: `1`, returns ranked matches).
- `--year YEAR` - optional year hint.
- `--filename PATH` - optional filename hint; defaults to the search string.
- `--keep` - leave a server started by the script running.

## Notes

- The script uses the existing process environment and the repo's `.env` loading behavior (`go run ./cmd/server` loads `.env` if present; existing env vars win). Do not print secrets.
- Default port is `3300` to avoid colliding with an already-running dev server on `3000`.
- If a healthy server is already running on the chosen port, the script reuses it and does **not** restart it. If you need new code, stop the old server or pick another `--port`.
- PornDB rate-limits at 20 requests / 10 seconds; if you see 429s in logs, wait and retry.
- The request body is JSON (`type`, `title`, `filename`, `manual`, optional `year`) sent as `Content-Type: application/json`, matching Plex match requests.
- For endpoint details, see `docs/troubleshooting.md`.

## Manual equivalent

```bash
PORT=3300 go run ./cmd/server
curl -sS -X POST "http://127.0.0.1:3300/all/library/metadata/matches" \
  -H 'Content-Type: application/json' \
  -H 'X-Plex-Container-Start: 0' \
  -H 'X-Plex-Container-Size: 20' \
  -d '{"type":1,"title":"QUERY","filename":"QUERY","manual":1}'
```

// Package porndb implements The PornDB integration.
//
// The generated API client lives in the openapi subpackage. It is produced
// with github.com/ogen-go/ogen from the gitignored, repaired spec at
// specs/porndb/porndb-specs.fixed.json. `make regenerate` downloads the public
// upstream spec, repairs it, and regenerates the client (see
// specs/porndb/README.md). Those files are generated; do not edit.
package porndb

//go:generate go tool ogen -clean -package openapi -target ./openapi ../../../specs/porndb/porndb-specs.fixed.json

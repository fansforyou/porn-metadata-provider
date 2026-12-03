// Package porndb implements The PornDB integration.
//
// The PornDB API client (oas_*_gen.go) is generated with
// github.com/ogen-go/ogen from the gitignored, repaired spec at
// specs/porndb/porndb-specs.fixed.json. `make regenerate` downloads the public
// upstream spec, repairs it, and regenerates the client (see
// specs/porndb/README.md). Those files are generated; do not edit.
// Hand-written code (e.g. PornDBSource) lives alongside.
package porndb

//go:generate go tool ogen -clean -package porndb -target . ../../../specs/porndb/porndb-specs.fixed.json

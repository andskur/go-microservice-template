// Package migrations embeds the SQL migrations of this service, so the binary
// (and the scratch Docker image) can apply them with `<binary> migrate up`.
package migrations

import "embed"

// FS holds every *.sql migration in this directory (golang-migrate file names:
// NNNNNN_name.up.sql / NNNNNN_name.down.sql).
//
//go:embed *.sql
var FS embed.FS

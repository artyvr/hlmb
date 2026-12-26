// Package migrations embeds the SQL migration files into the backend binary.
package migrations

import "embed"

// FS contains the ordered up/down SQL migrations.
//
//go:embed *.sql
var FS embed.FS

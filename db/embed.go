// Package db holds the schema migrations, embedded so that the API binary
// always carries the ones it was built against.
package db

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS

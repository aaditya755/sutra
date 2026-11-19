// Package migrations holds the SQL schema files. They are embedded in the
// sutra binary and applied by `sutra migrate` (see internal/store/migrate.go).
//
// Rule: never edit a file that has been released. Add a new numbered file.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

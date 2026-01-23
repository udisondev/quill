// Package migrations содержит SQL миграции для goose.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

// Package migrations embeds the database schema and the seed data.
package migrations

import "embed"

// FS holds the goose migrations.
//
//go:embed *.sql
var FS embed.FS

// Seed is idempotent reference data, applied separately from the schema.
//
//go:embed seed/seed.sql
var Seed string

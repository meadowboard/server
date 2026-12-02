// Package store is the only place that talks to the database. It defines the
// storage interfaces the rest of the server depends on and implements them
// for PostgreSQL.
//
// Postgres-specific features are used only behind named methods here, so the
// rest of the code base stays portable.
package store

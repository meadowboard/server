// Package tenancy routes requests to the right workspace database and runs
// schema migrations across the control-plane database and every workspace
// database. Workspace data never leaves its own database.
package tenancy

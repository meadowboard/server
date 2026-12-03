// Package apiclient is the public API client generated from specs/openapi,
// using the same generator as the Go SDK. The MCP server uses it so that new
// API features reach MCP in the same change.
package apiclient

//go:generate go tool -modfile=../../tools/go.mod oapi-codegen -config oapi-codegen.yaml ../../specs/openapi/v1.yaml

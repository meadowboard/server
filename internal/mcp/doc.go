// Package mcp implements the remote MCP server served at /mcp.
//
// It reaches the rest of the system only through internal/apiclient, the
// generated public API client, so every MCP tool behaves exactly like a call
// to the public API. A depguard lint rule forbids importing any other
// internal package from here.
package mcp

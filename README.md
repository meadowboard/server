# meadowboard/server

Go backend, MCP server and the specs that define every Meadowboard contract.

Meadowboard is an open-source, agent-native project tracker: agents and apps work through one public API and MCP, and people supervise in a fast, accessible, local-first web client.

> **Pre-alpha.** Nothing here is usable yet. Not for production.

Licensed under the Apache License 2.0.

## Development

Requires Go 1.27 or newer and [golangci-lint](https://golangci-lint.run/) v2.

```sh
go build ./cmd/meadowboard   # build the server binary
go test ./...                # run the tests
golangci-lint run            # lint, including the package boundary rules
```

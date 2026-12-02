# 2. Mutation args schemas live in the OpenAPI document

Status: accepted

## Context

Every write is a named mutation, submitted as one envelope (`name`, `version`, `args`) to `POST /v1/mutations` or over the sync socket. Each mutation needs a machine-readable schema for its `args`: the server validates requests against it, the Go and TypeScript SDKs generate typed helpers from it, the MCP server turns it into tool input schemas, and `sync-core` needs the same shapes for its optimistic effects.

The SDKs generate their clients from `specs/openapi/v1.yaml` with oapi-codegen and openapi-typescript. oapi-codegen does not resolve references to other files unless each one is mapped to a separately generated Go package.

## Decision

- Each mutation's args are a component schema, `<Name>Args`, in `specs/openapi/v1.yaml`. OpenAPI 3.1 schemas are JSON Schema 2020-12, so consumers that are not OpenAPI tools can read them directly.
- `Mutation`, the request body of `submitMutation`, is a `oneOf` over `<Name>Mutation` variants with a discriminator on `name`. Each variant is the shared `MutationEnvelope` plus a fixed `name`, the accepted `version`s and a `$ref` to its args.
- Each variant carries an `x-meadowboard-mutation` extension with its scopes, events and whether it is commutative, so generators can build MCP tools and documentation without parsing prose.
- Behaviour (validation, effects, concurrency, optimistic client effect) is described on one page per mutation in `specs/mutations/<name>.md`, which points to its schema.

## Consequences

- The OpenAPI document is the only place a mutation's shape is defined, so the server, SDKs and MCP tools cannot drift apart, and no bundling step is needed before generating clients.
- `v1.yaml` grows with every mutation. That is acceptable: the args schemas are small, and the document stays valid for every generator in use.
- A new mutation touches the OpenAPI document in four places (args, variant, `MutationName`, `oneOf` and mapping). The `add-mutation` skill lists them.

# Model providers

A workspace brings its own language models. The core has one provider slot per **role**:

| Role | Used for |
|---|---|
| `embeddings` | Item embeddings for `findSimilarItems` (duplicate detection and triage). |
| `chat` | Chat completions, for features and first-party apps that need a model. |

Each slot holds one provider configuration, or none. A feature that needs a role that isn't configured is unavailable, with a clear reason (for example `search.embeddings_unavailable`), and never falls back to a provider the workspace didn't choose. The schemas are `ModelProvider` and `ModelProviderInput` in `specs/openapi/v1.yaml`.

## Kinds

| `kind` | Protocol | Roles |
|---|---|---|
| `openai_compatible` | The OpenAI-style `/chat/completions` and `/embeddings` HTTP APIs at `base_url`. This covers Ollama, vLLM, LiteLLM and most hosted providers. | `chat`, `embeddings` |
| `anthropic` | The Anthropic Messages API at `base_url`. | `chat` |

`base_url` is where the provider's API starts: for `openai_compatible` the path up to `/chat/completions` and `/embeddings` (such as `https://api.openai.com/v1` or `http://localhost:11434/v1`), and for `anthropic` the host (`https://api.anthropic.com`, which gets `/v1/messages`). It has no user info, query or fragment. The key is sent as `Authorization: Bearer` for `openai_compatible` and as `x-api-key` for `anthropic`.

New kinds are added without a schema change. A kind that doesn't offer a role is rejected for that role with `model_provider.role_unsupported`.

## Endpoints

All of them need a session of an owner or admin. Agents and apps can't read or change provider settings.

| Endpoint | Does |
|---|---|
| `GET /v1/model-providers` | Lists both slots. Each configured one is a `ModelProvider`, which never contains the API key, only `has_api_key`. |
| `PUT /v1/model-providers/{role}` | Configures or replaces the slot from a `ModelProviderInput`. The server first makes one small test request (an embedding of a short fixed text, or a one-token completion). If it fails, nothing is saved and the answer is `422 model_provider.unreachable`, with the provider's HTTP status in `detail`. |
| `DELETE /v1/model-providers/{role}` | Clears the slot. Stored embeddings stay, but are not used until a provider for the same model is configured again. |

Every change emits `model_provider.updated` or `model_provider.removed`. Their payloads have the role, kind, `base_url` and model, and never the key.

## API keys

- `api_key` is write-only. It is accepted on `PUT`, stored encrypted with the server's secret key (`MB_SECRET_KEY` in `specs/operations.md`; AES-256-GCM, bound to the workspace and role so a sealed key copied elsewhere can't be opened), and never returned, logged or included in exports or events. A server without `MB_SECRET_KEY` can't store keys: a `PUT` with `api_key` answers `422 model_provider.secret_key_missing`, and providers that need no key still work. A later version may also accept a reference to an external secret store (`api_key_ref` in `specs/data-model.md`).
- When the stored key can't be decrypted, because `MB_SECRET_KEY` was removed or changed, a `PUT` that would keep it answers `422 model_provider.api_key_unreadable`, and the admin enters the key again.
- Omitting `api_key` on a `PUT` keeps the stored key when the `kind` and `base_url` are unchanged. Otherwise the stored key is dropped, so a key is never sent to a different host than the one it was configured for.
- `null` clears the key, for providers that need none, such as a local Ollama.

## Outbound requests

- `base_url` must be `https`. Plain `http` is accepted only when the server operator allows it with `MB_MODEL_PROVIDER_ALLOW_HTTP=true`, for local models on a trusted network.
- The operator can limit the hosts that providers may use with `MB_MODEL_PROVIDER_ALLOWED_HOSTS`, a comma-separated list. When it is set, other hosts are rejected with `model_provider.host_not_allowed`. Hosted deployments set it to keep providers off private networks.
- Requests time out after 30 seconds, except chat completions with tools, which time out after 60 seconds. They never follow redirects (so a key only goes to the configured host), answers over 4 MiB are not read, and failures are retried with backoff for background jobs only.
- Chat completions with tools use the provider's own tool format: `tools` with `function` entries and `tool_calls` for `openai_compatible`, `tools` with `input_schema` and `tool_use` and `tool_result` blocks for `anthropic`. A failed or unusable answer (no message, an empty one, or one cut off by the token limit inside a tool call) has the same `detail` strings as the test request.
- The test request on `PUT` is an embedding of the text "Meadowboard connection test" (checking that the answer has a vector, of `dimensions` length when set) or a completion of it with `max_tokens: 1`. `detail` of `model_provider.unreachable` is `HTTP <status>`, `HTTP <status>, unexpected answer` or `no answer`; the provider's own answer is never passed on, since it might echo the key.
- Item text goes to the provider only for workspaces that configured one. Each workspace's settings say which provider receives its data.

## Embeddings and model changes

- Each item has at most one stored vector, which records its `model` and `dimensions` (`embeddings` in `specs/data-model.md`). Vectors are normalised to unit length. They are derived from the item and can always be computed again, so storing them is not an audited change.
- A background job, every 30 seconds, embeds the items that have no vector of the configured model, or whose vector is older than the item, in requests of up to 32 texts and at most 10 requests per workspace a round. The text is the title, a blank line and the Markdown body, cut to its first 8000 characters. When only something other than the title and body changed, the stored vector is kept and the provider isn't called. A failed request is tried again in the next round. Nothing is embedded for a workspace without an embedding provider, or whose stored key can't be opened.
- A vector is current when its `model` is the configured model and, if the configuration sets `dimensions`, has that many dimensions.
- Changing the embedding model or its dimensions makes every stored vector stale, and the job embeds every item again. While any vector of another model is left, `ModelProvider.reembed` reports `{ done, total }` (items with a current vector, and all items), and is otherwise `null`. Until it finishes, `findSimilarItems` answers `search.embeddings_unavailable`, because scores from different models can't be compared. It also answers that while no item has a current vector yet, when the workspace has no embedding provider, and when the provider fails to embed the query text.
- `findSimilarItems` compares the query with every current vector of the items the caller may see, and maps the cosine similarity `c` to the score `(c + 1) / 2`. A query by `item_id` uses the item's stored vector when it is current, and otherwise embeds the item's text, as a `text` query does. Query text is sent to the provider and not stored.
- A future first-party embedding model is just another provider configuration, with no schema change.

## Reasons

| `reason_key` | When |
|---|---|
| `model_provider.unreachable` | The test request failed. |
| `model_provider.role_unsupported` | The kind does not offer this role. |
| `model_provider.host_not_allowed` | `base_url` is not `https`, or its host is not in the operator's allow-list. |
| `model_provider.secret_key_missing` | An `api_key` was given, but the server has no `MB_SECRET_KEY` to store it with. |
| `model_provider.api_key_unreadable` | The stored key would be kept, but the server's secret key can't decrypt it. |
| `model_provider.not_found` | `DELETE` of a role that has no provider. |

Requests with an unknown role in the path answer `404 problem.not_found`, and malformed input (an unknown `kind`, a `base_url` with user info, `dimensions` for `chat`) answers `400` with the field's JSON pointer in `detail`.

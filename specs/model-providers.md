# Model providers (draft)

Status: draft for maintainer review. A workspace brings its own language models. The core has one provider slot per **role**:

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

- `api_key` is write-only. It is accepted on `PUT`, stored encrypted with the server's secret key (or as a reference to an external secret store, `api_key_ref` in `specs/data-model.md`), and never returned, logged or included in exports or events.
- Omitting `api_key` on a `PUT` keeps the stored key when the `kind` and `base_url` are unchanged. Otherwise the stored key is dropped, so a key is never sent to a different host than the one it was configured for.
- `null` clears the key, for providers that need none, such as a local Ollama.

## Outbound requests

- `base_url` must be `https`. Plain `http` is accepted only when the server operator allows it with `MB_MODEL_PROVIDER_ALLOW_HTTP=true`, for local models on a trusted network.
- The operator can limit the hosts that providers may use with `MB_MODEL_PROVIDER_ALLOWED_HOSTS`, a comma-separated list. When it is set, other hosts are rejected with `model_provider.host_not_allowed`. Hosted deployments set it to keep providers off private networks.
- Requests time out after 30 seconds, and failures are retried with backoff for background jobs only.
- Item text goes to the provider only for workspaces that configured one. Each workspace's settings say which provider receives its data.

## Embeddings and model changes

- Each stored vector records its `model` and `dimensions` (`embeddings` in `specs/data-model.md`).
- Items are embedded when they are created or their title or body changes, in a background job, from the title and the Markdown body.
- Changing the embedding model or its dimensions starts a re-embed job for every item. `ModelProvider.reembed` reports its progress. Until it finishes, `findSimilarItems` answers `search.embeddings_unavailable`, because scores from different models can't be compared.
- A future first-party embedding model is just another provider configuration, with no schema change.

## Reasons

| `reason_key` | When |
|---|---|
| `model_provider.unreachable` | The test request failed. |
| `model_provider.role_unsupported` | The kind does not offer this role. |
| `model_provider.host_not_allowed` | `base_url` is not `https`, or its host is not in the operator's allow-list. |

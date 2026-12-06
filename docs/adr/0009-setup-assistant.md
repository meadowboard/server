# 9. The setup assistant is an MCP client with its own agent per person

Status: accepted

## Context

Setting up a workspace from a conversation needs a model that can read the configuration, pick a playbook and draft a change set. External agents can already do all of this through the MCP server and its `setup_workspace` prompt. A built-in assistant should do the same for workspaces that configured a chat model, without becoming a second, privileged way into the system, and without sending item content to a third party.

## Decision

- The assistant runs in the server as an MCP client of the server's own MCP endpoint, so it has exactly the tools, schemas, error results and prompt an external agent gets. The package that runs the loop reaches the system only through that endpoint and the outbound model client.
- Each owner or admin gets their own built-in setup-assistant agent, created on first use with that person as actor and owner. Every rule about agents assumes an agent acts for its owner (event visibility, consent, ownership checks, offboarding), and a shared agent would break each of them.
- Each request runs on a token issued for that agent on behalf of the caller, with `projects:read`, `members:read` and `config:propose`, revoked when the request ends. What the assistant can do is enforced by ordinary permission checks, not by its prompt: it can read configuration and draft change sets, and a person applies them.
- The model sees a fixed list of ten configuration tools and never app tools, so it causes no outbound calls and reads no untrusted app output.
- No item content and no email address is sent to the chat provider: the token has no `items:read`, and emails are removed from member lists.
- The endpoint is stateless. The client sends only user and assistant text and receives only the final text; tool calls stay on the server, and a turn continues an earlier draft through `change_set_id`.
- A provider failure ends the request without retry and keeps any draft already saved, since drafts change nothing and are audited.

## Consequences

- New MCP tools and prompt changes reach the assistant without a second implementation.
- Owners and admins see one setup-assistant agent per person in the agent list, and can switch the assistant off for someone by disabling theirs.
- `token.issued` and `token.revoked` are the trail of who used the assistant; the conversation itself is never stored.

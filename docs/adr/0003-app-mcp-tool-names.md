# 3. App MCP tools are named with a short prefix

Status: accepted

## Context

Apps can contribute tools to the core MCP server (`specs/app-manifest.md`, `specs/mcp.md`). The core server must give every app tool a name that doesn't collide with the core tools or with another app's tools.

The obvious choice is the app's reverse-DNS id followed by the tool name, such as `com.example.files.search_files`. It is unique by construction. However, MCP clients pass tool names straight to model APIs, and the common model APIs accept only letters, digits, `_` and `-` in a tool name, with a length limit of 64 characters. A dotted name would be rejected, or silently rewritten by some clients, which breaks the link between the name a model calls and the tool the server knows.

## Decision

- An app that declares `mcp_tools` also declares `mcp_tool_prefix`: 2–16 lower-case letters or digits.
- Its tools are exposed as `<mcp_tool_prefix>__<name>`. Tool names are at most 45 characters, so a full name is at most 64.
- Core tool names never contain `__`, so they can't collide with app tools.
- The prefix is unique among the apps installed in a workspace. Installing an app whose prefix is taken is refused. An update that changes the prefix is not applied, because agents and their configurations refer to tools by name.

## Consequences

- Every tool name the server lists matches `^[a-z][a-z0-9_]{0,63}$` and works with any MCP client and model API.
- Two apps from different publishers can want the same prefix. Only one of them can be installed in a given workspace, and the admin sees why the second install fails. We accept this, because it is rare and because short, readable names help models choose tools.
- An app author can't rename the prefix after publishing without asking admins to uninstall and reinstall the app.

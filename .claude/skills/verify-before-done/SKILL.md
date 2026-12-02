---
name: verify-before-done
description: Use before saying a Meadowboard task is done, pushing, or marking a PR ready: run the checks and show the evidence.
---

# Verify before done

"Done" means proven, not believed. Never claim a change works without the output that shows it.

## Checklist

1. **Tests.** Run the full suite for each package you touched and paste the summary line into the PR. If anything was skipped, say so and why.
2. **Lint and types.** Server: `go vet ./...` and `golangci-lint run` (includes the depguard rule for `internal/mcp`). Web: `pnpm lint` and `pnpm typecheck`.
3. **Contracts.** If you touched an endpoint, event or mutation, the contract tests ran against the spec and passed.
4. **Generated code is current.** Regenerate (`internal/apiclient`, types) and confirm `git diff --exit-code` shows nothing left to regenerate.
5. **Web UI changes.** axe-core and Playwright keyboard tests pass. Take screenshots at 390px and 1280px wide, in light and dark, in `en` and the pseudo-locale, and look at them. Attach them to the PR.
6. **Localisation.** No new hard-coded strings; new keys exist in `en` only.
7. **Diff review.** Read your own `git diff` top to bottom. Remove debug output, commented-out code and unrelated changes.
8. **Commits.** Conventional Commits. Agents don't add `Signed-off-by:` (AGENTS.md section 7).
9. **PR description** has every section from AGENTS.md section 7, including "Manual a11y check needed" when UI changed, and new dependencies with licenses.

If any step fails, the task is not done. Fix it or report exactly what is still failing.

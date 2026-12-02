---
name: test-first
description: Use when adding a feature or fixing a bug in Meadowboard code: write the failing test first, then the smallest change that makes it pass.
---

# Test first

Every behaviour change starts with a test that fails for the right reason. This keeps agent-written code honest: the test is the evidence that the change does what the PR says.

## Steps

1. **Find the contract.** Read the relevant part of `specs/` (server) or the pinned specs release (other repos). If the behaviour is not in a spec, stop: the spec change comes first (AGENTS.md rule 1).
2. **Write the test.** Pick the lowest level that proves the behaviour:
   - Go domain logic: a table-driven case in `internal/domain/..._test.go`.
   - Persistence, events, outbox: an integration test against real Postgres (testcontainers). Never mock the database.
   - HTTP and events: a contract test validated against the spec.
   - Web: a Vitest unit test; for UI, a Playwright keyboard test plus axe-core.
   - Bug fix: a test that reproduces the reported bug.
3. **Run it and watch it fail.** Read the failure message. It must fail because the behaviour is missing, not because of a typo, missing import or broken fixture. Fix the test until it fails for the right reason.
4. **Make it pass with the smallest change.** No extra features, no speculative options.
5. **Run it again, then the neighbouring tests** in the same package to catch regressions.
6. **Refactor** only while green, and re-run after each step.
7. **Commit** test and implementation together. Agents don't add `Signed-off-by:`; the maintainer's sign-off is added at squash merge (AGENTS.md section 7).

## Rules

- Never weaken, skip or delete a test to get green. If a test is wrong, fix it in a separate commit and say why in the PR.
- A test that passed on the first run proves nothing. Break the code on purpose once to see it fail, then restore.
- Tests use injected clocks and ID generators, never `time.Now()` or random UUIDs directly.
- Name tests after behaviour (`TestMoveItem_RejectsArchivedTarget`), not after functions.

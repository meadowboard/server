---
name: systematic-debugging
description: Use when a test fails, a build breaks or something behaves unexpectedly in Meadowboard: find the root cause with evidence before changing code.
---

# Systematic debugging

Guessing at fixes wastes time and hides real bugs. Find the cause first, then fix it once.

## Steps

1. **Read the whole error.** Full message, stack trace, the failing assertion's expected and actual values. Note the exact command that failed.
2. **Reproduce it reliably.** Re-run only the failing test (`go test ./internal/x -run TestName -count=1`, `pnpm vitest run path -t name`, `pnpm playwright test file --grep name --trace off`). If it is flaky, run it 20 times and record the failure rate before doing anything else.
3. **Check what changed.** `git diff`, `git log -p -5`, and the pinned specs version. Most failures come from the last change.
4. **Form one hypothesis** and write it down in one sentence: "X fails because Y."
5. **Test the hypothesis with evidence**: a log line, a debugger, a smaller test, a SQL query against the test database. Do not change production code yet.
6. **If the hypothesis is wrong, go back to step 4.** Do not stack speculative fixes.
7. **Fix the root cause**, not the symptom. Add a regression test that failed before the fix (see the `test-first` skill).
8. **Remove debug output** before committing.

## Stop and ask the maintainer when

- Three hypotheses in a row were wrong.
- The fix would touch a spec, a migration, auth, permissions, tenancy, sync filtering or confidential items (AGENTS.md section 8).
- The only way to green is to loosen a test.

## Meadowboard-specific suspects

- Event or outbox row missing: the write did not go through the store transaction helper.
- Item leaking to a client or webhook: a permission filter is missing on the sync or delivery path. Treat as a security bug.
- Test passes alone, fails in the suite: shared database state, missing per-test workspace database, or an unfrozen clock.
- Web test flaky: missing `await` on a sync-core promise, or a focus assertion before the DOM settled.

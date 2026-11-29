---
name: fix-bug
description: Fix a bug in Gloski by reproducing it first, finding the cause from logs, and proving the fix. Use when something is reported broken, flaky, hanging or wrong, or when a device or agent misbehaves.
---

# Fix a bug

The owner's main pain is "I want to do a task and some random issue blocks
me". A fix that was never reproduced tends to fix something else.

## Steps

1. **Reproduce it** on a scratch master (`live-test` skill), in the browser if
   it is a UI report (`ui-test` skill). Write down the exact steps. If you
   cannot reproduce it, say so and say what you tried; do not guess a fix.
2. **Find the cause, not the symptom.** Get the trace ID of the failing action
   and read what the master and the agent did (`trace-request` skill). Check
   the device's `offline_reason` and `POST /api/devices/<id>/diagnose` for
   connection problems.
3. **Write a test that fails for this reason**: Go tests beside the package,
   frontend tests in `web/tests/`. If a test is not practical (timing, a real
   device), keep the live reproduction steps as the check.
4. **Fix it at the cause**, with the smallest change. Prefer the general repair
   that already exists (restart, reinstall) over a new mechanism for this one
   case. Do not add a fallback that hides the failure.
5. **Make the failure plain.** If the user can still hit this state, the
   message must say what happened and what to do, on the API and on the page.
6. **Prove it**: the new test passes, the reproduction no longer fails, and the
   `verify` skill is clean.
7. If this kind of mistake has happened before, add a rule to
   `.agents/skills/review-changes/checklist.md`. Add a pitfall to `AGENTS.md`
   if another agent could walk into it.

## Report

Cause in one or two sentences, what changed, how it was proven, and anything
you could not check.

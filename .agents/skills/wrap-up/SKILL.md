---
name: wrap-up
description: Close a piece of Gloski work so the next agent or session can pick it up - update AGENTS.md, the docs and the plan, and report what is and is not done. Use at the end of a task or session, before handing off, or when asked to "update the notes" or "save the state".
---

# Wrap up a piece of work

`AGENTS.md` is the project's shared memory. Another agent, in another harness,
starts from it with none of this conversation. Knowledge kept anywhere else
(a tool's private memory, the chat) is lost.

## Steps

1. Stop what you started: `scripts/live.sh down`, and any dev server.
2. `git status --short`: know exactly what you changed. Leave other agents'
   files alone.
3. Update `AGENTS.md`, editing in place rather than appending a diary:
   - **Current state**: what is built, what is not committed or pushed, with
     today's date. Remove lines that are no longer true.
   - **Owner's priorities and preferences**: any new decision or correction the
     owner gave, in their terms, with the reason.
   - **Pitfalls already hit**: a trap that cost you time and would cost the
     next agent too.
   - **Known gaps**: something found but not fixed.
4. Update the docs the change made untrue (the documentation checklist in
   `CONTRIBUTING.md`), and the status of the plan in `docs/wip/` if there is one.
5. If a procedure changed, change its skill in `.agents/skills/`. If a mistake
   recurred, add it to `review-changes/checklist.md`.
6. Do not commit or push unless the owner asked (`commit` skill).
7. Report: what was done and verified, what was not verified, what is left,
   and any decision the owner needs to make.

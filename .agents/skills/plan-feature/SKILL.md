---
name: plan-feature
description: Settle the design of a larger Gloski change with the owner and write the plan before building. Use for a new feature, a change that touches several subsystems, or anything from the roadmap; not for a small fix.
---

# Plan a larger change

The owner settles design in short question-and-answer rounds and wants a
written plan before a large build. The owner also wants decisions, not menus.

## Steps

1. Read the current state first: `AGENTS.md`, `docs/wip/goals.md`,
   `docs/wip/roadmap.md`, any existing plan in `docs/wip/` for this area, and
   the code the change touches (`docs/where-to-change-what.md` says where).
2. Decide everything you can work out yourself: the simplest approach that
   covers the failure cases at hand. Leave rare cases out until they happen.
3. Ask only what cannot be worked out, a few short questions per round, each
   with your recommendation first. One or two rounds, not a questionnaire.
4. Write the plan to `docs/wip/<name>-plan.md` (the folder is gitignored):
   - **Goal**: the problem in the owner's words.
   - **Decisions**: what was decided with the owner, with the date.
   - **Design**: numbered, short; what changes on the master, the agent, the
     protocol, the database and the dashboard.
   - **Failure cases**: what happens when the device is offline, the agent is
     old, the master restarts midway.
   - **Steps**: batches that each leave `main` working and can be committed
     alone, each with how it will be verified live.
   - **Not doing**: what was left out on purpose.
5. Get the owner's go-ahead on the plan, then build batch by batch. Keep the
   plan's status section current, and move what was built into `docs/` (which
   documents only what exists).

## Standing decisions - do not reopen in a plan

Master owns the agent lifecycle; agents are deployed only from the dashboard;
no SSH fallback for actions; no offline alerts; no hardening unless asked;
agents under `/tmp` and no systemd on devices; Podman only. The full list and
the reasons are under "Owner's priorities and preferences" in `AGENTS.md`.

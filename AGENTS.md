Read `PROJECT.md` first. It describes the project **as it is now**: design, scope, status,
next steps. It is the plan.

`DECISIONS.md` is **history, not the plan**. Read it only when you need to know *why*
something is the way it is or how it got there. Never act on an entry whose status is not
**Current**; if `PROJECT.md` and `DECISIONS.md` disagree, `PROJECT.md` wins (and tell me
about the mismatch).

Be careful - PROJECT.md was AI generated, so its not necessarily fully true, but main ideas
are correct.

- When a decision is made or changed: add a new entry to `DECISIONS.md` (mark any entry it
  replaces as `Replaced by D-xx`, never delete it) **and** update `PROJECT.md` so it shows
  the new current state. Do both in the same session as the work.
- `PROJECT.md` stays short and current: no history, no commit lists (use `git log`).
- Never read or serve `~/.pi/agent/auth.json`. Never store API keys.
- `proxy/` is a spike;
- I'm learning: explain unfamiliar patterns in 1–2 lines.
- Looking for a PDF or research doc? Start at `research/map-pdf.md`; add new PDFs to it.
- Knowledge base: `wiki/`. For questions about what is known, what happened, why, or
  what changed, start at `wiki/index.md`, check code/git where it's about code, and file
  new findings back. After new research, runs, bugs or decisions, update it in the same
  session. Rules: `wiki/RULES.md`.

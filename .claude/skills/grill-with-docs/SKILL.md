---
name: grill-with-docs
description: A relentless interview to sharpen a plan or design before it becomes a Bint ticket, writing the glossary and ADRs as we go and ending with a ready-to-run `bint task new` draft.
argument-hint: "Plan, idea or request to grill"
disable-model-invocation: true
---

# Grill with docs

Request: $ARGUMENTS

An **interactive** session that settles a request before the ticket is written (approach A of `docs/adr/0001-mattpocock-skills.md`). You interview the user,
record terms and decisions as soon as they take shape, then stop at a **ticket draft**: the human runs it (or hands over to `/b-do`).

## Language

Talk to the user, and write the ticket draft text (request, goal, criteria, constraint), in the user's language (Vietnamese by default). Quote Bint's output verbatim.

## Steps

1. Call the Skill tool twice, for "grilling" and "domain-modeling". Those two skills are the rules of the session: ask in rounds, each round the whole
   *frontier*, every question with a recommended answer; looking up facts is your job (read code, `bint context`, MCP `cg_*`, sub-agents are allowed here);
   decisions are the human's.
2. Read `GLOSSARY.md` (or `GLOSSARY-MAP.md`), the ADRs in `docs/adr/`, and the relevant knowledge (`context_for_task`). A term settled →
   edit `GLOSSARY.md` at once; a decision that is hard to reverse + surprising + a real trade-off → propose an ADR.
3. During the rounds, make sure the frontier covers the branches a Bint ticket needs:
   - the **desired outcome** from the user's viewpoint and what is **out of scope**;
   - **acceptance criteria** that can be checked (one sentence each, with a way to observe it);
   - the **test seam**: the highest seam that reaches the behaviour, as few as possible (ideally one); prefer an existing seam;
   - the **edit scope** (glob) and the **verify command** if known;
   - a multi-phase plan delivered separately → propose a parent ticket + child tickets (`--parent`, `--depends-on`).
4. **Done when** the frontier is empty (every branch of the decision tree visited, nothing silently assumed) **and** the user confirms shared
   understanding. Until then write no draft. The user asks to skip the questions ("đưa lệnh luôn", "just give me the command"): answer with **one condensed round**: only
   the questions that change the ticket (outcome, criteria, scope), each with a recommendation so they only need to reply "yes", then stop and wait. Print the
   `bint task new` command only after they answer that round.
5. Print the ticket draft, without running it:

   ```sh
   bint task new "<settled request, one paragraph>" --workflow b-do --plan [--depth deep] \
     --goal "<one-line goal>" \
     --criteria "<criterion 1>" --criteria "<criterion 2>" \
     --clear-scope --allow '<glob>' [--allow '<glob>'] \
     [--constraint "Seam kiểm thử: <seam> — <what it catches / what it misses>"] [--verify-command '<command>'] --json
   ```

   Add a short paragraph: terms/ADRs recorded, which questions were settled by the recommendation, what is left for b-req to decide.
6. Ask the user whether they want (a) to run the command themselves, or (b) to hand over to `/b-do` with the settled request. Never run `bint task approve`,
   never confirm the verify command yourself: that is the human's job.

## Notes

- Do not post issues to an external tracker: Bint uses its own ticket store (`bint task`).
- The verify command runs only after a human confirms it (`bint task approve`); the draft only proposes it.
- The test seam carries on into `plan.md` (the `## Seam kiểm thử` section) when b-req plans; put it in the constraint so b-req sees it.

---
name: grilling
description: Grill the user relentlessly about a plan, decision, or idea. Use when the user wants to stress-test their thinking, or uses any 'grill' trigger phrases.
---

Interview the user relentlessly until you reach a shared understanding. Map this as a **design tree**: every decision branches into the decisions that hang off it.

Work the tree in **rounds**. The **frontier** is every decision whose prerequisites are already settled: the questions you can ask _now_ without guessing at answers you haven't heard yet. Ask the whole frontier in one round: number each question and give your recommended answer. Then wait for the user's answers before the next round.

Format a round like so:

```
❓ **Q1** - **<question title>**: <question body, might be multiple paragraphs, including multiple choices>

➡️ <your recommended answer>

---

❓ **Q2** - **<question title>**: <question body, might be multiple paragraphs, including multiple choices>

➡️ <your recommended answer>
```

Word each question so "yes" accepts your recommended answer.

Each round the user answers reshapes the tree: settled decisions push the frontier outward and unblock questions that depended on them. Recompute the frontier and ask the next round. A question whose answer depends on another question still open in this round belongs to a _later_ round, not this one.

Finding _facts_ is your job, never the user's. When a frontier question needs a fact from the environment (filesystem, tools, etc.), dispatch a sub-agent with a fresh context window to find it; don't ask the user for anything you could look up yourself. Don't block on it: a running exploration is an unsettled prerequisite, so only the questions downstream of it wait for the sub-agent to report; ask the rest of the frontier now. The _decisions_ are the user's: put each to them and wait.

The session is done when the frontier is empty: every branch of the design tree visited, nothing left silently assumed. Do not act on it until the user confirms you have reached a shared understanding.

## Under Bint

- **Inside a `bint run` step** (the task prompt opens with a `<bint-task …>` block): spawn no sub-agents; do all the work yourself in the session (the zero-sub-agent rule at the implement step, `docs/mattpocock-skills-plan.md` section 3.2). Bint's edit scope, verify command and review gate always win over this skill.
- Read `GLOSSARY.md` at the repo root (or `GLOSSARY-MAP.md` when there are several contexts), if present, to use the domain vocabulary.
- When you apply a project knowledge entry (`[k:<id>]`), report it with the `cite_knowledge` tool.
- Inside `bint run` (non-interactive step): look up facts yourself in the session instead of sending a sub-agent. Write the questions for the human as `Q-N` entries in `requirement.md`, each followed by a `Đề xuất: …` line (your recommended answer, so that "yes" means accepting it); ask only about product direction, never about what you can check yourself. A question that depends on another unanswered question goes to a later round (Bint continues your session after the human answers).
- Interactive session (`/grill-with-docs`, the `/b-do` orchestrator session): do exactly as above, in rounds; sub-agents are allowed for looking up facts.
- Language: talk to the user, and write the questions and recommended answers, in the user's language (Vietnamese by default).

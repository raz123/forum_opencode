# Live debate provenance — `reason-moral-truths-live`

This is the first debate run end-to-end with real language models through the
Go Forum engine. It is **not** historical Debate 05: the motion text is the
same, but it is a new session with new agents, a new scope and no continuity
with the missing Python-era session. Debate 05 remains
`continuation_pending_missing_source_state` in
[`../05-reason-moral-truths/record.json`](../05-reason-moral-truths/record.json).

## How it was run

- Engine: this repository, `forumctl create` + `forumctl run --agents …`.
- Agents: provider `command` via [`../../scripts/opencode_agent.py`](../../scripts/opencode_agent.py),
  which feeds the protocol packet to the locally installed OpenCode CLI
  (`opencode run --archived --format json -m <model>`) in an empty scratch
  directory, tells the model not to use tools, extracts one JSON object, and
  validates its shape locally. The Forum engine then applies its normal
  protocol validation.
- Per-agent isolation: each call runs in a fresh temporary directory; the
  model only sees the packet the engine builds for its side (its own previous
  submission, the opponent's previous-round submission, no current-round
  opponent text, no other ballot).
- Budget: 3 rounds, rubric `logical` (logic 60%, rebuttal 20%, evidence 10%,
  intellectual honesty 10%). No early termination: only FOR set
  `request_end=true` in round 3, so the debate closed at `max_rounds=3`.

## Which model produced what

| Phase | FOR | AGAINST |
|-------|-----|---------|
| Rounds 1–3 submissions | `opencode/deepseek-v4.1-flash-free` | `opencode/muse-ember-1.1-free` |
| Independent ballots | `opencode/deepseek-v4.1-flash-free` | `opencode/muse-ember-1.1-free` |
| Ratification | `opencode/flint-v1.1-free` *(substitute)* | `opencode/nemotron-3.5-lightning-free` *(substitute)* |

Evidence review was performed by the engine's default automated reviewer
(`agents.UnreviewedReviewer`), not by a model or a human fact-checker. All 28
evidence entries were therefore recorded as `unreviewed` with reviewer
`neutral-reviewer-unavailable`.

### Why the ratification models were substituted

At `2026-12-30T06:17:50Z`, immediately after the ballots were committed and
ratification opened, both original models (and several other free models)
returned `Free usage limit reached`. The ratification step failed as a pair;
per the engine's atomic-pair rule no ratification was committed and the
session stayed in `RATIFICATION` with the verdict intact. Quota-available
models were probed, and the two that responded were used to produce the
ratification answers, which were submitted with `forumctl ratify`. The
`config.agents` metadata still names the original models, so this file is the
authoritative record of the substitution.

## Result

| Item | Value |
|------|-------|
| Rounds | 3 of 3 |
| Evidence entries | 28 (10 + 10 + 8); all `unreviewed` |
| Votes | FOR 1, AGAINST 1, TIE 0 → `split` |
| Normalized scores, FOR evaluator | FOR 73.00, AGAINST 85.00 (vote AGAINST) |
| Normalized scores, AGAINST evaluator | FOR 70.00, AGAINST 64.00 (vote FOR) |
| Average scores | FOR **71.50**, AGAINST **74.50** |
| Winner / basis | **AGAINST** / `average_scores_tiebreak` |
| Dissent | `AGAINST` (the AGAINST-side evaluator voted FOR) |
| Ratification | FOR accepted, AGAINST rejected |
| Final outcome | **ONE_SIDED_RATIFICATION** |

Both evaluators voted against their own assigned side. The 1–1 split was
decided by the 3.00-point average-score margin (71.50 vs 74.50 on the 0–100
scale), so the verdict is a score tiebreak, not consensus. Arithmetic was
re-verified independently against the stored ballots and the `logical`
weights.

### Operator notes on the ratification text

- The FOR ratification accepts the verdict and notes that its own ballot also
  voted AGAINST.
- The AGAINST ratification rejects the verdict. Its explanation is stored
  verbatim as the agent's response. One sentence in it claims the 74.5–71.5
  score discrepancy is "inconsistent with the actual ballot contents"; that
  claim is incorrect — the averages follow exactly from the four weighted
  ballot scores above. Its complaint that the verdict "records dissent from
  AGAINST" misreads the `dissent` list, which names the dissenting
  *evaluator* (`AGAINST`, whose ballot voted FOR), not a dissenting side.
  Rejection is permitted regardless of the explanation's accuracy, and the
  engine recorded it as submitted.

## Files

- `sessions/reason-moral-truths-live/config.json`, `state.json` — frozen
  configuration with `config_hash`, and the full state including raw
  submission payloads, evidence ledger, ballots, verdict, ratifications and
  audit trail.
- [`transcript.md`](transcript.md) — human-readable export.
- [`export.json`](export.json) — machine-readable export.
- [`record.json`](record.json) — structured summary of this debate.

## Limits

- One debate, three rounds, two free-tier models with their default sampling
  settings; nothing here is a benchmark or a philosophical settlement.
- All evidence is unverified philosophical citation and argument, marked
  `unreviewed`. The agents were asked not to fabricate sources; that
  instruction cannot substitute for checking editions, page numbers or
  quotations.
- The ratification answers came from different models than the rounds and
  ballots, for the quota reason above.
- During the failed ratification attempt the runner cancelled the still-running
  FOR call when the AGAINST call failed; no partial state was written.

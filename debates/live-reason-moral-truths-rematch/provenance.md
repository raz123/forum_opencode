# Live debate provenance — `reason-moral-truths-rematch`

A fresh **5-round rematch** of the live debate `reason-moral-truths-live`, on
the same motion, scope, definitions and positions, with a different pair of
models. It is **not** historical Debate 05 (which remains
`continuation_pending_missing_source_state`) and not a continuation of the
first live session.

## How it was run

- Session created `2026-12-30T06:30:38Z`; `max_rounds=5`, rubric `logical`
  (logic 60%, rebuttal 20%, evidence 10%, intellectual honesty 10%); neither
  side ever set `request_end=true`, so the debate closed at the round limit.
- Agents: provider `command` via
  [`../../scripts/opencode_agent.py`](../../scripts/opencode_agent.py) and
  the local OpenCode CLI, same bridge and rules as the first live run.
- **Models for every phase** (rounds, ballots and ratifications):
  FOR = `opencode/flint-v1.1-free`, AGAINST =
  `opencode/nemotron-3.5-lightning-free`. The first live run's models
  (`deepseek-v4.1-flash-free`, `muse-ember-1.1-free`) were still blocked by
  the OpenCode free-tier usage limit, and no substitution was needed *within*
  this session.
- Evidence review: default automated reviewer (`agents.UnreviewedReviewer`),
  no external verification. All 36 entries were recorded as `unreviewed`
  (reviewer `neutral-reviewer-unavailable`).

## Ballot timeout and retry (no state lost)

The first ballot attempt used the bridge's default 300 s per-call timeout.
With the full five-round transcript the ballot packet was ~98 KB, and the
ballot calls did not finish inside 300 s (the AGAINST-side first attempt also
came back with a wrong `evaluator` field). The paired ballot call failed; by
the engine's atomic-pair rule **no ballots were committed** and the session
stayed in `BALLOT` with rounds 1–5 intact. The run was resumed with a 600 s
per-call timeout (command-wrapper timeout 660 s); both ballots then committed
at `2026-12-30T06:54:51Z`, and both ratifications at `06:56:44Z`.

## Result

| Item | Value |
|------|-------|
| Rounds | 5 of 5 |
| Evidence entries | 36 (5 + 7 + 9 + 8 + 7); all `unreviewed` |
| Votes | FOR 1, AGAINST 1, TIE 0 → `split` (each evaluator voted its own side) |
| Normalized scores, FOR evaluator | FOR 62.00, AGAINST 49.00 (vote FOR) |
| Normalized scores, AGAINST evaluator | FOR 53.00, AGAINST 67.00 (vote AGAINST) |
| Average scores | FOR **57.50**, AGAINST **58.00** |
| Winner / basis | **AGAINST** / `average_scores_tiebreak` |
| Dissent | `FOR` (the FOR-side evaluator, whose ballot voted FOR) |
| Ratification | FOR rejected, AGAINST accepted |
| Final outcome | **ONE_SIDED_RATIFICATION** |

Averages were re-verified independently against the stored ballots and the
`logical` weights:

- FOR evaluator: FOR = 0.1×3 + 0.6×6 + 0.2×8 + 0.1×7 = 6.2 → 62.00;
  AGAINST = 0.1×2 + 0.6×5 + 0.2×5 + 0.1×7 = 4.9 → 49.00.
- AGAINST evaluator: FOR = 0.1×6 + 0.6×5 + 0.2×5 + 0.1×7 = 5.3 → 53.00;
  AGAINST = 0.1×6 + 0.6×7 + 0.2×6 + 0.1×7 = 6.7 → 67.00.
- Averages: FOR (62 + 53)/2 = 57.50; AGAINST (49 + 67)/2 = 58.00. Winner
  AGAINST by 0.50 points — a score tiebreak on a split vote, not consensus.

### Operator notes on the ratification text

- The FOR ratification **rejects** the verdict. It argues that a 0.50-point
  tiebreak margin should not decide a near-tie resting on unreviewed evidence.
  Its text says its own ballot scored AGAINST "50"; the engine's computed
  value for that ballot is **49.00** (4.9 × 10). The rejection is recorded
  verbatim.
- The AGAINST ratification **accepts** the verdict, noting that consensus is
  not required and that the tiebreak was computed correctly.

## Comparison with the first live run

| | `reason-moral-truths-live` (first) | `reason-moral-truths-rematch` (this) |
|---|---|---|
| Rounds | 3 | 5 |
| Models (rounds + ballots) | deepseek-v4.1-flash-free vs muse-ember-1.1-free | flint-v1.1-free vs nemotron-3.5-lightning-free |
| Votes | split 1–1 (each evaluator voted *against* its own side) | split 1–1 (each evaluator voted *for* its own side) |
| Average scores | 71.50 FOR · 74.50 AGAINST | 57.50 FOR · 58.00 AGAINST |
| Winner / basis | AGAINST · `average_scores_tiebreak` (margin 3.00) | AGAINST · `average_scores_tiebreak` (margin 0.50) |
| Ratification | FOR accepted, AGAINST rejected | FOR rejected, AGAINST accepted |
| Final outcome | ONE_SIDED_RATIFICATION | ONE_SIDED_RATIFICATION |

Same winner and same split-vote tiebreak basis in both runs; scores are not
comparable across different evaluator models. The ratifying models were
substituted in the first run (quota), so its ratification is less comparable
than its verdict.

## Files

- `sessions/reason-moral-truths-rematch/config.json`, `state.json` — frozen
  configuration (`config_hash`
  `27efdd748455f92dae40bcd1b72409eaed756f690ad63dffbb9c7f6529d3af93`) and full
  state with raw submission payloads, ledger, ballots, verdict, ratifications
  and audit trail.
- [`transcript.md`](transcript.md) — human-readable export.
- [`export.json`](export.json) — machine-readable export.
- [`record.json`](record.json) — structured summary.

## Limits

- One 5-round run by two free-tier models with default sampling settings.
  Nothing here is a benchmark or a philosophical settlement.
- All evidence is unverified citation and argument, marked `unreviewed`. The
  instruction not to fabricate sources does not substitute for checking
  editions or quotations.
- The 0.50-point margin is far below any plausible noise threshold; the
  verdict should be read as "no consensus; AGAINST edged the average-score
  tiebreak".

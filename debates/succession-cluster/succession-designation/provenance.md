# Provenance — `succession-designation`

First debate of the succession cluster: **"The Prophet Muhammad ﷺ explicitly
designated his successor."** A new Go-engine debate (3 rounds, `balanced`
rubric); not a reconstruction of any historical session.

## How it was run

- Session created `2026-12-30T06:51:55Z`; completed `07:16:56Z`.
- **Rounds and ballots:** FOR = `opencode/iceman-free`, AGAINST =
  `opencode/flint-v1.1-free`, via `scripts/opencode_agent.py` and the local
  OpenCode CLI (fresh scratch dir per call, model told not to use tools).
- **Evidence review:** default `agents.UnreviewedReviewer`. This session was
  created *before* the neutral `REVIEWER` command existed, so all 39 entries
  are `unreviewed` with reviewer `neutral-reviewer-unavailable`.
- **Claim-accuracy audit:** not in the frozen instructions (also predates
  that upgrade). The debaters did raise some challenges themselves (FOR
  corrected a source-placement issue about the Ghadir formula in
  Bukhari/Muslim; the ballots note the exchange about the `nass` threshold),
  but there was no required per-claim audit.
- **Ratification:** all `opencode/*-free` models had hit the free-tier usage
  limit by the time ratification ran. The failed ratification call committed
  nothing (state stayed in `RATIFICATION` with both ballots and the verdict
  intact). Both answers were then produced by OpenCode Go models through the
  same bridge — FOR: `opencode-go/deepseek-v4.1-flash`, AGAINST:
  `opencode-go/muse-ember-1.1` — and submitted by resuming `forumctl run`.

## Result

| Item | Value |
|------|-------|
| Rounds | 3 of 3 (FOR requested end in round 3; AGAINST did not) |
| Evidence entries | 39 (12 + 14 + 13); all `unreviewed` |
| Votes | FOR 0, AGAINST 1, TIE 1 → `split` |
| Normalized scores, FOR evaluator | FOR 71.00, AGAINST 71.00 (vote TIE) |
| Normalized scores, AGAINST evaluator | FOR 47.00, AGAINST 52.00 (vote AGAINST) |
| Average scores | FOR **59.00**, AGAINST **61.50** |
| Winner / basis | **AGAINST** / `average_scores_tiebreak` (margin 2.50) |
| Dissent | none recorded (the only non-TIE vote was for the winner) |
| Ratification | FOR accepted, AGAINST accepted |
| Final outcome | **MUTUAL_AGREEMENT** |

Arithmetic re-checked against the ballots with the `balanced` weights
(evidence 0.40, logic 0.30, rebuttal 0.20, intellectual honesty 0.10):

- FOR evaluator: both sides 0.4×7 + 0.3×7 + 0.2×7 + 0.1×8 = 7.1 → 71.00.
- AGAINST evaluator: FOR 0.4×3 + 0.3×6 + 0.2×6 + 0.1×5 = 4.7 → 47.00;
  AGAINST 0.4×3 + 0.3×7 + 0.2×6 + 0.1×7 = 5.2 → 52.00.
- Averages: FOR (71 + 47)/2 = 59.00; AGAINST (71 + 52)/2 = 61.50.

FOR's evaluator (iceman) called it a TIE despite a long FOR-friendly
rationale about presentation; AGAINST's evaluator (flint) scored both sides
low on evidence because every ledger item was unreviewed and judged the
`nass` (explicit designation) threshold strictly. Both ratifications accepted
the verdict — FOR's because its own ballot was a TIE and the average-score
tiebreak was arithmetically consistent; AGAINST's because it read the
tiebreak as a narrow win without consensus. This is the first
`MUTUAL_AGREEMENT` among the live debates; because the FOR ratification came
from a substitute model, it should not be over-read as the iceman agent
changing its mind.

## Files

- `sessions/succession-designation/config.json`, `state.json` — frozen
  configuration (`config_hash`
  `dce7ef1d30f7d091bc6c7f83566024fa6acabe502b617879fdb8d2e5efb21a16`) and full
  state with raw submissions, ledger, ballots, verdict, ratifications, audit.
- [`transcript.md`](transcript.md) — human-readable export.
- [`export.json`](export.json) — machine-readable export.
- [`record.json`](record.json) — structured summary.

## Limits

- One 3-round run by small free-tier models, ratified by different models
  after a quota cut-off; nothing here settles a historical-theological
  question.
- Every citation and hadith grading in the transcript is unverified
  (`unreviewed`); several claims in the debate concern hadith gradings and
  historical reports that require specialist checking.
- The verdict rests on a 2.50-point tiebreak margin from two very differently
  calibrated evaluators (one scored 71–71, the other 47–52).

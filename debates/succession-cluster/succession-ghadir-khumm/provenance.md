# Provenance — `succession-ghadir-khumm`

Fourth and last debate of the succession cluster: **"The events of Ghadir
Khumm establish political and religious succession rather than merely
spiritual allegiance."** A new Go-engine debate (3 rounds, `balanced` rubric),
with the claim-accuracy audit instructions in force and model-reviewed
evidence.

## How it was run

- Session created `2026-12-30T07:17:02Z` (with the Go-plan agents), started
  `07:51:18Z` after the companions debate.
- **Rounds, ballots and ratifications:** FOR = `opencode-go/deepseek-v4.1-flash`,
  AGAINST = `opencode-go/muse-ember-1.1`, via `scripts/opencode_agent.py`
  (fresh scratch dir per call, tool-less debaters, 600 s bridge timeout).
- **Evidence reviewer:** `opencode-go/glm-5.3-flash` via the `REVIEWER`
  command, with web tools enabled in the prompt. Its notes mostly say what it
  knows "from my own knowledge" and flag what it could not verify; no URLs
  are recorded. Review ran `08:04:25` → `08:24:12` (about 20 minutes for 44
  entries; all reviews are committed together at the end, so the 44
  `evidence_review` audit events share the final timestamp).
- Timeline: rounds closed `07:55:13`, `08:00:11`, `08:04:24`; debate closed
  `08:04:25`; evidence finalized `08:24:12`; ballots and verdict `08:25:46`;
  ratifications `08:25:51`. FOR set `request_end=true` in round 3, AGAINST
  did not; the debate closed at `max_rounds=3`.

## Result

| Item | Value |
|------|-------|
| Rounds | 3 of 3 |
| Evidence entries | 44 (20 + 13 + 11): reviewer 39 `supports`, 1 `contradicts`, 4 `inconclusive`, 0 `unreviewed` |
| Contradicted | `FOR-R02-E02` — attributed Tirmidhi 3712 to a report of ʿImrān ibn Ḥuṣayn with the wording "the walī of every believer after me"; the reviewer says Tirmidhī 3712 is the Ghadir report of Zayd ibn Arqam (graded ḥasan gharīb), so the entry conflates reports |
| Inconclusive | `FOR-R01-E03`, `FOR-R01-E07`, `AGAINST-R02-E06`, `FOR-R03-E02` (numbering/wording or broad characterisations the reviewer could not verify) |
| Votes | FOR 1, AGAINST 1, TIE 0 → `split` (each evaluator voted its own side) |
| Normalized scores, FOR evaluator | FOR 78.40, AGAINST 81.50 (vote AGAINST) |
| Normalized scores, AGAINST evaluator | FOR 77.00, AGAINST 76.00 (vote FOR) |
| Average scores | FOR **77.70**, AGAINST **78.75** |
| Winner / basis | **AGAINST** / `average_scores_tiebreak` (margin 1.05) |
| Dissent | `AGAINST` (the AGAINST-side evaluator, whose ballot voted FOR) |
| Ratification | FOR accepted, AGAINST rejected |
| Final outcome | **ONE_SIDED_RATIFICATION** |

Arithmetic re-checked against the `balanced` weights:

- FOR evaluator: FOR = 0.4×7.5 + 0.3×7.3 + 0.2×8.5 + 0.1×9.5 = 7.84 → 78.40;
  AGAINST = 0.4×7.8 + 0.3×8.1 + 0.2×8.4 + 0.1×9.2 = 8.15 → 81.50.
- AGAINST evaluator: FOR = 0.4×7 + 0.3×8 + 0.2×8 + 0.1×9 = 7.7 → 77.00;
  AGAINST = 0.4×8 + 0.3×7 + 0.2×7 + 0.1×9 = 7.6 → 76.00.
- Averages: FOR (78.4 + 77.0)/2 = 77.70; AGAINST (81.5 + 76.0)/2 = 78.75.

The FOR evaluator (deepseek) concluded the affirmative motion was not
established (AGAINST wins by 1.05); the AGAINST evaluator (muse) voted FOR
(77–76), so a split decided by the average-score tiebreak. FOR's ratifier
accepted the verdict; AGAINST's ratifier rejected it, arguing that its own
ballot's FOR vote should not be overturned by an average-score tiebreak. No
consensus was reached.

The single `contradicts` finding is the first time the reviewer caught a
concrete citation error in these runs: an entry conflating a Tirmidhī report
of ʿImrān ibn Ḥuṣayn with Tirmidhī 3712 (the Zayd ibn Arqam Ghadir report).

## Files

- `sessions/succession-ghadir-khumm/config.json`, `state.json` — frozen
  configuration (`config_hash`
  `7a82e25163cea4a2b4d31868a8da699d6a372c7811b4207fd5b6611335e6d0ba`) and full
  state, including the 44 reviewer notes and raw submissions.
- [`transcript.md`](transcript.md), [`export.json`](export.json),
  [`record.json`](record.json).

## Limits

- One 3-round run by two Go-plan flash models; not a ruling on the historical
  meaning of Ghadir Khumm.
- The reviewer's judgments are its own knowledge, not a citation database;
  most entries were marked `supports` without verifiable locators, and the
  one `contradicts` finding is also "from memory".
- A 1.05-point tiebreak margin from two differently calibrated evaluators
  means the verdict should be read as "no consensus; AGAINST narrowly edged
  the average score".

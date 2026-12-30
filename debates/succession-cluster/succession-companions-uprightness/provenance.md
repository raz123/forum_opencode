# Provenance — `succession-companions-uprightness`

Third debate of the succession cluster: **"The presumption of moral
uprightness of all the Prophet's companions is unjustified."** A new Go-engine
debate (3 rounds, `balanced` rubric), with the claim-accuracy audit
instructions in force and the first session whose evidence was actually
model-reviewed.

## How it was run

- Session created `2026-12-30T07:17:02Z` with OpenCode Go models; started
  `07:28:18Z` after the previous debate.
- **Rounds, ballots and ratifications:** FOR = `opencode-go/deepseek-v4.1-flash`,
  AGAINST = `opencode-go/muse-ember-1.1`, via `scripts/opencode_agent.py`
  (fresh scratch dir per call, tool-less debaters, 600 s bridge timeout).
- **Evidence reviewer:** `opencode-go/glm-5.3-flash` via the `REVIEWER`
  command, the first time the reviewer feature actually executed (the binary
  was rebuilt and smoke-tested just before this debate's review phase). The
  reviewer prompt allowed web tools; in practice its notes mostly say what it
  knows "to my knowledge" and what it could not verify, and no URLs are
  recorded. Treat "supports" as one independent model's assessment, not a
  fact-check.
- Timeline: rounds closed `07:32:51`, `07:38:20`, `07:40:47`; evidence review
  ran `07:40:47` → `07:49:51` (all reviews are committed together at the end,
  hence the 39 `evidence_review` audit events at `07:49:50–51`); ballots and
  verdict `07:51:08`; ratifications `07:51:17`. FOR set `request_end=true` in
  round 3, AGAINST did not; the debate closed at `max_rounds=3`.

## Result

| Item | Value |
|------|-------|
| Rounds | 3 of 3 |
| Evidence entries | 39 (18 + 10 + 11); reviewer: 37 `supports`, 2 `inconclusive`, 0 `contradicts` |
| Inconclusive entries | `FOR-R02-E03` (Ibn al-Salah/al-Suyuti formulations — specific passages not checked), `AGAINST-R03-E01` (an internal packet definition — not verifiable) |
| Votes | FOR 2, AGAINST 0, TIE 0 → `unanimous` (both evaluators voted FOR) |
| Normalized scores, FOR evaluator | FOR 84.50, AGAINST 81.50 (vote FOR) |
| Normalized scores, AGAINST evaluator | FOR 90.00, AGAINST 71.00 (vote FOR) |
| Average scores | FOR **87.25**, AGAINST **76.25** |
| Winner / basis | **FOR** (the presumption is unjustified) / `unanimous_vote` |
| Dissent | none |
| Ratification | FOR accepted, AGAINST accepted |
| Final outcome | **MUTUAL_AGREEMENT** |

Arithmetic re-checked against the `balanced` weights:

- FOR evaluator: FOR = 0.4×8.5 + 0.3×8 + 0.2×8.5 + 0.1×9.5 = 8.45 → 84.50;
  AGAINST = 0.4×8 + 0.3×8 + 0.2×8 + 0.1×9.5 = 8.15 → 81.50.
- AGAINST evaluator: FOR = 0.4×9 + 0.3×9 + 0.2×9 + 0.1×9 = 9.0 → 90.00;
  AGAINST = 0.4×7 + 0.3×6 + 0.2×8 + 0.1×9 = 7.1 → 71.00.
- Averages: FOR (84.5 + 90)/2 = 87.25; AGAINST (81.5 + 71)/2 = 76.25.

Both evaluators — including the AGAINST-side agent — voted FOR. The ballots
agreed that the strongest reading of the classical Sunni doctrine is a
categorical presumption of collective uprightness, that the FOR side's
Quranic reproofs (e.g. 3:152–155, 8:67–69, 24:11–20) and reports of serious
faults show it cannot be sustained as framed, and that the narrower
"defeasible default against deliberate lying" reading defended by AGAINST did
not fit the motion's wording. Both ratifications accepted the verdict.

## Files

- `sessions/succession-companions-uprightness/config.json`, `state.json` —
  frozen configuration (`config_hash`
  `c8aef304b8a6199314a260c1edd1d95d9c71ee7084edb06a8d6a1896950a1a6e`) and full
  state, including the 39 reviewer notes and raw submissions.
- [`transcript.md`](transcript.md), [`export.json`](export.json),
  [`record.json`](record.json).

## Limits

- One 3-round run by two Go-plan flash models; not a scholarly ruling on the
  status of the Prophet's companions.
- The reviewer (`glm-5.3-flash`) marked 37 of 39 entries `supports`, mostly on
  its own knowledge and without recorded URLs; only two entries were marked
  `inconclusive`. This is weaker verification than an independent fact-check
  and should not be read as confirming every verse reference or hadith
  grading.
- Several evidence entries restate the same Quranic passages or reports from
  both sides; the high supports count partly reflects well-known Qur'anic
  material that the reviewer could confirm from memory.

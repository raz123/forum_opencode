# Provenance — `succession-imamate-quran`

Second debate of the succession cluster: **"The doctrine of Imamate has
sufficient foundations in the Quran."** A new Go-engine debate (3 rounds,
`balanced` rubric), with the claim-accuracy audit instructions in force.

## How it was run

- Session created `2026-12-30T07:15:44Z` with free-model agents
  (`opencode/iceman-free` FOR, `opencode/nemotron-3.5-lightning-free`
  AGAINST). Its first round-1 attempt failed immediately on
  `Free usage limit reached`; nothing was committed (no transcript entries,
  no evidence).
- The session was resumed with OpenCode Go models through the same bridge:
  **FOR = `opencode-go/deepseek-v4.1-flash`, AGAINST =
  `opencode-go/muse-ember-1.1`** for all rounds, ballots and ratifications.
  `config.agents` is frozen and still names the originally configured free
  models; this file records the models that actually ran.
- **Evidence review did not actually run.** The queue was still using a stale
  `bin/forum` binary built before `REVIEWER` support existed, so the runner
  fell back to `UnreviewedReviewer`: all 44 entries were finalized as
  `unreviewed` within about one second (`07:27:53` → `07:27:54`). The queue
  was stopped, the binary rebuilt and smoke-tested right after this debate;
  it could not be retrofitted here because the ledger is frozen and the
  session is complete. Treat every citation in this debate as unverified.
- Timeline: rounds closed at `07:22:21`, `07:26:21` and `07:27:53`; both sides
  set `request_end=true` in round 3; ballots and verdict at `07:28:15`;
  ratifications at `07:28:18`.

## Result

| Item | Value |
|------|-------|
| Rounds | 3 of 3 (both sides requested end in round 3) |
| Evidence entries | 44 (22 + 10 + 12); all `unreviewed` due to the stale-binary bug |
| Votes | FOR 0, AGAINST 2, TIE 0 → `unanimous` |
| Normalized scores, FOR evaluator | FOR 76.00, AGAINST 81.00 (vote AGAINST) |
| Normalized scores, AGAINST evaluator | FOR 76.00, AGAINST 80.00 (vote AGAINST) |
| Average scores | FOR **76.00**, AGAINST **80.50** |
| Winner / basis | **AGAINST** / `unanimous_vote` |
| Dissent | none |
| Ratification | FOR accepted, AGAINST accepted |
| Final outcome | **MUTUAL_AGREEMENT** |

Arithmetic re-checked against the `balanced` weights:

- FOR evaluator: FOR = 0.4×8 + 0.3×7 + 0.2×7 + 0.1×9 = 7.6 → 76.00;
  AGAINST = 0.4×8 + 0.3×8 + 0.2×8 + 0.1×9 = 8.1 → 81.00.
- AGAINST evaluator: FOR = 0.4×7 + 0.3×7 + 0.2×9 + 0.1×9 = 7.6 → 76.00;
  AGAINST = 0.4×7 + 0.3×9 + 0.2×8 + 0.1×9 = 8.0 → 80.00.
- Averages: FOR (76 + 76)/2 = 76.00; AGAINST (81 + 80)/2 = 80.50.

Even the FOR-side evaluator voted AGAINST: both ballots concluded that the
Quranic passages adduced (2:124, 21:73, 32:24, 4:59, 5:55, 33:33, 42:23 and
others) support a general theme of divinely guided leadership but do not by
themselves establish the specific Twelver doctrine of twelve designated,
infallible Imams from Ahl al-Bayt — with all evidence unreviewed. The FOR
ratifier accepted the verdict, noting its own ballot had voted the same way.

## Files

- `sessions/succession-imamate-quran/config.json`, `state.json` — frozen
  configuration (`config_hash`
  `b166bc535c8248633183c1b17fa6694b4bf56b8be12404c3ba284e1b37a7d39d`) and full
  state.
- [`transcript.md`](transcript.md), [`export.json`](export.json),
  [`record.json`](record.json).

## Limits

- One 3-round run by two Go-plan flash models; no evidence verification took
  place during this session (see above).
- The 44 citations are unverified; hadith gradings and exegetical claims in
  the transcript need specialist checking.
- The unanimous vote reflects two ballots from the same small model pair, not
  a scholarly consensus.

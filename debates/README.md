# Debate records

This directory holds the debate results that carried over from the earlier
Python prototype, plus one clearly labelled demo produced by the Go engine.

## Historical results (reported by the handoff brief)

| # | Motion | Winner | Reported average scores | Record |
|---|--------|--------|-------------------------|--------|
| 02 | Modular monolith versus microservices. | FOR | 82 – 77 | [record](02-modular-monolith-vs-microservices/record.json) |
| 03 | Should engineers be prohibited from deploying code on Fridays? | AGAINST | 82.5 – 76 | [record](03-friday-deploys/record.json) |
| 04 | Full automation of software quality assurance is ultimately achievable. | FOR | 82.5 – 77.5 | [record](04-qa-automation/record.json) |
| 05 | Reason can independently establish moral truths without divine revelation. | _not decided_ | _not decided_ | [record](05-reason-moral-truths/record.json) |

### What is and is not here

- **Debates 02–04** are recorded with the winner and reported average scores
  exactly as stated in the handoff brief. The original Python prototype's
  session files, transcripts, ballots and evidence ledgers were **not present**
  in the migration environment (see `../docs/MIGRATION_ASSESSMENT.md`).
  Those fields are deliberately `null` rather than reconstructed.
- **Debate 05** is the active continuation target. Per the brief it must not
  be recreated, overwritten, extended or manufactured. Because no original
  Debate 05 session file was found, this record contains only the motion,
  scope, reported opening positions and reported opening audit from the
  brief, with `status: "continuation_pending_missing_source_state"`. No
  rounds, evidence, ballots, verdict or ratification have been invented.
  Its `transcript`, `evidence_ledger`, `ballots`, `verdict` and `ratification`
  are `null`.
- The original record in `../debates/results.json` is an aggregate summary
  for convenience. Unknown fields in every record are preserved losslessly
  by `debate.ParseLegacySummary` (tested in `tests/integration_test.go`).

## Demo debate

`sessions/demo-offline/` was produced end-to-end by the Go engine using the
deterministic offline `mock` agents (`forum demo`). It is an engine
demonstration — not a historical debate — and its evidence uses non-external
`mock://` sources reviewed honestly as `unreviewed`. Its outcome shows the
split-vote/tiebreak and one-sided-ratification paths.

## Importing an original session later

If the original Python session files become available, import them without
touching the originals:

```bash
forum --sessions sessions import-legacy /path/to/legacy-session.json --id debate-05
```

The importer preserves unknown fields and rejects conflicting frozen config
hashes rather than silently rewriting them.

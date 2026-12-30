# Debate records

This directory holds the debate results reported from the earlier Python
prototype, one clearly labelled demo and one live debate produced by the Go
engine, and the live debate's exported transcript.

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
deterministic offline `mock` agents (`forumctl demo`). It is an engine
demonstration — not a historical debate — and its evidence uses non-external
`mock://` sources reviewed honestly as `unreviewed`. Its outcome shows the
split-vote/tiebreak and one-sided-ratification paths.

## Live debates (Go engine, real models)

Two new, completed debates run through the Go engine with real language
models on the motion "Reason can independently establish moral truths without
divine revelation." — the same wording as historical Debate 05, but **not**
Debate 05 and no continuation of it. Debate 05 remains missing-source above.

### First run: `live-reason-moral-truths` (3 rounds)

- Session state: `sessions/reason-moral-truths-live/`
- Winner **AGAINST**, `average_scores_tiebreak`, average scores 74.50–71.50,
  vote `split` 1–1 (both evaluators voted against their own side)
- Ratification: FOR accepted, AGAINST rejected → `ONE_SIDED_RATIFICATION`
- 28 evidence entries, all `unreviewed` by the default automated reviewer
- Rounds and ballots: `opencode/deepseek-v4.1-flash-free` (FOR) and
  `opencode/muse-ember-1.1-free` (AGAINST); ratification answers came from
  substitute models after the free-tier quota was hit. See
  [`provenance.md`](live-reason-moral-truths/provenance.md).

Files: [`record.json`](live-reason-moral-truths/record.json),
[`transcript.md`](live-reason-moral-truths/transcript.md),
[`export.json`](live-reason-moral-truths/export.json),
[`provenance.md`](live-reason-moral-truths/provenance.md).

### Rematch: `live-reason-moral-truths-rematch` (5 rounds)

[`live-reason-moral-truths-rematch/`](live-reason-moral-truths-rematch/) is a
fresh 5-round rematch of the first run (same motion, scope and definitions;
different models; not a continuation of the first session).

- Session state: `sessions/reason-moral-truths-rematch/`
- Winner **AGAINST**, `average_scores_tiebreak`, average scores 58.00–57.50
  (margin 0.50), vote `split` 1–1 (each evaluator voted its own side)
- Ratification: FOR rejected, AGAINST accepted → `ONE_SIDED_RATIFICATION`
- 36 evidence entries, all `unreviewed` by the default automated reviewer
- Models: `opencode/flint-v1.1-free` (FOR) and
  `opencode/nemotron-3.5-lightning-free` (AGAINST) for every phase; the
  first ballot attempt exceeded the bridge's 300 s default timeout and
  committed nothing, and was resumed from `BALLOT` with a 600 s timeout. See
  [`provenance.md`](live-reason-moral-truths-rematch/provenance.md).

Files: [`record.json`](live-reason-moral-truths-rematch/record.json),
[`transcript.md`](live-reason-moral-truths-rematch/transcript.md),
[`export.json`](live-reason-moral-truths-rematch/export.json),
[`provenance.md`](live-reason-moral-truths-rematch/provenance.md).

## Importing an original session later

If the original Python session files become available, import them without
touching the originals:

```bash
forumctl --sessions sessions import-legacy /path/to/legacy-session.json --id debate-05
```

The importer preserves unknown fields and rejects conflicting frozen config
hashes rather than silently rewriting them.

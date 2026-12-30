# Migration Assessment — Discovery Before Implementation

Date: 2026-12-30
Status: Discovery completed before writing the Go implementation.

## 1. Discovery result (short version)

**No existing Python Forum repository, session files, dashboard, tests or agent
execution code were found in the migration environment or on the GitHub
account.** The only authoritative description of the earlier system available
was the Master Project Handoff brief itself. In particular, **no Debate 05
session file exists here**, so its actual on-disk phase could not be verified.

Per the brief's own guardrails, nothing was recreated or manufactured to fill
that gap: Debates 02–04 are recorded as reported summaries, and Debate 05 is
recorded as `continuation_pending_missing_source_state` with its transcript,
evidence ledger, ballots, verdict and ratification left `null`.

## 2. Discovery checklist (Part 13 of the brief)

| # | Requested item | Finding |
|---|----------------|---------|
| 1 | Locate existing Forum project | Not found. Searched home `Documents`, `Desktop`, `Downloads`, `/tmp`, `/Volumes`, and hidden project directories; searched GitHub repositories for account `raz123` (`gh repo list`, `gh api user/repos`). No forum/debate repository or project directory exists. |
| 2 | Python entry point | Not found. No Python file in the home tree contains `ratification`, `preliminary_verdict` or `evidence_review` (the only `divine revelation` matches were an unrelated Quran reader project). |
| 3 | Complete existing debate engine | Not available. No Python engine source exists in this environment. |
| 4 | Locate Debate 05 | No session file, directory, JSON record or transcript found by filename or content search (`Debate 05`, `Mu'tazilite`, motion text, `debate-05`). |
| 5 | Inspect state file and round submissions | Impossible — files absent. |
| 6 | Determine actual current phase | **Unverified.** The brief reports round 2 underway at handoff; no original state file exists to confirm it. |
| 7 | What is already completed | As reported by the brief: Debate 05 motion/scope fixed; FOR opening argument and AGAINST opening challenge submitted; neutral opening-reference audit completed; round 2 reported underway. Debates 02–04 reported completed with winners/scores. |
| 8 | What remains | For Debate 05 (per protocol, not executed here): confirm original state, finish round 2 (and any later rounds up to 10), close debate, complete independent evidence review, collect independent ballots, compute preliminary verdict, obtain ratification from both agents, export final record. For Debates 02–04: nothing — only the reported outcome exists; transcripts cannot be recovered from absent files. |
| 9 | Existing agent execution infrastructure | Not found. No Python CLI, provider adapter or agent runner available. |
| 10 | Migration plan | See section 4. Implemented as the smallest complete Go foundation with a provider-independent JSON protocol, lossless legacy import path, manual control, dashboard, automated runner and tests. |

## 3. What was preserved, and how

Because the original files were unavailable:

- **Debates 02–04** — winner and reported average scores are stored verbatim in
  `debates/*/record.json` with provenance marking them as reported summaries.
  Transcripts, ballots and evidence ledgers are `null` (not fabricated).
  Debate 03's brief text ("82.5 versus 76") does not label the sides; the record
  stores `FOR: 76, AGAINST: 82.5` (winner-high) and explicitly documents that
  assumption in `reported_average_scores_note`.
- **Debate 05** — motion, scope bullets, reported opening arguments, reported
  opening audit, and the brief's reported round-2 state are stored. The record
  explicitly says the state was not verified against original files. Nothing
  was recreated, overwritten, extended or manufactured. If original session
  files surface later, they are to be imported untouched with
  `forumctl import-legacy <file> --id debate-05`.
- **Compatibility layer** — `internal/debate/legacy.go` imports historical
  session JSON (`{config, state}` or flat) while preserving unknown top-level
  fields in both `config.json` and `state.json`, filling only missing
  metadata and rejecting conflicting frozen config hashes.
  `debate.ParseLegacySummary` round-trips historical summary records
  losslessly. Tests in `internal/debate/legacy_test.go` and
  `tests/integration_test.go` verify that loading and re-saving historical
  records loses no fields, including unknown ones.

## 4. Migration plan and what was built

This is a fresh Go implementation with continuity of historical records, not
a line-by-line port.

| Phase | Plan | Delivered |
|-------|------|-----------|
| 1 Discovery | Inspect Python prototype, Debate 05, reviews, dashboard, tests | This document. Original assets absent; recorded honestly. |
| 2 Compatibility | Go structs read historical JSON; lossless re-save | `ImportLegacySession`, extras preservation for config/state, `LegacySummary` lossless parse/marshal, historical records + tests. |
| 3 Core engine | Sessions, state machine, creation, round packets, evidence review, scoring, ballots, verdict, ratification | `internal/debate` + `internal/evidence` with explicit lifecycle, atomic JSON files, file locks, recovery from `.bak`/temp files. |
| 4 Agent integrations | Provider-independent adapters; respect provider interfaces | `internal/agents`: `Agent` interface, OpenAI-compatible Chat Completions adapter, Anthropic Messages adapter (native request/headers), subprocess `command` adapter, deterministic `mock`; concurrent runner; no hardcoded credentials. |
| 5 Dashboard | Preserve visual functionality on Go engine | `web/` + `internal/dashboard`: single-page vanilla HTML/CSS/JS dashboard served from embedded assets, full HTTP API, manual controls, exports, packet inspection, auto-run when configured. |
| 6 Testing | `go test ./...`, `go vet ./...`, `go test -race ./...`, `go build ./...` plus edge cases | Unit/integration suites cover interrupted calls, concurrent & duplicate submissions, invalid JSON, corrupt state files, restart recovery, round limits, ballot independence, ratification, evidence gates, legacy compatibility. |
| 7 Cutover | Switch default to Go after compatibility/functional checks | Go binary is the only implementation in this repo. Python fallback could not be bundled because its source was not present; original files were not modified (none existed). |

## 5. Decisions and assumptions

1. **Repository is authoritative** — where the brief and the environment
   disagree (the brief describes an existing Python project), the environment
   is reported as found: absent. No Python code or Debate 05 rounds were
   invented.
2. **Continuity without fabrication** — historical outcomes are kept with
   explicit provenance; Debate 05 is parked, not recreated.
3. **Protocol version 1.0** — documented in `docs/PROTOCOL.md`; payloads are
   plain JSON and validated strictly at the engine boundary (unknown fields and
   trailing data rejected).
4. **Phases** — the brief's lifecycle is implemented explicitly:
   `CREATED`, `ROUND_01`…`ROUND_10`, `DEBATE_CLOSED`, `EVIDENCE_REVIEW`,
   `BALLOT`, `PRELIMINARY_VERDICT`, `RATIFICATION`, `COMPLETE`. Administrative
   phases never consume rounds.
5. **Early termination** — only when both sides request it via
   `request_end: true` in the same round, and only after at least two rounds.
6. **Evidence gate** — every ledger entry needs an explicit neutral review
   (including the explicit outcome `unreviewed`) before finalization; ballots
   are rejected in every earlier phase; FOR/AGAINST may not act as reviewers.
7. **Ballot independence** — ballots are accepted only after evidence
   finalization and are hidden from side-specific views until both exist.
   Ratifications are likewise hidden from side views until both exist.
8. **Verdict integrity** — average weighted score is reported separately from
   vote status. Split votes fall back to average score and are labelled
   `average_scores_tiebreak`; they are never reported as unanimous.
9. **Persistence** — one directory per session (`config.json`, `state.json`,
   `.bak`, `.lock`); atomic temp + fsync + rename; recovery tries primary,
   backup, then leftover temp files; corrupt or tampered config is rejected.
10. **Out of scope deliberately** — Kubernetes, Redis, microservices, message
    brokers, SQLite, WASM runtime, plugin marketplace, frontend frameworks
    (per Part 11 guardrails).

## 6. Operations still required for Debate 05

These require the missing original session files and were intentionally not
performed:

1. Supply the original Debate 05 session JSON/state and round submissions.
2. Import them without modifying the originals (`import-legacy`) and compare
   the recovered phase/round against the brief's "round 2 underway".
3. Resume from the confirmed phase, preserving every existing field.
4. If round 2 is current: collect both round-2 submissions, then continue up
   to the agreed maximum or mutual early termination.
5. Close debate, conduct independent evidence review, finalize the ledger.
6. Collect both independent ballots, compute the preliminary verdict.
7. Collect both ratifications and record the honest final outcome.
8. Export Markdown + JSON and archive alongside the originals.

Because step 1 is impossible in this environment, the repository stops
honestly at the recorded handoff state rather than manufacturing a result.

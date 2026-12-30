# Forum — multi-agent debate and deliberation platform (Go)

A Go implementation of the Forum protocol described in the project handoff
brief: structured, blind multi-agent debate with neutral evidence review,
independent scoring ballots, a deterministic preliminary verdict, explicit
ratification, and a browser dashboard for manual control.

- Core engine, HTTP server, CLI and dashboard use the Go standard library
  only (`net/http`, `encoding/json`, `log/slog`, `testing`). No web framework,
  React build, database, message queue, container orchestrator or WASM runtime.
- Agents are provider-independent. They exchange documented JSON protocol
  v1.0 packets and payloads; the engine never imports an agent provider.
- Every accepted mutation is persisted atomically to per-session JSON files
  under `sessions/`. The dashboard and CLI work offline against the same
  files, and an interrupted manual debate can be resumed by a human or the
  automated runner.

> **Historical note — read before looking for the original debates.**
> The earlier Python Forum prototype and its Debate 05 session files were
> **not present** in the migration environment or on GitHub. Nothing was
> recreated or invented to fill that gap: Debates 02–04 are stored as reported
> summaries (winner and reported averages only), and Debate 05 is stored with
> `status: "continuation_pending_missing_source_state"` and null transcript,
> ledger, ballots, verdict and ratification. See
> [`docs/MIGRATION_ASSESSMENT.md`](docs/MIGRATION_ASSESSMENT.md) and
> [`debates/README.md`](debates/README.md). A later import of real legacy
> session JSON is supported losslessly with `forumctl import-legacy`.

## Quick start

Requires Go 1.24 or newer.

```bash
# Build
go build -o bin/forumctl ./cmd/forum

# Run the bundled offline demo if sessions/demo-offline is absent
./bin/forumctl demo

# Start the dashboard (manual control, no external calls)
./bin/forumctl serve --addr :8080

# Or allow automated runs from the dashboard using deterministic mock agents
./bin/forumctl serve --addr :8080 --agents agents.mock.json
```

Open <http://localhost:8080>. The checked-in `sessions/demo-offline/` session
was produced by `forumctl demo`; it is an engine demonstration with illustrative
`mock://` evidence, not a historical debate.

Run the test suite:

```bash
go test ./...
go test -race ./...
go vet ./...
```

## Repository layout

```
cmd/forum/main.go        builds the `forumctl` executable: manual CLI, runner, demo, import/export, serve
internal/debate/         state machine, validation, scoring, verdict, persistence, export, legacy import
internal/evidence/       evidence ledger and neutral review rules
internal/agents/         Agent/Reviewer interfaces, mock/OpenAI/Anthropic/command adapters, concurrent runner
internal/storage/        atomic JSON write, .bak rotation, temp-file recovery, advisory file lock
internal/dashboard/      HTTP API and embedded static dashboard handler
web/                     index.html, dashboard.js, styles.css (plain HTML/JS/CSS, embedded with go:embed)
scripts/opencode_agent.py    command-provider bridge between Forum packets and the local OpenCode CLI
sessions/demo-offline/   generated offline demo session (config.json + state.json)
sessions/reason-moral-truths-live/     live 3-round debate with real models
sessions/reason-moral-truths-rematch/  live 5-round rematch with a different model pair
debates/                 historical records (02–05), live debate exports, results.json
docs/                    PROTOCOL.md (wire protocol), MIGRATION_ASSESSMENT.md (discovery + migration plan)
tests/                   end-to-end CLI/HTTP tests and synthetic legacy fixture
agents.mock.json         offline deterministic mock agents (demo, tests)
agents.example.json      OpenAI / Anthropic provider example (credentials read from env)
agents.command.example.json  external command/stdin-stdout agent example
agents.opencode.example.json command-provider example using scripts/opencode_agent.py
```

### Live debate runs

Two completed debates on "Reason can independently establish moral truths
without divine revelation.", driven by real models through
`scripts/opencode_agent.py`. Both are new sessions, **not** a continuation of
historical Debate 05:

- `sessions/reason-moral-truths-live/` — 3 rounds; `deepseek-v4.1-flash-free`
  vs `muse-ember-1.1-free`; **AGAINST** on `average_scores_tiebreak`
  (71.50–74.50), split 1–1; FOR accepted / AGAINST rejected →
  `ONE_SIDED_RATIFICATION`; 28 entries, all `unreviewed`; substitute models
  gave the ratification answers after a free-tier quota cut-off.
- `sessions/reason-moral-truths-rematch/` — fresh 5-round rematch;
  `flint-v1.1-free` vs `nemotron-3.5-lightning-free`; **AGAINST** again on
  `average_scores_tiebreak` (57.50–58.00), split 1–1; FOR rejected / AGAINST
  accepted → `ONE_SIDED_RATIFICATION`; 36 entries, all `unreviewed`.

Details, transcripts and caveats:
[`debates/live-reason-moral-truths/`](debates/live-reason-moral-truths/provenance.md)
and [`debates/live-reason-moral-truths-rematch/`](debates/live-reason-moral-truths-rematch/provenance.md).

## Lifecycle and invariants

```
CREATED → ROUND_01 → ROUND_02 → … → ROUND_N → DEBATE_CLOSED
        → EVIDENCE_REVIEW → BALLOT → PRELIMINARY_VERDICT → RATIFICATION → COMPLETE
```

- **Frozen configuration.** Motion, scope, definitions, positions, max rounds
  (1–10, default 10), rubric, weights, instructions and recorded
  provider/model labels are hashed with SHA-256 into `config_hash`. The hash is
  verified on every load and on legacy import; tampering with `config.json`
  makes the session fail to load.
- **Rounds.** A round closes only when both sides have submitted. The engine
  then opens the next round, or `DEBATE_CLOSED` at `max_rounds`. Early close
  requires **both** sides to set `request_end: true` in the same round and the
  round number must be at least 2. Administrative phases (`EVIDENCE_REVIEW`,
  `BALLOT`, `PRELIMINARY_VERDICT`, `RATIFICATION`) never count toward the
  round limit.
- **Blind current round.** An agent's round packet contains the full transcript
  through the previous round only, plus its own prior submissions. The
  opponent's current-round submission is never included. Side-filtered views
  (`?side=FOR|AGAINST`, `--side`) hide the opponent's current-round submission
  while the round is incomplete. A duplicate submission by the same side is
  rejected.
- **Raw payload preservation.** Each accepted submission stores the original
  JSON bytes (`raw`) alongside the normalized protocol object. Original fields
  unknown to the Go structs survive round-trips in config/state files.
- **Evidence gate.** Debating agents only propose evidence. A separate neutral
  reviewer records one of `supports`, `contradicts`, `inconclusive` or
  `unreviewed` for every entry during `EVIDENCE_REVIEW`. Reviewers identifying
  as `FOR`/`AGAINST` (or variants) are rejected. The ledger must be finalized
  explicitly before voting; every entry needs an explicit outcome, and
  `unreviewed` must be used honestly rather than assuming support. Ballots are
  rejected before finalization. Finalization is one-way.
- **Independent ballots.** Both agents score both sides on the four criteria
  (0–10 each), pick `FOR`, `AGAINST` or `TIE`, and give a rationale. Ballots are
  produced concurrently by the runner without seeing each other. While only
  one ballot exists, the other side's view cannot see it. The second ballot
  computes the preliminary verdict.
- **Rubrics and deterministic scoring.**

  | Rubric    | evidence | logic | rebuttal | intellectual_honesty |
  |-----------|---------:|------:|---------:|---------------------:|
  | `balanced`| 0.40     | 0.30  | 0.20     | 0.10                 |
  | `logical` | 0.10     | 0.60  | 0.20     | 0.10                 |

  Each side's weighted average is normalized to 100 and rounded to 2 decimals
  deterministically (half-up on integer hundredths, no float accumulation
  drift). Each ballot's per-side scores are stored with the ballot; headline
  scores are the average of the two ballots' normalized scores.
- **Preliminary verdict.** The verdict reports `vote_status` (`unanimous`,
  `split`, `tied`), the vote counts, `score_leader`, `winner`, the `basis`
  (`unanimous_vote`, `unanimous_tie`, or `average_scores_tiebreak`), average
  scores and `dissent`. A split vote is resolved by higher average score and
  is explicitly labelled a tiebreak — a higher score is never presented as
  consensus. Two `TIE` ballots yield `TIE` via `unanimous_tie`.
- **Ratification.** Each side explicitly accepts or rejects the preliminary
  verdict (a rejection requires an explanation). Final outcomes are
  `MUTUAL_AGREEMENT`, `ONE_SIDED_RATIFICATION`, `DISAGREEMENT`, `TIE`
  (unanimous tie accepted by both) or `INCOMPLETE`. A partial acceptance never
  becomes mutual agreement.
- **Atomic agent execution.** The runner calls both agents concurrently and
  commits paired submissions, ballots or ratifications only after both succeed
  and validate. A failed or invalid agent call leaves the session state
  untouched, so the debate can be retried or finished manually.

Full wire format: [`docs/PROTOCOL.md`](docs/PROTOCOL.md).

## Session storage

Each session lives in `sessions/<id>/` (or `$FORUM_SESSIONS/<id>/`):

- `config.json` — frozen configuration and `config_hash` (never rewritten after
  creation; unknown fields are preserved).
- `state.json` — phase, transcript (including raw payloads), evidence ledger
  and reviews, ballots, verdict, ratifications, audit trail (unknown fields in
  `config.json`/`state.json` are preserved).
- `state.json.bak` — previous valid version, rotated on save.
- `.lock` — advisory per-session file lock held during mutations.

Writes use a temporary file, `fsync`, and atomic rename. On load, if
`state.json` is missing, corrupt or fails validation, recovery tries the
backup and then leftover atomic temp files (newest first, validating each),
restores the primary and records a `recovery` audit entry. Writes never rotate
a corrupt primary over a good backup. Mutations are serialized in-process by
an engine mutex and across processes by the per-session lock.

## Agents and providers

`agents.json` maps `FOR` and `AGAINST` to a provider configuration
(`agents.example.json` shows OpenAI and Anthropic; `agents.mock.json` is the
offline demo):

- `provider: "mock"` — deterministic offline agent for demos and tests. It
  attaches one clearly illustrative `mock://` evidence item in round 1 and is
  never represented as a real research claim.
- `provider: "openai"` — `POST {endpoint}/chat/completions`, API key read from
  the environment variable named by `api_key_env` (default `OPENAI_API_KEY`).
- `provider: "anthropic"` — `POST {endpoint}` (default
  `https://api.anthropic.com/v1/messages`), API key from `ANTHROPIC_API_KEY`.
- `provider: "command"` — runs an argv command, writes the JSON packet to its
  stdin and reads the JSON reply from stdout (`agents.command.example.json`).

`scripts/opencode_agent.py` is a ready-made command-provider bridge for the
local [OpenCode](https://opencode.ai) CLI, used for the live debate in this
repository (`agents.opencode.example.json`). For each packet it starts the
selected `opencode run --archived --format json -m <model>` call in an empty
scratch directory, instructs the model not to use tools, extracts the single
JSON object from the reply, retries up to three times on malformed output,
and validates the reply shape locally before the Forum engine's own
validation. The CLI is located via `--cli`, `$OPENCODE_CLI`, `PATH`, or the
desktop app's bundled CLI. Any model the CLI can reach may be named; the
example uses free-tier models, whose usage limits can be exhausted mid-run
(see the live-debate provenance for how the engine kept the session
consistent when ratification hit that limit).

Credentials are never stored in session files or serialized configuration.
All provider adapters enforce timeouts and reject non-JSON or protocol-invalid
replies. Agent output is schema-validated by the engine exactly like a manual
submission. Adding another provider means implementing the `agents.Agent`
interface (`Submit`, `Evaluate`, `Ratify`); the engine has no provider-specific
code.

Automated evidence review uses `UnreviewedReviewer` by default: it records
every entry as `unreviewed` with an explanation, because the runner performs
no external verification. A custom neutral `agents.Reviewer` can be supplied
by embedding the runner; automated review never fabricates support.

### Neutral reviewer command (`REVIEWER`)

An agents config may include an optional `REVIEWER` section, used by both
`forumctl run` and `forumctl serve`:

```json
"REVIEWER": {
  "provider": "command",
  "model": "opencode/nemotron-3.5-lightning-free",
  "command": ["python3", "scripts/opencode_agent.py", "--model", "opencode/nemotron-3.5-lightning-free", "--timeout", "300"],
  "timeout_seconds": 330
}
```

For every pending evidence entry the runner writes one `evidence_review`
packet (`protocol_version`, `kind`, `entry`, `instructions`) to the command's
stdin and reads one review object (`claim_id`, `outcome`, `source`, `note`,
`reviewer`) from stdout. `scripts/opencode_agent.py` handles this packet
kind too: its reviewer prompt is deliberately conservative, tells the model
it has no web access and must not use tools, prefers `inconclusive` or
`unreviewed` when it cannot verify a detail, and the bridge fixes the
`reviewer` label to `reviewer:<model>` so a model cannot mislabel who
reviewed. `BuildReviewer` rejects a reviewer command identical to either
debater's command, and a declared reviewer model equal to a debater's
declared model; the engine still rejects reviews attributed to `FOR`/`AGAINST`.
If the reviewer fails part-way, no review is committed (the ledger stays
pending). Without a `REVIEWER` section the honest `UnreviewedReviewer`
remains in use.

A model reviewer is only as reliable as its own knowledge: closed-book
verdicts about exact pages, editions, hadith gradings or quotations are
uncertain, which is why the prompt routes those to `inconclusive`. It is not
a substitute for a human or retrieval-backed check.

## CLI reference

Global option: `--sessions DIR` (or `FORUM_SESSIONS`, default `./sessions`).
Flags may appear before or after positional arguments.

```bash
forumctl demo [--id demo-offline] [--rounds 2] [--rubric balanced] [--motion TEXT]
forumctl create --id ID --motion TEXT [--scope TEXT] [--defs "a;b"]
             [--for-position TEXT] [--against-position TEXT] [--rounds N]
             [--rubric balanced|logical] [--instructions TEXT]
forumctl list [--json]
forumctl status ID [--json] [--side FOR|AGAINST]
forumctl advance ID
forumctl submit ID [--file FILE] [--side FOR|AGAINST]     # payload from file or stdin
forumctl packet ID --side FOR|AGAINST                     # print current round/ballot/ratification packet
forumctl review ID --claim-id CID --outcome supports|contradicts|inconclusive|unreviewed \
                --source REF --note TEXT [--reviewer operator]
forumctl finalize-evidence ID
forumctl ballot ID [--file FILE]
forumctl ratify ID [--file FILE]
forumctl run ID --agents agents.json                      # run remaining phases automatically
forumctl export ID [--format md|json] [--out FILE]
forumctl import-legacy FILE --id NEW_ID                   # lossless import, original untouched
forumctl serve [--addr :8080] [--agents agents.json]
```

Example manual flow:

```bash
B=./bin/forumctl
$B create --id sample --motion "Structured debate improves policy decisions." --rounds 2
$B advance sample
$B packet sample --side FOR
$B submit sample --side FOR --file for-round1.json
$B submit sample --side AGAINST --file against-round1.json
$B advance sample
# … round 2, then advance to DEBATE_CLOSED, advance to EVIDENCE_REVIEW
$B review sample --claim-id FOR-R01-E01 --outcome supports --source https://… --note "Checked."
$B finalize-evidence sample
$B ballot sample --file for-ballot.json
$B ballot sample --file against-ballot.json
$B advance sample
$B ratify sample --file for-ratification.json
$B ratify sample --file against-ratification.json
$B export sample --format md --out sample.md
$B export sample --format json --out sample.json
```

## HTTP API and dashboard

`forumctl serve` hosts the dashboard at `/` and a small JSON API under `/api`:

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/api/config` | `{auto_run}` — whether a runner is configured |
| GET | `/api/sessions` | list session summaries |
| POST | `/api/sessions` | create a session (`session_id` optional, `motion`, `scope`, `definitions`, positions, `max_rounds`, `rubric`, `special_instructions`) |
| GET | `/api/sessions/{id}?side=FOR|AGAINST` | session view (optionally blinded for a side) |
| POST | `/api/sessions/{id}/advance` | next lifecycle transition |
| GET | `/api/sessions/{id}/packet?side=FOR|AGAINST` | current agent packet for the phase (409 if none) |
| POST | `/api/sessions/{id}/submit` | submit one side's round payload |
| POST | `/api/sessions/{id}/review` | record a neutral evidence review |
| POST | `/api/sessions/{id}/finalize-evidence` | freeze the ledger and open ballots |
| POST | `/api/sessions/{id}/ballot` | submit one independent ballot |
| POST | `/api/sessions/{id}/ratify` | submit one ratification response |
| POST | `/api/sessions/{id}/run?step=` | automated run (`complete`, `round`, `evidence`, `ballots`, `ratification`); 503 when no runner is configured |
| GET | `/api/sessions/{id}/export?format=md|json` | download Markdown or JSON export |

Errors are JSON `{"error": "..."}`. Status codes: 400 validation/body errors,
404 unknown session or evidence claim, 409 phase/duplicate/incomplete-ledger
conflicts, 503 automation unavailable. Request bodies are limited to 4 MiB.

The dashboard (plain HTML/CSS/JS, no build step) lets an operator select or
create a session, start it, advance rounds and phases, pause for review,
inspect prompts/blinding, record neutral evidence reviews and finalize the
ledger, submit ballots and ratifications, trigger automated runs when a runner
is configured, and export Markdown/JSON. It shows motion, scope, definitions,
current round, agents, transcript, evidence and reviews, scorecards, votes,
the preliminary verdict and ratification outcomes. Assets are embedded into
the binary from `web/` and also match the files on disk.

When a runner is configured (`--agents`), **Pause automation** stops automatic
progression: a queued automated step is not started, an in-flight automated
request is aborted client-side (the server cancels the agent work and commits
nothing partial), and automated buttons are replaced by **Resume automation**.
Manual advance, submission, review, ballot and ratification controls stay
available while paused. The pause flag is remembered in browser storage.

## Historical records

- `debates/results.json` — aggregate index of historical records and the
  offline demo note.
- `debates/02-modular-monolith-vs-microservices/record.json` —
  winner FOR, reported scores 82–77.
- `debates/03-friday-deploys/record.json` — winner AGAINST, reported 82.5–76
  (the brief does not attach side labels to those two numbers; the record
  stores the winner-high convention and says so explicitly).
- `debates/04-qa-automation/record.json` — winner FOR, reported 82.5–77.5.
- `debates/05-reason-moral-truths/record.json` — motion, scope, reported
  opening summaries and opening audit only; status
  `continuation_pending_missing_source_state`; no rounds, evidence, ballots,
  verdict or ratification are claimed.

Unknown fields in these records are preserved by `debate.ParseLegacySummary`.
Legacy session documents (either `{"config": {...}, "state": {...}}` or flat)
can be imported without modifying the source file:

```bash
forumctl import-legacy /path/to/session.json --id debate-05
```

The import fills only missing protocol metadata, recomputes/validates the
frozen config hash, validates state invariants, preserves unknown config,
state and top-level fields, and refuses to overwrite an existing session or
accept a session id mismatch. The test fixture
`tests/testdata/legacy_session.json` is a synthetic format example, not a
recovered historical debate.

### Live debate (Go engine, real models)

`debates/live-reason-moral-truths/` records the completed live run on the same
motion text as historical Debate 05 — a new session, not a continuation or
reconstruction of it (Debate 05 stays missing-source):

| Field | Value |
|-------|-------|
| Session | `sessions/reason-moral-truths-live/` |
| Rounds / rubric | 3 of 3 / `logical` (logic 60%) |
| FOR / AGAINST in rounds and ballots | `opencode/deepseek-v4.1-flash-free` / `opencode/muse-ember-1.1-free` |
| Votes | split 1–1 (each evaluator voted against its own side) |
| Average scores | FOR 71.50, AGAINST 74.50 → winner **AGAINST**, `average_scores_tiebreak` |
| Dissent | `AGAINST` evaluator (the one whose ballot voted FOR) |
| Ratification | FOR accepted · AGAINST rejected → **ONE_SIDED_RATIFICATION** |
| Evidence | 28 entries, all `unreviewed` (default automated reviewer; no verification performed) |

The original models hit the OpenCode free-tier usage limit right after the
ballots; the failed ratification call committed nothing, and both
ratification answers were then produced by substitute models
(`opencode/flint-v1.1-free` for FOR, `opencode/nemotron-3.5-lightning-free`
for AGAINST) and submitted with `forumctl ratify`. Files:
[`record.json`](debates/live-reason-moral-truths/record.json),
[`provenance.md`](debates/live-reason-moral-truths/provenance.md),
[`transcript.md`](debates/live-reason-moral-truths/transcript.md),
[`export.json`](debates/live-reason-moral-truths/export.json).

A fresh **5-round rematch** (`sessions/reason-moral-truths-rematch/`, models
`opencode/flint-v1.1-free` vs `opencode/nemotron-3.5-lightning-free`, same
rubric, same motion/scope/definitions) reached the same winner and the same
split-vote basis, much more narrowly: 57.50 FOR vs 58.00 AGAINST (margin
0.50), FOR rejected and AGAINST accepted → `ONE_SIDED_RATIFICATION`, 36
entries all `unreviewed`. Its first ballot attempt exceeded the bridge's
300 s default timeout and committed nothing; the resumed run used a 600 s
timeout. Files:
[`record.json`](debates/live-reason-moral-truths-rematch/record.json),
[`provenance.md`](debates/live-reason-moral-truths-rematch/provenance.md),
[`transcript.md`](debates/live-reason-moral-truths-rematch/transcript.md),
[`export.json`](debates/live-reason-moral-truths-rematch/export.json).

## Testing

- `internal/debate` — lifecycle, bounds and early termination, blindness and
  packet content, submission/ballot/ratification validation, evidence review
  gate and reviewer independence, rubric/scoring determinism, verdict and
  ratification scenarios, atomic pair commits, concurrency, restart
  persistence, corrupt-state recovery, frozen-config tamper detection, legacy
  import/round-trip preservation, view masking.
- `internal/evidence` — ledger transitions, reviewer independence, duplicate
  and source-conflict detection.
- `internal/storage` — atomic writes, backup rotation, temp recovery order,
  lock serialization.
- `internal/agents` — provider adapters against local `httptest` servers,
  command/stdin-stdout agent, mock determinism, error/timeout handling,
  concurrent blind rounds and ballots, failure atomicity, evidence review.
- `internal/dashboard` — static assets, API lifecycle, status codes, manual
  workflow and automated endpoints.
- `tests` — builds the real binary and exercises manual CLI flow, early
  termination, automated mock run, demo, legacy import/resume, and a live
  `forumctl serve` instance with exported files and graceful SIGINT shutdown.

## Scope and limitations

- The dashboard/API has no authentication or TLS; it is a local operator tool.
  Bind to localhost or put it behind an authenticating proxy before exposing it.
- Evidence review is only as independent and thorough as the reviewer used.
  The default automated reviewer truthfully marks everything `unreviewed`.
- The mock provider is deterministic and illustrative only; its `mock://`
  evidence is not research and its ballots do not reflect real judgment.
- The live debate is one 3-round run by two free-tier models with every
  citation left `unreviewed` and substituted models for ratification; it is a
  demonstration of the protocol, not a settled verdict on the motion.
- No original Python Forum source, tests or Debate 05 state existed to migrate;
  see the historical note above and the migration assessment for evidence.

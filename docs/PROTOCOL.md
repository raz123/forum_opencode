# Forum Agent Protocol 1.0

The protocol is language- and provider-independent. Every agent interaction
is a documented JSON document; Go types are internal and never required by
agents. The engine validates all incoming payloads, stores the original
submitted payload alongside the normalized version, and persists state
atomically after each accepted mutation.

## 1. Lifecycle

```
CREATED
  -> ROUND_01 -> ROUND_02 -> ... -> ROUND_10
  -> DEBATE_CLOSED
  -> EVIDENCE_REVIEW
  -> BALLOT
  -> PRELIMINARY_VERDICT
  -> RATIFICATION
  -> COMPLETE
```

- Maximum rounds default to 10 and may be set 1–10 at creation. The
  configuration (motion, scope, definitions, positions, max rounds, rubric,
  weights, instructions) is frozen once created and hashed with SHA-256 into
  `config_hash`; every load verifies the hash.
- A round closes when both sides have submitted. The engine advances to the
  next round, or to `DEBATE_CLOSED` when `max_rounds` is reached, or early when
  **both** sides set `request_end: true` in the same round **and** the round
  number is at least 2. One-sided end requests do not end the debate.
- Administrative stages do not count against the round limit.
- `EVIDENCE_REVIEW -> BALLOT` happens only through evidence finalization. Every
  evidence entry must carry an explicit review outcome (including the explicit
  outcome `unreviewed`). Ballots submitted earlier are rejected.
- `BALLOT -> PRELIMINARY_VERDICT` happens automatically when the second
  independent ballot is stored.
- `PRELIMINARY_VERDICT -> RATIFICATION` happens on advance.
- `RATIFICATION -> COMPLETE` happens automatically when the second ratification
  is stored. Both independent ballots are required before ratification.
- A failure by one agent in automated execution leaves the phase and state
  untouched (paired submissions are committed atomically only after both
  agents succeed).

## 2. Round packet (engine → agent)

The engine sends a packet of kind `round`:

```json
{
  "protocol_version": "1.0",
  "kind": "round",
  "session_id": "example",
  "round": 2,
  "max_rounds": 10,
  "side": "FOR",
  "motion": "…",
  "scope": "…",
  "definitions": [],
  "position": "Defends the proposition.",
  "opponent_position": "Challenges the proposition.",
  "rubric": "balanced",
  "weights": {"evidence": 0.4, "logic": 0.3, "rebuttal": 0.2, "intellectual_honesty": 0.1},
  "special_instructions": "",
  "previous_opponent_submission": { "…round 1 submission…": "…" },
  "your_previous_submission": { "…your round 1 submission…": "…" },
  "evidence_ledger": [],
  "response_instructions": "…"
}
```

In round 1 both previous submissions are `null`. A packet **never** includes
the opponent's current-round submission: both agents work concurrently from
identical prior state, and side-specific views hide the opponent's current
submission until both exist. After both submit, the round can advance; from
round 2 onward the opponent's previous-round submission is supplied.

## 3. Submission (agent → engine)

```json
{
  "protocol_version": "1.0",
  "session_id": "debate-001",
  "round": 1,
  "side": "FOR",
  "argument": "The substantive argument.",
  "rebuttal": "Response to the opponent's previous-round submission.",
  "evidence": [
    {
      "id": "FOR-R01-E01",
      "claim": "Specific factual claim.",
      "source": "https://example.org",
      "evidence_type": "empirical"
    }
  ],
  "concessions": [],
  "questions": [],
  "uncertainties": [],
  "request_end": false,
  "improvements": []
}
```

Validation rules:

- Strict JSON object; unknown fields and trailing data are rejected.
- `protocol_version` must be `"1.0"`; `session_id` must match; `round` must
  equal the current round; `side` must be `FOR` or `AGAINST`.
- `argument` is required (non-blank). `rebuttal` may be empty in round 1.
- Each evidence item requires `claim`, `source`, `evidence_type`. `id` is
  optional and generated deterministically as `SIDE-RNN-EXX` when omitted. IDs
  must be unique within the submission and across the session evidence ledger.
- Duplicate submission by the same side in the same round is rejected.
- The exact uploaded JSON is stored in `raw` with the accepted submission.

## 4. Evidence review

Evidence proposed by debating agents enters a ledger and is reviewed only by a
separate neutral reviewer during `EVIDENCE_REVIEW` after the debate closes.
Review input:

```json
{
  "claim_id": "FOR-R01-E01",
  "outcome": "supports",
  "source": "Exact source reference checked",
  "note": "Explanation of the verification and its limits.",
  "reviewer": "operator"
}
```

- Allowed outcomes: `supports`, `contradicts`, `inconclusive`, `unreviewed`.
- `source` and `note` are required; each entry can be reviewed once.
- `reviewer` must not be `FOR` or `AGAINST` (or obvious aliases) — debating
  agents are not independent reviewers. Empty reviewer defaults to `operator`.
- Finalizing requires every entry to have a review; finalizing freezes the
  ledger. After finalization no evidence or review changes are accepted.
- The engine's default automated reviewer marks everything `unreviewed` with a
  note rather than pretending a source was verified. Custom neutral reviewers
  can implement `agents.Reviewer`.
- The ledger summary keeps unsupported/unreviewed claims visibly unverified so
  they are not presented as established fact.

### Command reviewer packet

The automated runner accepts an optional neutral `REVIEWER` in the agents
configuration. For each pending ledger entry it writes this packet to the
reviewer command's stdin:

```json
{
  "protocol_version": "1.0",
  "kind": "evidence_review",
  "entry": { "id": "FOR-R01-E01", "round": 1, "side": "FOR", "claim": "…", "source": "…", "evidence_type": "…", "review": null },
  "instructions": "You are the neutral evidence reviewer…"
}
```

and reads one review object from stdout:

```json
{
  "claim_id": "FOR-R01-E01",
  "outcome": "inconclusive",
  "source": "Immanuel Kant, Groundwork of the Metaphysics of Morals (1785), Ak. 4:428-429.",
  "note": "The attribution matches the work, but the exact page reference was not independently checked.",
  "reviewer": "reviewer:opencode/nemotron-3.5-lightning-free"
}
```

- `outcome` must be one of the four ledger outcomes. The reviewer must be
  independent: `BuildReviewer` refuses a command identical to a debater's
  command or a declared model equal to a debater's model, and the engine
  rejects reviewer names `FOR`/`AGAINST`. The reference bridge fixes
  `reviewer` to `reviewer:<model>` and auto-fills `claim_id`/`source`.
- A reviewer without web access should answer `inconclusive` for page-level,
  edition or grading details it cannot confirm, and `unreviewed` when it
  cannot assess the entry at all. A reviewer failure aborts the review pass
  without committing any review, so the pass can be retried.
- Absent a `REVIEWER` configuration the runner keeps `UnreviewedReviewer`.

## 5. Independent ballot

Sent only in `BALLOT` (after evidence finalization). A ballot packet contains
the full transcript, finalized evidence ledger, rubric and weights, and
contains **no ballot** from either agent.

```json
{
  "protocol_version": "1.0",
  "session_id": "debate-001",
  "evaluator": "FOR",
  "scores": {
    "FOR":     {"evidence": 8, "logic": 9, "rebuttal": 8, "intellectual_honesty": 9},
    "AGAINST": {"evidence": 7, "logic": 8, "rebuttal": 7, "intellectual_honesty": 8}
  },
  "vote": "FOR",
  "rationale": "Reasoning for the decision."
}
```

- `evaluator` must be `FOR` or `AGAINST`; exactly `scores.FOR` and
  `scores.AGAINST` are allowed; each criterion is 0–10; `vote` is
  `FOR`, `AGAINST` or `TIE`; `rationale` is required.
- Both ballots must exist before either is revealed. Side-specific views omit
  the opponent's ballot while only one exists. Duplicate ballots are rejected.

### Rubrics and deterministic scoring

| Criterion | Balanced | Logical |
|-----------|----------|---------|
| evidence | 40% | 10% |
| logic | 30% | 60% |
| rebuttal | 20% | 20% |
| intellectual_honesty | 10% | 10% |

```
weighted(position) = round2( (Σ weight_i * score_i) * 10 )   // 0..100
average(position)  = round2( mean of weighted(position) over both ballots )
```

## 6. Preliminary verdict

Computed deterministically once both ballots exist:

```json
{
  "protocol_version": "1.0",
  "session_id": "debate-001",
  "computed_at": "2026-12-30T00:00:00Z",
  "ballot_count": 2,
  "average_scores": {"FOR": 73.5, "AGAINST": 69},
  "votes": {"FOR": 1, "AGAINST": 1, "TIE": 0},
  "vote_status": "split",
  "score_leader": "FOR",
  "winner": "FOR",
  "basis": "average_scores_tiebreak",
  "dissent": ["AGAINST"]
}
```

- `vote_status`: `unanimous` (both voted the same side), `tied` (both voted
  `TIE`), `split` (anything else).
- If both ballots vote the same non-tie side, winner is that side
  (`basis: unanimous_vote`). If both vote `TIE`, winner is `TIE`
  (`basis: unanimous_tie`). Otherwise the higher average weighted score
  decides; equal averages produce `TIE` (`basis: average_scores_tiebreak`).
- A higher average score is never reported as unanimity: `vote_status` and
  `basis` make the difference explicit.

## 7. Ratification packet and response

After the preliminary verdict exists (both ballots present), the engine sends:

```json
{
  "protocol_version": "1.0",
  "kind": "ratification",
  "session_id": "debate-001",
  "side": "FOR",
  "motion": "…",
  "preliminary_verdict": { "…": "…" },
  "ballots": [ { "…FOR ballot…": "…" }, { "…AGAINST ballot…": "…" } ],
  "your_ballot": { "…": "…" },
  "response_instructions": "…"
}
```

Response:

```json
{
  "protocol_version": "1.0",
  "session_id": "debate-001",
  "side": "FOR",
  "accept": false,
  "explanation": "Reason for rejecting or accepting."
}
```

- Rejection requires a non-empty `explanation`. Acceptance explanation is
  optional. Duplicate responses are rejected.
- Both responses are stored before the debate completes; side views hide the
  opponent's response until both exist.

### Final outcome

| Condition | Outcome |
|-----------|---------|
| Both accept, preliminary winner is not `TIE` | `MUTUAL_AGREEMENT` |
| Both accept, preliminary winner is `TIE` | `TIE` |
| Exactly one accepts | `ONE_SIDED_RATIFICATION` |
| Neither accepts | `DISAGREEMENT` |
| Missing response (e.g. verdict absent) | `INCOMPLETE` |

Consensus is never forced, and a rejection is recorded rather than smoothed
away.

## 8. Session files on disk

```
sessions/<session_id>/
  config.json        frozen configuration (written once)
  state.json         current phase, transcript, ledger, ballots, verdict, audit
  state.json.bak     previous valid state written before each atomic replace
  .lock              advisory flock file for cross-process serialization
```

- Writes go to a temp file in the same directory, `fsync`, then rename; the
  previous valid file is kept as `.bak`. Leftover `.state.json.tmp-*` files are
  recovery candidates.
- Load verifies the config hash and state invariants; if `state.json` is
  corrupt or invalid it recovers from `.bak`, then temp files, restores the
  primary file, and logs a `recovery` audit event.
- Unknown top-level fields in historical `config.json`/`state.json` are kept
  in memory and re-emitted on save (lossless compatibility).
- Sessions can be inspected/exported as Markdown and JSON.

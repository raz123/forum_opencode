# Succession cluster (generic counsel setup)

Four 3-round Forum debates on succession and authority questions, run with
generic "FOR/AGAINST counsel" agents through the OpenCode CLI bridge. They
are new Go-engine sessions (not reconstructions of any historical session) and
served as the testbed for the claim-accuracy audit instructions and the
neutral model reviewer. The later
[`../shia-sunni/`](../shia-sunni/README.md) expert series replaces this setup
with tradition-grounded experts and pre-debate research dossiers.

| Session | Motion | Votes | Avg scores (FOR–AGAINST) | Winner / basis | Evidence review | Ratification → outcome |
|---|---|---|---|---|---|---|
| [`succession-designation`](succession-designation/) | The Prophet Muhammad ﷺ explicitly designated his successor. | FOR 0 · AGAINST 1 · TIE 1 (split) | 59.00 – 61.50 | **AGAINST** · `average_scores_tiebreak` | 39 entries, all `unreviewed` (default reviewer; predates `REVIEWER`) | FOR ✓, AGAINST ✓ → `MUTUAL_AGREEMENT` |
| [`succession-imamate-quran`](succession-imamate-quran/) | The doctrine of Imamate has sufficient foundations in the Quran. | AGAINST 2 · FOR 0 (unanimous) | 76.00 – 80.50 | **AGAINST** · `unanimous_vote` | 44 entries, all `unreviewed` (stale binary bug; no actual review) | FOR ✓, AGAINST ✓ → `MUTUAL_AGREEMENT` |
| [`succession-companions-uprightness`](succession-companions-uprightness/) | The presumption of moral uprightness of all the Prophet's companions is unjustified. | FOR 2 · AGAINST 0 (unanimous) | 87.25 – 76.25 | **FOR** · `unanimous_vote` | 39 entries: 37 `supports`, 2 `inconclusive` (glm-5.3-flash) | FOR ✓, AGAINST ✓ → `MUTUAL_AGREEMENT` |
| [`succession-ghadir-khumm`](succession-ghadir-khumm/) | The events of Ghadir Khumm establish political and religious succession rather than merely spiritual allegiance. | FOR 1 · AGAINST 1 (split) | 77.70 – 78.75 | **AGAINST** · `average_scores_tiebreak` | 44 entries: 39 `supports`, 4 `inconclusive`, 1 `contradicts` (glm-5.3-flash) | FOR ✓, AGAINST ✗ → `ONE_SIDED_RATIFICATION` |

Every debate used the `balanced` rubric (evidence 40%, logic 30%, rebuttal
20%, intellectual honesty 10%) and `max_rounds` 3. In designation and
companions, FOR set `request_end=true` in round 3 but AGAINST did not; imamate
closed with both requesting end in round 3; ghadir closed at the round limit.
Each debate has its own `record.json`, `provenance.md`, `transcript.md` and
`export.json` in its subdirectory; session state is in `sessions/<id>/`.

## Models actually used

| Debate | Rounds & ballots | Ratification | Reviewer |
|---|---|---|---|
| designation | `opencode/iceman-free` (FOR), `opencode/flint-v1.1-free` (AGAINST) | `opencode-go/deepseek-v4.1-flash` (FOR), `opencode-go/muse-ember-1.1` (AGAINST) — substitutes | none (default `UnreviewedReviewer`) |
| imamate | `opencode-go/deepseek-v4.1-flash` (FOR), `opencode-go/muse-ember-1.1` (AGAINST) | same | none in effect (stale binary; default `UnreviewedReviewer`) |
| companions | `opencode-go/deepseek-v4.1-flash` (FOR), `opencode-go/muse-ember-1.1` (AGAINST) | same | `opencode-go/glm-5.3-flash` |
| ghadir | `opencode-go/deepseek-v4.1-flash` (FOR), `opencode-go/muse-ember-1.1` (AGAINST) | same | `opencode-go/glm-5.3-flash` |

The free `opencode/*-free` pool was exhausted early in the cluster (about
07:17Z), so most rounds ran on OpenCode Go models. Where records differ from
the `agents` block frozen in `config.json`, the debate's `provenance.md` is
authoritative (notably imamate, whose config names the original free models
that never completed a round).

## Read these with care

- These were **generic counsel agents**, not tradition-grounded experts. They
  argued the two sides of each motion but did not do a research pass over
  each tradition's principal works; the Shia–Sunni expert series was built to
  fix that.
- **Evidence review coverage is uneven**: designation and imamate have no
  actual review (all `unreviewed`); companions and ghadir were reviewed by
  `glm-5.3-flash` mostly from its own knowledge, with no URLs recorded. High
  `supports` counts are not independent fact-checking. In ghadir the reviewer
  did catch one concrete misattribution (a report attributed to Tirmidhī
  3712/ʿImrān ibn Ḥuṣayn that is actually the Zayd ibn Arqam Ghadir report).
- The ballots are the two debating agents' own independent evaluations. In two
  debates both evaluators voted the same side (imamate: AGAINST; companions:
  FOR). Designation (one TIE ballot, one AGAINST) and ghadir (1–1) were split
  and resolved by small average-score margins (2.50 and 1.05 points). A verdict
  here is a protocol outcome, not a scholarly ruling.
- Claim-accuracy audit instructions were added partway through: they are in
  imamate, companions and ghadir, not in designation.

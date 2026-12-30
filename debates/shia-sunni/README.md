# Shia–Sunni expert debates

A separate debate series with a different setup from the earlier runs: a
**Shia expert agent** and a **Sunni expert agent**, each fighting from inside
their own tradition's strongest scholarship, with a **research pass** before
the debate.

Status: **running** — first slate (topics **1, 2, 4, 8**), five rounds each:
`sessions/shia-sunni-occultation`, `sessions/shia-sunni-purification-verse`,
`sessions/shia-sunni-saqifa`, `sessions/shia-sunni-muta`. Research dossiers
for all eight expert sides are in `debates/shia-sunni/*/dossiers/`.

Models for this slate (OpenCode Go plan; the free `opencode/*-free` pool was
exhausted): Shia expert `opencode-go/muse-ember-1.1`, Sunni expert
`opencode-go/qwen3.8-flash`, neutral reviewer `opencode-go/glm-5.3-flash`
(web tools enabled in the reviewer prompt). The orchestration lives in
`scripts/expert_series.py`; resolution of the propositions is a model
judgment, not a scholarly ruling.

## Why this setup

Earlier runs used generic "FOR/AGAINST counsel" agents with no tools and no
web access; all citations were later marked `unreviewed` by a closed-book
reviewer. For intra-Muslim topics that is weak: the interesting question is
not just formal logic but which primary works each tradition actually relies
on and whether the citations are accurate.

Pipeline per debate:

1. **Research pass (tools on).** Each expert researches its own tradition's
   top works on the proposition with web access (search/fetch), and produces
   a dossier: 8–15 primary works, the positions they defend, and usable
   citations with edition/volume/page or URL where found. Dossiers are kept
   with the debate records and labelled as unverified research notes compiled
   by a model.
2. **The debate.** The Shia expert and the Sunni expert argue the proposition
   in the Forum (3 rounds, balanced rubric), each citing its dossier's works.
   The expert who holds the proposition is the FOR agent on that topic; the
   other is AGAINST. From round 2 they must run a claim-accuracy audit of the
   opponent's key evidence (label each `VALID / MISSTATED / WRONG-SOURCE /
   UNVERIFIABLE-BY-ME / CONTESTED-INTERPRETATION`) and answer audits of their
   own claims next round.
3. **Neutral evidence review.** A third model checks each evidence entry,
   with web tools enabled, and records `supports` / `contradicts` /
   `inconclusive` / `unreviewed` plus what it could and could not check.
4. **Ballots and ratification** under the existing protocol (two independent
   ballots, deterministic verdict, explicit ratification by both experts).

Shared rules: argue the strongest, accurate case of your tradition; represent
both traditions and their internal diversity fairly; cite primary sources
precisely; never invent a citation; no takfir, sectarian slurs, abuse or
glorification of violence.

## Candidate topics

Positions are simplified for debate framing; both traditions are internally
diverse, and "mainstream" below means the position most commonly associated
with the classical scholarly literature, not the only one.

| # | Field | Proposition | FOR | AGAINST |
|---|-------|-------------|-----|---------|
| 1 | Aqida / history | The Twelfth Imam, Muhammad ibn al-Hasan al-Askari, was born and remains alive in occultation. | Shia expert | Sunni expert |
| 2 | Quran / tafsir | The verse of purification (Q 33:33) establishes the infallibility (ʿiṣma) of the Ahl al-Bayt. | Shia expert | Sunni expert |
| 3 | Hadith | The hadith of al-Thaqalayn establishes the religious authority of the Ahl al-Bayt alongside the Quran. | Shia expert | Sunni expert |
| 4 | History / authority | The election of Abu Bakr at Saqifa established a legitimate caliphate. | Sunni expert | Shia expert |
| 5 | History / authority | Abu Bakr, Umar, Uthman and Ali all ruled as legitimate, rightly guided caliphs. | Sunni expert | Shia expert |
| 6 | History | Fadak was Fatima's rightful property and was wrongfully taken from her. | Shia expert | Sunni expert |
| 7 | History / authority | Ali ibn Abi Talib was the most excellent of the Prophet's companions after him. | Shia expert | Sunni expert |
| 8 | Fiqh | Temporary marriage (mutʿa) is permissible in Islamic law. | Shia expert | Sunni expert |
| 9 | Hadith | The four canonical Twelver Shia hadith collections (al-Kutub al-Arbaʿa) are a reliable foundation for doctrine and law. | Shia expert | Sunni expert |
| 10 | Fiqh | The adhan should include "hayya ʿala khayr al-ʿamal". | Shia expert | Sunni expert |

Notes on the less obvious ones:

- **1** — Twelver Shia: born 255 AH in Samarra, occultation from 260 AH,
  still alive. Sunni: the Mahdi will come, but not as this figure; hadiths on
  the Mahdi (Sunan Abi Dawud, Tirmidhi, Musnad Ahmad) do not identify him as
  the Twelfth Imam; classical Sunni critics questioned many of those reports.
- **2** — The verse's first part addresses the Prophet's wives; the "Ahl
  al-Bayt" clause is read by Shia as covering the Ahl al-Kisa and the Imams
  and implying ʿiṣma; Sunni exegetes differ on the scope of "Ahl al-Bayt" and
  do not derive infallibility from the verse.
- **4 / 5** — The Shia expert is the AGAINST agent in these two, because the
  mainstream Shia position denies the legitimacy of the first three
  caliphates.
- **7** — Mainstream Sunni scholarship ranks Abu Bakr, then Umar, then
  Uthman, then Ali; a minority of Sunni scholars (and the Shia tradition)
  held Ali to be the most excellent.
- **10** — Standard Sunni adhan omits the phrase; Shia adhan includes it
  twice in the call to prayer.

### Proposed first slate (the four to run first)

**1, 2, 4, 8** — one topic per field: occultation (aqida/history), the
purification verse (Quran/tafsir), Saqifa (history/authority), and mutʿa
(fiqh). Each has a clear Shia/Sunni split, rich primary literature on both
sides, and a different FOR/AGAINST orientation (the Shia expert affirms 1, 2
and 8; the Sunni expert affirms 4).

### Not a clean two-tradition topic

Tawassul / seeking intercession is permitted in the Shia tradition and by
most classical Sunni scholarship, but rejected by the Salafi current; it is a
Sunni-internal dispute more than a Shia–Sunni one, so it is not in the table.

### Already covered by the generic "succession cluster" (old setup)

The four earlier `succession-*` debates used generic counsel agents without
the expert/research pipeline: explicit designation of a successor, Quranic
foundations of the Imamate, the uprightness of all companions, and Ghadir
Khumm as succession. They are kept as a baseline; the topics above do not
repeat them.

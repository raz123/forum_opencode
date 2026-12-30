package debate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"forum/internal/evidence"
)

// ---------------------------------------------------------------------------
// helpers

func testConfig(id string) Config {
	return Config{
		SessionID: id,
		Motion:    "Structured debate improves consequential decisions.",
		Scope:     "Institutional policy decisions with material consequences.",
		Definitions: []string{
			"Structured debate: blind simultaneous rounds with neutral review.",
		},
		MaxRounds: 3,
		Rubric:    RubricBalanced,
	}
}

func mustCreate(t *testing.T, e *Engine, cfg Config) *Session {
	t.Helper()
	s, err := e.Create(cfg)
	if err != nil {
		t.Fatalf("Create(%s): %v", cfg.SessionID, err)
	}
	return s
}

func cs(ev, logic, reb, hon float64) CriteriaScores {
	return CriteriaScores{Evidence: ev, Logic: logic, Rebuttal: reb, IntellectualHonesty: hon}
}

func subFor(sessionID string, round int, side string, requestEnd bool, ev ...EvidenceInput) Submission {
	return Submission{
		ProtocolVersion: ProtocolVersion,
		SessionID:       sessionID,
		Round:           round,
		Side:            side,
		Argument:        fmt.Sprintf("%s argument for round %d", side, round),
		Rebuttal:        "",
		Evidence:        ev,
		Concessions:     []string{},
		Questions:       []string{},
		Uncertainties:   []string{},
		RequestEnd:      requestEnd,
		Improvements:    []string{},
	}
}

func subJSON(t *testing.T, sub Submission) []byte {
	t.Helper()
	b, err := json.Marshal(sub)
	if err != nil {
		t.Fatalf("marshal submission: %v", err)
	}
	return b
}

func ballot(evaluator, vote string, forScores, againstScores CriteriaScores) Ballot {
	return Ballot{
		ProtocolVersion: ProtocolVersion,
		Evaluator:       evaluator,
		Scores: map[string]CriteriaScores{
			SideFor:     forScores,
			SideAgainst: againstScores,
		},
		Vote:      vote,
		Rationale: evaluator + " rationale for vote " + vote,
	}
}

func cloneBallot(b Ballot) Ballot {
	out := b
	out.Scores = make(map[string]CriteriaScores, len(b.Scores))
	for k, v := range b.Scores {
		out.Scores[k] = v
	}
	return out
}

func ballotJSON(t *testing.T, b Ballot) []byte {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal ballot: %v", err)
	}
	return raw
}

func ratifyJSON(t *testing.T, side string, accept bool, explanation string) []byte {
	t.Helper()
	raw, err := json.Marshal(Ratification{
		ProtocolVersion: ProtocolVersion,
		Side:            side,
		Accept:          accept,
		Explanation:     explanation,
	})
	if err != nil {
		t.Fatalf("marshal ratification: %v", err)
	}
	return raw
}

func mustAdvance(t *testing.T, e *Engine, id string, want Phase) *Session {
	t.Helper()
	s, err := e.Advance(id)
	if err != nil {
		t.Fatalf("Advance(%s): %v", id, err)
	}
	if s.State.Phase != want {
		t.Fatalf("Advance phase = %s, want %s", s.State.Phase, want)
	}
	return s
}

// submitBoth submits FOR and AGAINST for the session's current round.
func submitBoth(t *testing.T, e *Engine, id string, round int, requestEnd bool) *Session {
	t.Helper()
	for _, side := range ValidSides {
		raw := subJSON(t, subFor(id, round, side, requestEnd))
		if _, err := e.SubmitRound(id, raw); err != nil {
			t.Fatalf("SubmitRound(%s, %s, round %d): %v", id, side, round, err)
		}
	}
	s, err := e.Load(id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

// readyForBallot drives a session from CREATED through EVIDENCE_REVIEW and
// returns the engine in the EVIDENCE_REVIEW phase with every entry reviewed.
func readyForBallot(t *testing.T, e *Engine, id string, maxRounds int) *Session {
	t.Helper()
	mustAdvance(t, e, id, RoundPhaseName(1))
	for r := 1; r <= maxRounds; r++ {
		submitBoth(t, e, id, r, false)
		s := mustAdvance(t, e, id, map[bool]Phase{true: PhaseDebateClosed, false: RoundPhaseName(r + 1)}[r == maxRounds])
		if s.State.Phase == PhaseDebateClosed {
			break
		}
	}
	mustAdvance(t, e, id, PhaseEvidenceReview)
	s, err := e.Load(id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, ev := range s.State.EvidenceLedger.Entries {
		outcome := evidence.OutcomeSupports
		if ev.EvidenceType == "illustrative" {
			outcome = evidence.OutcomeUnreviewed
		}
		if _, err := e.ReviewEvidence(id, evidence.Review{
			ClaimID: ev.ID, Outcome: outcome, Source: ev.Source, Note: "checked " + ev.ID, Reviewer: "neutral-auditor",
		}); err != nil {
			t.Fatalf("ReviewEvidence(%s): %v", ev.ID, err)
		}
	}
	s, err = e.FinalizeEvidence(id)
	if err != nil {
		t.Fatalf("FinalizeEvidence: %v", err)
	}
	if s.State.Phase != PhaseBallot {
		t.Fatalf("phase after finalize = %s, want BALLOT", s.State.Phase)
	}
	return s
}

// ---------------------------------------------------------------------------
// lifecycle tests

func TestParseRoundPhase(t *testing.T) {
	for i := 1; i <= MaxRoundsLimit; i++ {
		p := RoundPhaseName(i)
		got, ok := ParseRoundPhase(p)
		if !ok || got != i {
			t.Errorf("ParseRoundPhase(%s) = %d, %v; want %d, true", p, got, ok, i)
		}
	}
	for _, bad := range []Phase{"", "ROUND_0", "ROUND_00", "ROUND_1", "ROUND_11", "ROUND_010", "round_01", "ROUND_01 ", "CREATED"} {
		if got, ok := ParseRoundPhase(bad); ok {
			t.Errorf("ParseRoundPhase(%q) = %d, true; want false", bad, got)
		}
	}
}

func TestFullLifecycleAndExport(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	fixed := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return fixed }

	cfg := testConfig("lifecycle")
	cfg.MaxRounds = 2
	s := mustCreate(t, e, cfg)
	if s.State.Phase != PhaseCreated || s.State.CurrentRound != 0 {
		t.Fatalf("initial state phase=%s round=%d", s.State.Phase, s.State.CurrentRound)
	}
	if s.Config.Weights != (Weights{Evidence: 0.40, Logic: 0.30, Rebuttal: 0.20, IntellectualHonesty: 0.10}) {
		t.Fatalf("unexpected default weights: %+v", s.Config.Weights)
	}

	mustAdvance(t, e, "lifecycle", RoundPhaseName(1))

	// Round 1: both sides submit one evidence item each.
	forSide := subFor("lifecycle", 1, SideFor, false, EvidenceInput{
		Claim: "Structured debate reduces decision reversals.", Source: "https://example.org/study-a", EvidenceType: "empirical",
	})
	againstSide := subFor("lifecycle", 1, SideAgainst, false, EvidenceInput{
		Claim: "Debate can entrench prior positions.", Source: "mock://illustrative/entrenchment", EvidenceType: "illustrative",
	})
	if _, err := e.SubmitRound("lifecycle", subJSON(t, againstSide)); err != nil {
		t.Fatalf("submit AGAINST round 1: %v", err)
	}
	if _, err := e.SubmitRound("lifecycle", subJSON(t, forSide)); err != nil {
		t.Fatalf("submit FOR round 1: %v", err)
	}
	mustAdvance(t, e, "lifecycle", RoundPhaseName(2))

	// Round 2.
	submitBoth(t, e, "lifecycle", 2, false)
	mustAdvance(t, e, "lifecycle", PhaseDebateClosed)
	mustAdvance(t, e, "lifecycle", PhaseEvidenceReview)

	// Ledger has both entries, unreviewed.
	s, _ = e.Load("lifecycle")
	if len(s.State.EvidenceLedger.Entries) != 2 {
		t.Fatalf("ledger entries = %d, want 2", len(s.State.EvidenceLedger.Entries))
	}

	// Review both entries. Reviewer "FOR" is rejected; a neutral reviewer works.
	if _, err := e.ReviewEvidence("lifecycle", evidence.Review{
		ClaimID: "FOR-R01-E01", Outcome: "supports", Source: "https://example.org/study-a", Note: "method matches", Reviewer: "FOR",
	}); !errors.Is(err, evidence.ErrInvalidReview) {
		t.Fatalf("review by FOR: got %v, want invalid review error", err)
	}
	if _, err := e.ReviewEvidence("lifecycle", evidence.Review{
		ClaimID: "FOR-R01-E01", Outcome: "supports", Source: "https://example.org/study-a", Note: "method matches", Reviewer: "neutral-auditor",
	}); err != nil {
		t.Fatalf("review FOR evidence: %v", err)
	}
	// Finalizing with a pending entry must fail and leave phase unchanged.
	if _, err := e.FinalizeEvidence("lifecycle"); err == nil {
		t.Fatal("FinalizeEvidence succeeded with a pending entry")
	}
	if _, err := e.ReviewEvidence("lifecycle", evidence.Review{
		ClaimID: "AGAINST-R01-E01", Outcome: "unreviewed", Source: "mock://illustrative/entrenchment", Note: "no external verification possible", Reviewer: "neutral-auditor",
	}); err != nil {
		t.Fatalf("review AGAINST evidence: %v", err)
	}
	s, err := e.FinalizeEvidence("lifecycle")
	if err != nil {
		t.Fatalf("FinalizeEvidence: %v", err)
	}
	if s.State.Phase != PhaseBallot || !s.State.EvidenceLedger.Finalized {
		t.Fatalf("after finalize phase=%s finalized=%v", s.State.Phase, s.State.EvidenceLedger.Finalized)
	}

	// Independent ballots: FOR voted FOR, AGAINST voted AGAINST; the average
	// scores favor FOR, so the split is resolved by the explicit tiebreak.
	forBallot := ballot(SideFor, VoteFor, cs(8, 8, 7, 8), cs(7, 7, 6, 7))
	againstBallot := ballot(SideAgainst, VoteAgainst, cs(8, 7, 7, 8), cs(7, 8, 7, 8))
	if _, err := e.SubmitBallot("lifecycle", ballotJSON(t, forBallot)); err != nil {
		t.Fatalf("submit FOR ballot: %v", err)
	}
	// Still BALLOT with one ballot; the second independent ballot arrives.
	s, _ = e.Load("lifecycle")
	if s.State.Phase != PhaseBallot || s.State.Verdict != nil {
		t.Fatalf("with one ballot phase=%s verdict=%v", s.State.Phase, s.State.Verdict)
	}
	s, err = e.SubmitBallot("lifecycle", ballotJSON(t, againstBallot))
	if err != nil {
		t.Fatalf("submit AGAINST ballot: %v", err)
	}
	if s.State.Phase != PhasePreliminaryVerdict {
		t.Fatalf("phase with both ballots = %s, want PRELIMINARY_VERDICT", s.State.Phase)
	}
	v := s.State.Verdict
	if v == nil {
		t.Fatal("verdict not computed")
	}
	if v.VoteStatus != VoteStatusSplit || v.Basis != BasisAverageScoreBreak || v.Winner != SideFor {
		t.Fatalf("verdict = %+v", v)
	}
	if v.Votes[VoteFor] != 1 || v.Votes[VoteAgainst] != 1 || v.ScoreLeader != SideFor {
		t.Fatalf("verdict votes/leader = %+v", v)
	}
	// For ballot: FOR = .4*8+.3*8+.2*7+.1*8 = 7.8 -> 78; AGAINST = 2.8+2.1+1.2+.7=6.8 -> 68.
	// Against ballot: FOR = 3.2+2.1+1.4+.8=7.5 -> 75; AGAINST = 2.8+2.4+1.4+.8=7.4 -> 74.
	// Averages: FOR 76.5, AGAINST 71.
	if v.AverageScores[SideFor] != 76.5 || v.AverageScores[SideAgainst] != 71 {
		t.Fatalf("average scores = %+v, want FOR 76.5 AGAINST 71", v.AverageScores)
	}
	// FOR's vote matches the winner; AGAINST's vote differs from the winner.
	if !reflect.DeepEqual(v.Dissent, []string{SideAgainst}) {
		t.Fatalf("dissent = %v, want [AGAINST]", v.Dissent)
	}

	mustAdvance(t, e, "lifecycle", PhaseRatification)
	s, err = e.SubmitRatification("lifecycle", ratifyJSON(t, SideFor, true, "I accept the reasoned outcome."))
	if err != nil {
		t.Fatalf("FOR ratify: %v", err)
	}
	if s.State.Phase != PhaseRatification || s.State.FinalOutcome != "" {
		t.Fatalf("with one ratification phase=%s outcome=%q", s.State.Phase, s.State.FinalOutcome)
	}
	s, err = e.SubmitRatification("lifecycle", ratifyJSON(t, SideAgainst, false, "I maintain that the logic criterion favored AGAINST."))
	if err != nil {
		t.Fatalf("AGAINST ratify: %v", err)
	}
	if s.State.Phase != PhaseComplete || s.State.FinalOutcome != RatificationOneSided {
		t.Fatalf("final phase=%s outcome=%q, want COMPLETE / %s", s.State.Phase, s.State.FinalOutcome, RatificationOneSided)
	}

	// Complete is terminal.
	if _, err := e.Advance("lifecycle"); !errors.Is(err, ErrComplete) {
		t.Fatalf("Advance on complete: got %v, want ErrComplete", err)
	}

	// Export JSON and Markdown.
	jsonOut, err := e.ExportJSON("lifecycle")
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	var doc ExportDocument
	if err := json.Unmarshal(jsonOut, &doc); err != nil {
		t.Fatalf("export JSON invalid: %v", err)
	}
	if doc.Config.SessionID != "lifecycle" || doc.State.FinalOutcome != RatificationOneSided {
		t.Fatalf("unexpected export doc: %+v", doc)
	}
	md, err := e.ExportMarkdown("lifecycle")
	if err != nil {
		t.Fatalf("ExportMarkdown: %v", err)
	}
	mdStr := string(md)
	for _, want := range []string{
		"Structured debate improves consequential decisions.",
		"Round 1", "Round 2",
		"FOR argument for round 1", "AGAINST argument for round 2",
		"Structured debate reduces decision reversals.",
		"unreviewed",
		"preliminary verdict", "ONE_SIDED_RATIFICATION", "PRELIMINARY_VERDICT", "COMPLETE",
	} {
		if !strings.Contains(mdStr, want) {
			// Markdown heading casing may differ; retry lowercase.
			if !strings.Contains(strings.ToLower(mdStr), strings.ToLower(want)) {
				t.Errorf("markdown export missing %q", want)
			}
		}
	}
}

func TestTenRoundDefaultAndAdministrativePhasesDoNotConsumeRounds(t *testing.T) {
	e := NewEngine(t.TempDir())
	cfg := testConfig("ten")
	cfg.MaxRounds = 0 // default -> 10
	s := mustCreate(t, e, cfg)
	if s.Config.MaxRounds != 10 || s.Config.Rubric != RubricBalanced {
		t.Fatalf("defaults: max_rounds=%d rubric=%s", s.Config.MaxRounds, s.Config.Rubric)
	}
	mustAdvance(t, e, "ten", RoundPhaseName(1))
	for r := 1; r <= 10; r++ {
		if r > 1 {
			// The previous iteration already advanced to this round.
		}
		submitBoth(t, e, "ten", r, false)
		s = mustAdvance(t, e, "ten", map[bool]Phase{true: PhaseDebateClosed, false: RoundPhaseName(r + 1)}[r == 10])
		if r < 10 && s.State.CurrentRound != r+1 {
			t.Fatalf("after round %d current_round=%d, want %d", r, s.State.CurrentRound, r+1)
		}
	}
	if s.State.CurrentRound != 10 || s.State.Phase != PhaseDebateClosed || s.State.EndedEarly {
		t.Fatalf("after 10 rounds: phase=%s round=%d early=%v", s.State.Phase, s.State.CurrentRound, s.State.EndedEarly)
	}
	// Administrative phases do not increment the round counter.
	mustAdvance(t, e, "ten", PhaseEvidenceReview)
	if s, _ = e.Load("ten"); s.State.CurrentRound != 10 {
		t.Fatalf("evidence review changed current_round to %d", s.State.CurrentRound)
	}
	s, err := e.FinalizeEvidence("ten") // no evidence entries, finalize allowed
	if err != nil {
		t.Fatalf("finalize with empty ledger: %v", err)
	}
	if s.State.Phase != PhaseBallot || s.State.CurrentRound != 10 {
		t.Fatalf("after finalize phase=%s round=%d", s.State.Phase, s.State.CurrentRound)
	}
	// Voting cannot create round 11.
	if _, err := e.SubmitBallot("ten", ballotJSON(t, ballot(SideFor, VoteFor, cs(5, 5, 5, 5), cs(5, 5, 5, 5)))); err != nil {
		t.Fatalf("FOR ballot: %v", err)
	}
	s, err = e.SubmitBallot("ten", ballotJSON(t, ballot(SideAgainst, VoteTie, cs(5, 5, 5, 5), cs(5, 5, 5, 5))))
	if err != nil {
		t.Fatalf("AGAINST ballot: %v", err)
	}
	// Split vote with equal averages -> TIE.
	if s.State.Phase != PhasePreliminaryVerdict || s.State.Verdict.Winner != OutcomeTie || s.State.Verdict.Basis != BasisAverageScoreBreak {
		t.Fatalf("verdict = %+v phase=%s", s.State.Verdict, s.State.Phase)
	}
	if s.State.CurrentRound != 10 {
		t.Fatalf("current_round changed to %d during voting", s.State.CurrentRound)
	}
	// ADMINISTRATIVE RULE: advancing from PRELIMINARY_VERDICT opens
	// RATIFICATION and does not create round 11.
	mustAdvance(t, e, "ten", PhaseRatification)
}

func TestMaxRoundsBounds(t *testing.T) {
	e := NewEngine(t.TempDir())
	for _, tc := range []struct {
		name string
		id   string
		max  int
		ok   bool
	}{
		{"zero defaults", "bounds-zero", 0, true},
		{"one", "bounds-one", 1, true},
		{"ten", "bounds-ten", 10, true},
		{"eleven", "bounds-eleven", 11, false},
		{"negative", "bounds-negative", -1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(tc.id)
			cfg.MaxRounds = tc.max
			_, err := e.Create(cfg)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && (err == nil || !IsValidationError(err)) {
				t.Fatalf("got %v, want validation error", err)
			}
		})
	}
}

func TestEarlyTerminationRules(t *testing.T) {
	t.Run("one-sided request does not end", func(t *testing.T) {
		e := NewEngine(t.TempDir())
		cfg := testConfig("early-one")
		cfg.MaxRounds = 5
		mustCreate(t, e, cfg)
		mustAdvance(t, e, "early-one", RoundPhaseName(1))
		submitBoth(t, e, "early-one", 1, true)
		// Both ask in round 1: too early to end.
		s := mustAdvance(t, e, "early-one", RoundPhaseName(2))
		if s.State.EndedEarly {
			t.Fatal("ended early in round 1")
		}
		// Round 2: only FOR asks to end.
		if _, err := e.SubmitRound("early-one", subJSON(t, subFor("early-one", 2, SideFor, true))); err != nil {
			t.Fatal(err)
		}
		if _, err := e.SubmitRound("early-one", subJSON(t, subFor("early-one", 2, SideAgainst, false))); err != nil {
			t.Fatal(err)
		}
		s = mustAdvance(t, e, "early-one", RoundPhaseName(3))
		if s.State.EndedEarly {
			t.Fatal("ended early with only one side requesting")
		}
	})
	t.Run("both request after round 2 ends early", func(t *testing.T) {
		e := NewEngine(t.TempDir())
		cfg := testConfig("early-both")
		cfg.MaxRounds = 5
		mustCreate(t, e, cfg)
		mustAdvance(t, e, "early-both", RoundPhaseName(1))
		submitBoth(t, e, "early-both", 1, false)
		mustAdvance(t, e, "early-both", RoundPhaseName(2))
		submitBoth(t, e, "early-both", 2, true)
		s := mustAdvance(t, e, "early-both", PhaseDebateClosed)
		if !s.State.EndedEarly {
			t.Fatal("expected ended_early=true when both request end in round 2")
		}
		if s.State.CurrentRound != 2 {
			t.Fatalf("current_round = %d, want 2", s.State.CurrentRound)
		}
	})
}

func TestAdvanceRequiresCompleteRound(t *testing.T) {
	e := NewEngine(t.TempDir())
	mustCreate(t, e, testConfig("incomplete"))
	mustAdvance(t, e, "incomplete", RoundPhaseName(1))
	if _, err := e.SubmitRound("incomplete", subJSON(t, subFor("incomplete", 1, SideFor, false))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Advance("incomplete"); !errors.Is(err, ErrRoundIncomplete) {
		t.Fatalf("Advance with one submission: got %v, want ErrRoundIncomplete", err)
	}
	s, _ := e.Load("incomplete")
	if s.State.Phase != RoundPhaseName(1) {
		t.Fatalf("failed advance changed phase to %s", s.State.Phase)
	}
}

// ---------------------------------------------------------------------------
// blindness tests

func TestRoundBlindnessAndPacketContents(t *testing.T) {
	e := NewEngine(t.TempDir())
	mustCreate(t, e, testConfig("blind"))
	mustAdvance(t, e, "blind", RoundPhaseName(1))
	s, _ := e.Load("blind")

	pFor, err := s.BuildRoundPacket(SideFor)
	if err != nil {
		t.Fatal(err)
	}
	if pFor.ProtocolVersion != ProtocolVersion || pFor.Kind != PacketKindRound || pFor.Round != 1 || pFor.Side != SideFor {
		t.Fatalf("packet metadata: %+v", pFor)
	}
	if pFor.PreviousOpponentSubmission != nil || pFor.YourPreviousSubmission != nil {
		t.Fatal("round 1 packet must not contain previous submissions")
	}

	forSub := subFor("blind", 1, SideFor, false)
	forSub.Argument = "FOR secret round-1 argument"
	if _, err := e.SubmitRound("blind", subJSON(t, forSub)); err != nil {
		t.Fatal(err)
	}
	s, _ = e.Load("blind")

	// Operator view sees the submission; the AGAINST side view must not.
	if got := s.View(""); len(got.State.Transcript[0].Submissions) != 1 {
		t.Fatalf("operator view submissions = %d, want 1 before AGAINST submits", len(got.State.Transcript[0].Submissions))
	}
	if _, leaked := s.View(SideAgainst).State.Transcript[0].Submissions[SideFor]; leaked {
		t.Fatal("AGAINST view leaked FOR's current-round submission")
	}
	if _, ok := s.View(SideFor).State.Transcript[0].Submissions[SideFor]; !ok {
		t.Fatal("FOR view should include its own submission")
	}
	if _, ok := s.View("").State.Transcript[0].Submissions[SideFor]; !ok {
		t.Fatal("operator view should include FOR's submission")
	}

	// Packet for AGAINST while FOR has already submitted must not contain the
	// current-round FOR submission (blind simultaneous rounds).
	pAgainst, err := s.BuildRoundPacket(SideAgainst)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(pAgainst)
	if strings.Contains(string(b), "FOR secret round-1 argument") {
		t.Fatal("AGAINST packet leaked FOR's current-round submission")
	}
	if pAgainst.PreviousOpponentSubmission != nil {
		t.Fatal("AGAINST round-1 packet has a previous opponent submission")
	}

	// AGAINST submits; the round is complete and the operator view has both.
	againstSub := subFor("blind", 1, SideAgainst, false)
	againstSub.Argument = "AGAINST secret round-1 argument"
	if _, err := e.SubmitRound("blind", subJSON(t, againstSub)); err != nil {
		t.Fatal(err)
	}
	s, _ = e.Load("blind")
	if len(s.View("").State.Transcript[0].Submissions) != 2 {
		t.Fatal("operator view should show both submissions after both exist")
	}
	if _, ok := s.View(SideFor).State.Transcript[0].Submissions[SideAgainst]; !ok {
		t.Fatal("after both submit, side view should include both submissions")
	}

	// A second FOR submission in the same round is a duplicate.
	if _, err := e.SubmitRound("blind", subJSON(t, forSub)); !errors.Is(err, ErrDuplicateSubmission) {
		t.Fatalf("duplicate submission: got %v, want ErrDuplicateSubmission", err)
	}

	// Round 2: packets contain the opponent's previous-round submission and
	// your own previous submission, but never the opponent's current round.
	mustAdvance(t, e, "blind", RoundPhaseName(2))
	s, _ = e.Load("blind")
	pFor2, err := s.BuildRoundPacket(SideFor)
	if err != nil {
		t.Fatal(err)
	}
	if pFor2.PreviousOpponentSubmission == nil || pFor2.PreviousOpponentSubmission.Argument != "AGAINST secret round-1 argument" {
		t.Fatalf("FOR round-2 packet previous opponent = %+v", pFor2.PreviousOpponentSubmission)
	}
	if pFor2.YourPreviousSubmission == nil || pFor2.YourPreviousSubmission.Argument != "FOR secret round-1 argument" {
		t.Fatalf("FOR round-2 packet your previous = %+v", pFor2.YourPreviousSubmission)
	}
	// AGAINST submits first in round 2.
	against2 := subFor("blind", 2, SideAgainst, false)
	against2.Argument = "AGAINST secret round-2 argument"
	if _, err := e.SubmitRound("blind", subJSON(t, against2)); err != nil {
		t.Fatal(err)
	}
	s, _ = e.Load("blind")
	pFor2b, _ := s.BuildRoundPacket(SideFor)
	raw, _ := json.Marshal(pFor2b)
	if strings.Contains(string(raw), "AGAINST secret round-2 argument") {
		t.Fatal("FOR round-2 packet leaked AGAINST's current-round submission")
	}
	if _, leaked := s.View(SideFor).State.Transcript[1].Submissions[SideAgainst]; leaked {
		t.Fatal("FOR view leaked AGAINST's current-round submission")
	}
}

func TestSubmitRoundRejections(t *testing.T) {
	e := NewEngine(t.TempDir())
	mustCreate(t, e, testConfig("reject"))
	// Submissions before the round starts are rejected.
	if _, err := e.SubmitRound("reject", subJSON(t, subFor("reject", 1, SideFor, false))); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("submit in CREATED: %v", err)
	}
	mustAdvance(t, e, "reject", RoundPhaseName(1))

	cases := []struct {
		name string
		raw  []byte
	}{
		{"empty", []byte("  ")},
		{"not json", []byte("not json")},
		{"truncated json", []byte(`{"protocol_version":"1.0"`)},
		{"trailing data", append(subJSON(t, subFor("reject", 1, SideFor, false)), []byte(` {"extra":true}`)...)},
		{"unknown field", []byte(`{"protocol_version":"1.0","session_id":"reject","round":1,"side":"FOR","argument":"x","rebuttal":"","evidence":[],"concessions":[],"questions":[],"uncertainties":[],"request_end":false,"improvements":[],"unexpected":1}`)},
		{"wrong protocol", subJSON(t, func() Submission { s := subFor("reject", 1, SideFor, false); s.ProtocolVersion = "2.0"; return s }())},
		{"wrong session", subJSON(t, func() Submission { s := subFor("reject", 1, SideFor, false); s.SessionID = "other"; return s }())},
		{"wrong round", subJSON(t, func() Submission { s := subFor("reject", 2, SideFor, false); return s }())},
		{"bad side", subJSON(t, func() Submission { s := subFor("reject", 1, "NEUTRAL", false); return s }())},
		{"empty argument", subJSON(t, func() Submission { s := subFor("reject", 1, SideFor, false); s.Argument = "   "; return s }())},
		{"evidence missing source", subJSON(t, subFor("reject", 1, SideFor, false, EvidenceInput{Claim: "c", EvidenceType: "empirical"}))},
		{"evidence missing type", subJSON(t, subFor("reject", 1, SideFor, false, EvidenceInput{Claim: "c", Source: "s"}))},
		{"duplicate evidence id", subJSON(t, subFor("reject", 1, SideFor, false, EvidenceInput{ID: "DUP", Claim: "c", Source: "s", EvidenceType: "empirical"}, EvidenceInput{ID: "DUP", Claim: "c2", Source: "s2", EvidenceType: "empirical"}))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := e.SubmitRound("reject", tc.raw); err == nil {
				t.Fatal("expected rejection")
			} else if !IsValidationError(err) {
				t.Fatalf("got %v, want validation error", err)
			}
		})
	}
	s, _ := e.Load("reject")
	if len(s.State.Transcript[0].Submissions) != 0 || len(s.State.EvidenceLedger.Entries) != 0 {
		t.Fatal("rejected submissions mutated state")
	}
}

func TestRawPayloadStoredAndEvidenceIDsGenerated(t *testing.T) {
	e := NewEngine(t.TempDir())
	mustCreate(t, e, testConfig("raw"))
	mustAdvance(t, e, "raw", RoundPhaseName(1))
	raw := []byte(`{
  "protocol_version": "1.0",
  "session_id": "raw",
  "round": 1,
  "side": "FOR",
  "argument": "  Argument with spaces.  ",
  "rebuttal": "",
  "evidence": [
    {"claim": "Claim one", "source": "https://example.org/1", "evidence_type": "Empirical"},
    {"claim": "Claim two", "source": "https://example.org/2", "evidence_type": "testimony"}
  ],
  "concessions": [], "questions": [], "uncertainties": [], "request_end": false, "improvements": []
}`)
	s, err := e.SubmitRound("raw", raw)
	if err != nil {
		t.Fatalf("SubmitRound: %v", err)
	}
	stored := s.State.Transcript[0].Submissions[SideFor]
	if string(stored.Raw) != string(raw) {
		t.Fatal("original raw payload was not preserved verbatim")
	}
	if stored.Submission.Argument != "Argument with spaces." {
		t.Fatalf("normalized argument = %q", stored.Submission.Argument)
	}
	if len(stored.Submission.Evidence) != 2 {
		t.Fatalf("evidence = %+v", stored.Submission.Evidence)
	}
	if stored.Submission.Evidence[0].ID != "FOR-R01-E01" || stored.Submission.Evidence[1].ID != "FOR-R01-E02" {
		t.Fatalf("generated ids = %q, %q", stored.Submission.Evidence[0].ID, stored.Submission.Evidence[1].ID)
	}
	if stored.Submission.Evidence[0].EvidenceType != "empirical" {
		t.Fatalf("evidence_type not normalized: %q", stored.Submission.Evidence[0].EvidenceType)
	}
	if len(s.State.EvidenceLedger.Entries) != 2 {
		t.Fatalf("ledger entries = %d, want 2", len(s.State.EvidenceLedger.Entries))
	}
	// Finish round 1 and open round 2.
	if _, err := e.SubmitRound("raw", subJSON(t, subFor("raw", 1, SideAgainst, false))); err != nil {
		t.Fatalf("submit AGAINST round 1: %v", err)
	}
	mustAdvance(t, e, "raw", RoundPhaseName(2))
	against := subFor("raw", 2, SideAgainst, false)
	if _, err := e.SubmitRound("raw", subJSON(t, against)); err != nil {
		t.Fatal(err)
	}
	// Reusing a generated ledger ID in a later round must be rejected.
	dup := subFor("raw", 2, SideFor, false, EvidenceInput{ID: "FOR-R01-E01", Claim: "again", Source: "x", EvidenceType: "empirical"})
	if _, err := e.SubmitRound("raw", subJSON(t, dup)); err == nil || !IsValidationError(err) {
		t.Fatalf("duplicate ledger id across rounds: got %v, want validation error", err)
	}
	// A fresh generated ID continues the sequence without colliding.
	fresh := subFor("raw", 2, SideFor, false, EvidenceInput{Claim: "new claim", Source: "https://example.org/3", EvidenceType: "empirical"})
	s, err = e.SubmitRound("raw", subJSON(t, fresh))
	if err != nil {
		t.Fatalf("submit FOR round 2: %v", err)
	}
	if got := s.State.Transcript[1].Submissions[SideFor].Submission.Evidence[0].ID; got != "FOR-R02-E01" {
		t.Fatalf("round-2 generated id = %q, want FOR-R02-E01", got)
	}
}

// ---------------------------------------------------------------------------
// evidence gate tests

func TestEvidenceReviewGateAndValidation(t *testing.T) {
	e := NewEngine(t.TempDir())
	cfg := testConfig("gate")
	cfg.MaxRounds = 2
	mustCreate(t, e, cfg)
	mustAdvance(t, e, "gate", RoundPhaseName(1))

	// Review and finalize are rejected outside EVIDENCE_REVIEW.
	if _, err := e.ReviewEvidence("gate", evidence.Review{ClaimID: "x", Outcome: "supports", Source: "s", Note: "n"}); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("review in round: %v", err)
	}
	if _, err := e.FinalizeEvidence("gate"); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("finalize in round: %v", err)
	}

	// Submit evidence with one explicit id and one generated id.
	forSub := subFor("gate", 1, SideFor, false, EvidenceInput{ID: "EVID-1", Claim: "c1", Source: "https://example.org/a", EvidenceType: "empirical"})
	againstSub := subFor("gate", 1, SideAgainst, false, EvidenceInput{Claim: "c2", Source: "https://example.org/b", EvidenceType: "testimony"})
	if _, err := e.SubmitRound("gate", subJSON(t, forSub)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SubmitRound("gate", subJSON(t, againstSub)); err != nil {
		t.Fatal(err)
	}
	mustAdvance(t, e, "gate", RoundPhaseName(2))
	// Round 2 with no new evidence.
	submitBoth(t, e, "gate", 2, false)
	mustAdvance(t, e, "gate", PhaseDebateClosed)
	mustAdvance(t, e, "gate", PhaseEvidenceReview)

	// Ballots are impossible before finalization.
	b := ballot(SideFor, VoteFor, cs(5, 5, 5, 5), cs(5, 5, 5, 5))
	if _, err := e.SubmitBallot("gate", ballotJSON(t, b)); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("ballot before finalize: got %v, want ErrInvalidPhase", err)
	}
	// Advance cannot skip finalization.
	if _, err := e.Advance("gate"); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("advance in EVIDENCE_REVIEW: got %v, want ErrInvalidPhase", err)
	}

	invalidReviews := []struct {
		name string
		rev  evidence.Review
	}{
		{"missing claim id", evidence.Review{Outcome: "supports", Source: "s", Note: "n", Reviewer: "auditor"}},
		{"unknown claim id", evidence.Review{ClaimID: "NOPE", Outcome: "supports", Source: "s", Note: "n", Reviewer: "auditor"}},
		{"bad outcome", evidence.Review{ClaimID: "EVID-1", Outcome: "verified", Source: "s", Note: "n", Reviewer: "auditor"}},
		{"missing source", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Note: "n", Reviewer: "auditor"}},
		{"missing note", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "s", Reviewer: "auditor"}},
		{"reviewer FOR", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "s", Note: "n", Reviewer: "FOR"}},
		{"reviewer against lowercase", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "s", Note: "n", Reviewer: "against"}},
		{"reviewer for agent alias", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "s", Note: "n", Reviewer: "for-agent"}},
	}
	for _, tc := range invalidReviews {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := e.ReviewEvidence("gate", tc.rev); err == nil {
				t.Fatal("expected review rejection")
			}
		})
	}
	s, _ := e.Load("gate")
	for _, entry := range s.State.EvidenceLedger.Entries {
		if entry.Review != nil {
			t.Fatalf("invalid review was recorded on %s", entry.ID)
		}
	}

	// Review first entry, finalization still blocked by the second.
	if _, err := e.ReviewEvidence("gate", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "https://example.org/a", Note: "source verified", Reviewer: "auditor"}); err != nil {
		t.Fatalf("review EVID-1: %v", err)
	}
	if _, err := e.ReviewEvidence("gate", evidence.Review{ClaimID: "EVID-1", Outcome: "contradicts", Source: "s", Note: "again", Reviewer: "auditor"}); !errors.Is(err, evidence.ErrAlreadyReviewed) {
		t.Fatalf("duplicate review: got %v, want ErrAlreadyReviewed", err)
	}
	if _, err := e.FinalizeEvidence("gate"); !errors.Is(err, evidence.ErrLedgerIncomplete) {
		t.Fatalf("finalize with pending entry: got %v, want ErrLedgerIncomplete", err)
	}
	s, _ = e.Load("gate")
	if s.State.Phase != PhaseEvidenceReview || s.State.EvidenceLedger.Finalized {
		t.Fatalf("failed finalize changed state: phase=%s finalized=%v", s.State.Phase, s.State.EvidenceLedger.Finalized)
	}

	// Second entry is reviewed "unreviewed" explicitly.
	if _, err := e.ReviewEvidence("gate", evidence.Review{ClaimID: "AGAINST-R01-E01", Outcome: "unreviewed", Source: "https://example.org/b", Note: "could not verify", Reviewer: "auditor"}); err != nil {
		t.Fatalf("review second entry: %v", err)
	}
	s, err := e.FinalizeEvidence("gate")
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	if s.State.Phase != PhaseBallot || !s.State.EvidenceLedger.Finalized {
		t.Fatalf("after finalize phase=%s finalized=%v", s.State.Phase, s.State.EvidenceLedger.Finalized)
	}
	// The finalized ledger is frozen: further review is rejected.
	if _, err := e.ReviewEvidence("gate", evidence.Review{ClaimID: "EVID-1", Outcome: "supports", Source: "s", Note: "late", Reviewer: "auditor"}); err == nil {
		t.Fatal("review accepted after finalization")
	}
	if _, err := e.FinalizeEvidence("gate"); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("second finalize: got %v, want ErrInvalidPhase", err)
	}
}

// ---------------------------------------------------------------------------
// ballot and verdict tests

func setupBallotPhase(t *testing.T, id string, maxRounds int) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	e := NewEngine(dir)
	cfg := testConfig(id)
	cfg.MaxRounds = maxRounds
	mustCreate(t, e, cfg)
	readyForBallot(t, e, id, maxRounds)
	return e, dir
}

func TestBallotBlindnessDuplicatesAndValidation(t *testing.T) {
	e, _ := setupBallotPhase(t, "vote", 1)

	forBallot := ballot(SideFor, VoteFor, cs(8, 8, 8, 8), cs(6, 6, 6, 6))

	// Invalid ballots are rejected without mutating state.
	bad := []struct {
		name string
		raw  []byte
	}{
		{"invalid json", []byte("{")},
		{"unknown field", []byte(`{"evaluator":"FOR","scores":{"FOR":{"evidence":1,"logic":1,"rebuttal":1,"intellectual_honesty":1},"AGAINST":{"evidence":1,"logic":1,"rebuttal":1,"intellectual_honesty":1}},"vote":"FOR","rationale":"ok","extra":true}`)},
		{"score above 10", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Scores[SideFor] = cs(10.1, 5, 5, 5); return b }())},
		{"score below 0", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Scores[SideAgainst] = cs(-0.1, 5, 5, 5); return b }())},
		{"missing target", ballotJSON(t, func() Ballot {
			b := cloneBallot(forBallot)
			b.Scores = map[string]CriteriaScores{SideFor: cs(5, 5, 5, 5)}
			return b
		}())},
		{"unknown target", ballotJSON(t, func() Ballot {
			b := cloneBallot(forBallot)
			b.Scores = map[string]CriteriaScores{SideFor: cs(5, 5, 5, 5), "NEUTRAL": cs(5, 5, 5, 5)}
			return b
		}())},
		{"bad vote", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Vote = "MAYBE"; return b }())},
		{"missing evaluator", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Evaluator = ""; return b }())},
		{"bad evaluator", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Evaluator = "CHAIR"; return b }())},
		{"empty rationale", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.Rationale = "   "; return b }())},
		{"wrong session", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.SessionID = "other"; return b }())},
		{"wrong protocol", ballotJSON(t, func() Ballot { b := cloneBallot(forBallot); b.ProtocolVersion = "9"; return b }())},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := e.SubmitBallot("vote", tc.raw); err == nil {
				t.Fatal("expected ballot rejection")
			}
		})
	}
	s, _ := e.Load("vote")
	if len(s.State.Ballots) != 0 || s.State.Phase != PhaseBallot {
		t.Fatalf("rejected ballots mutated state: %d ballots, phase %s", len(s.State.Ballots), s.State.Phase)
	}

	// First ballot stored; still blind and incomplete.
	s, err := e.SubmitBallot("vote", ballotJSON(t, forBallot))
	if err != nil {
		t.Fatalf("FOR ballot: %v", err)
	}
	if s.State.Phase != PhaseBallot || s.State.Verdict != nil {
		t.Fatalf("after one ballot phase=%s verdict=%v", s.State.Phase, s.State.Verdict)
	}
	if s.State.Ballots[SideFor].SubmittedAt == "" {
		t.Fatal("ballot submitted_at not stamped")
	}
	// Duplicate from FOR is rejected.
	if _, err := e.SubmitBallot("vote", ballotJSON(t, forBallot)); !errors.Is(err, ErrDuplicateBallot) {
		t.Fatalf("duplicate ballot: got %v, want ErrDuplicateBallot", err)
	}
	// Advance while waiting for the second ballot is rejected.
	if _, err := e.Advance("vote"); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("advance during BALLOT: got %v, want ErrInvalidPhase", err)
	}
	// Side-specific views: each side sees only its own ballot while partial.
	viewFor := s.View(SideFor)
	viewAgainst := s.View(SideAgainst)
	if _, ok := viewFor.State.Ballots[SideFor]; !ok {
		t.Fatal("FOR should see its own ballot")
	}
	if _, leaked := viewFor.State.Ballots[SideAgainst]; leaked {
		t.Fatal("FOR view leaked AGAINST ballot")
	}
	if len(viewAgainst.State.Ballots) != 0 {
		t.Fatalf("AGAINST view while only FOR voted exposes ballots: %v", viewAgainst.State.Ballots)
	}
	if len(s.View("").State.Ballots) != 1 {
		t.Fatal("operator view should see the partial ballot")
	}

	// Ballot packets must not contain any ballot.
	bp, err := s.BuildBallotPacket(SideAgainst)
	if err != nil {
		t.Fatalf("BuildBallotPacket: %v", err)
	}
	rawPacket, _ := json.Marshal(bp)
	if strings.Contains(string(rawPacket), forBallot.Rationale) {
		t.Fatal("ballot packet leaked existing ballot")
	}
	if !bp.EvidenceLedger.Finalized || len(bp.Transcript) != 1 {
		t.Fatalf("ballot packet missing finalized ledger or transcript: %+v", bp)
	}

	// Second ballot completes voting, reveals both, computes verdict.
	againstBallot := ballot(SideAgainst, VoteFor, cs(7, 7, 7, 7), cs(5, 5, 5, 5))
	s, err = e.SubmitBallot("vote", ballotJSON(t, againstBallot))
	if err != nil {
		t.Fatalf("AGAINST ballot: %v", err)
	}
	if s.State.Phase != PhasePreliminaryVerdict || s.State.Verdict == nil {
		t.Fatalf("after both ballots phase=%s verdict=%v", s.State.Phase, s.State.Verdict)
	}
	if len(s.View(SideFor).State.Ballots) != 2 {
		t.Fatal("after both ballots, views should reveal both ballots")
	}
	// Further ballots rejected in PRELIMINARY_VERDICT.
	if _, err := e.SubmitBallot("vote", ballotJSON(t, forBallot)); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("ballot after voting closed: got %v, want ErrInvalidPhase", err)
	}
}

func TestBallotPairAtomicity(t *testing.T) {
	e, _ := setupBallotPhase(t, "pair", 1)
	// One valid ballot and one invalid ballot: neither is committed.
	valid := ballotJSON(t, ballot(SideFor, VoteFor, cs(8, 8, 8, 8), cs(6, 6, 6, 6)))
	invalid := ballotJSON(t, Ballot{Evaluator: SideAgainst, Vote: VoteAgainst, Rationale: "missing scores"})
	if _, err := e.SubmitBallotPair("pair", map[string][]byte{SideFor: valid, SideAgainst: invalid}); err == nil {
		t.Fatal("pair with invalid ballot accepted")
	}
	s, _ := e.Load("pair")
	if len(s.State.Ballots) != 0 || s.State.Phase != PhaseBallot {
		t.Fatalf("failed pair mutated state: ballots=%d phase=%s", len(s.State.Ballots), s.State.Phase)
	}
	// Swapped sides: payload labelled FOR arriving as AGAINST must be rejected.
	if _, err := e.SubmitBallotPair("pair", map[string][]byte{SideFor: valid, SideAgainst: valid}); err == nil {
		t.Fatal("pair with mismatched evaluator accepted")
	}
	// Valid pair commits atomically.
	against := ballotJSON(t, ballot(SideAgainst, VoteAgainst, cs(7, 7, 7, 7), cs(8, 8, 8, 8)))
	s, err := e.SubmitBallotPair("pair", map[string][]byte{SideFor: valid, SideAgainst: against})
	if err != nil {
		t.Fatalf("valid pair: %v", err)
	}
	if s.State.Phase != PhasePreliminaryVerdict || len(s.State.Ballots) != 2 {
		t.Fatalf("after pair phase=%s ballots=%d", s.State.Phase, len(s.State.Ballots))
	}
}

func TestVerdictScenarios(t *testing.T) {
	cfg := testConfig("verdict")
	cfg.Weights = mustWeights(t, RubricBalanced)
	highFor := cs(10, 10, 10, 10) // 100
	lowFor := cs(0, 0, 0, 0)      // 0
	highAgainst := cs(10, 10, 10, 10)
	midFor := cs(5, 5, 5, 5) // 50
	midAgainst := cs(5, 5, 5, 5)

	cases := []struct {
		name          string
		forBallot     Ballot
		againstBallot Ballot
		winner        string
		basis         string
		voteStatus    string
		scoreLeader   string
		avgFor        float64
		avgAgainst    float64
		dissent       []string
	}{
		{
			name:          "unanimous FOR even though scores favor AGAINST",
			forBallot:     ballot(SideFor, VoteFor, lowFor, highAgainst),
			againstBallot: ballot(SideAgainst, VoteFor, lowFor, highAgainst),
			winner:        OutcomeFor, basis: BasisUnanimousVote, voteStatus: VoteStatusUnanimous,
			scoreLeader: OutcomeAgainst, avgFor: 0, avgAgainst: 100,
		},
		{
			name:          "unanimous AGAINST",
			forBallot:     ballot(SideFor, VoteAgainst, highFor, lowFor),
			againstBallot: ballot(SideAgainst, VoteAgainst, highFor, lowFor),
			winner:        OutcomeAgainst, basis: BasisUnanimousVote, voteStatus: VoteStatusUnanimous,
			scoreLeader: OutcomeFor, avgFor: 100, avgAgainst: 0,
		},
		{
			name:          "both voted tie",
			forBallot:     ballot(SideFor, VoteTie, highFor, lowFor), // score favors FOR, but both voted TIE
			againstBallot: ballot(SideAgainst, VoteTie, highFor, lowFor),
			winner:        OutcomeTie, basis: BasisUnanimousTie, voteStatus: VoteStatusTied,
			scoreLeader: OutcomeFor, avgFor: 100, avgAgainst: 0,
			// Both ballots voted TIE, which matches the outcome: no dissent.
		},
		{
			name:          "split votes resolved by average score",
			forBallot:     ballot(SideFor, VoteFor, highFor, lowFor),
			againstBallot: ballot(SideAgainst, VoteAgainst, midFor, midAgainst), // 50/50
			winner:        OutcomeFor, basis: BasisAverageScoreBreak, voteStatus: VoteStatusSplit,
			scoreLeader: OutcomeFor, avgFor: 75, avgAgainst: 25, dissent: []string{SideAgainst},
		},
		{
			name:          "split votes with equal averages is a tie",
			forBallot:     ballot(SideFor, VoteFor, midFor, midAgainst),
			againstBallot: ballot(SideAgainst, VoteAgainst, midFor, midAgainst),
			winner:        OutcomeTie, basis: BasisAverageScoreBreak, voteStatus: VoteStatusSplit,
			scoreLeader: OutcomeTie, avgFor: 50, avgAgainst: 50, dissent: []string{SideAgainst, SideFor},
		},
		{
			name:          "FOR plus TIE vote resolved to AGAINST by score",
			forBallot:     ballot(SideFor, VoteFor, lowFor, highAgainst),
			againstBallot: ballot(SideAgainst, VoteTie, lowFor, highAgainst),
			winner:        OutcomeAgainst, basis: BasisAverageScoreBreak, voteStatus: VoteStatusSplit,
			scoreLeader: OutcomeAgainst, avgFor: 0, avgAgainst: 100, dissent: []string{SideFor},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := ComputeVerdict("verdict", cfg, map[string]Ballot{SideFor: tc.forBallot, SideAgainst: tc.againstBallot}, "2026-12-30T00:00:00Z")
			if err != nil {
				t.Fatalf("ComputeVerdict: %v", err)
			}
			if v.Winner != tc.winner || v.Basis != tc.basis || v.VoteStatus != tc.voteStatus || v.ScoreLeader != tc.scoreLeader {
				t.Fatalf("got winner=%s basis=%s vote_status=%s leader=%s; want %s %s %s %s",
					v.Winner, v.Basis, v.VoteStatus, v.ScoreLeader, tc.winner, tc.basis, tc.voteStatus, tc.scoreLeader)
			}
			if v.AverageScores[SideFor] != tc.avgFor || v.AverageScores[SideAgainst] != tc.avgAgainst {
				t.Fatalf("averages = %v, want FOR=%v AGAINST=%v", v.AverageScores, tc.avgFor, tc.avgAgainst)
			}
			if len(tc.dissent) == 0 {
				if len(v.Dissent) != 0 {
					t.Fatalf("dissent = %v, want none", v.Dissent)
				}
			} else if !reflect.DeepEqual(v.Dissent, tc.dissent) {
				t.Fatalf("dissent = %v, want %v", v.Dissent, tc.dissent)
			}
			if v.BallotCount != 2 || v.ProtocolVersion != ProtocolVersion || v.SessionID != "verdict" {
				t.Fatalf("verdict metadata = %+v", v)
			}
		})
	}

	// Verdict cannot be computed without both ballots.
	onlyFor := map[string]Ballot{SideFor: ballot(SideFor, VoteFor, highFor, lowFor)}
	if _, err := ComputeVerdict("verdict", cfg, onlyFor, "now"); err == nil {
		t.Fatal("ComputeVerdict succeeded with one ballot")
	}
	if _, err := ComputeVerdict("verdict", cfg, nil, "now"); err == nil {
		t.Fatal("ComputeVerdict succeeded with no ballots")
	}
}

func TestScoringDeterminismAndRubrics(t *testing.T) {
	balanced := mustWeights(t, RubricBalanced)
	logical := mustWeights(t, RubricLogical)

	// Balanced: 8,8,7,8 -> 0.4*8 + 0.3*8 + 0.2*7 + 0.1*8 = 7.8 -> 78
	if got := WeightedScore(cs(8, 8, 7, 8), balanced); got != 78 {
		t.Errorf("balanced WeightedScore = %v, want 78", got)
	}
	// Logical weights (.10,.60,.20,.10): 5,9,6,10 -> .5+5.4+1.2+1.0=8.1 -> 81
	if got := WeightedScore(cs(5, 9, 6, 10), logical); got != 81 {
		t.Errorf("logical WeightedScore = %v, want 81", got)
	}
	// Same scores, different rubrics produce different results.
	if WeightedScore(cs(10, 0, 0, 0), balanced) != 40 || WeightedScore(cs(10, 0, 0, 0), logical) != 10 {
		t.Errorf("rubric weighting mismatch: balanced=%v logical=%v",
			WeightedScore(cs(10, 0, 0, 0), balanced), WeightedScore(cs(10, 0, 0, 0), logical))
	}
	// Deterministic rounding to two decimals.
	if got := WeightedScore(cs(7.8125, 0, 0, 0), Weights{Evidence: 1}); got != 78.13 {
		t.Errorf("rounding of 78.125 = %v, want 78.13", got)
	}
	if got := WeightedScore(cs(0, 0, 0, 0), balanced); got != 0 {
		t.Errorf("zero score = %v", got)
	}
	// .4*8.3=3.32, .3*7.7=2.31, .2*6.1=1.22, .1*9.9=.99 => 7.84 => 78.4
	for i := 0; i < 1000; i++ {
		if got := WeightedScore(cs(8.3, 7.7, 6.1, 9.9), balanced); got != 78.4 {
			t.Fatalf("iteration %d: got %v, want 78.4", i, got)
		}
	}

	// Average scores across both ballots, rounded to 2 decimals.
	ballots := map[string]Ballot{
		// FOR: 60 ; 75.5 ; avg 67.75
		SideFor:     ballot(SideFor, VoteFor, cs(6, 6, 6, 6), cs(0, 0, 0, 0)),
		SideAgainst: ballot(SideAgainst, VoteFor, cs(7.55, 7.55, 7.55, 7.55), cs(0, 0, 0, 0)),
	}
	avg := AverageScores(ballots, balanced)
	if avg[SideFor] != 67.75 || avg[SideAgainst] != 0 {
		t.Errorf("AverageScores = %v, want FOR 67.75 AGAINST 0", avg)
	}
	if len(AverageScores(nil, balanced)) != 0 {
		t.Error("AverageScores(nil) should be empty")
	}

	// Weights validation.
	if err := ValidateWeights(Weights{}); err == nil {
		t.Error("zero weights accepted")
	}
	if err := ValidateWeights(Weights{Evidence: -0.1, Logic: 0.6, Rebuttal: 0.3, IntellectualHonesty: 0.2}); err == nil {
		t.Error("negative weights accepted")
	}
	if err := ValidateWeights(Weights{Evidence: 0.5, Logic: 0.3, Rebuttal: 0.2, IntellectualHonesty: 0.2}); err == nil {
		t.Error("weights not summing to 1 accepted")
	}
	if err := ValidateWeights(Weights{Evidence: 0.4, Logic: 0.3, Rebuttal: 0.2, IntellectualHonesty: 0.1}); err != nil {
		t.Errorf("valid weights rejected: %v", err)
	}

	// Config normalization picks rubric weights; unknown rubric rejected.
	c := Config{SessionID: "r", Motion: "m", Rubric: "logical"}
	if err := NormalizeConfig(&c); err != nil {
		t.Fatalf("NormalizeConfig logical: %v", err)
	}
	if c.Weights != logical {
		t.Errorf("logical weights = %+v, want %+v", c.Weights, logical)
	}
	c2 := Config{SessionID: "r2", Motion: "m", Rubric: "vibes"}
	if err := NormalizeConfig(&c2); err == nil {
		t.Error("unknown rubric accepted")
	}
	c3 := Config{SessionID: "r3", Motion: "m"} // defaults
	if err := NormalizeConfig(&c3); err != nil {
		t.Fatalf("NormalizeConfig defaults: %v", err)
	}
	if c3.MaxRounds != 10 || c3.Rubric != RubricBalanced || c3.Weights != balanced {
		t.Errorf("defaults = max %d rubric %s weights %+v", c3.MaxRounds, c3.Rubric, c3.Weights)
	}
}

func mustWeights(t *testing.T, rubric string) Weights {
	t.Helper()
	w, ok := RubricWeights(rubric)
	if !ok {
		t.Fatalf("unknown rubric %s", rubric)
	}
	return w
}

func TestRatificationRulesAndOutcomes(t *testing.T) {
	e, _ := setupBallotPhase(t, "rat", 1)
	forBallot := ballot(SideFor, VoteFor, cs(9, 9, 9, 9), cs(5, 5, 5, 5))
	againstBallot := ballot(SideAgainst, VoteFor, cs(9, 9, 9, 9), cs(5, 5, 5, 5))
	if _, err := e.SubmitBallot("rat", ballotJSON(t, forBallot)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SubmitBallot("rat", ballotJSON(t, againstBallot)); err != nil {
		t.Fatal(err)
	}
	// Ratification is rejected during PRELIMINARY_VERDICT (must advance first).
	if _, err := e.SubmitRatification("rat", ratifyJSON(t, SideFor, true, "")); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("ratify in PRELIMINARY_VERDICT: got %v, want ErrInvalidPhase", err)
	}
	mustAdvance(t, e, "rat", PhaseRatification)

	// Rejection without an explanation is rejected.
	if _, err := e.SubmitRatification("rat", ratifyJSON(t, SideFor, false, "  ")); err == nil || !IsValidationError(err) {
		t.Fatalf("reject without explanation: got %v, want validation error", err)
	}
	// Invalid JSON and mismatched session are rejected.
	if _, err := e.SubmitRatification("rat", []byte("{oops")); err == nil || !IsValidationError(err) {
		t.Fatalf("invalid ratification JSON: got %v", err)
	}
	badSession, _ := json.Marshal(Ratification{ProtocolVersion: ProtocolVersion, SessionID: "other", Side: SideFor, Accept: true})
	if _, err := e.SubmitRatification("rat", badSession); err == nil {
		t.Fatal("ratification with wrong session accepted")
	}
	if _, err := e.SubmitRatification("rat", ratifyJSON(t, "BOTH", true, "")); err == nil {
		t.Fatal("ratification with bad side accepted")
	}

	s, err := e.SubmitRatification("rat", ratifyJSON(t, SideFor, true, ""))
	if err != nil {
		t.Fatalf("FOR ratify: %v", err)
	}
	if s.State.Phase != PhaseRatification || s.State.FinalOutcome != "" || s.State.RatificationStatus != "" {
		t.Fatalf("after one ratification phase=%s final=%q status=%q", s.State.Phase, s.State.FinalOutcome, s.State.RatificationStatus)
	}
	if _, err := e.SubmitRatification("rat", ratifyJSON(t, SideFor, true, "")); !errors.Is(err, ErrDuplicateRatification) {
		t.Fatalf("duplicate ratification: got %v, want ErrDuplicateRatification", err)
	}
	// Views hide the opponent's ratification until both exist.
	if len(s.View(SideAgainst).State.Ratifications) != 0 {
		t.Fatal("AGAINST view leaked FOR's ratification while partial")
	}
	if len(s.View(SideFor).State.Ratifications) != 1 {
		t.Fatal("FOR should see its own ratification")
	}
	if _, err := e.Advance("rat"); !errors.Is(err, ErrInvalidPhase) {
		t.Fatalf("advance while awaiting second ratification: got %v", err)
	}
	// Ratification packet contains the verdict and both revealed ballots.
	pkt, err := s.BuildRatificationPacket(SideFor)
	if err != nil {
		t.Fatalf("BuildRatificationPacket: %v", err)
	}
	if pkt.PreliminaryVerdict.Winner != SideFor || len(pkt.Ballots) != 2 || pkt.YourBallot.Evaluator != SideFor {
		t.Fatalf("ratification packet = %+v", pkt)
	}

	s, err = e.SubmitRatification("rat", ratifyJSON(t, SideAgainst, true, "Accepted."))
	if err != nil {
		t.Fatalf("AGAINST ratify: %v", err)
	}
	if s.State.Phase != PhaseComplete || s.State.FinalOutcome != RatificationMutualAgreement || s.State.RatificationStatus != RatificationMutualAgreement {
		t.Fatalf("final: phase=%s outcome=%q status=%q", s.State.Phase, s.State.FinalOutcome, s.State.RatificationStatus)
	}

	// Unit table for ComputeFinalOutcome.
	verdictFor := &Verdict{Winner: OutcomeFor}
	verdictTie := &Verdict{Winner: OutcomeTie}
	r := func(side string, accept bool) Ratification { return Ratification{Side: side, Accept: accept} }
	cases := []struct {
		name    string
		verdict *Verdict
		rats    map[string]Ratification
		want    string
	}{
		{"both accept, FOR verdict", verdictFor, map[string]Ratification{SideFor: r(SideFor, true), SideAgainst: r(SideAgainst, true)}, RatificationMutualAgreement},
		{"both accept, TIE verdict", verdictTie, map[string]Ratification{SideFor: r(SideFor, true), SideAgainst: r(SideAgainst, true)}, RatificationTie},
		{"one accepts", verdictFor, map[string]Ratification{SideFor: r(SideFor, true), SideAgainst: r(SideAgainst, false)}, RatificationOneSided},
		{"other one accepts", verdictFor, map[string]Ratification{SideFor: r(SideFor, false), SideAgainst: r(SideAgainst, true)}, RatificationOneSided},
		{"neither accepts", verdictFor, map[string]Ratification{SideFor: r(SideFor, false), SideAgainst: r(SideAgainst, false)}, RatificationDisagreement},
		{"one response", verdictFor, map[string]Ratification{SideFor: r(SideFor, true)}, RatificationIncomplete},
		{"no responses", verdictFor, map[string]Ratification{}, RatificationIncomplete},
		{"no verdict", nil, map[string]Ratification{SideFor: r(SideFor, true), SideAgainst: r(SideAgainst, true)}, RatificationIncomplete},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeFinalOutcome(tc.verdict, tc.rats); got != tc.want {
				t.Errorf("ComputeFinalOutcome = %s, want %s", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// concurrency tests

func TestDuplicateAndConcurrentSubmissions(t *testing.T) {
	dir := t.TempDir()
	e1 := NewEngine(dir)
	e2 := NewEngine(dir) // separate Engine, same store: exercises the file lock too
	mustCreate(t, e1, testConfig("conc"))
	mustAdvance(t, e1, "conc", RoundPhaseName(1))

	const workers = 12
	rawFor := subJSON(t, subFor("conc", 1, SideFor, false))
	rawAgainst := subJSON(t, subFor("conc", 1, SideAgainst, false))

	run := func(engine *Engine, raw []byte) error {
		_, err := engine.SubmitRound("conc", raw)
		return err
	}

	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(2)
		en := e1
		if i%2 == 1 {
			en = e2
		}
		go func() {
			defer wg.Done()
			errs <- run(en, rawFor)
		}()
		go func() {
			defer wg.Done()
			errs <- run(en, rawAgainst)
		}()
	}
	wg.Wait()
	close(errs)

	okFor, okAgainst, dup := 0, 0, 0
	for err := range errs {
		switch {
		case err == nil:
			// Counted below by checking stored state.
		case errors.Is(err, ErrDuplicateSubmission):
			dup++
		default:
			t.Fatalf("unexpected concurrent submission error: %v", err)
		}
	}
	s, err := e1.Load("conc")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, side := range ValidSides {
		if _, ok := s.State.Transcript[0].Submissions[side]; ok {
			if side == SideFor {
				okFor++
			} else {
				okAgainst++
			}
		}
	}
	if okFor != 1 || okAgainst != 1 || dup != workers*2-2 {
		t.Fatalf("concurrent submissions: stored FOR=%d AGAINST=%d duplicates=%d, want 1/1/%d", okFor, okAgainst, dup, workers*2-2)
	}
	// Exactly one transcript and one audit entry per accepted submission.
	if len(s.State.Transcript) != 1 || len(s.State.Transcript[0].Submissions) != 2 {
		t.Fatalf("transcript corrupted: %+v", s.State.Transcript)
	}
	submitEvents := 0
	for _, a := range s.State.Audit {
		if a.Event == "submit" {
			submitEvents++
		}
	}
	if submitEvents != 2 {
		t.Fatalf("submit audit events = %d, want 2", submitEvents)
	}
}

func TestConcurrentBallotAndRatificationPairs(t *testing.T) {
	e, _ := setupBallotPhase(t, "concballot", 1)
	forBallot := ballot(SideFor, VoteFor, cs(8, 8, 8, 8), cs(6, 6, 6, 6))
	againstBallot := ballot(SideAgainst, VoteAgainst, cs(6, 6, 6, 6), cs(9, 9, 9, 9))

	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := e.SubmitBallot("concballot", ballotJSON(t, forBallot))
		results <- err
	}()
	go func() {
		defer wg.Done()
		_, err := e.SubmitBallot("concballot", ballotJSON(t, againstBallot))
		results <- err
	}()
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent ballot: %v", err)
		}
	}
	s, _ := e.Load("concballot")
	if s.State.Phase != PhasePreliminaryVerdict || s.State.Verdict == nil || len(s.State.Ballots) != 2 {
		t.Fatalf("after concurrent ballots phase=%s verdict=%v ballots=%d", s.State.Phase, s.State.Verdict, len(s.State.Ballots))
	}
	// Ballot order must not affect the verdict.
	v := s.State.Verdict
	if v.Winner != OutcomeAgainst || v.VoteStatus != VoteStatusSplit || v.ScoreLeader != OutcomeAgainst {
		t.Fatalf("verdict = %+v", v)
	}
	if _, err := e.Advance("concballot"); err != nil {
		t.Fatalf("advance to ratification: %v", err)
	}
	var wg2 sync.WaitGroup
	res2 := make(chan error, 2)
	wg2.Add(2)
	go func() {
		defer wg2.Done()
		_, err := e.SubmitRatification("concballot", ratifyJSON(t, SideFor, true, "accept"))
		res2 <- err
	}()
	go func() {
		defer wg2.Done()
		_, err := e.SubmitRatification("concballot", ratifyJSON(t, SideAgainst, true, "accept"))
		res2 <- err
	}()
	wg2.Wait()
	close(res2)
	for err := range res2 {
		if err != nil {
			t.Fatalf("concurrent ratification: %v", err)
		}
	}
	s, _ = e.Load("concballot")
	if s.State.Phase != PhaseComplete || s.State.FinalOutcome != RatificationMutualAgreement {
		t.Fatalf("final phase=%s outcome=%q", s.State.Phase, s.State.FinalOutcome)
	}
}

// ---------------------------------------------------------------------------
// persistence, recovery and frozen-config tests

func TestPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	e1 := NewEngine(dir)
	mustCreate(t, e1, testConfig("persist"))
	mustAdvance(t, e1, "persist", RoundPhaseName(1))
	if _, err := e1.SubmitRound("persist", subJSON(t, subFor("persist", 1, SideFor, false))); err != nil {
		t.Fatal(err)
	}

	// A brand-new engine (simulating a restart) sees the persisted state and
	// can continue.
	e2 := NewEngine(dir)
	s, err := e2.Load("persist")
	if err != nil {
		t.Fatalf("Load after restart: %v", err)
	}
	if s.State.Phase != RoundPhaseName(1) {
		t.Fatalf("phase after restart = %s", s.State.Phase)
	}
	if _, ok := s.State.Transcript[0].Submissions[SideFor]; !ok {
		t.Fatal("FOR submission lost across restart")
	}
	if _, err := e2.SubmitRound("persist", subJSON(t, subFor("persist", 1, SideAgainst, false))); err != nil {
		t.Fatalf("continue after restart: %v", err)
	}
	s, _ = e2.Load("persist")
	if !s.State.Transcript[0].Complete() || s.State.Transcript[0].Submissions[SideFor].Submission.Argument == "" {
		t.Fatalf("round not complete after restart: %+v", s.State.Transcript[0])
	}
	if _, err := e2.Advance("persist"); err != nil {
		t.Fatalf("advance after restart: %v", err)
	}
	// Duplicate create is rejected, including through a fresh engine.
	if _, err := NewEngine(dir).Create(testConfig("persist")); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("re-create existing session: got %v, want ErrSessionExists", err)
	}
	if _, err := e2.Load("does-not-exist"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("load missing session: got %v, want ErrSessionNotFound", err)
	}
	if _, err := e2.Load("../escape"); err == nil {
		t.Fatal("path traversal session id accepted")
	}
}

func TestCorruptStateRecoveryFromBackup(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("recover"))
	mustAdvance(t, e, "recover", RoundPhaseName(1))
	submitBoth(t, e, "recover", 1, false) // phase ROUND_01 both submitted (state S3)
	// Next advance writes ROUND_02 (state S4) and rotates S3 into state.json.bak.
	mustAdvance(t, e, "recover", RoundPhaseName(2))

	statePath := filepath.Join(dir, "recover", "state.json")
	bakPath := statePath + ".bak"
	if _, err := os.Stat(bakPath); err != nil {
		t.Fatalf("backup not written: %v", err)
	}
	// Corrupt the primary state file.
	if err := os.WriteFile(statePath, []byte("{ this is not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := e.Load("recover")
	if err != nil {
		t.Fatalf("Load did not recover from backup: %v", err)
	}
	// The backup was the previous valid state: ROUND_01 with both submissions.
	if s.State.Phase != RoundPhaseName(1) || !s.State.Transcript[0].Complete() {
		t.Fatalf("recovered state = phase %s, transcript %+v", s.State.Phase, s.State.Transcript)
	}
	if len(s.State.Transcript) != 1 {
		t.Fatalf("recovered transcript rounds = %d, want 1 (pre-crash snapshot)", len(s.State.Transcript))
	}
	foundRecovery := false
	for _, a := range s.State.Audit {
		if a.Event == "recovery" && strings.Contains(a.Detail, "state.json.bak") {
			foundRecovery = true
		}
	}
	if !foundRecovery {
		t.Fatalf("recovery audit entry missing: %+v", s.State.Audit)
	}
	// Primary file was restored and is valid JSON again.
	restored, err := os.ReadFile(statePath)
	if err != nil || !json.Valid(restored) {
		t.Fatalf("primary file not restored to valid JSON: %v", err)
	}
	// Continuing from the recovered state works and reaches ROUND_02 again.
	s2, err := e.Advance("recover")
	if err != nil {
		t.Fatalf("advance after recovery: %v", err)
	}
	if s2.State.Phase != RoundPhaseName(2) {
		t.Fatalf("phase after recovery advance = %s", s2.State.Phase)
	}
}

func TestCorruptStateRecoveryFromTempFile(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("temp"))
	mustAdvance(t, e, "temp", RoundPhaseName(1))
	submitBoth(t, e, "temp", 1, false)
	mustAdvance(t, e, "temp", RoundPhaseName(2))

	statePath := filepath.Join(dir, "temp", "state.json")
	// Keep a valid full copy as a leftover temp file, then destroy primary and backup.
	good, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(statePath + ".bak"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "temp", ".state.json.tmp-123456"), good, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := e.Load("temp")
	if err != nil {
		t.Fatalf("Load did not recover from temp file: %v", err)
	}
	if s.State.Phase != RoundPhaseName(2) {
		t.Fatalf("recovered phase = %s, want ROUND_02", s.State.Phase)
	}
	if len(s.State.Transcript) != 2 {
		t.Fatalf("recovered transcript rounds = %d, want 2", len(s.State.Transcript))
	}
	// Primary restored.
	restored, _ := os.ReadFile(statePath)
	if !json.Valid(restored) {
		t.Fatal("primary not restored from temp candidate")
	}
}

func TestNoRecoveryCandidateFails(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("dead"))
	statePath := filepath.Join(dir, "dead", "state.json")
	if err := os.WriteFile(statePath, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Load("dead"); err == nil {
		t.Fatal("Load succeeded with no valid state candidate")
	}
}

func TestCorruptBaseStateFallsBackToBackupOnlyWhenValid(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("dead2"))
	// Corrupt primary and also write an invalid backup; load must fail.
	statePath := filepath.Join(dir, "dead2", "state.json")
	_ = os.WriteFile(statePath, []byte("corrupt"), 0o644)
	_ = os.WriteFile(statePath+".bak", []byte("also corrupt"), 0o644)
	if _, err := e.Load("dead2"); err == nil {
		t.Fatal("Load succeeded with only corrupt candidates")
	}
}

func TestFrozenConfigCannotBeModified(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("frozen"))
	cfgPath := filepath.Join(dir, "frozen", "config.json")
	orig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	// Sanity: unmodified config loads.
	if _, err := e.Load("frozen"); err != nil {
		t.Fatalf("Load original: %v", err)
	}

	// Tamper with the motion while keeping the old hash.
	var m map[string]any
	if err := json.Unmarshal(orig, &m); err != nil {
		t.Fatal(err)
	}
	hashBefore, _ := m["config_hash"].(string)
	m["motion"] = "A secretly different motion"
	tampered, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(cfgPath, tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Load("frozen"); err == nil {
		t.Fatal("Load succeeded with tampered config (motion changed)")
	}

	// Tamper with max_rounds and recompute the hash: the state still binds the
	// original hash, so the session must not load.
	m["max_rounds"] = 7
	tampered2, _ := json.MarshalIndent(m, "", "  ")
	_ = os.WriteFile(cfgPath, tampered2, 0o644)
	if _, err := e.Load("frozen"); err == nil {
		t.Fatal("Load succeeded with tampered max_rounds")
	}
	// Even updating the hash in config.json cannot make the old state accept it.
	var c Config
	if err := json.Unmarshal(tampered2, &c); err != nil {
		t.Fatal(err)
	}
	c.ConfigHash = c.ComputeHash()
	fixed, _ := json.MarshalIndent(c, "", "  ")
	_ = os.WriteFile(cfgPath, fixed, 0o644)
	if _, err := e.Load("frozen"); err == nil {
		t.Fatal("Load succeeded after config change even with recomputed hash (state hash mismatch)")
	}
	// Restoring the original config works again; hash never changed on disk.
	_ = os.WriteFile(cfgPath, orig, 0o644)
	s, err := e.Load("frozen")
	if err != nil {
		t.Fatalf("Load after restore: %v", err)
	}
	if s.Config.ConfigHash != hashBefore || s.Config.Motion != testConfig("frozen").Motion {
		t.Fatal("config not restored")
	}
}

func TestConfigHashDeterministicAndSensitive(t *testing.T) {
	a := testConfig("hash")
	if err := NormalizeConfig(&a); err != nil {
		t.Fatal(err)
	}
	ha := a.ComputeHash()
	if ha == "" || len(ha) != 64 {
		t.Fatalf("hash = %q, want 64 hex chars", ha)
	}
	b := a
	if b.ComputeHash() != ha {
		t.Fatal("hash is not deterministic")
	}
	// Setting ConfigHash does not change the computed hash (canonical form).
	b.ConfigHash = "something-else"
	if b.ComputeHash() != ha {
		t.Fatal("ComputeHash depends on existing ConfigHash")
	}
	for name, mutate := range map[string]func(*Config){
		"motion":       func(c *Config) { c.Motion += "!" },
		"scope":        func(c *Config) { c.Scope += "!" },
		"definitions":  func(c *Config) { c.Definitions = append(c.Definitions, "extra") },
		"max_rounds":   func(c *Config) { c.MaxRounds = 9 },
		"rubric":       func(c *Config) { c.Rubric = RubricLogical; c.Weights, _ = RubricWeights(RubricLogical) },
		"weights":      func(c *Config) { c.Weights.Logic = 0.31; c.Weights.Evidence = 0.39 },
		"for_position": func(c *Config) { c.ForPosition = "different" },
		"instructions": func(c *Config) { c.SpecialInstructions = "extra" },
		"agents":       func(c *Config) { c.Agents = map[string]AgentConfig{SideFor: {Provider: "mock"}} },
	} {
		c := a
		c.Definitions = append([]string{}, a.Definitions...)
		// reset weights to canonical before applying mutation
		c.Weights, _ = RubricWeights(a.Rubric)
		c.Rubric = a.Rubric
		mutate(&c)
		if c.ComputeHash() == ha {
			t.Errorf("changing %s did not change the config hash", name)
		}
	}
}

func TestStateValidationRejectsTamperedGates(t *testing.T) {
	cfg := testConfig("gates")
	if err := NormalizeConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.ConfigHash = cfg.ComputeHash()
	newValidState := func() State {
		return State{
			ProtocolVersion: ProtocolVersion,
			SessionID:       "gates",
			Phase:           PhaseBallot,
			CurrentRound:    1,
			ConfigHash:      cfg.ConfigHash,
			Transcript:      []RoundTranscript{},
			EvidenceLedger:  evidence.Ledger{Entries: []evidence.Entry{}, Finalized: true},
			Ballots:         map[string]Ballot{},
			Ratifications:   map[string]Ratification{},
			Audit:           []AuditEntry{},
		}
	}
	base := newValidState()
	if err := ValidateState(&base, cfg); err != nil {
		t.Fatalf("valid BALLOT state rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*State)
	}{
		{"ballot phase without finalized ledger", func(s *State) { s.EvidenceLedger.Finalized = false }},
		{"preliminary verdict phase without verdict", func(s *State) { s.Phase = PhasePreliminaryVerdict }},
		{"complete without ratifications", func(s *State) { s.Phase = PhaseComplete }},
		{"round phase mismatched with current_round", func(s *State) {
			s.Phase = RoundPhaseName(2)
			s.CurrentRound = 1
		}},
		{"round beyond max", func(s *State) { s.Phase = RoundPhaseName(4); s.CurrentRound = 4 }},
		{"config hash mismatch", func(s *State) { s.ConfigHash = "tampered" }},
		{"unknown phase", func(s *State) { s.Phase = "DONE" }},
		{"unknown ballot side", func(s *State) { s.Ballots["CHAIR"] = Ballot{} }},
		{"ballot key and evaluator disagree", func(s *State) {
			s.Phase = PhaseBallot
			s.Ballots[SideFor] = Ballot{Evaluator: SideAgainst, Vote: VoteFor, Rationale: "x"}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newValidState()
			tc.mutate(&st)
			if err := ValidateState(&st, cfg); err == nil {
				t.Fatalf("ValidateState accepted invalid state (%s)", tc.name)
			}
		})
	}
}

func TestUnknownFieldsPreservedOnStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	e := NewEngine(dir)
	mustCreate(t, e, testConfig("extras"))
	// Inject unknown fields into state.json and config.json, then advance and
	// verify they survive the save.
	statePath := filepath.Join(dir, "extras", "state.json")
	cfgPath := filepath.Join(dir, "extras", "config.json")
	var sm, cm map[string]any
	rawState, _ := os.ReadFile(statePath)
	rawCfg, _ := os.ReadFile(cfgPath)
	_ = json.Unmarshal(rawState, &sm)
	_ = json.Unmarshal(rawCfg, &cm)
	sm["legacy_extra"] = map[string]any{"nested": []any{1, "two", true}}
	cm["legacy_config_extra"] = "keep-me"
	writeJSONFile(t, statePath, sm)
	writeJSONFile(t, cfgPath, cm)

	// Config extras do not alter the frozen hash (unknown keys are excluded).
	s, err := e.Load("extras")
	if err != nil {
		t.Fatalf("Load with extras: %v", err)
	}
	if _, err := e.Advance("extras"); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	_ = s
	var afterState, afterCfg map[string]any
	rawState, _ = os.ReadFile(statePath)
	rawCfg, _ = os.ReadFile(cfgPath)
	_ = json.Unmarshal(rawState, &afterState)
	_ = json.Unmarshal(rawCfg, &afterCfg)
	extra, ok := afterState["legacy_extra"].(map[string]any)
	if !ok || !reflect.DeepEqual(extra["nested"], []any{float64(1), "two", true}) {
		t.Fatalf("state unknown field lost or corrupted: %v", afterState["legacy_extra"])
	}
	if afterCfg["legacy_config_extra"] != "keep-me" {
		t.Fatalf("config unknown field lost: %v", afterCfg["legacy_config_extra"])
	}
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forum/internal/debate"
	"forum/internal/evidence"
)

func TestBuildReviewerValidationAndIndependence(t *testing.T) {
	// No REVIEWER section -> nil reviewer (runner falls back to UnreviewedReviewer).
	if r, err := BuildReviewer(AgentsConfig{FOR: ProviderConfig{Provider: "mock"}, AGAINST: ProviderConfig{Provider: "mock"}}); err != nil || r != nil {
		t.Fatalf("BuildReviewer without REVIEWER = %v, %v; want nil, nil", r, err)
	}

	// Unknown and incomplete provider configs are rejected.
	if _, err := BuildReviewer(AgentsConfig{Reviewer: &ProviderConfig{Provider: "bogus"}}); err == nil {
		t.Fatal("unknown REVIEWER provider accepted")
	}
	if _, err := BuildReviewer(AgentsConfig{Reviewer: &ProviderConfig{Provider: "command"}}); err == nil {
		t.Fatal("REVIEWER command without argv accepted")
	}

	base := AgentsConfig{
		FOR:     ProviderConfig{Provider: "command", Model: "vendor/for-model", Command: []string{"/bin/sh", "for.sh", "--side", "FOR"}},
		AGAINST: ProviderConfig{Provider: "command", Model: "vendor/against-model", Command: []string{"/bin/sh", "against.sh", "--side", "AGAINST"}},
	}
	// Same command as a debater is rejected.
	cfg := base
	cfg.Reviewer = &ProviderConfig{Provider: "command", Model: "vendor/reviewer-model", Command: []string{"/bin/sh", "for.sh", "--side", "FOR"}}
	if _, err := BuildReviewer(cfg); err == nil || !strings.Contains(err.Error(), "independent") {
		t.Fatalf("same-command reviewer error = %v, want independence error", err)
	}
	// Same declared model as a debater is rejected.
	cfg = base
	cfg.Reviewer = &ProviderConfig{Provider: "command", Model: "vendor/against-model", Command: []string{"/bin/sh", "review.sh"}}
	if _, err := BuildReviewer(cfg); err == nil || !strings.Contains(err.Error(), "independent") {
		t.Fatalf("same-model reviewer error = %v, want independence error", err)
	}
	// An independent command reviewer builds.
	cfg = base
	cfg.Reviewer = &ProviderConfig{Provider: "command", Model: "vendor/reviewer-model", Command: []string{"/bin/sh", "review.sh"}}
	if r, err := BuildReviewer(cfg); err != nil || r == nil {
		t.Fatalf("independent command reviewer = %v, %v", r, err)
	}
	// mock maps to the honest default reviewer.
	r, err := BuildReviewer(AgentsConfig{Reviewer: &ProviderConfig{Provider: "mock"}})
	if err != nil || r == nil {
		t.Fatalf("mock reviewer = %v, %v", r, err)
	}
	rev, err := r.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E01", Source: "s"})
	if err != nil || rev.Outcome != evidence.OutcomeUnreviewed {
		t.Fatalf("mock reviewer = %+v, %v; want unreviewed", rev, err)
	}
}

func writeReviewerScript(t *testing.T, body string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "reviewer.sh")
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestCommandReviewerAndEvidenceGate(t *testing.T) {
	script := writeReviewerScript(t, `#!/bin/sh
input=$(cat)
case "$input" in
  *'"kind": "evidence_review"'*)
    case "$input" in
      *'"id": "FOR-R01-E01"'*)
        echo '{"claim_id":"FOR-R01-E01","outcome":"supports","source":"entry source","note":"work and thesis confirmed from memory","reviewer":"reviewer:test"}' ;;
      *'"id": "AGAINST-R01-E01"'*)
        echo '{"claim_id":"AGAINST-R01-E01","outcome":"contradicts","source":"entry source","note":"source says the opposite","reviewer":"reviewer:test"}' ;;
      *)
        echo '{"claim_id":"WRONG-ID","outcome":"inconclusive","source":"s","note":"n","reviewer":"reviewer:test"}' ;;
    esac ;;
  *)
    echo 'not an evidence review packet' >&2; exit 3 ;;
esac
`)

	cfg := AgentsConfig{
		FOR:      ProviderConfig{Provider: "mock", Model: "mock/for"},
		AGAINST:  ProviderConfig{Provider: "mock", Model: "mock/against"},
		Reviewer: &ProviderConfig{Provider: "command", Model: "reviewer/test", Command: []string{"/bin/sh", script}, TimeoutSeconds: 10},
	}
	reviewer, err := BuildReviewer(cfg)
	if err != nil {
		t.Fatalf("BuildReviewer: %v", err)
	}

	// The command reviewer receives the entry and returns its review.
	rev, err := reviewer.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E01", Side: "FOR", Round: 1, Claim: "c", Source: "entry source", EvidenceType: "philosophical"})
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	if rev.ClaimID != "FOR-R01-E01" || rev.Outcome != evidence.OutcomeSupports || rev.Reviewer != "reviewer:test" {
		t.Fatalf("Review = %+v", rev)
	}
	// A review for a different claim is rejected.
	if _, err := reviewer.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E99", Source: "s"}); err == nil || !strings.Contains(err.Error(), "while reviewing") {
		t.Fatalf("mismatched claim id error = %v", err)
	}

	e, _ := newTestEngine(t, "reviewer-gate", 1, "balanced")
	r, err := NewRunner(e, cfg, reviewer)
	if err != nil {
		t.Fatalf("NewRunner: %v", err)
	}
	ctx := context.Background()
	if _, err := e.Advance("reviewer-gate"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRound(ctx, "reviewer-gate"); err != nil {
		t.Fatalf("RunRound: %v", err)
	}
	if _, err := e.Advance("reviewer-gate"); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.Load("reviewer-gate"); s.State.Phase != debate.PhaseEvidenceReview {
		t.Fatalf("phase = %s, want EVIDENCE_REVIEW", s.State.Phase)
	}
	// Ballots are still blocked until the reviewer pass has run and finalized.
	if _, err := e.SubmitBallot("reviewer-gate", mockBallotJSON(t, "reviewer-gate", debate.SideFor)); err == nil {
		t.Fatal("ballot accepted before evidence finalization")
	}
	if _, err := r.RunEvidenceReview(ctx, "reviewer-gate"); err != nil {
		t.Fatalf("RunEvidenceReview: %v", err)
	}
	s, _ := e.Load("reviewer-gate")
	if !s.State.EvidenceLedger.Finalized {
		t.Fatal("ledger not finalized after evidence review")
	}
	for _, entry := range s.State.EvidenceLedger.Entries {
		if entry.Review == nil {
			t.Fatalf("entry %s has no review", entry.ID)
		}
		if entry.Review.Reviewer != "reviewer:test" || entry.Review.ReviewedAt == "" {
			t.Fatalf("entry %s review metadata = %+v", entry.ID, entry.Review)
		}
		switch entry.Side {
		case debate.SideFor:
			if entry.Review.Outcome != evidence.OutcomeSupports {
				t.Fatalf("FOR entry %s outcome = %q, want supports", entry.ID, entry.Review.Outcome)
			}
		case debate.SideAgainst:
			if entry.Review.Outcome != evidence.OutcomeContradicts {
				t.Fatalf("AGAINST entry %s outcome = %q, want contradicts", entry.ID, entry.Review.Outcome)
			}
		}
	}
	// The debate can proceed to completion with the reviewed ledger.
	if _, err := r.RunBallots(ctx, "reviewer-gate"); err != nil {
		t.Fatalf("RunBallots: %v", err)
	}
	if _, err := e.Advance("reviewer-gate"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRatification(ctx, "reviewer-gate"); err != nil {
		t.Fatalf("RunRatification: %v", err)
	}
	if s, _ := e.Load("reviewer-gate"); s.State.Phase != debate.PhaseComplete {
		t.Fatalf("final phase = %s, want COMPLETE", s.State.Phase)
	}

	// Failing reviewer command surfaces stderr.
	failCfg := AgentsConfig{Reviewer: &ProviderConfig{Provider: "command", Command: []string{"/bin/sh", "-c", "echo reviewer-boom >&2; exit 4"}, TimeoutSeconds: 5}}
	failRev, _ := BuildReviewer(failCfg)
	if failRev == nil {
		t.Fatal("failing reviewer config not built")
	}
	if _, err := failRev.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E01"}); err == nil || !strings.Contains(err.Error(), "reviewer-boom") {
		t.Fatalf("failing reviewer error = %v, want stderr included", err)
	}
	// Invalid output is rejected.
	badCfg := AgentsConfig{Reviewer: &ProviderConfig{Provider: "command", Command: []string{"/bin/sh", "-c", "echo not-json"}, TimeoutSeconds: 5}}
	badRev, _ := BuildReviewer(badCfg)
	if _, err := badRev.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E01"}); err == nil {
		t.Fatal("invalid reviewer output accepted")
	}
	// A slow reviewer times out.
	slowCfg := AgentsConfig{Reviewer: &ProviderConfig{Provider: "command", Command: []string{"/bin/sh", "-c", "sleep 3"}, TimeoutSeconds: 1}}
	slowRev, _ := BuildReviewer(slowCfg)
	start := time.Now()
	if _, err := slowRev.Review(context.Background(), evidence.Entry{ID: "FOR-R01-E01"}); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("slow reviewer error = %v, want timeout", err)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatal("slow reviewer was not interrupted by its timeout")
	}
}

// mockBallotJSON asks the deterministic mock evaluator for a ballot and
// returns it as a protocol payload.
func mockBallotJSON(t *testing.T, sessionID, side string) []byte {
	t.Helper()
	m := &MockAgent{Side: side}
	b, err := m.Evaluate(context.Background(), debate.BallotPacket{
		ProtocolVersion: debate.ProtocolVersion,
		Kind:            debate.PacketKindBallot,
		SessionID:       sessionID,
		Evaluator:       side,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

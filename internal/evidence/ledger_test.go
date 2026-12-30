package evidence

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func testTime() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func entry(id, side string) Entry {
	return Entry{ID: id, SessionID: "s", Round: 1, Side: side, Claim: "claim " + id, Source: "https://example.org/" + id, EvidenceType: "empirical"}
}

func TestLedgerAddReviewFinalize(t *testing.T) {
	var l Ledger
	if err := l.Add(entry("E1", "FOR"), entry("E2", "AGAINST")); err != nil {
		t.Fatalf("Add: %v", err)
	}
	// Duplicate IDs are rejected and nothing is added.
	if err := l.Add(entry("E2", "FOR"), entry("E3", "FOR")); !errors.Is(err, ErrDuplicateEvidence) {
		t.Fatalf("duplicate Add: got %v, want ErrDuplicateEvidence", err)
	}
	if len(l.Entries) != 2 {
		t.Fatalf("failed Add partially mutated ledger: %d entries", len(l.Entries))
	}
	if got := len(l.Pending()); got != 2 {
		t.Fatalf("pending = %d, want 2", got)
	}

	// Finalize blocked while entries are pending.
	if err := l.Finalize("2026-01-01T00:00:00Z"); !errors.Is(err, ErrLedgerIncomplete) {
		t.Fatalf("Finalize with pending: got %v, want ErrLedgerIncomplete", err)
	}
	if l.Finalized {
		t.Fatal("failed Finalize marked ledger finalized")
	}

	// Review validation.
	if err := l.ApplyReview(Review{ClaimID: "E1", Outcome: "maybe", Source: "s", Note: "n", Reviewer: "auditor"}, "now"); err == nil || !strings.Contains(err.Error(), "outcome") {
		t.Fatalf("bad outcome: %v", err)
	}
	if err := l.ApplyReview(Review{ClaimID: "NOPE", Outcome: OutcomeSupports, Source: "s", Note: "n", Reviewer: "auditor"}, "now"); !errors.Is(err, ErrEvidenceNotFound) {
		t.Fatalf("unknown claim: got %v, want ErrEvidenceNotFound", err)
	}
	// Reviewer independence: debating agents are rejected.
	for _, r := range []string{"FOR", "AGAINST", "for", "Against", "FOR-AGENT", "against-agent", "DEBATER"} {
		err := l.ApplyReview(Review{ClaimID: "E1", Outcome: OutcomeSupports, Source: "s", Note: "n", Reviewer: r}, "now")
		if !errors.Is(err, ErrInvalidReview) {
			t.Errorf("reviewer %q accepted (err=%v)", r, err)
		}
	}
	if l.Entries[0].Review != nil {
		t.Fatal("rejected review was applied")
	}

	if err := l.ApplyReview(Review{ClaimID: "E1", Outcome: " SUPPORTS ", Source: "https://example.org/E1", Note: "verified", Reviewer: "auditor"}, "2026-01-01T00:00:01Z"); err != nil {
		t.Fatalf("apply review E1: %v", err)
	}
	if l.Entries[0].Review == nil || l.Entries[0].Review.Outcome != OutcomeSupports || l.Entries[0].Review.ReviewedAt != "2026-01-01T00:00:01Z" {
		t.Fatalf("review not recorded correctly: %+v", l.Entries[0].Review)
	}
	if err := l.ApplyReview(Review{ClaimID: "E1", Outcome: OutcomeContradicts, Source: "s", Note: "n", Reviewer: "auditor"}, "now"); !errors.Is(err, ErrAlreadyReviewed) {
		t.Fatalf("second review: got %v, want ErrAlreadyReviewed", err)
	}

	// Apply explicit "unreviewed" outcome to the second entry.
	if err := l.ApplyReview(Review{ClaimID: "E2", Outcome: OutcomeUnreviewed, Source: "s", Note: "could not verify"}, "2026-01-01T00:00:02Z"); err != nil {
		t.Fatalf("apply unreviewed: %v", err)
	}
	if l.Entries[1].Review.Reviewer != "operator" {
		t.Fatalf("empty reviewer not normalized to operator: %q", l.Entries[1].Review.Reviewer)
	}
	if len(l.Pending()) != 0 {
		t.Fatal("pending entries remain")
	}
	if err := l.Finalize("2026-01-01T00:00:03Z"); err != nil {
		t.Fatalf("Finalize: %v", err)
	}
	if !l.Finalized || l.FinalizedAt != "2026-01-01T00:00:03Z" {
		t.Fatalf("finalized=%v at=%q", l.Finalized, l.FinalizedAt)
	}
	if err := l.Finalize("later"); !errors.Is(err, ErrLedgerFinalized) {
		t.Fatalf("second Finalize: got %v, want ErrLedgerFinalized", err)
	}
	if err := l.ApplyReview(Review{ClaimID: "E1", Outcome: OutcomeSupports, Source: "s", Note: "late", Reviewer: "auditor"}, "now"); !errors.Is(err, ErrLedgerFinalized) {
		t.Fatalf("review after finalize: got %v, want ErrLedgerFinalized", err)
	}
	sum := l.Summary()
	if sum[OutcomeSupports] != 1 || sum[OutcomeUnreviewed] != 1 {
		t.Fatalf("summary = %v", sum)
	}
}

func TestLedgerCloneAndValidate(t *testing.T) {
	var l Ledger
	_ = l.Add(entry("E1", "FOR"))
	_ = l.ApplyReview(Review{ClaimID: "E1", Outcome: OutcomeSupports, Source: "s", Note: "n", Reviewer: "auditor"}, "now")
	clone := l.Clone()
	clone.Entries[0].Review.Note = "changed in clone"
	clone.Entries[0].Claim = "changed claim"
	if l.Entries[0].Review.Note != "n" || l.Entries[0].Claim != "claim E1" {
		t.Fatal("Clone shares memory with original")
	}
	clone.Entries = append(clone.Entries, entry("E2", "AGAINST"))
	if len(l.Entries) != 1 {
		t.Fatal("Clone slice append affected original")
	}

	// Clone of zero ledger is valid and append-safe.
	empty := Ledger{}.Clone()
	if err := empty.Validate(); err != nil {
		t.Fatalf("zero clone invalid: %v", err)
	}

	// Validation failures.
	bad := l.Clone()
	bad.Finalized = true
	bad.Entries[0].Review = nil // finalized with an unreviewed entry
	if err := bad.Validate(); err == nil {
		t.Fatal("Validate accepted finalized ledger with unreviewed entry")
	}
	dup := l.Clone()
	dup.Entries = append(dup.Entries, entry("E1", "AGAINST"))
	if err := dup.Validate(); err == nil {
		t.Fatal("Validate accepted duplicate entry ids")
	}
	badOutcome := l.Clone()
	badOutcome.Entries[0].Review.Outcome = "certain"
	if err := badOutcome.Validate(); err == nil {
		t.Fatal("Validate accepted invalid review outcome")
	}
	badReviewer := l.Clone()
	badReviewer.Entries[0].Review.Reviewer = "FOR"
	if err := badReviewer.Validate(); err == nil {
		t.Fatal("Validate accepted a debating agent as reviewer")
	}
}

func TestReviewHelpers(t *testing.T) {
	for _, ok := range []string{OutcomeSupports, OutcomeContradicts, OutcomeInconclusive, OutcomeUnreviewed} {
		if !ValidateOutcome(ok) {
			t.Errorf("ValidateOutcome(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "true", "false", "verified", "pending", "SUPPORTS"} {
		if ValidateOutcome(bad) {
			t.Errorf("ValidateOutcome(%q) = true", bad)
		}
	}

	var l Ledger
	_ = l.Add(
		Entry{ID: "A", Claim: "Same  Claim", Source: "src1", Side: "FOR", Round: 1},
		Entry{ID: "B", Claim: "same claim", Source: "src2", Side: "AGAINST", Round: 2},
		Entry{ID: "C", Claim: "same claim", Source: "src1", Side: "FOR", Round: 3},
	)
	groups := l.DuplicateGroups()
	if len(groups) != 1 {
		t.Fatalf("DuplicateGroups = %v, want one group", groups)
	}
	for _, ids := range groups {
		if len(ids) != 3 {
			t.Fatalf("duplicate group = %v, want 3 ids", ids)
		}
	}
	// With no reviews yet there are no source conflicts.
	if conflicts := l.FindSourceConflicts(); len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts without reviews: %v", conflicts)
	}
	// A supports B's source; C contradicts the same source -> one conflict,
	// while B's different source has no counterpart.
	_ = l.ApplyReview(Review{ClaimID: "A", Outcome: OutcomeSupports, Source: "src1", Note: "ok", Reviewer: "auditor"}, "now")
	_ = l.ApplyReview(Review{ClaimID: "B", Outcome: OutcomeSupports, Source: "src2", Note: "ok", Reviewer: "auditor"}, "now")
	_ = l.ApplyReview(Review{ClaimID: "C", Outcome: OutcomeContradicts, Source: "src1", Note: "contradicted", Reviewer: "auditor"}, "now")
	conflicts := l.FindSourceConflicts()
	if len(conflicts) != 1 {
		t.Fatalf("FindSourceConflicts = %v, want one conflict on src1", conflicts)
	}
	wantPair := map[string]bool{"A": true, "C": true}
	if !wantPair[conflicts[0][0]] || !wantPair[conflicts[0][1]] || conflicts[0][0] == conflicts[0][1] {
		t.Fatalf("conflict pair = %v, want A and C", conflicts[0])
	}
	// Lowercase/whitespace differences in the claim text still group together.
	if len(l.DuplicateGroups()) != 1 {
		t.Fatalf("duplicate grouping not normalized: %v", l.DuplicateGroups())
	}
	// CheckFinalized is a pure helper.
	if err := CheckFinalized(l); err == nil {
		t.Fatal("CheckFinalized accepted non-finalized ledger")
	}
	l.Finalized = true
	if err := CheckFinalized(l); err != nil {
		t.Fatalf("CheckFinalized rejected finalized ledger: %v", err)
	}
	if NowRFC3339(testTime()) != "2026-01-02T03:04:05Z" {
		t.Fatalf("NowRFC3339 = %s", NowRFC3339(testTime()))
	}
}

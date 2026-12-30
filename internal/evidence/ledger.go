// Package evidence implements the evidence ledger and neutral review gate.
//
// Evidence is proposed by debating agents but reviewed only by a separate
// reviewer. The ledger must be finalized (every entry explicitly reviewed,
// possibly as "unreviewed") before any ballot can be cast.
package evidence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Review outcomes allowed by the protocol.
const (
	OutcomeSupports     = "supports"
	OutcomeContradicts  = "contradicts"
	OutcomeInconclusive = "inconclusive"
	OutcomeUnreviewed   = "unreviewed"
)

var validOutcomes = map[string]bool{
	OutcomeSupports:     true,
	OutcomeContradicts:  true,
	OutcomeInconclusive: true,
	OutcomeUnreviewed:   true,
}

// Sentinel errors returned by the ledger.
var (
	ErrLedgerFinalized   = errors.New("evidence ledger is already finalized")
	ErrLedgerIncomplete  = errors.New("evidence ledger has unreviewed entries")
	ErrDuplicateEvidence = errors.New("duplicate evidence id")
	ErrEvidenceNotFound  = errors.New("evidence entry not found")
	ErrAlreadyReviewed   = errors.New("evidence entry already has a review")
)

// Review is the independent adjudication of one evidence entry.
type Review struct {
	ClaimID    string `json:"claim_id"`
	Outcome    string `json:"outcome"`
	Source     string `json:"source"`
	Note       string `json:"note"`
	Reviewer   string `json:"reviewer,omitempty"`
	ReviewedAt string `json:"reviewed_at,omitempty"`
}

// Entry is one row of the evidence ledger: the immutable fields submitted by
// a debating agent plus the optional neutral review.
type Entry struct {
	ID           string  `json:"id"`
	SessionID    string  `json:"session_id,omitempty"`
	Round        int     `json:"round"`
	Side         string  `json:"side"`
	Claim        string  `json:"claim"`
	Source       string  `json:"source"`
	EvidenceType string  `json:"evidence_type"`
	SubmittedAt  string  `json:"submitted_at,omitempty"`
	Review       *Review `json:"review"`
}

// Ledger is the complete evidence store for one debate session.
type Ledger struct {
	Entries     []Entry `json:"entries"`
	Finalized   bool    `json:"finalized"`
	FinalizedAt string  `json:"finalized_at,omitempty"`
}

// ValidateOutcome reports whether an outcome string is allowed.
func ValidateOutcome(outcome string) bool { return validOutcomes[outcome] }

// ValidateReview checks the review payload itself, independent of the ledger.
func ValidateReview(r Review) error {
	if strings.TrimSpace(r.ClaimID) == "" {
		return errors.New("review: claim_id is required")
	}
	if !ValidateOutcome(r.Outcome) {
		return fmt.Errorf("review: outcome %q is not one of supports, contradicts, inconclusive, unreviewed", r.Outcome)
	}
	if strings.TrimSpace(r.Source) == "" {
		return errors.New("review: source is required")
	}
	if strings.TrimSpace(r.Note) == "" {
		return errors.New("review: note is required")
	}
	return nil
}

// Find returns a pointer to the entry with the given id.
func (l *Ledger) Find(id string) (*Entry, bool) {
	for i := range l.Entries {
		if l.Entries[i].ID == id {
			return &l.Entries[i], true
		}
	}
	return nil, false
}

// Add appends entries. Duplicate ids (within the batch or the existing
// ledger) are rejected and the ledger is left unchanged.
func (l *Ledger) Add(entries ...Entry) error {
	if l.Finalized {
		return ErrLedgerFinalized
	}
	seen := make(map[string]bool, len(l.Entries)+len(entries))
	for _, e := range l.Entries {
		seen[e.ID] = true
	}
	for _, e := range entries {
		if strings.TrimSpace(e.ID) == "" {
			return errors.New("evidence entry id is required")
		}
		if seen[e.ID] {
			return fmt.Errorf("%w: %s", ErrDuplicateEvidence, e.ID)
		}
		seen[e.ID] = true
	}
	l.Entries = append(l.Entries, entries...)
	return nil
}

// ApplyReview records the independent review for an entry. An entry can only
// be reviewed once; correcting a review requires an explicit future workflow.
func (l *Ledger) ApplyReview(r Review, reviewedAt string) error {
	if l.Finalized {
		return ErrLedgerFinalized
	}
	norm, err := NormalizeReview(r)
	if err != nil {
		return err
	}
	r = norm
	entry, ok := l.Find(r.ClaimID)
	if !ok {
		return fmt.Errorf("%w: %s", ErrEvidenceNotFound, r.ClaimID)
	}
	if entry.Review != nil {
		return fmt.Errorf("%w: %s", ErrAlreadyReviewed, r.ClaimID)
	}
	r.ClaimID = entry.ID
	if r.ReviewedAt == "" {
		r.ReviewedAt = reviewedAt
	}
	cp := r
	entry.Review = &cp
	return nil
}

// Pending returns entries that do not yet carry an explicit review.
func (l *Ledger) Pending() []Entry {
	var out []Entry
	for _, e := range l.Entries {
		if e.Review == nil {
			out = append(out, e)
		}
	}
	return out
}

// Finalize freezes the ledger. Every entry must have been explicitly reviewed
// by a neutral reviewer, even if the recorded outcome is "unreviewed".
func (l *Ledger) Finalize(at string) error {
	if l.Finalized {
		return ErrLedgerFinalized
	}
	pending := l.Pending()
	if len(pending) > 0 {
		ids := make([]string, 0, len(pending))
		for _, e := range pending {
			ids = append(ids, e.ID)
		}
		return fmt.Errorf("%w: cannot finalize evidence ledger: %d entr%s still unreviewed (%s)",
			ErrLedgerIncomplete, len(pending), pluralY(len(pending)), strings.Join(ids, ", "))
	}
	l.Finalized = true
	l.FinalizedAt = at
	return nil
}

// Summary counts entries by review outcome (or "pending" when no review was
// recorded yet).
func (l *Ledger) Summary() map[string]int {
	counts := map[string]int{"pending": 0}
	for _, e := range l.Entries {
		if e.Review == nil {
			counts["pending"]++
			continue
		}
		counts[e.Review.Outcome]++
	}
	return counts
}

// Clone returns a deep copy safe for read-only views.
func (l Ledger) Clone() Ledger {
	out := Ledger{Finalized: l.Finalized, FinalizedAt: l.FinalizedAt}
	out.Entries = make([]Entry, len(l.Entries))
	for i, e := range l.Entries {
		out.Entries[i] = e
		if e.Review != nil {
			r := *e.Review
			out.Entries[i].Review = &r
		}
	}
	return out
}

// Validate checks structural invariants of a ledger loaded from disk.
func (l *Ledger) Validate() error {
	seen := make(map[string]bool, len(l.Entries))
	for i, e := range l.Entries {
		if strings.TrimSpace(e.ID) == "" {
			return fmt.Errorf("ledger entry %d has empty id", i)
		}
		if seen[e.ID] {
			return fmt.Errorf("ledger has duplicate id %q", e.ID)
		}
		seen[e.ID] = true
		if strings.TrimSpace(e.Claim) == "" || strings.TrimSpace(e.Source) == "" {
			return fmt.Errorf("ledger entry %q is missing claim or source", e.ID)
		}
		if e.Review != nil {
			if err := ValidateReviewer(e.Review.Reviewer); err != nil {
				return fmt.Errorf("ledger entry %q: %w", e.ID, err)
			}
			if err := ValidateReview(*e.Review); err != nil {
				return fmt.Errorf("ledger entry %q: %w", e.ID, err)
			}
			if e.Review.ClaimID != e.ID {
				return fmt.Errorf("ledger entry %q has review for different claim %q", e.ID, e.Review.ClaimID)
			}
		}
	}
	if l.Finalized {
		for _, e := range l.Entries {
			if e.Review == nil {
				return fmt.Errorf("ledger is finalized but entry %q has no review", e.ID)
			}
		}
	}
	return nil
}

func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

// NowRFC3339 is the canonical timestamp format used across the project.
func NowRFC3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

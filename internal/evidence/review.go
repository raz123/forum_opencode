package evidence

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidReview marks malformed review payloads or reviews submitted by
// a debating agent (violating reviewer independence).
var ErrInvalidReview = errors.New("invalid evidence review")

// Debating sides are not allowed to act as neutral evidence reviewers.
var debatingAgents = map[string]bool{
	"FOR":     true,
	"AGAINST": true,
}

// ValidateReviewer enforces reviewer independence: a debating agent may not
// review its own (or its opponent's) evidence. An empty reviewer is treated as
// the manual operator.
func ValidateReviewer(reviewer string) error {
	r := strings.TrimSpace(reviewer)
	if r == "" {
		return nil
	}
	upper := strings.ToUpper(r)
	if debatingAgents[upper] {
		return fmt.Errorf("reviewer %q is a debating agent; evidence review must be independent", reviewer)
	}
	switch upper {
	case "FOR-AGENT", "AGAINST-AGENT", "DEBATER", "DEBATER-FOR", "DEBATER-AGAINST":
		return fmt.Errorf("reviewer %q is a debating agent; evidence review must be independent", reviewer)
	}
	return nil
}

// NormalizeReview trims whitespace, defaults the reviewer to "operator" and
// validates reviewer independence plus the review fields.
func NormalizeReview(r Review) (Review, error) {
	r.ClaimID = strings.TrimSpace(r.ClaimID)
	r.Outcome = strings.ToLower(strings.TrimSpace(r.Outcome))
	r.Source = strings.TrimSpace(r.Source)
	r.Note = strings.TrimSpace(r.Note)
	r.Reviewer = strings.TrimSpace(r.Reviewer)
	if r.Reviewer == "" {
		r.Reviewer = "operator"
	}
	if err := ValidateReviewer(r.Reviewer); err != nil {
		return Review{}, fmt.Errorf("%w: %v", ErrInvalidReview, err)
	}
	if err := ValidateReview(r); err != nil {
		return Review{}, fmt.Errorf("%w: %v", ErrInvalidReview, err)
	}
	return r, nil
}

// DuplicateGroups returns evidence ids grouped by normalized claim text when
// the same claim appears more than once. It is advisory metadata only; the
// first release does not use it to block evidence.
func (l *Ledger) DuplicateGroups() map[string][]string {
	byClaim := map[string][]string{}
	display := map[string]string{}
	for _, e := range l.Entries {
		key := strings.ToLower(strings.Join(strings.Fields(e.Claim), " "))
		byClaim[key] = append(byClaim[key], e.ID)
		if _, ok := display[key]; !ok {
			display[key] = e.Claim
		}
	}
	dups := map[string][]string{}
	for key, ids := range byClaim {
		if len(ids) > 1 {
			dups[display[key]] = ids
		}
	}
	return dups
}

// CheckFinalized returns a descriptive error when voting is attempted before
// the evidence review is complete.
func CheckFinalized(l Ledger) error {
	if !l.Finalized {
		pending := len(l.Pending())
		if pending > 0 {
			return fmt.Errorf("evidence ledger is not finalized: %d evidence entr%s awaiting review", pending, pluralY(pending))
		}
		return errors.New("evidence ledger is not finalized")
	}
	return nil
}

// FindSourceConflicts returns pairs of reviewed entries where the same
// normalized source was reviewed with opposite outcomes (supports vs
// contradicts). Advisory only.
func (l *Ledger) FindSourceConflicts() [][2]string {
	type rec struct {
		id      string
		outcome string
	}
	bySource := map[string][]rec{}
	for _, e := range l.Entries {
		if e.Review == nil {
			continue
		}
		src := strings.ToLower(strings.TrimSpace(e.Source))
		bySource[src] = append(bySource[src], rec{e.ID, e.Review.Outcome})
	}
	var out [][2]string
	for _, recs := range bySource {
		for i := 0; i < len(recs); i++ {
			for j := i + 1; j < len(recs); j++ {
				if (recs[i].outcome == OutcomeSupports && recs[j].outcome == OutcomeContradicts) ||
					(recs[i].outcome == OutcomeContradicts && recs[j].outcome == OutcomeSupports) {
					out = append(out, [2]string{recs[i].id, recs[j].id})
				}
			}
		}
	}
	return out
}

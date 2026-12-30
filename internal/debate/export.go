package debate

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ExportDocument is the JSON export envelope for a completed or partial
// session. It contains the complete frozen config and complete state.
type ExportDocument struct {
	ExportedAt string `json:"exported_at"`
	Config     Config `json:"config"`
	State      State  `json:"state"`
}

// ExportJSON returns an indented JSON export of the session.
func (e *Engine) ExportJSON(id string) ([]byte, error) {
	s, err := e.Load(id)
	if err != nil {
		return nil, err
	}
	doc := ExportDocument{ExportedAt: e.now(), Config: s.Config, State: s.State}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ExportMarkdown renders a human-readable transcript and result summary.
func (e *Engine) ExportMarkdown(id string) ([]byte, error) {
	s, err := e.Load(id)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	cfg := s.Config
	st := s.State
	fmt.Fprintf(&b, "# Forum Debate: %s\n\n", cfg.SessionID)
	fmt.Fprintf(&b, "**Motion:** %s\n\n", cfg.Motion)
	if cfg.Scope != "" {
		fmt.Fprintf(&b, "**Scope:** %s\n\n", cfg.Scope)
	}
	if len(cfg.Definitions) > 0 {
		fmt.Fprintf(&b, "**Definitions:**\n")
		for _, d := range cfg.Definitions {
			fmt.Fprintf(&b, "- %s\n", d)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "- **Phase:** %s\n", PhaseLabel(st.Phase))
	fmt.Fprintf(&b, "- **Round:** %d of %d\n", st.CurrentRound, cfg.MaxRounds)
	fmt.Fprintf(&b, "- **FOR:** %s\n", cfg.ForPosition)
	fmt.Fprintf(&b, "- **AGAINST:** %s\n", cfg.AgainstPosition)
	fmt.Fprintf(&b, "- **Rubric:** %s (evidence %.0f%%, logic %.0f%%, rebuttal %.0f%%, intellectual honesty %.0f%%)\n",
		cfg.Rubric, cfg.Weights.Evidence*100, cfg.Weights.Logic*100, cfg.Weights.Rebuttal*100, cfg.Weights.IntellectualHonesty*100)
	if cfg.SpecialInstructions != "" {
		fmt.Fprintf(&b, "- **Special instructions:** %s\n", cfg.SpecialInstructions)
	}
	if st.EndedEarly {
		fmt.Fprintf(&b, "- **Ended early:** yes (both sides requested termination after at least two rounds)\n")
	}
	b.WriteString("\n")

	if len(st.Transcript) == 0 {
		b.WriteString("_Debate not started; no rounds recorded._\n\n")
	}
	rounds := append([]RoundTranscript(nil), st.Transcript...)
	sort.Slice(rounds, func(i, j int) bool { return rounds[i].Round < rounds[j].Round })
	for _, tr := range rounds {
		fmt.Fprintf(&b, "## Round %d\n\n", tr.Round)
		for _, side := range ValidSides {
			stored, ok := tr.Submissions[side]
			if !ok {
				fmt.Fprintf(&b, "### %s\n\n_No submission._\n\n", side)
				continue
			}
			sub := stored.Submission
			fmt.Fprintf(&b, "### %s\n\n", side)
			fmt.Fprintf(&b, "**Argument:** %s\n\n", sub.Argument)
			if sub.Rebuttal != "" {
				fmt.Fprintf(&b, "**Rebuttal:** %s\n\n", sub.Rebuttal)
			}
			if len(sub.Evidence) > 0 {
				fmt.Fprintf(&b, "**Evidence proposed:**\n")
				for _, ev := range sub.Evidence {
					fmt.Fprintf(&b, "- `%s` (%s): %s — source: %s\n", ev.ID, ev.EvidenceType, ev.Claim, ev.Source)
				}
				b.WriteString("\n")
			}
			writeList(&b, "Concessions", sub.Concessions)
			writeList(&b, "Questions", sub.Questions)
			writeList(&b, "Uncertainties", sub.Uncertainties)
			writeList(&b, "Suggested improvements", sub.Improvements)
			if sub.RequestEnd {
				b.WriteString("**Requested end of debate:** yes\n\n")
			}
		}
	}

	if len(st.EvidenceLedger.Entries) > 0 {
		b.WriteString("## Evidence ledger\n\n")
		fmt.Fprintf(&b, "Ledger finalized: %t\n\n", st.EvidenceLedger.Finalized)
		b.WriteString("| ID | Side | Round | Claim | Source | Type | Review | Note |\n")
		b.WriteString("|---|---|---|---|---|---|---|---|\n")
		for _, ev := range st.EvidenceLedger.Entries {
			outcome, note := "pending", ""
			if ev.Review != nil {
				outcome, note = ev.Review.Outcome, ev.Review.Note
			}
			fmt.Fprintf(&b, "| %s | %s | %d | %s | %s | %s | %s | %s |\n",
				mdCell(ev.ID), mdCell(ev.Side), ev.Round, mdCell(ev.Claim), mdCell(ev.Source), mdCell(ev.EvidenceType), mdCell(outcome), mdCell(note))
		}
		b.WriteString("\n")
	}

	if len(st.Ballots) > 0 {
		b.WriteString("## Independent ballots\n\n")
		for _, side := range ValidSides {
			ballot, ok := st.Ballots[side]
			if !ok {
				continue
			}
			fmt.Fprintf(&b, "### Ballot by %s\n\n", side)
			fmt.Fprintf(&b, "- **Vote:** %s\n", ballot.Vote)
			for _, target := range ValidSides {
				if sc, ok := ballot.Scores[target]; ok {
					fmt.Fprintf(&b, "- **%s weighted score:** %.2f (evidence %.1f, logic %.1f, rebuttal %.1f, intellectual honesty %.1f)\n",
						target, WeightedScore(sc, cfg.Weights), sc.Evidence, sc.Logic, sc.Rebuttal, sc.IntellectualHonesty)
				}
			}
			fmt.Fprintf(&b, "- **Rationale:** %s\n\n", ballot.Rationale)
		}
	}

	if st.Verdict != nil {
		v := st.Verdict
		b.WriteString("## Preliminary verdict (deterministic from both ballots)\n\n")
		fmt.Fprintf(&b, "- **Winner:** %s\n", v.Winner)
		fmt.Fprintf(&b, "- **Basis:** %s\n", v.Basis)
		fmt.Fprintf(&b, "- **Vote status:** %s (FOR %d, AGAINST %d, TIE %d)\n", v.VoteStatus, v.Votes[VoteFor], v.Votes[VoteAgainst], v.Votes[VoteTie])
		fmt.Fprintf(&b, "- **Average weighted scores:** FOR %.2f, AGAINST %.2f\n", v.AverageScores[SideFor], v.AverageScores[SideAgainst])
		if len(v.Dissent) > 0 {
			fmt.Fprintf(&b, "- **Dissent:** %s\n", strings.Join(v.Dissent, ", "))
		}
		b.WriteString("\n")
	}

	if len(st.Ratifications) > 0 {
		b.WriteString("## Ratification\n\n")
		for _, side := range ValidSides {
			r, ok := st.Ratifications[side]
			if !ok {
				continue
			}
			decision := "rejected"
			if r.Accept {
				decision = "accepted"
			}
			fmt.Fprintf(&b, "- **%s:** %s", side, decision)
			if r.Explanation != "" {
				fmt.Fprintf(&b, " — %s", r.Explanation)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if st.FinalOutcome != "" {
		b.WriteString("## Final outcome\n\n")
		fmt.Fprintf(&b, "**%s**\n\n", st.FinalOutcome)
	} else {
		b.WriteString("## Final outcome\n\n_NOT YET COMPLETE_\n\n")
	}

	b.WriteString("---\n\n## Audit trail\n\n")
	for _, a := range st.Audit {
		fmt.Fprintf(&b, "- `%s` **%s** %s\n", a.At, a.Event, a.Detail)
	}
	return []byte(b.String()), nil
}

func writeList(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "**%s:**\n", title)
	for _, it := range items {
		fmt.Fprintf(b, "- %s\n", it)
	}
	b.WriteString("\n")
}

func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

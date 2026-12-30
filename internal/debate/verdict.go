package debate

import (
	"fmt"
	"sort"
)

// Verdict basis values.
const (
	BasisUnanimousVote     = "unanimous_vote"
	BasisUnanimousTie      = "unanimous_tie"
	BasisAverageScoreBreak = "average_scores_tiebreak"
)

// ComputeVerdict deterministically derives the preliminary verdict from both
// independent ballots. A higher average score is never treated as unanimous
// agreement: the vote status is reported separately from the score leader.
func ComputeVerdict(sessionID string, cfg Config, ballots map[string]Ballot, at string) (*Verdict, error) {
	if len(ballots) != 2 {
		return nil, fmt.Errorf("verdict requires both independent ballots (have %d)", len(ballots))
	}
	for _, side := range ValidSides {
		b, ok := ballots[side]
		if !ok {
			return nil, fmt.Errorf("missing ballot from %s", side)
		}
		if err := ValidateBallot(b, sessionID, side); err != nil {
			return nil, fmt.Errorf("ballot from %s: %w", side, err)
		}
	}

	avg := AverageScores(ballots, cfg.Weights)
	votes := map[string]int{VoteFor: 0, VoteAgainst: 0, VoteTie: 0}
	for _, side := range ValidSides {
		votes[ballots[side].Vote]++
	}

	voteStatus := VoteStatusSplit
	switch {
	case votes[VoteFor] == 2 || votes[VoteAgainst] == 2:
		voteStatus = VoteStatusUnanimous
	case votes[VoteTie] == 2:
		voteStatus = VoteStatusTied
	}

	scoreLeader := OutcomeTie
	switch {
	case avg[SideFor] > avg[SideAgainst]:
		scoreLeader = OutcomeFor
	case avg[SideAgainst] > avg[SideFor]:
		scoreLeader = OutcomeAgainst
	}

	var winner, basis string
	switch {
	case votes[VoteFor] == 2:
		winner, basis = OutcomeFor, BasisUnanimousVote
	case votes[VoteAgainst] == 2:
		winner, basis = OutcomeAgainst, BasisUnanimousVote
	case votes[VoteTie] == 2:
		winner, basis = OutcomeTie, BasisUnanimousTie
	default:
		// Split vote (or one tie vote): fall back to the higher average
		// score, which is deterministic and explicitly reported as a
		// tiebreak rather than consensus.
		winner, basis = scoreLeader, BasisAverageScoreBreak
	}

	v := &Verdict{
		ProtocolVersion: ProtocolVersion,
		SessionID:       sessionID,
		ComputedAt:      at,
		BallotCount:     len(ballots),
		AverageScores:   avg,
		Votes:           votes,
		VoteStatus:      voteStatus,
		ScoreLeader:     scoreLeader,
		Winner:          winner,
		Basis:           basis,
	}
	// Dissent records evaluators whose ballot voted for something other than
	// the outcome. An evaluator who voted TIE is not counted as dissenting
	// against a score-tiebreak winner, and a unanimous TIE has no dissent.
	for _, side := range ValidSides {
		if ballots[side].Vote != winner && ballots[side].Vote != VoteTie {
			v.Dissent = append(v.Dissent, side)
		}
	}
	sort.Strings(v.Dissent)
	return v, nil
}

// ComputeFinalOutcome maps the two ratification responses onto one of the
// documented final outcomes. It never upgrades partial acceptance into
// consensus.
func ComputeFinalOutcome(verdict *Verdict, ratifications map[string]Ratification) string {
	if len(ratifications) != 2 || verdict == nil {
		return RatificationIncomplete
	}
	for _, side := range ValidSides {
		if _, ok := ratifications[side]; !ok {
			return RatificationIncomplete
		}
	}
	accepts := 0
	for _, side := range ValidSides {
		if ratifications[side].Accept {
			accepts++
		}
	}
	switch accepts {
	case 2:
		if verdict.Winner == OutcomeTie {
			return RatificationTie
		}
		return RatificationMutualAgreement
	case 1:
		return RatificationOneSided
	default:
		return RatificationDisagreement
	}
}

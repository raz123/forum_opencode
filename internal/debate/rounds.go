package debate

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"forum/internal/evidence"
)

const submissionSchema = `{
  "protocol_version": "1.0",
  "session_id": "<session_id>",
  "round": <round>,
  "side": "FOR|AGAINST",
  "argument": "substantive argument for this round",
  "rebuttal": "direct response to the opponent's previous-round submission (empty in round 1)",
  "evidence": [{"id": "FOR-R01-E01", "claim": "specific factual claim", "source": "exact source reference", "evidence_type": "empirical"}],
  "concessions": [],
  "questions": [],
  "uncertainties": [],
  "request_end": false,
  "improvements": []
}`

const ballotSchema = `{
  "protocol_version": "1.0",
  "session_id": "<session_id>",
  "evaluator": "FOR|AGAINST",
  "scores": {
    "FOR": {"evidence": 0, "logic": 0, "rebuttal": 0, "intellectual_honesty": 0},
    "AGAINST": {"evidence": 0, "logic": 0, "rebuttal": 0, "intellectual_honesty": 0}
  },
  "vote": "FOR|AGAINST|TIE",
  "rationale": "reasoning for the scores and the vote"
}`

const ratificationSchema = `{
  "protocol_version": "1.0",
  "session_id": "<session_id>",
  "side": "FOR|AGAINST",
  "accept": true,
  "explanation": "required when accept is false; optional otherwise"
}`

// BuildRoundPacket constructs the JSON packet for one side's current turn.
// Only the opponent's previous-round submission is included; the current
// round's opposing submission is never exposed before both are committed.
func (s *Session) BuildRoundPacket(side string) (*RoundPacket, error) {
	if !ValidSide(side) {
		return nil, fmt.Errorf("side must be FOR or AGAINST (got %q)", side)
	}
	round, ok := ParseRoundPhase(s.State.Phase)
	if !ok {
		return nil, fmt.Errorf("%w: round packet requested in phase %s", ErrInvalidPhase, s.State.Phase)
	}
	cfg := s.Config
	position, opponentPosition := cfg.ForPosition, cfg.AgainstPosition
	if side == SideAgainst {
		position, opponentPosition = cfg.AgainstPosition, cfg.ForPosition
	}
	p := &RoundPacket{
		ProtocolVersion:      ProtocolVersion,
		Kind:                 PacketKindRound,
		SessionID:            cfg.SessionID,
		Round:                round,
		MaxRounds:            cfg.MaxRounds,
		Side:                 side,
		Motion:               cfg.Motion,
		Scope:                cfg.Scope,
		Definitions:          append([]string{}, cfg.Definitions...),
		Position:             position,
		OpponentPosition:     opponentPosition,
		Rubric:               cfg.Rubric,
		Weights:              cfg.Weights,
		SpecialInstructions:  cfg.SpecialInstructions,
		EvidenceLedger:       s.State.EvidenceLedger.Clone().Entries,
		ResponseInstructions: roundInstructions(cfg.MaxRounds),
	}
	if p.Definitions == nil {
		p.Definitions = []string{}
	}
	if p.EvidenceLedger == nil {
		p.EvidenceLedger = []evidence.Entry{}
	}
	if round > 1 {
		if prev := s.State.TranscriptFor(round - 1); prev != nil {
			if st, ok := prev.Submissions[OtherSide(side)]; ok {
				sub := st.Submission
				p.PreviousOpponentSubmission = &sub
			}
			if st, ok := prev.Submissions[side]; ok {
				sub := st.Submission
				p.YourPreviousSubmission = &sub
			}
		}
	}
	return p, nil
}

func roundInstructions(maxRounds int) string {
	return fmt.Sprintf(`You are participating in a structured Forum debate (protocol 1.0), maximum %d rounds.
Rules:
- Argue from your assigned position. You may concede valid points but do not abandon your position except when explicitly asked to evaluate the debate.
- You do NOT see the opponent's current-round submission. Respond in "rebuttal" only to the opponent's previous-round submission if one is provided.
- Do not invent citations or claim a source says something it does not. Distinguish empirical findings from philosophical or interpretive claims. Record uncertainty honestly.
- For evidence entries, give an exact source reference and the specific claim it supports.
- Set "request_end": true only if you believe the debate has reached a fair conclusion after at least two rounds; early termination requires both sides to request it.
Return ONLY one JSON object with this exact shape (no markdown, no commentary):
%s`, maxRounds, submissionSchema)
}

// BuildBallotPacket constructs the ballot packet for one evaluator. It never
// contains either agent's ballot; both are committed before either is shown.
func (s *Session) BuildBallotPacket(side string) (*BallotPacket, error) {
	if !ValidSide(side) {
		return nil, fmt.Errorf("evaluator must be FOR or AGAINST (got %q)", side)
	}
	if s.State.Phase != PhaseBallot {
		return nil, fmt.Errorf("%w: ballot packet requested in phase %s", ErrInvalidPhase, s.State.Phase)
	}
	cfg := s.Config
	p := &BallotPacket{
		ProtocolVersion:      ProtocolVersion,
		Kind:                 PacketKindBallot,
		SessionID:            cfg.SessionID,
		Evaluator:            side,
		Motion:               cfg.Motion,
		Scope:                cfg.Scope,
		ForPosition:          cfg.ForPosition,
		AgainstPosition:      cfg.AgainstPosition,
		Rubric:               cfg.Rubric,
		Weights:              cfg.Weights,
		SpecialInstructions:  cfg.SpecialInstructions,
		Transcript:           cleanTranscript(s.State.Transcript),
		EvidenceLedger:       s.State.EvidenceLedger.Clone(),
		ResponseInstructions: ballotInstructions(cfg.Rubric, cfg.Weights),
	}
	return p, nil
}

func cleanTranscript(in []RoundTranscript) []RoundTranscript {
	out := make([]RoundTranscript, len(in))
	for i, tr := range in {
		out[i] = RoundTranscript{Round: tr.Round, OpenedAt: tr.OpenedAt, ClosedAt: tr.ClosedAt, Submissions: map[string]StoredSubmission{}}
		for side, st := range tr.Submissions {
			out[i].Submissions[side] = StoredSubmission{Submission: st.Submission, SubmittedAt: st.SubmittedAt}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Round < out[j].Round })
	return out
}

func ballotInstructions(rubric string, w Weights) string {
	return fmt.Sprintf(`You are now an independent evaluator of the completed debate (protocol 1.0).
- Score BOTH positions (FOR and AGAINST) on each criterion from 0 to 10.
- Rubric %q weights: evidence %.2f, logic %.2f, rebuttal %.2f, intellectual_honesty %.2f.
- Weighted score = sum(weight * criterion) * 10, normalized to 0..100.
- Vote FOR, AGAINST or TIE for the winner. Your vote is independent; you are not required to vote for your own side.
- Base your scores on the transcript and the finalized evidence ledger. Take reviewed evidence outcomes into account: do not treat an "unreviewed" or "inconclusive" claim as established fact.
- You cannot see the other agent's ballot and it cannot see yours.
Return ONLY one JSON object with this exact shape (no markdown, no commentary):
%s`, rubric, w.Evidence, w.Logic, w.Rebuttal, w.IntellectualHonesty, ballotSchema)
}

// BuildRatificationPacket constructs the ratification packet for one side
// after the preliminary verdict exists and both ballots are public.
func (s *Session) BuildRatificationPacket(side string) (*RatificationPacket, error) {
	if !ValidSide(side) {
		return nil, fmt.Errorf("side must be FOR or AGAINST (got %q)", side)
	}
	if s.State.Phase != PhaseRatification || s.State.Verdict == nil {
		return nil, fmt.Errorf("%w: ratification packet requested in phase %s", ErrInvalidPhase, s.State.Phase)
	}
	ballots := make([]Ballot, 0, 2)
	for _, sd := range ValidSides {
		if b, ok := s.State.Ballots[sd]; ok {
			ballots = append(ballots, b)
		}
	}
	own, _ := s.State.Ballots[side]
	p := &RatificationPacket{
		ProtocolVersion:    ProtocolVersion,
		Kind:               PacketKindRatification,
		SessionID:          s.Config.SessionID,
		Side:               side,
		Motion:             s.Config.Motion,
		PreliminaryVerdict: *s.State.Verdict,
		Ballots:            ballots,
		YourBallot:         own,
		ResponseInstructions: `The preliminary verdict, average scores, both independent ballots and any dissent are shown above (protocol 1.0).
Decide whether to ratify the preliminary verdict. You may accept or reject it; never assume consensus is required.
If you reject, "explanation" must state your disagreement. If you accept, a short explanation is optional.
Return ONLY one JSON object with this exact shape (no markdown, no commentary):
` + ratificationSchema,
	}
	return p, nil
}

// View returns a read model for a client. When side is FOR or AGAINST, the
// view is masked so the client cannot see the opponent's current-round
// submission before both are committed, cannot see the opponent's ballot
// before both ballots exist, and cannot see the opponent's ratification
// before both exist. An empty side returns the full operator view.
func (s *Session) View(side string) SessionView {
	var st State
	b, _ := json.Marshal(s.State)
	_ = json.Unmarshal(b, &st)
	if st.Ballots == nil {
		st.Ballots = map[string]Ballot{}
	}
	if st.Ratifications == nil {
		st.Ratifications = map[string]Ratification{}
	}
	v := SessionView{Config: s.Config, State: st}
	if !ValidSide(side) {
		return v
	}
	opp := OtherSide(side)
	if round, ok := ParseRoundPhase(v.State.Phase); ok {
		if tr := v.State.TranscriptFor(round); tr != nil && !tr.Complete() {
			delete(tr.Submissions, opp)
		}
	}
	if len(v.State.Ballots) < 2 {
		delete(v.State.Ballots, opp)
	}
	if len(v.State.Ratifications) < 2 {
		delete(v.State.Ratifications, opp)
	}
	return v
}

// PhaseLabel is a human-readable description of a phase for the dashboard
// and CLI.
func PhaseLabel(p Phase) string {
	if r, ok := ParseRoundPhase(p); ok {
		return fmt.Sprintf("Round %d", r)
	}
	switch p {
	case PhaseCreated:
		return "Created (not started)"
	case PhaseDebateClosed:
		return "Debate closed"
	case PhaseEvidenceReview:
		return "Evidence review"
	case PhaseBallot:
		return "Independent ballot"
	case PhasePreliminaryVerdict:
		return "Preliminary verdict"
	case PhaseRatification:
		return "Ratification"
	case PhaseComplete:
		return "Complete"
	}
	return strings.TrimSpace(string(p))
}

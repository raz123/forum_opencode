// Package debate implements the Forum debate protocol: an explicit state
// machine, blind simultaneous round submissions, neutral evidence review,
// weighted independent ballots, verdict computation and ratification.
//
// All protocol payloads are plain JSON and versioned with ProtocolVersion.
// Internal Go types are an implementation detail of the engine; agents only
// ever see the JSON packets defined in this file.
package debate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"forum/internal/evidence"
)

// ProtocolVersion is the version of the JSON agent protocol.
const ProtocolVersion = "1.0"

// Debate sides.
const (
	SideFor     = "FOR"
	SideAgainst = "AGAINST"
)

// Phase is one state of the explicit debate lifecycle.
type Phase string

const (
	PhaseCreated            Phase = "CREATED"
	PhaseDebateClosed       Phase = "DEBATE_CLOSED"
	PhaseEvidenceReview     Phase = "EVIDENCE_REVIEW"
	PhaseBallot             Phase = "BALLOT"
	PhasePreliminaryVerdict Phase = "PRELIMINARY_VERDICT"
	PhaseRatification       Phase = "RATIFICATION"
	PhaseComplete           Phase = "COMPLETE"
)

// RoundPhaseName returns "ROUND_01" .. "ROUND_10".
func RoundPhaseName(round int) Phase { return Phase(fmt.Sprintf("ROUND_%02d", round)) }

// ParseRoundPhase parses a round phase name and reports whether p is one.
func ParseRoundPhase(p Phase) (int, bool) {
	s := string(p)
	var n int
	if len(s) != len("ROUND_00") || !strings.HasPrefix(s, "ROUND_") {
		return 0, false
	}
	if _, err := fmt.Sscanf(s, "ROUND_%02d", &n); err != nil {
		return 0, false
	}
	if n < 1 || n > MaxRoundsLimit {
		return 0, false
	}
	if RoundPhaseName(n) != p {
		return 0, false
	}
	return n, true
}

// MaxRoundsLimit is the protocol ceiling on debating rounds. Administrative
// stages do not count toward it.
const MaxRoundsLimit = 10

// DefaultMaxRounds is used when a debate does not specify a round count.
const DefaultMaxRounds = 10

// ValidSides lists the sides supported by the initial release.
var ValidSides = []string{SideFor, SideAgainst}

// OtherSide returns the opposing side.
func OtherSide(side string) string {
	if side == SideFor {
		return SideAgainst
	}
	if side == SideAgainst {
		return SideFor
	}
	return ""
}

// ValidSide reports whether s is FOR or AGAINST.
func ValidSide(s string) bool { return s == SideFor || s == SideAgainst }

// Weights holds rubric criteria weights. They must be non-negative and sum
// to 1 so a 0..10 criterion score maps deterministically onto 0..100.
type Weights struct {
	Evidence            float64 `json:"evidence"`
	Logic               float64 `json:"logic"`
	Rebuttal            float64 `json:"rebuttal"`
	IntellectualHonesty float64 `json:"intellectual_honesty"`
}

// Rubric names.
const (
	RubricBalanced = "balanced"
	RubricLogical  = "logical"
)

// RubricWeights returns the canonical weights for a named rubric.
func RubricWeights(name string) (Weights, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case RubricBalanced:
		return Weights{Evidence: 0.40, Logic: 0.30, Rebuttal: 0.20, IntellectualHonesty: 0.10}, true
	case RubricLogical:
		return Weights{Evidence: 0.10, Logic: 0.60, Rebuttal: 0.20, IntellectualHonesty: 0.10}, true
	default:
		return Weights{}, false
	}
}

// AgentConfig records non-secret agent configuration for a debate. Provider
// credentials are never stored in a session; they live in environment
// variables referenced by the runtime agent configuration.
type AgentConfig struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

// Config is the frozen debate configuration, written to config.json when the
// debate is created. Agents cannot change it afterwards.
type Config struct {
	ProtocolVersion     string                 `json:"protocol_version"`
	SessionID           string                 `json:"session_id,omitempty"`
	Motion              string                 `json:"motion"`
	Scope               string                 `json:"scope"`
	Definitions         []string               `json:"definitions"`
	ForPosition         string                 `json:"for_position"`
	AgainstPosition     string                 `json:"against_position"`
	MaxRounds           int                    `json:"max_rounds"`
	Rubric              string                 `json:"rubric"`
	Weights             Weights                `json:"weights"`
	SpecialInstructions string                 `json:"special_instructions"`
	Agents              map[string]AgentConfig `json:"agents,omitempty"`
	CreatedAt           string                 `json:"created_at"`
	ConfigHash          string                 `json:"config_hash,omitempty"`
}

// canonicalConfig returns a copy without ConfigHash for hashing.
func (c Config) canonical() Config {
	c.ConfigHash = ""
	if c.ProtocolVersion == "" {
		c.ProtocolVersion = ProtocolVersion
	}
	return c
}

// ComputeHash returns the deterministic SHA-256 hash of the frozen config.
func (c Config) ComputeHash() string {
	b, _ := json.Marshal(c.canonical())
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// EvidenceInput is a piece of evidence as proposed by a debater.
type EvidenceInput struct {
	ID           string `json:"id"`
	Claim        string `json:"claim"`
	Source       string `json:"source"`
	EvidenceType string `json:"evidence_type"`
}

// Submission is a debater's round submission (protocol v1.0).
type Submission struct {
	ProtocolVersion string          `json:"protocol_version"`
	SessionID       string          `json:"session_id"`
	Round           int             `json:"round"`
	Side            string          `json:"side"`
	Argument        string          `json:"argument"`
	Rebuttal        string          `json:"rebuttal"`
	Evidence        []EvidenceInput `json:"evidence"`
	Concessions     []string        `json:"concessions"`
	Questions       []string        `json:"questions"`
	Uncertainties   []string        `json:"uncertainties"`
	RequestEnd      bool            `json:"request_end"`
	Improvements    []string        `json:"improvements"`
}

// StoredSubmission keeps the normalized submission, the exact original
// payload and when it was accepted.
type StoredSubmission struct {
	Submission  Submission      `json:"submission"`
	Raw         json.RawMessage `json:"raw,omitempty"`
	SubmittedAt string          `json:"submitted_at"`
}

// RoundTranscript holds the two blind submissions for one round.
type RoundTranscript struct {
	Round       int                         `json:"round"`
	OpenedAt    string                      `json:"opened_at,omitempty"`
	ClosedAt    string                      `json:"closed_at,omitempty"`
	Submissions map[string]StoredSubmission `json:"submissions"`
}

// Complete reports whether both sides have submitted for the round.
func (r *RoundTranscript) Complete() bool {
	_, okFor := r.Submissions[SideFor]
	_, okAgainst := r.Submissions[SideAgainst]
	return okFor && okAgainst
}

// CriteriaScores holds one evaluator's 0..10 scores for a single position.
type CriteriaScores struct {
	Evidence            float64 `json:"evidence"`
	Logic               float64 `json:"logic"`
	Rebuttal            float64 `json:"rebuttal"`
	IntellectualHonesty float64 `json:"intellectual_honesty"`
}

// Ballot is one agent's independent evaluation of both positions.
type Ballot struct {
	ProtocolVersion string                    `json:"protocol_version,omitempty"`
	SessionID       string                    `json:"session_id,omitempty"`
	Evaluator       string                    `json:"evaluator"`
	Scores          map[string]CriteriaScores `json:"scores"`
	Vote            string                    `json:"vote"`
	Rationale       string                    `json:"rationale"`
	SubmittedAt     string                    `json:"submitted_at,omitempty"`
}

// Ratification is one agent's explicit response to the preliminary verdict.
type Ratification struct {
	ProtocolVersion string `json:"protocol_version,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	Side            string `json:"side"`
	Accept          bool   `json:"accept"`
	Explanation     string `json:"explanation"`
	SubmittedAt     string `json:"submitted_at,omitempty"`
}

// Vote values allowed in a ballot.
const (
	VoteFor     = "FOR"
	VoteAgainst = "AGAINST"
	VoteTie     = "TIE"
)

// Verdict statuses for the vote round.
const (
	VoteStatusUnanimous = "unanimous"
	VoteStatusSplit     = "split"
	VoteStatusTied      = "tied"
)

// Verdict outcomes.
const (
	OutcomeFor     = "FOR"
	OutcomeAgainst = "AGAINST"
	OutcomeTie     = "TIE"
)

// Ratification / final outcome values.
const (
	RatificationMutualAgreement = "MUTUAL_AGREEMENT"
	RatificationOneSided        = "ONE_SIDED_RATIFICATION"
	RatificationDisagreement    = "DISAGREEMENT"
	RatificationTie             = "TIE"
	RatificationIncomplete      = "INCOMPLETE"
)

// Verdict is the deterministic result computed from both independent ballots.
type Verdict struct {
	ProtocolVersion string             `json:"protocol_version"`
	SessionID       string             `json:"session_id"`
	ComputedAt      string             `json:"computed_at"`
	BallotCount     int                `json:"ballot_count"`
	AverageScores   map[string]float64 `json:"average_scores"`
	Votes           map[string]int     `json:"votes"`
	VoteStatus      string             `json:"vote_status"`
	ScoreLeader     string             `json:"score_leader"`
	Winner          string             `json:"winner"`
	Basis           string             `json:"basis"`
	Dissent         []string           `json:"dissent,omitempty"`
}

// AuditEntry is one append-only audit event recorded in the session state.
type AuditEntry struct {
	Event  string `json:"event"`
	At     string `json:"at"`
	Detail string `json:"detail,omitempty"`
}

// State is the mutable session state persisted to state.json.
type State struct {
	ProtocolVersion    string                  `json:"protocol_version"`
	SessionID          string                  `json:"session_id"`
	Phase              Phase                   `json:"phase"`
	CurrentRound       int                     `json:"current_round"`
	ConfigHash         string                  `json:"config_hash"`
	EndedEarly         bool                    `json:"ended_early,omitempty"`
	Transcript         []RoundTranscript       `json:"transcript"`
	EvidenceLedger     evidence.Ledger         `json:"evidence_ledger"`
	Ballots            map[string]Ballot       `json:"ballots"`
	Verdict            *Verdict                `json:"verdict,omitempty"`
	Ratifications      map[string]Ratification `json:"ratifications"`
	RatificationStatus string                  `json:"ratification_status,omitempty"`
	FinalOutcome       string                  `json:"final_outcome,omitempty"`
	Audit              []AuditEntry            `json:"audit"`
	CreatedAt          string                  `json:"created_at"`
	UpdatedAt          string                  `json:"updated_at"`
}

// RoundTranscript returns the transcript for a specific round.
func (s *State) TranscriptFor(round int) *RoundTranscript {
	for i := range s.Transcript {
		if s.Transcript[i].Round == round {
			return &s.Transcript[i]
		}
	}
	return nil
}

// CurrentTranscript returns the transcript for the current round, if any.
func (s *State) CurrentTranscript() *RoundTranscript {
	return s.TranscriptFor(s.CurrentRound)
}

// AddAudit appends an audit event.
func (s *State) AddAudit(t, event, detail string) {
	s.Audit = append(s.Audit, AuditEntry{Event: event, At: t, Detail: detail})
}

// Session binds a frozen Config to its mutable State and filesystem location.
type Session struct {
	Config Config `json:"config"`
	State  State  `json:"state"`

	dir          string
	configExtras map[string]json.RawMessage
	stateExtras  map[string]json.RawMessage
}

// Dir returns the session directory on disk.
func (s *Session) Dir() string { return s.dir }

// SessionSummary is the compact listing shown by `forum list`.
type SessionSummary struct {
	SessionID          string `json:"session_id"`
	Motion             string `json:"motion"`
	Phase              Phase  `json:"phase"`
	CurrentRound       int    `json:"current_round"`
	MaxRounds          int    `json:"max_rounds"`
	Rubric             string `json:"rubric"`
	Winner             string `json:"winner,omitempty"`
	FinalOutcome       string `json:"final_outcome,omitempty"`
	RatificationStatus string `json:"ratification_status,omitempty"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

// Summary builds a summary for listings.
func (s *Session) Summary() SessionSummary {
	sum := SessionSummary{
		SessionID:    s.Config.SessionID,
		Motion:       s.Config.Motion,
		Phase:        s.State.Phase,
		CurrentRound: s.State.CurrentRound,
		MaxRounds:    s.Config.MaxRounds,
		Rubric:       s.Config.Rubric,
		CreatedAt:    s.State.CreatedAt,
		UpdatedAt:    s.State.UpdatedAt,
	}
	if s.State.Verdict != nil {
		sum.Winner = s.State.Verdict.Winner
	}
	sum.FinalOutcome = s.State.FinalOutcome
	sum.RatificationStatus = s.State.RatificationStatus
	return sum
}

// Packet kinds sent to agents.
const (
	PacketKindRound        = "round"
	PacketKindBallot       = "ballot"
	PacketKindRatification = "ratification"
)

// RoundPacket is the JSON packet a debater receives for its current turn. It
// intentionally contains only the opponent's *previous* round submission, so
// the two agents' current-round submissions stay blind to each other.
type RoundPacket struct {
	ProtocolVersion            string           `json:"protocol_version"`
	Kind                       string           `json:"kind"`
	SessionID                  string           `json:"session_id"`
	Round                      int              `json:"round"`
	MaxRounds                  int              `json:"max_rounds"`
	Side                       string           `json:"side"`
	Motion                     string           `json:"motion"`
	Scope                      string           `json:"scope"`
	Definitions                []string         `json:"definitions"`
	Position                   string           `json:"position"`
	OpponentPosition           string           `json:"opponent_position"`
	Rubric                     string           `json:"rubric"`
	Weights                    Weights          `json:"weights"`
	SpecialInstructions        string           `json:"special_instructions"`
	PreviousOpponentSubmission *Submission      `json:"previous_opponent_submission"`
	YourPreviousSubmission     *Submission      `json:"your_previous_submission"`
	EvidenceLedger             []evidence.Entry `json:"evidence_ledger"`
	ResponseInstructions       string           `json:"response_instructions"`
}

// BallotPacket is the JSON packet an agent receives when voting. It contains
// no other agent's ballot; both ballots are committed before either is shown.
type BallotPacket struct {
	ProtocolVersion      string            `json:"protocol_version"`
	Kind                 string            `json:"kind"`
	SessionID            string            `json:"session_id"`
	Evaluator            string            `json:"evaluator"`
	Motion               string            `json:"motion"`
	Scope                string            `json:"scope"`
	ForPosition          string            `json:"for_position"`
	AgainstPosition      string            `json:"against_position"`
	Rubric               string            `json:"rubric"`
	Weights              Weights           `json:"weights"`
	SpecialInstructions  string            `json:"special_instructions"`
	Transcript           []RoundTranscript `json:"transcript"`
	EvidenceLedger       evidence.Ledger   `json:"evidence_ledger"`
	ResponseInstructions string            `json:"response_instructions"`
}

// RatificationPacket is sent to both agents after the preliminary verdict has
// been computed and both ballots are public.
type RatificationPacket struct {
	ProtocolVersion      string   `json:"protocol_version"`
	Kind                 string   `json:"kind"`
	SessionID            string   `json:"session_id"`
	Side                 string   `json:"side"`
	Motion               string   `json:"motion"`
	PreliminaryVerdict   Verdict  `json:"preliminary_verdict"`
	Ballots              []Ballot `json:"ballots"`
	YourBallot           Ballot   `json:"your_ballot"`
	ResponseInstructions string   `json:"response_instructions"`
}

// SessionView is a read model returned to clients, optionally masked for a
// specific side so that blind submissions and blind ballots stay blind.
type SessionView struct {
	Config Config `json:"config"`
	State  State  `json:"state"`
}

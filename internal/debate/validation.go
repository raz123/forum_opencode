package debate

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// ValidationError collects every field-level problem in a payload so callers
// get a complete report rather than failing on the first issue.
type ValidationError struct {
	Errors []string
}

func (e *ValidationError) Error() string {
	if len(e.Errors) == 1 {
		return "validation failed: " + e.Errors[0]
	}
	return fmt.Sprintf("validation failed (%d problems): %s", len(e.Errors), strings.Join(e.Errors, "; "))
}

func newValidationError(errs ...string) error {
	if len(errs) == 0 {
		return nil
	}
	return &ValidationError{Errors: errs}
}

// IsValidationError reports whether err is a ValidationError.
func IsValidationError(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}$`)

// ValidateSessionID checks the filesystem-safe session id format.
func ValidateSessionID(id string) error {
	if !sessionIDPattern.MatchString(id) {
		return fmt.Errorf("session_id %q must match %s", id, sessionIDPattern.String())
	}
	return nil
}

// ValidateWeights checks non-negativity and that weights sum to 1.
func ValidateWeights(w Weights) error {
	var errs []string
	check := func(name string, v float64) {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			errs = append(errs, fmt.Sprintf("weight %s must be between 0 and 1 (got %v)", name, v))
		}
	}
	check("evidence", w.Evidence)
	check("logic", w.Logic)
	check("rebuttal", w.Rebuttal)
	check("intellectual_honesty", w.IntellectualHonesty)
	sum := w.Evidence + w.Logic + w.Rebuttal + w.IntellectualHonesty
	if math.Abs(sum-1.0) > 1e-6 {
		errs = append(errs, fmt.Sprintf("weights must sum to 1 (got %.6f)", sum))
	}
	return newValidationError(errs...)
}

// NormalizeConfig trims fields, applies documented defaults (10 rounds,
// balanced rubric, standard positions) and validates the configuration.
func NormalizeConfig(c *Config) error {
	c.SessionID = strings.TrimSpace(c.SessionID)
	c.Motion = strings.TrimSpace(c.Motion)
	c.Scope = strings.TrimSpace(c.Scope)
	c.SpecialInstructions = strings.TrimSpace(c.SpecialInstructions)
	c.Rubric = strings.ToLower(strings.TrimSpace(c.Rubric))
	c.ForPosition = strings.TrimSpace(c.ForPosition)
	c.AgainstPosition = strings.TrimSpace(c.AgainstPosition)
	for i := range c.Definitions {
		c.Definitions[i] = strings.TrimSpace(c.Definitions[i])
	}
	c.ConfigHash = ""

	if c.ProtocolVersion == "" {
		c.ProtocolVersion = ProtocolVersion
	}
	if c.MaxRounds == 0 {
		c.MaxRounds = DefaultMaxRounds
	}
	if c.Rubric == "" {
		c.Rubric = RubricBalanced
	}
	if c.ForPosition == "" {
		c.ForPosition = "Defends the proposition."
	}
	if c.AgainstPosition == "" {
		c.AgainstPosition = "Challenges the proposition."
	}

	var errs []string
	if c.ProtocolVersion != ProtocolVersion {
		errs = append(errs, fmt.Sprintf("protocol_version must be %q (got %q)", ProtocolVersion, c.ProtocolVersion))
	}
	if err := ValidateSessionID(c.SessionID); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Motion == "" {
		errs = append(errs, "motion is required")
	}
	if c.MaxRounds < 1 || c.MaxRounds > MaxRoundsLimit {
		errs = append(errs, fmt.Sprintf("max_rounds must be between 1 and %d (got %d)", MaxRoundsLimit, c.MaxRounds))
	}
	canonical, knownRubric := RubricWeights(c.Rubric)
	if !knownRubric {
		errs = append(errs, fmt.Sprintf("rubric must be %q or %q (got %q)", RubricBalanced, RubricLogical, c.Rubric))
	} else {
		zero := Weights{}
		if c.Weights == zero {
			c.Weights = canonical
		} else if err := ValidateWeights(c.Weights); err != nil {
			errs = append(errs, err.Error())
		}
	}
	for side, ac := range c.Agents {
		if !ValidSide(side) {
			errs = append(errs, fmt.Sprintf("agents: unknown side %q", side))
		}
		if strings.TrimSpace(ac.Provider) == "" {
			errs = append(errs, fmt.Sprintf("agents.%s.provider is required", side))
		}
	}
	if len(errs) > 0 {
		return newValidationError(errs...)
	}
	return nil
}

// ValidateSubmission validates a round submission against the session state
// it is being submitted to.
func ValidateSubmission(sub Submission, sessionID string, round int, expectedSide string) error {
	var errs []string
	if sub.ProtocolVersion != ProtocolVersion {
		errs = append(errs, fmt.Sprintf("protocol_version must be %q (got %q)", ProtocolVersion, sub.ProtocolVersion))
	}
	if sub.SessionID != sessionID {
		errs = append(errs, fmt.Sprintf("session_id %q does not match this session %q", sub.SessionID, sessionID))
	}
	if sub.Round != round {
		errs = append(errs, fmt.Sprintf("round %d does not match the current round %d", sub.Round, round))
	}
	if sub.Side != expectedSide {
		errs = append(errs, fmt.Sprintf("side %q does not match expected side %q", sub.Side, expectedSide))
	}
	if strings.TrimSpace(sub.Argument) == "" {
		errs = append(errs, "argument is required")
	}
	seenID := map[string]bool{}
	for i, ev := range sub.Evidence {
		prefix := fmt.Sprintf("evidence[%d]", i)
		if strings.TrimSpace(ev.Claim) == "" {
			errs = append(errs, prefix+".claim is required")
		}
		if strings.TrimSpace(ev.Source) == "" {
			errs = append(errs, prefix+".source is required")
		}
		if strings.TrimSpace(ev.EvidenceType) == "" {
			errs = append(errs, prefix+".evidence_type is required")
		}
		if id := strings.TrimSpace(ev.ID); id != "" {
			if seenID[id] {
				errs = append(errs, fmt.Sprintf("%s.id %q is duplicated in this submission", prefix, id))
			}
			seenID[id] = true
		}
	}
	return newValidationError(errs...)
}

// NormalizeSubmission trims strings and fills deterministic evidence ids for
// entries that omitted them. existingIDs is the set of ids already present in
// the session evidence ledger.
func NormalizeSubmission(sub *Submission, round int, existingIDs map[string]bool) error {
	sub.ProtocolVersion = strings.TrimSpace(sub.ProtocolVersion)
	sub.SessionID = strings.TrimSpace(sub.SessionID)
	sub.Side = strings.TrimSpace(sub.Side)
	sub.Argument = strings.TrimSpace(sub.Argument)
	sub.Rebuttal = strings.TrimSpace(sub.Rebuttal)
	sub.Concessions = trimList(sub.Concessions)
	sub.Questions = trimList(sub.Questions)
	sub.Uncertainties = trimList(sub.Uncertainties)
	sub.Improvements = trimList(sub.Improvements)

	used := map[string]bool{}
	for id := range existingIDs {
		used[id] = true
	}
	for i := range sub.Evidence {
		ev := &sub.Evidence[i]
		ev.ID = strings.TrimSpace(ev.ID)
		ev.Claim = strings.TrimSpace(ev.Claim)
		ev.Source = strings.TrimSpace(ev.Source)
		ev.EvidenceType = strings.ToLower(strings.TrimSpace(ev.EvidenceType))
	}
	// Assign ids after validating provided ones, so generated ids never
	// collide with provided ids or earlier ledger ids.
	for i := range sub.Evidence {
		if sub.Evidence[i].ID != "" {
			used[sub.Evidence[i].ID] = true
		}
	}
	seq := 0
	for i := range sub.Evidence {
		if sub.Evidence[i].ID != "" {
			continue
		}
		for {
			seq++
			candidate := fmt.Sprintf("%s-R%02d-E%02d", sub.Side, round, seq)
			if !used[candidate] {
				used[candidate] = true
				sub.Evidence[i].ID = candidate
				break
			}
		}
	}
	return nil
}

func trimList(in []string) []string {
	if in == nil {
		return []string{}
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func validScore(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 10
}

// ValidateBallot validates an independent ballot. expectedSide is the side
// casting the ballot.
func ValidateBallot(b Ballot, sessionID string, expectedSide string) error {
	var errs []string
	if b.ProtocolVersion != "" && b.ProtocolVersion != ProtocolVersion {
		errs = append(errs, fmt.Sprintf("protocol_version must be %q (got %q)", ProtocolVersion, b.ProtocolVersion))
	}
	if b.SessionID != "" && b.SessionID != sessionID {
		errs = append(errs, fmt.Sprintf("session_id %q does not match this session %q", b.SessionID, sessionID))
	}
	if b.Evaluator != expectedSide {
		errs = append(errs, fmt.Sprintf("evaluator %q does not match expected side %q", b.Evaluator, expectedSide))
	}
	if len(b.Scores) != 2 {
		errs = append(errs, "scores must contain exactly FOR and AGAINST")
	}
	for _, target := range ValidSides {
		sc, ok := b.Scores[target]
		if !ok {
			errs = append(errs, fmt.Sprintf("scores.%s is required", target))
			continue
		}
		check := func(name string, v float64) {
			if !validScore(v) {
				errs = append(errs, fmt.Sprintf("scores.%s.%s must be between 0 and 10 (got %v)", target, name, v))
			}
		}
		check("evidence", sc.Evidence)
		check("logic", sc.Logic)
		check("rebuttal", sc.Rebuttal)
		check("intellectual_honesty", sc.IntellectualHonesty)
	}
	for target := range b.Scores {
		if !ValidSide(target) {
			errs = append(errs, fmt.Sprintf("scores has unknown target %q", target))
		}
	}
	switch b.Vote {
	case VoteFor, VoteAgainst, VoteTie:
	default:
		errs = append(errs, fmt.Sprintf("vote must be FOR, AGAINST or TIE (got %q)", b.Vote))
	}
	if strings.TrimSpace(b.Rationale) == "" {
		errs = append(errs, "rationale is required")
	}
	return newValidationError(errs...)
}

// ValidateRatification validates an agent's response to the preliminary verdict.
func ValidateRatification(r Ratification, sessionID string, expectedSide string) error {
	var errs []string
	if r.ProtocolVersion != "" && r.ProtocolVersion != ProtocolVersion {
		errs = append(errs, fmt.Sprintf("protocol_version must be %q (got %q)", ProtocolVersion, r.ProtocolVersion))
	}
	if r.SessionID != "" && r.SessionID != sessionID {
		errs = append(errs, fmt.Sprintf("session_id %q does not match this session %q", r.SessionID, sessionID))
	}
	if r.Side != expectedSide {
		errs = append(errs, fmt.Sprintf("side %q does not match expected side %q", r.Side, expectedSide))
	}
	if !r.Accept && strings.TrimSpace(r.Explanation) == "" {
		errs = append(errs, "explanation is required when rejecting the preliminary verdict")
	}
	return newValidationError(errs...)
}

// ValidPhase reports whether p is a recognized phase.
func ValidPhase(p Phase) bool {
	if _, ok := ParseRoundPhase(p); ok {
		return true
	}
	switch p {
	case PhaseCreated, PhaseDebateClosed, PhaseEvidenceReview, PhaseBallot,
		PhasePreliminaryVerdict, PhaseRatification, PhaseComplete:
		return true
	}
	return false
}

// validateLoadedConfig checks a frozen config read from disk.
func validateLoadedConfig(c Config, id string) error {
	var errs []string
	if c.SessionID != id {
		errs = append(errs, fmt.Sprintf("config session_id %q does not match directory %q", c.SessionID, id))
	}
	if c.ProtocolVersion != ProtocolVersion {
		errs = append(errs, fmt.Sprintf("config protocol_version must be %q (got %q)", ProtocolVersion, c.ProtocolVersion))
	}
	if strings.TrimSpace(c.Motion) == "" {
		errs = append(errs, "config motion is empty")
	}
	if c.MaxRounds < 1 || c.MaxRounds > MaxRoundsLimit {
		errs = append(errs, fmt.Sprintf("config max_rounds %d out of range 1..%d", c.MaxRounds, MaxRoundsLimit))
	}
	if err := ValidateWeights(c.Weights); err != nil {
		errs = append(errs, "config weights: "+err.Error())
	}
	if c.ConfigHash == "" {
		errs = append(errs, "config_hash is missing")
	} else if c.ConfigHash != c.ComputeHash() {
		errs = append(errs, "config_hash does not match the frozen configuration (config was modified after creation)")
	}
	return newValidationError(errs...)
}

// ValidateState checks structural invariants of a state loaded from disk and
// verifies it belongs to the given config.
func ValidateState(st *State, cfg Config) error {
	var errs []string
	if st.SessionID != cfg.SessionID {
		errs = append(errs, fmt.Sprintf("state session_id %q does not match config %q", st.SessionID, cfg.SessionID))
	}
	if st.ConfigHash != cfg.ComputeHash() {
		errs = append(errs, "state config_hash does not match the frozen config (config was modified after creation)")
	}
	if !ValidPhase(st.Phase) {
		errs = append(errs, fmt.Sprintf("unknown phase %q", st.Phase))
	}
	if r, ok := ParseRoundPhase(st.Phase); ok {
		if r != st.CurrentRound {
			errs = append(errs, fmt.Sprintf("phase %s disagrees with current_round %d", st.Phase, st.CurrentRound))
		}
		switch r {
		case 1:
			if st.CurrentRound != 1 {
				errs = append(errs, "first round phase requires current_round 1")
			}
		default:
			if st.CurrentRound != r {
				errs = append(errs, fmt.Sprintf("round phase %s requires current_round %d", st.Phase, r))
			}
		}
		if r > cfg.MaxRounds {
			errs = append(errs, fmt.Sprintf("round %d exceeds max_rounds %d", r, cfg.MaxRounds))
		}
	} else if st.CurrentRound < 0 || st.CurrentRound > cfg.MaxRounds {
		errs = append(errs, fmt.Sprintf("current_round %d out of range 0..%d", st.CurrentRound, cfg.MaxRounds))
	}
	if err := st.EvidenceLedger.Validate(); err != nil {
		errs = append(errs, "evidence_ledger: "+err.Error())
	}
	if st.Ballots == nil {
		st.Ballots = map[string]Ballot{}
	}
	if st.Ratifications == nil {
		st.Ratifications = map[string]Ratification{}
	}
	for side, b := range st.Ballots {
		if !ValidSide(side) {
			errs = append(errs, fmt.Sprintf("ballots has unknown side %q", side))
			continue
		}
		if b.Evaluator != side {
			errs = append(errs, fmt.Sprintf("ballot key %q has evaluator %q", side, b.Evaluator))
		}
	}
	for side := range st.Ratifications {
		if !ValidSide(side) {
			errs = append(errs, fmt.Sprintf("ratifications has unknown side %q", side))
		}
	}
	// Consistency gates: later phases imply earlier work exists.
	if phaseIndex(st.Phase) >= phaseIndex(PhasePreliminaryVerdict) && st.Verdict == nil {
		errs = append(errs, fmt.Sprintf("phase %s requires a computed verdict", st.Phase))
	}
	if phaseIndex(st.Phase) >= phaseIndex(PhaseBallot) && !st.EvidenceLedger.Finalized {
		errs = append(errs, fmt.Sprintf("phase %s requires a finalized evidence ledger", st.Phase))
	}
	if phaseIndex(st.Phase) >= phaseIndex(PhasePreliminaryVerdict) && len(st.Ballots) != 2 {
		errs = append(errs, fmt.Sprintf("phase %s requires both ballots", st.Phase))
	}
	if st.Phase == PhaseComplete && len(st.Ratifications) != 2 {
		errs = append(errs, "COMPLETE phase requires both ratifications")
	}
	return newValidationError(errs...)
}

// phaseIndex gives a total order for lifecycle phases; round phases are
// ordered by their round number between CREATED and DEBATE_CLOSED.
func phaseIndex(p Phase) int {
	if r, ok := ParseRoundPhase(p); ok {
		return 10 + r
	}
	switch p {
	case PhaseCreated:
		return 0
	case PhaseDebateClosed:
		return 10 + MaxRoundsLimit + 1
	case PhaseEvidenceReview:
		return 100
	case PhaseBallot:
		return 110
	case PhasePreliminaryVerdict:
		return 120
	case PhaseRatification:
		return 130
	case PhaseComplete:
		return 140
	}
	return -1
}

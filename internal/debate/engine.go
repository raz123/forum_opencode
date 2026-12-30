package debate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"forum/internal/evidence"
)

// Engine sentinel errors.
var (
	ErrSessionExists         = errors.New("session already exists")
	ErrSessionNotFound       = errors.New("session not found")
	ErrDuplicateSubmission   = errors.New("duplicate submission for side in this round")
	ErrRoundIncomplete       = errors.New("both sides must submit before the round can advance")
	ErrInvalidPhase          = errors.New("operation not allowed in current phase")
	ErrDuplicateBallot       = errors.New("ballot already submitted by this side")
	ErrDuplicateRatification = errors.New("ratification already submitted by this side")
	ErrComplete              = errors.New("debate is already complete")
	ErrNothingToRun          = errors.New("nothing for the automated runner to do in this phase")
)

// Engine is the debate orchestration engine. Mutating operations are
// serialized in-process by a mutex and cross-process by a per-session file
// lock; each mutation is committed atomically to state.json.
type Engine struct {
	Store *Store
	// Now is the clock; tests may replace it for deterministic timestamps.
	Now func() time.Time

	mu sync.Mutex
}

// NewEngine returns an Engine rooted at sessionsDir.
func NewEngine(sessionsDir string) *Engine {
	return &Engine{Store: NewStore(sessionsDir), Now: time.Now}
}

func (e *Engine) now() string {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	return now().UTC().Format(time.RFC3339)
}

// mutate loads a session under the engine mutex and session file lock, runs
// fn, then atomically saves the state. If fn returns an error nothing is
// saved, so failed operations never partially mutate persisted state.
func (e *Engine) mutate(id string, fn func(s *Session, now string) error) (*Session, error) {
	if err := ValidateSessionID(id); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	if !e.Store.Exists(id) {
		// A session directory may exist while state/config is being created or
		// recovered; Exists checks both required files.
		if !fileExists(e.Store.SessionDir(id)) {
			return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
		}
	}
	lock, err := e.Store.Lock(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Release() }()

	s, err := e.Store.Load(id)
	if err != nil {
		return nil, err
	}
	now := e.now()
	if err := fn(s, now); err != nil {
		return nil, err
	}
	s.State.UpdatedAt = now
	if err := e.Store.SaveState(s); err != nil {
		return nil, err
	}
	return s, nil
}

// Create validates and freezes a new debate configuration and writes its
// initial session state. Config fields default to 10 rounds, balanced rubric
// and standard FOR/AGAINST positions when omitted.
func (e *Engine) Create(cfg Config) (*Session, error) {
	if err := NormalizeConfig(&cfg); err != nil {
		return nil, err
	}
	now := e.now()
	if cfg.CreatedAt == "" {
		cfg.CreatedAt = now
	}
	cfg.ConfigHash = cfg.ComputeHash()

	initial := State{
		ProtocolVersion: ProtocolVersion,
		SessionID:       cfg.SessionID,
		Phase:           PhaseCreated,
		CurrentRound:    0,
		ConfigHash:      cfg.ConfigHash,
		Transcript:      []RoundTranscript{},
		Ballots:         map[string]Ballot{},
		Ratifications:   map[string]Ratification{},
		Audit:           []AuditEntry{},
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	initial.AddAudit(now, "create", fmt.Sprintf("motion=%q max_rounds=%d rubric=%s", cfg.Motion, cfg.MaxRounds, cfg.Rubric))

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Store.Exists(cfg.SessionID) {
		return nil, fmt.Errorf("%w: %s", ErrSessionExists, cfg.SessionID)
	}
	lockPath := e.Store.SessionDir(cfg.SessionID)
	if fileExists(lockPath) {
		entries, err := readDirNames(lockPath)
		if err == nil && len(entries) > 0 {
			return nil, fmt.Errorf("%w: %s", ErrSessionExists, cfg.SessionID)
		}
	}
	return e.Store.create(cfg, initial, nil, nil)
}

// Load returns a session snapshot. It is read-only and does not lock; writes
// always publish whole files atomically.
func (e *Engine) Load(id string) (*Session, error) {
	return e.Store.Load(id)
}

// List returns summaries of every session, sorted by session id.
func (e *Engine) List() ([]SessionSummary, error) {
	ids, err := e.Store.ListIDs()
	if err != nil {
		return nil, err
	}
	out := make([]SessionSummary, 0, len(ids))
	for _, id := range ids {
		s, err := e.Store.Load(id)
		if err != nil {
			return nil, fmt.Errorf("load session %s: %w", id, err)
		}
		out = append(out, s.Summary())
	}
	return out, nil
}

// Advance moves the state machine to its next phase:
//
//	CREATED -> ROUND_01
//	ROUND_N -> ROUND_{N+1} | DEBATE_CLOSED (max rounds, or both request end after round 2)
//	DEBATE_CLOSED -> EVIDENCE_REVIEW
//	PRELIMINARY_VERDICT -> RATIFICATION
//
// EVIDENCE_REVIEW -> BALLOT happens only via FinalizeEvidence, and both
// ballots / ratifications complete their phases automatically once both
// independent responses exist. Administrative phases never consume rounds.
func (e *Engine) Advance(id string) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		return advanceState(s, now)
	})
}

func advanceState(s *Session, now string) error {
	st := &s.State
	if st.Phase == PhaseComplete {
		return ErrComplete
	}
	if round, ok := ParseRoundPhase(st.Phase); ok {
		tr := st.CurrentTranscript()
		if tr == nil {
			return fmt.Errorf("state is missing transcript for round %d", round)
		}
		if !tr.Complete() {
			missing := missingSides(tr)
			return fmt.Errorf("%w: round %d is missing submission from %s", ErrRoundIncomplete, round, strings.Join(missing, ", "))
		}
		tr.ClosedAt = now

		forSub := tr.Submissions[SideFor].Submission
		againstSub := tr.Submissions[SideAgainst].Submission
		bothRequestEnd := forSub.RequestEnd && againstSub.RequestEnd
		earlyEnd := round >= 2 && bothRequestEnd

		if round >= s.Config.MaxRounds || earlyEnd {
			st.Phase = PhaseDebateClosed
			if earlyEnd {
				st.EndedEarly = true
			}
			reason := fmt.Sprintf("after round %d", round)
			if earlyEnd {
				reason = fmt.Sprintf("early termination requested by both sides after round %d", round)
			} else if round >= s.Config.MaxRounds {
				reason = fmt.Sprintf("max_rounds=%d reached", s.Config.MaxRounds)
			}
			st.AddAudit(now, "debate_closed", reason)
			return nil
		}
		next := round + 1
		st.CurrentRound = next
		st.Phase = RoundPhaseName(next)
		if st.TranscriptFor(next) == nil {
			st.Transcript = append(st.Transcript, RoundTranscript{
				Round:       next,
				OpenedAt:    now,
				Submissions: map[string]StoredSubmission{},
			})
		}
		st.AddAudit(now, "round_open", fmt.Sprintf("round=%d", next))
		return nil
	}

	switch st.Phase {
	case PhaseCreated:
		st.CurrentRound = 1
		st.Phase = RoundPhaseName(1)
		if st.TranscriptFor(1) == nil {
			st.Transcript = append(st.Transcript, RoundTranscript{
				Round:       1,
				OpenedAt:    now,
				Submissions: map[string]StoredSubmission{},
			})
		}
		st.AddAudit(now, "start", "round 1 opened")
		return nil
	case PhaseDebateClosed:
		st.Phase = PhaseEvidenceReview
		st.AddAudit(now, "evidence_review_opened", fmt.Sprintf("entries=%d", len(st.EvidenceLedger.Entries)))
		return nil
	case PhaseEvidenceReview:
		return fmt.Errorf("%w: evidence review must be finalized before voting (use finalize-evidence)", ErrInvalidPhase)
	case PhaseBallot:
		return fmt.Errorf("%w: waiting for both independent ballots", ErrInvalidPhase)
	case PhasePreliminaryVerdict:
		st.Phase = PhaseRatification
		winner := ""
		if st.Verdict != nil {
			winner = st.Verdict.Winner
		}
		st.AddAudit(now, "ratification_opened", fmt.Sprintf("preliminary_winner=%s", winner))
		return nil
	case PhaseRatification:
		return fmt.Errorf("%w: waiting for both ratifications", ErrInvalidPhase)
	default:
		return fmt.Errorf("%w: cannot advance from %s", ErrInvalidPhase, st.Phase)
	}
}

// SubmitRound parses, validates and records one side's round submission. The
// opponent never sees it until both have submitted (or the round closes).
func (e *Engine) SubmitRound(id string, raw []byte) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		round, ok := ParseRoundPhase(s.State.Phase)
		if !ok {
			return fmt.Errorf("%w: round submissions are not accepted in phase %s", ErrInvalidPhase, s.State.Phase)
		}
		prep, err := prepareSubmission(s, "", raw, round, now)
		if err != nil {
			return err
		}
		tr := s.State.CurrentTranscript()
		if _, exists := tr.Submissions[prep.sub.Submission.Side]; exists {
			return fmt.Errorf("%w: %s in round %d", ErrDuplicateSubmission, prep.sub.Submission.Side, round)
		}
		if err := s.State.EvidenceLedger.Add(prep.entries...); err != nil {
			return err
		}
		tr.Submissions[prep.sub.Submission.Side] = prep.sub
		s.State.AddAudit(now, "submit", fmt.Sprintf("round=%02d side=%s evidence=%d", round, prep.sub.Submission.Side, len(prep.entries)))
		return nil
	})
}

// SubmitRoundPair validates and commits both sides' submissions atomically.
// It is used by the concurrent runner so that a failure on either side
// leaves the round untouched.
func (e *Engine) SubmitRoundPair(id string, payloads map[string][]byte) (*Session, error) {
	if len(payloads) != 2 {
		return nil, newValidationError("both FOR and AGAINST submissions are required")
	}
	for _, side := range ValidSides {
		if _, ok := payloads[side]; !ok {
			return nil, newValidationError(fmt.Sprintf("missing submission for %s", side))
		}
	}
	return e.mutate(id, func(s *Session, now string) error {
		round, ok := ParseRoundPhase(s.State.Phase)
		if !ok {
			return fmt.Errorf("%w: round submissions are not accepted in phase %s", ErrInvalidPhase, s.State.Phase)
		}
		tr := s.State.CurrentTranscript()
		var preps []preparedSubmission
		for _, side := range ValidSides {
			if _, exists := tr.Submissions[side]; exists {
				return fmt.Errorf("%w: %s in round %d", ErrDuplicateSubmission, side, round)
			}
			p, err := prepareSubmission(s, side, payloads[side], round, now)
			if err != nil {
				return err
			}
			preps = append(preps, p)
		}
		if err := checkEvidenceUniquenessAcross(s, preps); err != nil {
			return err
		}
		var all []evidence.Entry
		for _, p := range preps {
			all = append(all, p.entries...)
		}
		if err := s.State.EvidenceLedger.Add(all...); err != nil {
			return err
		}
		for _, p := range preps {
			tr.Submissions[p.sub.Submission.Side] = p.sub
		}
		s.State.AddAudit(now, "submit_pair", fmt.Sprintf("round=%02d evidence=%d", round, len(all)))
		return nil
	})
}

type preparedSubmission struct {
	sub     StoredSubmission
	entries []evidence.Entry
}

func prepareSubmission(s *Session, expectedSide string, raw []byte, round int, now string) (preparedSubmission, error) {
	var out preparedSubmission
	if len(bytes.TrimSpace(raw)) == 0 {
		return out, newValidationError("submission payload is empty")
	}
	var sub Submission
	if err := decodeStrict(raw, &sub); err != nil {
		return out, newValidationError("invalid submission JSON: " + err.Error())
	}
	if expectedSide != "" && sub.Side != expectedSide {
		return out, newValidationError(fmt.Sprintf("submission side %q does not match expected side %q", sub.Side, expectedSide))
	}
	if !ValidSide(sub.Side) {
		return out, newValidationError(fmt.Sprintf("side %q must be FOR or AGAINST", sub.Side))
	}
	existing := map[string]bool{}
	for _, e := range s.State.EvidenceLedger.Entries {
		existing[e.ID] = true
	}
	if err := NormalizeSubmission(&sub, round, existing); err != nil {
		return out, err
	}
	if err := ValidateSubmission(sub, s.Config.SessionID, round, sub.Side); err != nil {
		return out, err
	}
	// A side submitting twice in the same round is a duplicate regardless of
	// whether its evidence would also collide with the ledger.
	if tr := s.State.CurrentTranscript(); tr != nil {
		if _, exists := tr.Submissions[sub.Side]; exists {
			return out, fmt.Errorf("%w: %s in round %d", ErrDuplicateSubmission, sub.Side, round)
		}
	}
	seen := map[string]bool{}
	for _, ev := range sub.Evidence {
		if existing[ev.ID] {
			return out, newValidationError(fmt.Sprintf("evidence id %q already exists in the ledger", ev.ID))
		}
		if seen[ev.ID] {
			return out, newValidationError(fmt.Sprintf("evidence id %q is duplicated in the submission", ev.ID))
		}
		seen[ev.ID] = true
	}
	entries := make([]evidence.Entry, 0, len(sub.Evidence))
	for _, ev := range sub.Evidence {
		entries = append(entries, evidence.Entry{
			ID:           ev.ID,
			SessionID:    s.Config.SessionID,
			Round:        round,
			Side:         sub.Side,
			Claim:        ev.Claim,
			Source:       ev.Source,
			EvidenceType: ev.EvidenceType,
			SubmittedAt:  now,
		})
	}
	out.sub = StoredSubmission{Submission: sub, Raw: append(json.RawMessage(nil), raw...), SubmittedAt: now}
	out.entries = entries
	return out, nil
}

func checkEvidenceUniquenessAcross(s *Session, preps []preparedSubmission) error {
	existing := map[string]bool{}
	for _, e := range s.State.EvidenceLedger.Entries {
		existing[e.ID] = true
	}
	for _, p := range preps {
		for _, e := range p.entries {
			if existing[e.ID] {
				return newValidationError(fmt.Sprintf("evidence id %q is duplicated across submissions", e.ID))
			}
			existing[e.ID] = true
		}
	}
	return nil
}

// ReviewEvidence records the neutral review of one evidence entry. It is
// only allowed during EVIDENCE_REVIEW, before finalization, and reviewers may
// not be the debating agents.
func (e *Engine) ReviewEvidence(id string, r evidence.Review) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseEvidenceReview {
			return fmt.Errorf("%w: evidence review is only allowed in EVIDENCE_REVIEW (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		norm, err := evidence.NormalizeReview(r)
		if err != nil {
			return err
		}
		if err := s.State.EvidenceLedger.ApplyReview(norm, now); err != nil {
			return err
		}
		s.State.AddAudit(now, "evidence_review", fmt.Sprintf("claim_id=%s outcome=%s reviewer=%s", norm.ClaimID, norm.Outcome, norm.Reviewer))
		return nil
	})
}

// FinalizeEvidence freezes the ledger and opens the ballot phase. Every
// evidence entry must have been explicitly reviewed (outcome "unreviewed" is
// allowed when verification was impossible).
func (e *Engine) FinalizeEvidence(id string) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseEvidenceReview {
			return fmt.Errorf("%w: evidence can only be finalized in EVIDENCE_REVIEW (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		if err := s.State.EvidenceLedger.Finalize(now); err != nil {
			return err
		}
		s.State.Phase = PhaseBallot
		s.State.AddAudit(now, "evidence_finalized", fmt.Sprintf("entries=%d phase=%s", len(s.State.EvidenceLedger.Entries), s.State.Phase))
		return nil
	})
}

// SubmitBallot records one side's independent ballot. Ballots are only
// accepted after the evidence ledger is finalized. Once both ballots exist,
// the preliminary verdict is computed deterministically and the phase moves
// to PRELIMINARY_VERDICT.
func (e *Engine) SubmitBallot(id string, raw []byte) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseBallot {
			return fmt.Errorf("%w: ballots are only accepted in BALLOT after evidence review is finalized (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		b, err := parseBallot(s, "", raw, now)
		if err != nil {
			return err
		}
		if _, exists := s.State.Ballots[b.Evaluator]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateBallot, b.Evaluator)
		}
		return commitBallots(s, map[string]Ballot{b.Evaluator: b}, now)
	})
}

// SubmitBallotPair validates and commits both independent ballots atomically
// (used by the concurrent runner). Neither ballot is visible to the other
// agent while they are being produced.
func (e *Engine) SubmitBallotPair(id string, payloads map[string][]byte) (*Session, error) {
	if len(payloads) != 2 {
		return nil, newValidationError("both FOR and AGAINST ballots are required")
	}
	for _, side := range ValidSides {
		if _, ok := payloads[side]; !ok {
			return nil, newValidationError(fmt.Sprintf("missing ballot from %s", side))
		}
	}
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseBallot {
			return fmt.Errorf("%w: ballots are only accepted in BALLOT after evidence review is finalized (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		ballots := map[string]Ballot{}
		for _, side := range ValidSides {
			if _, exists := s.State.Ballots[side]; exists {
				return fmt.Errorf("%w: %s", ErrDuplicateBallot, side)
			}
			b, err := parseBallot(s, side, payloads[side], now)
			if err != nil {
				return fmt.Errorf("ballot from %s: %w", side, err)
			}
			ballots[side] = b
		}
		return commitBallots(s, ballots, now)
	})
}

func parseBallot(s *Session, expectedSide string, raw []byte, now string) (Ballot, error) {
	var b Ballot
	if err := decodeStrict(raw, &b); err != nil {
		return b, newValidationError("invalid ballot JSON: " + err.Error())
	}
	b.Evaluator = strings.TrimSpace(b.Evaluator)
	b.Vote = strings.ToUpper(strings.TrimSpace(b.Vote))
	b.Rationale = strings.TrimSpace(b.Rationale)
	if expectedSide != "" {
		if err := ValidateBallot(b, s.Config.SessionID, expectedSide); err != nil {
			return b, err
		}
	} else {
		if !ValidSide(b.Evaluator) {
			return b, newValidationError(fmt.Sprintf("evaluator %q must be FOR or AGAINST", b.Evaluator))
		}
		if err := ValidateBallot(b, s.Config.SessionID, b.Evaluator); err != nil {
			return b, err
		}
	}
	if b.ProtocolVersion == "" {
		b.ProtocolVersion = ProtocolVersion
	}
	if b.SessionID == "" {
		b.SessionID = s.Config.SessionID
	}
	b.SubmittedAt = now
	return b, nil
}

func commitBallots(s *Session, add map[string]Ballot, now string) error {
	for side, b := range add {
		s.State.Ballots[side] = b
		s.State.AddAudit(now, "ballot", fmt.Sprintf("evaluator=%s vote=%s", side, b.Vote))
	}
	if len(s.State.Ballots) == 2 {
		v, err := ComputeVerdict(s.Config.SessionID, s.Config, s.State.Ballots, now)
		if err != nil {
			return err
		}
		s.State.Verdict = v
		s.State.Phase = PhasePreliminaryVerdict
		s.State.AddAudit(now, "preliminary_verdict", fmt.Sprintf("winner=%s basis=%s vote_status=%s averages FOR=%.2f AGAINST=%.2f",
			v.Winner, v.Basis, v.VoteStatus, v.AverageScores[SideFor], v.AverageScores[SideAgainst]))
	}
	return nil
}

// SubmitRatification records one side's explicit acceptance or rejection of
// the preliminary verdict. Ratification is only allowed once the preliminary
// verdict exists (which requires both ballots). When both responses exist the
// final outcome is computed and the debate reaches COMPLETE.
func (e *Engine) SubmitRatification(id string, raw []byte) (*Session, error) {
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseRatification {
			return fmt.Errorf("%w: ratification is only allowed after both ballots and the preliminary verdict (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		r, err := parseRatification(s, "", raw, now)
		if err != nil {
			return err
		}
		if _, exists := s.State.Ratifications[r.Side]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateRatification, r.Side)
		}
		return commitRatifications(s, map[string]Ratification{r.Side: r}, now)
	})
}

// SubmitRatificationPair validates and commits both ratifications atomically.
func (e *Engine) SubmitRatificationPair(id string, payloads map[string][]byte) (*Session, error) {
	if len(payloads) != 2 {
		return nil, newValidationError("both FOR and AGAINST ratifications are required")
	}
	for _, side := range ValidSides {
		if _, ok := payloads[side]; !ok {
			return nil, newValidationError(fmt.Sprintf("missing ratification from %s", side))
		}
	}
	return e.mutate(id, func(s *Session, now string) error {
		if s.State.Phase != PhaseRatification {
			return fmt.Errorf("%w: ratification is only allowed after both ballots and the preliminary verdict (current %s)", ErrInvalidPhase, s.State.Phase)
		}
		add := map[string]Ratification{}
		for _, side := range ValidSides {
			if _, exists := s.State.Ratifications[side]; exists {
				return fmt.Errorf("%w: %s", ErrDuplicateRatification, side)
			}
			r, err := parseRatification(s, side, payloads[side], now)
			if err != nil {
				return fmt.Errorf("ratification from %s: %w", side, err)
			}
			add[side] = r
		}
		return commitRatifications(s, add, now)
	})
}

func parseRatification(s *Session, expectedSide string, raw []byte, now string) (Ratification, error) {
	var r Ratification
	if err := decodeStrict(raw, &r); err != nil {
		return r, newValidationError("invalid ratification JSON: " + err.Error())
	}
	r.Side = strings.ToUpper(strings.TrimSpace(r.Side))
	r.Explanation = strings.TrimSpace(r.Explanation)
	if expectedSide != "" {
		if err := ValidateRatification(r, s.Config.SessionID, expectedSide); err != nil {
			return r, err
		}
	} else {
		if !ValidSide(r.Side) {
			return r, newValidationError(fmt.Sprintf("side %q must be FOR or AGAINST", r.Side))
		}
		if err := ValidateRatification(r, s.Config.SessionID, r.Side); err != nil {
			return r, err
		}
	}
	if r.ProtocolVersion == "" {
		r.ProtocolVersion = ProtocolVersion
	}
	if r.SessionID == "" {
		r.SessionID = s.Config.SessionID
	}
	r.SubmittedAt = now
	return r, nil
}

func commitRatifications(s *Session, add map[string]Ratification, now string) error {
	for side, r := range add {
		s.State.Ratifications[side] = r
		s.State.AddAudit(now, "ratification", fmt.Sprintf("side=%s accept=%t", side, r.Accept))
	}
	if len(s.State.Ratifications) == 2 {
		outcome := ComputeFinalOutcome(s.State.Verdict, s.State.Ratifications)
		s.State.RatificationStatus = outcome
		s.State.FinalOutcome = outcome
		s.State.Phase = PhaseComplete
		s.State.AddAudit(now, "complete", fmt.Sprintf("ratification_status=%s final_outcome=%s", s.State.RatificationStatus, outcome))
	}
	return nil
}

// decodeStrict decodes a single JSON object and rejects unknown fields and
// trailing data, so malformed or mistyped payloads fail loudly.
func decodeStrict(raw []byte, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("empty JSON payload")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing data after JSON object")
	}
	return nil
}

func missingSides(tr *RoundTranscript) []string {
	var out []string
	for _, side := range ValidSides {
		if _, ok := tr.Submissions[side]; !ok {
			out = append(out, side)
		}
	}
	sort.Strings(out)
	return out
}

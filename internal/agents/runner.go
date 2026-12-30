package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"forum/internal/debate"
	"forum/internal/evidence"
)

// Runner drives automated debate execution. A round runs the FOR and AGAINST
// agents concurrently; if either fails, nothing is committed and the debate
// does not advance. Ballots are produced from identical pre-ballot snapshots
// and committed together, so neither agent can see the other's ballot.
type Runner struct {
	Engine   *debate.Engine
	Agents   map[string]Agent
	Reviewer Reviewer
}

// NewRunner builds agents from configuration and returns a Runner. If
// reviewer is nil, the honest UnreviewedReviewer is used.
func NewRunner(engine *debate.Engine, cfg AgentsConfig, reviewer Reviewer) (*Runner, error) {
	agents, err := BuildAgents(cfg)
	if err != nil {
		return nil, err
	}
	return NewRunnerWithAgents(engine, agents, reviewer)
}

// NewRunnerWithAgents lets callers inject custom Agent implementations (for
// tests or embedded use).
func NewRunnerWithAgents(engine *debate.Engine, agents map[string]Agent, reviewer Reviewer) (*Runner, error) {
	if engine == nil {
		return nil, errors.New("runner requires an engine")
	}
	for _, side := range debate.ValidSides {
		if agents == nil || agents[side] == nil {
			return nil, fmt.Errorf("runner requires an agent for %s", side)
		}
	}
	if reviewer == nil {
		reviewer = UnreviewedReviewer{}
	}
	return &Runner{Engine: engine, Agents: agents, Reviewer: reviewer}, nil
}

// RunRound runs both agents for the current round concurrently, commits both
// submissions atomically, and advances the state machine.
func (r *Runner) RunRound(ctx context.Context, id string) (*debate.Session, error) {
	s, err := r.Engine.Load(id)
	if err != nil {
		return nil, err
	}
	round, ok := debate.ParseRoundPhase(s.State.Phase)
	if !ok {
		return nil, fmt.Errorf("%w: cannot run a round in phase %s", debate.ErrInvalidPhase, s.State.Phase)
	}
	if tr := s.State.CurrentTranscript(); tr != nil && len(tr.Submissions) > 0 {
		if tr.Complete() {
			return r.Engine.Advance(id)
		}
		return nil, fmt.Errorf("%w: round %d already has a manual submission; finish it manually or start the round cleanly", debate.ErrInvalidPhase, round)
	}
	packetFor, err := s.BuildRoundPacket(debate.SideFor)
	if err != nil {
		return nil, err
	}
	packetAgainst, err := s.BuildRoundPacket(debate.SideAgainst)
	if err != nil {
		return nil, err
	}
	results, err := concurrently(ctx, map[string]func(context.Context) (debate.Submission, error){
		debate.SideFor: func(c context.Context) (debate.Submission, error) {
			return r.Agents[debate.SideFor].Submit(c, *packetFor)
		},
		debate.SideAgainst: func(c context.Context) (debate.Submission, error) {
			return r.Agents[debate.SideAgainst].Submit(c, *packetAgainst)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("round %d failed; debate not advanced: %w", round, err)
	}
	payloads := map[string][]byte{}
	for side, sub := range results {
		raw, err := json.Marshal(sub)
		if err != nil {
			return nil, err
		}
		payloads[side] = raw
	}
	if _, err := r.Engine.SubmitRoundPair(id, payloads); err != nil {
		return nil, fmt.Errorf("round %d submissions rejected; debate not advanced: %w", round, err)
	}
	return r.Engine.Advance(id)
}

// RunEvidenceReview asks the neutral reviewer to adjudicate every pending
// evidence entry, then finalizes the ledger and opens the ballot phase.
func (r *Runner) RunEvidenceReview(ctx context.Context, id string) (*debate.Session, error) {
	s, err := r.Engine.Load(id)
	if err != nil {
		return nil, err
	}
	if s.State.Phase != debate.PhaseEvidenceReview {
		return nil, fmt.Errorf("%w: evidence review not available in phase %s", debate.ErrInvalidPhase, s.State.Phase)
	}
	pending := s.State.EvidenceLedger.Pending()
	// Collect and validate all reviews before committing any, so a reviewer
	// failure leaves the ledger untouched.
	reviews := make([]evidence.Review, 0, len(pending))
	for _, entry := range pending {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rev, err := r.Reviewer.Review(ctx, entry)
		if err != nil {
			return nil, fmt.Errorf("evidence review of %s failed: %w", entry.ID, err)
		}
		if strings.TrimSpace(rev.ClaimID) == "" {
			rev.ClaimID = entry.ID
		}
		if rev.ClaimID != entry.ID {
			return nil, fmt.Errorf("reviewer returned review for %s while reviewing %s", rev.ClaimID, entry.ID)
		}
		norm, err := evidence.NormalizeReview(rev)
		if err != nil {
			return nil, fmt.Errorf("review of %s rejected: %w", entry.ID, err)
		}
		reviews = append(reviews, norm)
	}
	for _, rev := range reviews {
		if _, err := r.Engine.ReviewEvidence(id, rev); err != nil {
			return nil, err
		}
	}
	return r.Engine.FinalizeEvidence(id)
}

// RunBallots runs both agents' independent evaluations concurrently and
// commits both ballots atomically, computing the preliminary verdict.
func (r *Runner) RunBallots(ctx context.Context, id string) (*debate.Session, error) {
	s, err := r.Engine.Load(id)
	if err != nil {
		return nil, err
	}
	if s.State.Phase != debate.PhaseBallot {
		return nil, fmt.Errorf("%w: ballots not available in phase %s", debate.ErrInvalidPhase, s.State.Phase)
	}
	if len(s.State.Ballots) > 0 {
		return nil, fmt.Errorf("%w: ballots already partially submitted", debate.ErrInvalidPhase)
	}
	packetFor, err := s.BuildBallotPacket(debate.SideFor)
	if err != nil {
		return nil, err
	}
	packetAgainst, err := s.BuildBallotPacket(debate.SideAgainst)
	if err != nil {
		return nil, err
	}
	results, err := concurrently(ctx, map[string]func(context.Context) (debate.Ballot, error){
		debate.SideFor: func(c context.Context) (debate.Ballot, error) {
			return r.Agents[debate.SideFor].Evaluate(c, *packetFor)
		},
		debate.SideAgainst: func(c context.Context) (debate.Ballot, error) {
			return r.Agents[debate.SideAgainst].Evaluate(c, *packetAgainst)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("ballot failed; no ballots committed: %w", err)
	}
	payloads := map[string][]byte{}
	for side, b := range results {
		raw, err := json.Marshal(b)
		if err != nil {
			return nil, err
		}
		payloads[side] = raw
	}
	return r.Engine.SubmitBallotPair(id, payloads)
}

// RunRatification sends the preliminary verdict to both agents concurrently
// and commits both responses atomically, completing the debate.
func (r *Runner) RunRatification(ctx context.Context, id string) (*debate.Session, error) {
	s, err := r.Engine.Load(id)
	if err != nil {
		return nil, err
	}
	if s.State.Phase != debate.PhaseRatification {
		return nil, fmt.Errorf("%w: ratification not available in phase %s", debate.ErrInvalidPhase, s.State.Phase)
	}
	if len(s.State.Ratifications) > 0 {
		return nil, fmt.Errorf("%w: ratifications already partially submitted", debate.ErrInvalidPhase)
	}
	packetFor, err := s.BuildRatificationPacket(debate.SideFor)
	if err != nil {
		return nil, err
	}
	packetAgainst, err := s.BuildRatificationPacket(debate.SideAgainst)
	if err != nil {
		return nil, err
	}
	results, err := concurrently(ctx, map[string]func(context.Context) (debate.Ratification, error){
		debate.SideFor: func(c context.Context) (debate.Ratification, error) {
			return r.Agents[debate.SideFor].Ratify(c, *packetFor)
		},
		debate.SideAgainst: func(c context.Context) (debate.Ratification, error) {
			return r.Agents[debate.SideAgainst].Ratify(c, *packetAgainst)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("ratification failed; no responses committed: %w", err)
	}
	payloads := map[string][]byte{}
	for side, rat := range results {
		raw, err := json.Marshal(rat)
		if err != nil {
			return nil, err
		}
		payloads[side] = raw
	}
	return r.Engine.SubmitRatificationPair(id, payloads)
}

// RunDebate advances a session through every remaining phase until COMPLETE.
// It is safe to call on a partially completed manual session: already
// submitted rounds are simply advanced.
func (r *Runner) RunDebate(ctx context.Context, id string) (*debate.Session, error) {
	for i := 0; i < 256; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s, err := r.Engine.Load(id)
		if err != nil {
			return nil, err
		}
		switch {
		case s.State.Phase == debate.PhaseComplete:
			return s, nil
		case s.State.Phase == debate.PhaseCreated:
			_, err = r.Engine.Advance(id)
		case isRoundPhase(s.State.Phase):
			tr := s.State.CurrentTranscript()
			switch {
			case tr == nil:
				err = fmt.Errorf("session %s is missing transcript for round %d", id, s.State.CurrentRound)
			case tr.Complete():
				_, err = r.Engine.Advance(id)
			case len(tr.Submissions) > 0:
				err = fmt.Errorf("%w: round %d has a partial manual submission; complete it manually", debate.ErrInvalidPhase, s.State.CurrentRound)
			default:
				_, err = r.RunRound(ctx, id)
			}
		case s.State.Phase == debate.PhaseDebateClosed || s.State.Phase == debate.PhasePreliminaryVerdict:
			_, err = r.Engine.Advance(id)
		case s.State.Phase == debate.PhaseEvidenceReview:
			_, err = r.RunEvidenceReview(ctx, id)
		case s.State.Phase == debate.PhaseBallot:
			_, err = r.RunBallots(ctx, id)
		case s.State.Phase == debate.PhaseRatification:
			_, err = r.RunRatification(ctx, id)
		default:
			err = fmt.Errorf("runner cannot handle phase %s", s.State.Phase)
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("runner exceeded the maximum number of state transitions")
}

func isRoundPhase(p debate.Phase) bool {
	_, ok := debate.ParseRoundPhase(p)
	return ok
}

// concurrently runs both side functions in goroutines and waits for both. On
// the first error the shared context is cancelled so the other call can stop.
func concurrently[T any](ctx context.Context, fns map[string]func(context.Context) (T, error)) (map[string]T, error) {
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		side string
		val  T
		err  error
	}
	ch := make(chan result, len(fns))
	for side, fn := range fns {
		side, fn := side, fn
		go func() {
			v, err := fn(cctx)
			ch <- result{side: side, val: v, err: err}
		}()
	}
	out := make(map[string]T, len(fns))
	var errs []string
	for i := 0; i < len(fns); i++ {
		res := <-ch
		if res.err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", res.side, res.err))
			cancel()
			continue
		}
		out[res.side] = res.val
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return nil, errors.New(strings.Join(errs, "; "))
	}
	return out, nil
}

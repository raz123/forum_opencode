// Package agents provides provider-independent agent interfaces, HTTP/command
// provider adapters, a deterministic offline mock agent, and the concurrent
// debate runner. The debate engine never imports this package; agents only
// communicate with the engine through documented JSON packets and payloads.
package agents

import (
	"context"

	"forum/internal/debate"
	"forum/internal/evidence"
)

// Agent is the provider-independent interface a debating agent implements.
// The engine does not care whether the agent is backed by OpenAI, Anthropic,
// a local model, an external coding agent or the offline mock.
type Agent interface {
	// Name identifies the backing provider/model for logs.
	Name() string
	// Submit answers a round packet with a protocol v1.0 submission.
	Submit(ctx context.Context, packet debate.RoundPacket) (debate.Submission, error)
	// Evaluate answers a ballot packet with an independent ballot.
	Evaluate(ctx context.Context, packet debate.BallotPacket) (debate.Ballot, error)
	// Ratify answers a ratification packet with an explicit accept/reject.
	Ratify(ctx context.Context, packet debate.RatificationPacket) (debate.Ratification, error)
}

// Reviewer is a neutral evidence reviewer, independent of the debating
// agents. Implementations must not be backed by the FOR or AGAINST agents.
type Reviewer interface {
	Review(ctx context.Context, entry evidence.Entry) (evidence.Review, error)
}

// ReviewerFunc adapts a function to the Reviewer interface (useful in tests
// and for plugging in a custom review module).
type ReviewerFunc func(ctx context.Context, entry evidence.Entry) (evidence.Review, error)

// Review implements Reviewer.
func (f ReviewerFunc) Review(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
	return f(ctx, entry)
}

// UnreviewedReviewer is the honest default automated reviewer: it performs no
// external verification and records every entry as "unreviewed" with an
// explanation, rather than pretending a source supports a claim. Human or
// custom neutral reviewers can replace it.
type UnreviewedReviewer struct{}

// Review implements Reviewer.
func (UnreviewedReviewer) Review(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
	select {
	case <-ctx.Done():
		return evidence.Review{}, ctx.Err()
	default:
	}
	return evidence.Review{
		ClaimID:  entry.ID,
		Outcome:  evidence.OutcomeUnreviewed,
		Source:   entry.Source,
		Note:     "Automated review unavailable: this source was not independently verified. The claim is not established fact and must be treated as unverified.",
		Reviewer: "neutral-reviewer-unavailable",
	}, nil
}

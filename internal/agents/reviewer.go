package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"forum/internal/debate"
	"forum/internal/evidence"
)

// ReviewPacketKind is the packet kind sent to a command reviewer.
const ReviewPacketKind = "evidence_review"

// ReviewPacket is the JSON document written to a command reviewer's stdin.
// The reviewer prints one evidence.Review JSON object on stdout.
type ReviewPacket struct {
	ProtocolVersion string         `json:"protocol_version"`
	Kind            string         `json:"kind"`
	Entry           evidence.Entry `json:"entry"`
	Instructions    string         `json:"instructions"`
}

// ReviewInstructions is a compact description of the neutral review task and
// the expected response shape, included in every ReviewPacket.
const ReviewInstructions = `You are the neutral evidence reviewer for a Forum debate (protocol 1.0). You are independent of the FOR and AGAINST debating agents and took no part in the debate.
Decide whether the cited source actually supports the evidence entry's claim as stated, and whether the citation details are accurate to the best of your knowledge.
Outcomes:
- supports: the claim is a fair and accurate statement of what the cited source says, and the citation identifies the source correctly.
- contradicts: the source does not say this, the claim misstates it, or the citation is demonstrably wrong (wrong work, author, verse, hadith, or grading).
- inconclusive: you cannot reliably verify the claim or citation from your knowledge.
- unreviewed: you cannot assess it at all.
Be conservative and honest. If you could not check page numbers, edition details, hadith gradings or exact quotations, say so in note and prefer inconclusive. Never invent a verification you did not perform.
Return ONLY one JSON object:
{"claim_id": "<entry id>", "outcome": "supports|contradicts|inconclusive|unreviewed", "source": "<the reference you checked>", "note": "<what you checked, what you found, and what you could not verify>", "reviewer": "<your reviewer identity>"}`

// commandReviewer adapts an external JSON-speaking command to the Reviewer
// interface (the same stdin/stdout convention as the command agent provider).
type commandReviewer struct {
	argv    []string
	timeout time.Duration
}

// Review implements Reviewer.
func (r *commandReviewer) Review(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
	cctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	pkt := ReviewPacket{
		ProtocolVersion: debate.ProtocolVersion,
		Kind:            ReviewPacketKind,
		Entry:           entry,
		Instructions:    ReviewInstructions,
	}
	b, err := json.MarshalIndent(pkt, "", "  ")
	if err != nil {
		return evidence.Review{}, err
	}
	cmd := exec.CommandContext(cctx, r.argv[0], r.argv[1:]...)
	cmd.Stdin = bytes.NewReader(append([]byte("Evidence review packet (protocol 1.0):\n"), b...))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			return evidence.Review{}, fmt.Errorf("reviewer command timed out after %s", r.timeout)
		}
		return evidence.Review{}, fmt.Errorf("reviewer command failed: %w (stderr: %s)", err, truncate(stderr.String(), 300))
	}
	var rev evidence.Review
	if err := unmarshalModelJSON(stdout.String(), &rev); err != nil {
		return evidence.Review{}, fmt.Errorf("reviewer command output: %w", err)
	}
	if strings.TrimSpace(rev.ClaimID) == "" {
		rev.ClaimID = entry.ID
	}
	if rev.ClaimID != entry.ID {
		return evidence.Review{}, fmt.Errorf("reviewer returned a review for %s while reviewing %s", rev.ClaimID, entry.ID)
	}
	return rev, nil
}

// BuildReviewer constructs the neutral evidence reviewer from the optional
// REVIEWER section of an agents config. A nil REVIEWER returns (nil, nil), in
// which case the runner uses UnreviewedReviewer. The reviewer must be
// independent: it may not reuse either debater's command, and when both
// declare a model it may not reuse a debater's model.
func BuildReviewer(cfg AgentsConfig) (Reviewer, error) {
	rc := cfg.Reviewer
	if rc == nil {
		return nil, nil
	}
	provider := strings.ToLower(strings.TrimSpace(rc.Provider))
	if provider == "" {
		return nil, errors.New("REVIEWER: provider is required")
	}
	if rc.TimeoutSeconds < 0 {
		return nil, errors.New("REVIEWER: timeout_seconds must be >= 0")
	}
	switch provider {
	case "mock":
		return UnreviewedReviewer{}, nil
	case "command":
		if len(rc.Command) == 0 {
			return nil, errors.New("REVIEWER: command is required")
		}
		for _, side := range debate.ValidSides {
			pc := cfg.FOR
			if side == debate.SideAgainst {
				pc = cfg.AGAINST
			}
			if sameCommand(rc.Command, pc.Command) {
				return nil, fmt.Errorf("REVIEWER: command must be independent of the %s agent", side)
			}
			if strings.TrimSpace(rc.Model) != "" && strings.TrimSpace(rc.Model) == strings.TrimSpace(pc.Model) {
				return nil, fmt.Errorf("REVIEWER: model %q is also used by the %s agent; evidence review must be independent", rc.Model, side)
			}
		}
		timeout := rc.TimeoutSeconds
		if timeout == 0 {
			timeout = 180
		}
		return &commandReviewer{argv: rc.Command, timeout: time.Duration(timeout) * time.Second}, nil
	default:
		return nil, fmt.Errorf("REVIEWER: unknown provider %q (supported: command, mock)", rc.Provider)
	}
}

func sameCommand(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 || len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

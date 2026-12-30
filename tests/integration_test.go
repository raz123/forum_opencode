// Package tests contains end-to-end tests that exercise the compiled forum
// binary, the on-disk session store, the HTTP API and the browser assets.
package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"forum/internal/debate"
)

var (
	forumBin    string
	repoRoot    string
	mockAgents  string
	legacyFile  string
	buildFailed string
)

func TestMain(m *testing.M) {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "getwd:", err)
		os.Exit(1)
	}
	repoRoot = filepath.Dir(wd)
	mockAgents = filepath.Join(repoRoot, "agents.mock.json")
	legacyFile = filepath.Join(wd, "testdata", "legacy_session.json")
	tmp, err := os.MkdirTemp("", "forum-integration-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkdtemp:", err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	forumBin = filepath.Join(tmp, "forum")
	build := exec.Command("go", "build", "-o", forumBin, "./cmd/forum")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		buildFailed = fmt.Sprintf("go build ./cmd/forum: %v\n%s", err, out)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

type cliResult struct {
	stdout string
	stderr string
	err    error
}

func runCLI(t *testing.T, sessions string, stdin string, args ...string) cliResult {
	t.Helper()
	if buildFailed != "" {
		t.Fatalf("forum binary was not built: %s", buildFailed)
	}
	full := append([]string{"--sessions", sessions}, args...)
	cmd := exec.Command(forumBin, full...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return cliResult{stdout: out.String(), stderr: errb.String(), err: err}
}

func mustCLI(t *testing.T, sessions string, stdin string, args ...string) string {
	t.Helper()
	res := runCLI(t, sessions, stdin, args...)
	if res.err != nil {
		t.Fatalf("forum %s failed: %v\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.err, res.stdout, res.stderr)
	}
	return res.stdout
}

func mustFailCLI(t *testing.T, sessions string, stdin string, wantSubstr string, args ...string) string {
	t.Helper()
	res := runCLI(t, sessions, stdin, args...)
	if res.err == nil {
		t.Fatalf("forum %s unexpectedly succeeded:\n%s", strings.Join(args, " "), res.stdout)
	}
	combined := res.stdout + res.stderr
	if wantSubstr != "" && !strings.Contains(combined, wantSubstr) {
		t.Fatalf("forum %s error did not contain %q:\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), wantSubstr, res.stdout, res.stderr)
	}
	return combined
}

func mustJSON(t *testing.T, raw string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, raw)
	}
}

func submission(t *testing.T, sessionID string, round int, side, argument, rebuttal string, requestEnd bool, ev ...debate.EvidenceInput) string {
	t.Helper()
	b, err := json.Marshal(debate.Submission{
		ProtocolVersion: debate.ProtocolVersion,
		SessionID:       sessionID,
		Round:           round,
		Side:            side,
		Argument:        argument,
		Rebuttal:        rebuttal,
		Evidence:        ev,
		Concessions:     []string{},
		Questions:       []string{},
		Uncertainties:   []string{},
		RequestEnd:      requestEnd,
		Improvements:    []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func ballotJSON(t *testing.T, sessionID, evaluator, vote string, forScores, againstScores debate.CriteriaScores, rationale string) string {
	t.Helper()
	b, err := json.Marshal(debate.Ballot{
		ProtocolVersion: debate.ProtocolVersion,
		SessionID:       sessionID,
		Evaluator:       evaluator,
		Scores: map[string]debate.CriteriaScores{
			debate.SideFor:     forScores,
			debate.SideAgainst: againstScores,
		},
		Vote:      vote,
		Rationale: rationale,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLIManualDebateFlow(t *testing.T) {
	sessions := t.TempDir()
	const id = "cli-flow"
	const motion = "Structured debate improves consequential policy decisions."
	const scope = "Institutional policy choices with disputed evidence."

	out := mustCLI(t, sessions, "",
		"create", "--id", id, "--motion", motion, "--scope", scope,
		"--rounds", "5", "--rubric", "balanced",
		"--defs", "Structured debate: blind rounds plus independent review.; Verification: neutral review before ballots.",
		"--for-position", "Defends the proposition.", "--against-position", "Challenges the proposition.",
		"--instructions", "Keep claims calibrated.")
	if !strings.Contains(out, "Created session "+id) || !strings.Contains(out, "config_hash:") {
		t.Fatalf("create output:\n%s", out)
	}

	list := mustCLI(t, sessions, "", "list")
	if !strings.Contains(list, id) || !strings.Contains(list, "CREATED") {
		t.Fatalf("list output:\n%s", list)
	}
	listJSON := mustCLI(t, sessions, "", "list", "--json")
	var summaries []debate.SessionSummary
	mustJSON(t, listJSON, &summaries)
	if len(summaries) != 1 || summaries[0].SessionID != id || summaries[0].Phase != debate.PhaseCreated || summaries[0].MaxRounds != 5 || summaries[0].Rubric != debate.RubricBalanced {
		t.Fatalf("list json = %+v", summaries)
	}

	// The config is frozen once created: agents cannot change it.
	cfgBefore, err := os.ReadFile(filepath.Join(sessions, id, "config.json"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}

	// No packet exists before the first round is opened.
	mustFailCLI(t, sessions, "", "no agent packet", "packet", id, "--side", "FOR")
	out = mustCLI(t, sessions, "", "advance", id)
	if !strings.Contains(out, "Round 1") {
		t.Fatalf("advance output: %s", out)
	}

	pktJSON := mustCLI(t, sessions, "", "packet", id, "--side", "FOR")
	var rp debate.RoundPacket
	mustJSON(t, pktJSON, &rp)
	if rp.Kind != "round" || rp.SessionID != id || rp.Round != 1 || rp.Side != debate.SideFor || rp.Motion != motion || rp.Scope != scope || rp.Rubric != debate.RubricBalanced {
		t.Fatalf("round packet = %+v", rp)
	}
	if len(rp.Definitions) != 2 {
		t.Fatalf("packet definitions = %v", rp.Definitions)
	}
	mustFailCLI(t, sessions, "", "FOR or AGAINST is required", "packet", id, "--side", "SIDEWAYS")

	// Advancing before both sides submit is rejected.
	mustFailCLI(t, sessions, "", "must submit", "advance", id)

	// FOR submits with one evidence claim.
	forSub := submission(t, id, 1, debate.SideFor, "Structured debate surfaces reasons and evidence in the open.", "",
		false, debate.EvidenceInput{ID: "FOR-R01-E01", Claim: "Structured deliberation reduces groupthink.", Source: "https://example.org/deliberation", EvidenceType: "empirical"})
	out = mustCLI(t, sessions, forSub, "submit", id, "--side", "FOR")
	if !strings.Contains(out, "Submission accepted") {
		t.Fatalf("submit FOR output: %s", out)
	}
	// Duplicate submission from the same side is rejected.
	mustFailCLI(t, sessions, forSub, "duplicate submission", "submit", id, "--side", "FOR")
	// Side mismatch is caught by the CLI sanity check.
	mustFailCLI(t, sessions, submission(t, id, 1, debate.SideAgainst, "x", "", false), "does not match", "submit", id, "--side", "FOR")

	// Flow: FOR sees its own submission, AGAINST does not.
	forViewJSON := mustCLI(t, sessions, "", "status", id, "--json", "--side", "FOR")
	var forView debate.SessionView
	mustJSON(t, forViewJSON, &forView)
	if _, ok := forView.State.Transcript[0].Submissions[debate.SideFor]; !ok {
		t.Fatal("FOR view missing its own submission")
	}
	againstViewJSON := mustCLI(t, sessions, "", "status", id, "--json", "--side", "AGAINST")
	var againstView debate.SessionView
	mustJSON(t, againstViewJSON, &againstView)
	if _, leaked := againstView.State.Transcript[0].Submissions[debate.SideFor]; leaked {
		t.Fatal("AGAINST view leaked FOR's blind submission")
	}
	if _, leaked := againstView.State.Transcript[0].Submissions[debate.SideAgainst]; leaked {
		t.Fatal("AGAINST view unexpectedly has AGAINST submission before it was submitted")
	}

	// AGAINST submits from a file rather than stdin.
	againstFile := filepath.Join(t.TempDir(), "against-r1.json")
	againstRaw := submission(t, id, 1, debate.SideAgainst, "Structured debate can entrench positions and amplify weak evidence.", "",
		false, debate.EvidenceInput{Claim: "Debate can polarize groups.", Source: "https://example.org/polarization", EvidenceType: "empirical"})
	if err := os.WriteFile(againstFile, []byte(againstRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, sessions, "", "submit", id, "--file", againstFile)

	out = mustCLI(t, sessions, "", "advance", id)
	if !strings.Contains(out, "Round 2") {
		t.Fatalf("advance to round 2 output: %s", out)
	}

	// Round 2: both rebut and both request_end after two rounds -> early close.
	forSub2 := submission(t, id, 2, debate.SideFor,
		"Groupthink is better addressed by blind simultaneous openings and neutral review.",
		"The polarization objection describes unstructured debate, not this protocol.", true)
	againstSub2 := submission(t, id, 2, debate.SideAgainst,
		"Amplification remains a risk even with neutral review.",
		"Surfacing reasons does not by itself validate the evidence offered.", true)
	mustCLI(t, sessions, forSub2, "submit", id)
	mustCLI(t, sessions, againstSub2, "submit", id)
	out = mustCLI(t, sessions, "", "advance", id)
	if !strings.Contains(out, "Debate closed") {
		t.Fatalf("early termination advance output: %s", out)
	}
	status := mustCLI(t, sessions, "", "status", id)
	if !strings.Contains(status, "Ended early") {
		t.Fatalf("status missing early-end note:\n%s", status)
	}
	stateOnDisk, err := os.ReadFile(filepath.Join(sessions, id, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var diskState debate.State
	if err := json.Unmarshal(stateOnDisk, &diskState); err != nil {
		t.Fatalf("state.json: %v", err)
	}
	if !diskState.EndedEarly || diskState.Phase != debate.PhaseDebateClosed || len(diskState.Transcript) != 2 {
		t.Fatalf("early-end state not persisted: ended=%v phase=%s rounds=%d", diskState.EndedEarly, diskState.Phase, len(diskState.Transcript))
	}

	// No ballot packet is available before evidence review is finalized.
	mustFailCLI(t, sessions, "", "no agent packet", "packet", id, "--side", "FOR")
	// Opening review is the next advance; another advance cannot skip it.
	out = mustCLI(t, sessions, "", "advance", id)
	if !strings.Contains(out, "Evidence review") {
		t.Fatalf("open review output: %s", out)
	}
	mustFailCLI(t, sessions, "", "must be finalized", "advance", id)
	mustFailCLI(t, sessions, "", "unreviewed", "finalize-evidence", id)
	mustFailCLI(t, sessions, ballotJSON(t, id, debate.SideFor, debate.VoteFor, debate.CriteriaScores{Evidence: 8, Logic: 8, Rebuttal: 8, IntellectualHonesty: 8}, debate.CriteriaScores{Evidence: 5, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5}, "premature"), "only accepted in BALLOT", "ballot", id)

	ledgerJSON := mustCLI(t, sessions, "", "status", id, "--json")
	mustJSON(t, ledgerJSON, &forView)
	entries := forView.State.EvidenceLedger.Entries
	if len(entries) != 2 || entries[0].Review != nil || entries[1].Review != nil {
		t.Fatalf("ledger before review = %+v", entries)
	}
	for _, e := range entries {
		if e.Side == debate.SideFor && e.ID != "FOR-R01-E01" {
			t.Fatalf("explicit evidence id not preserved: %q", e.ID)
		}
		if e.Side == debate.SideAgainst && !strings.HasPrefix(e.ID, "AGAINST-R01-E") {
			t.Fatalf("generated evidence id unexpected: %q", e.ID)
		}
	}
	againstEvidenceID := entries[1].ID

	// A debating agent cannot act as reviewer.
	mustFailCLI(t, sessions, "", "reviewer", "review", id, "--claim-id", "FOR-R01-E01", "--outcome", "supports", "--source", "https://example.org/deliberation", "--note", "checked", "--reviewer", "FOR")
	mustFailCLI(t, sessions, "", "outcome", "review", id, "--claim-id", "FOR-R01-E01", "--outcome", "probably", "--source", "s", "--note", "n", "--reviewer", "auditor")
	mustFailCLI(t, sessions, "", "not found", "review", id, "--claim-id", "NOPE", "--outcome", "supports", "--source", "s", "--note", "n", "--reviewer", "auditor")

	out = mustCLI(t, sessions, "", "review", id, "--claim-id", "FOR-R01-E01", "--outcome", "supports", "--source", "https://example.org/deliberation", "--note", "Source checked; claim has partial support.", "--reviewer", "auditor")
	if !strings.Contains(out, "Review recorded for FOR-R01-E01") || !strings.Contains(out, "finalized=false") {
		t.Fatalf("review 1 output: %s", out)
	}
	mustFailCLI(t, sessions, "", "already", "review", id, "--claim-id", "FOR-R01-E01", "--outcome", "supports", "--source", "s", "--note", "again", "--reviewer", "auditor")
	// Still one entry pending: finalize remains blocked.
	mustFailCLI(t, sessions, "", "unreviewed", "finalize-evidence", id)

	// The second claim is explicitly marked unreviewed (honest unknown).
	out = mustCLI(t, sessions, "", "review", id, "--claim-id", againstEvidenceID, "--outcome", "unreviewed", "--source", "https://example.org/polarization", "--note", "Could not access the underlying study.", "--reviewer", "auditor")
	if !strings.Contains(out, "Review recorded") {
		t.Fatalf("review 2 output: %s", out)
	}

	out = mustCLI(t, sessions, "", "finalize-evidence", id)
	if !strings.Contains(out, "phase=BALLOT") {
		t.Fatalf("finalize output: %s", out)
	}
	// Reviewer actions after finalization are rejected.
	mustFailCLI(t, sessions, "", "only allowed in EVIDENCE_REVIEW", "review", id, "--claim-id", "FOR-R01-E01", "--outcome", "contradicts", "--source", "s", "--note", "late", "--reviewer", "auditor")
	mustFailCLI(t, sessions, "", "only be finalized", "finalize-evidence", id)

	bpJSON := mustCLI(t, sessions, "", "packet", id, "--side", "FOR")
	var bp debate.BallotPacket
	mustJSON(t, bpJSON, &bp)
	if bp.Kind != "ballot" || !bp.EvidenceLedger.Finalized || len(bp.EvidenceLedger.Entries) != 2 || len(bp.Transcript) != 2 {
		t.Fatalf("ballot packet = %+v", bp)
	}

	// Split-vote scenario: FOR's ballot votes AGAINST while scoring FOR higher;
	// AGAINST's ballot votes FOR while scoring AGAINST higher. The 1-1 vote
	// tie is resolved by average weighted score, which favors FOR.
	forBallot := ballotJSON(t, id, debate.SideFor, debate.VoteAgainst,
		debate.CriteriaScores{Evidence: 9, Logic: 9, Rebuttal: 9, IntellectualHonesty: 9},
		debate.CriteriaScores{Evidence: 5, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5},
		"FOR casts a split ballot against its own side to exercise the score tiebreak.")
	againstBallot := ballotJSON(t, id, debate.SideAgainst, debate.VoteFor,
		debate.CriteriaScores{Evidence: 7, Logic: 7, Rebuttal: 7, IntellectualHonesty: 7},
		debate.CriteriaScores{Evidence: 8, Logic: 8, Rebuttal: 8, IntellectualHonesty: 8},
		"AGAINST likewise crosses over; scores favor its own side slightly.")

	mustFailCLI(t, sessions, "not-json", "invalid", "ballot", id)
	mustFailCLI(t, sessions, ballotJSON(t, id, "CHAIR", debate.VoteFor, debate.CriteriaScores{Evidence: 5, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5}, debate.CriteriaScores{Evidence: 5, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5}, "bad evaluator"), "evaluator", "ballot", id)
	mustFailCLI(t, sessions, ballotJSON(t, id, debate.SideFor, debate.VoteFor, debate.CriteriaScores{Evidence: 11, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5}, debate.CriteriaScores{Evidence: 5, Logic: 5, Rebuttal: 5, IntellectualHonesty: 5}, "bad score"), "between 0 and 10", "ballot", id)

	out = mustCLI(t, sessions, forBallot, "ballot", id)
	if !strings.Contains(out, "Ballot accepted") || strings.Contains(out, "Preliminary verdict") {
		t.Fatalf("first ballot output: %s", out)
	}
	// Ballots stay blind while partial: FOR sees only its own ballot, and
	// AGAINST's view sees no ballot at all (FOR's ballot is hidden from it).
	var partialView debate.SessionView
	mustJSON(t, mustCLI(t, sessions, "", "status", id, "--json", "--side", "FOR"), &partialView)
	if len(partialView.State.Ballots) != 1 || partialView.State.Ballots[debate.SideFor].Evaluator != debate.SideFor {
		t.Fatalf("FOR view should show only its own partial ballot: %+v", partialView.State.Ballots)
	}
	if _, leaked := partialView.State.Ballots[debate.SideAgainst]; leaked {
		t.Fatal("FOR view leaked AGAINST ballot")
	}
	var againstPartial debate.SessionView
	mustJSON(t, mustCLI(t, sessions, "", "status", id, "--json", "--side", "AGAINST"), &againstPartial)
	if len(againstPartial.State.Ballots) != 0 {
		t.Fatalf("AGAINST view leaked FOR's partial ballot: %+v", againstPartial.State.Ballots)
	}
	mustFailCLI(t, sessions, forBallot, "already", "ballot", id)
	// Voting is not complete until both ballots exist.
	mustFailCLI(t, sessions, "", "ballot", "advance", id)

	out = mustCLI(t, sessions, againstBallot, "ballot", id)
	if !strings.Contains(out, "Preliminary verdict: winner=FOR basis=average_scores_tiebreak vote_status=split") {
		t.Fatalf("second ballot output: %s", out)
	}

	// Both ballots are now visible and the verdict is recorded as a split
	// decision, not a consensus.
	statusJSON := mustCLI(t, sessions, "", "status", id, "--json")
	mustJSON(t, statusJSON, &forView)
	if forView.State.Phase != debate.PhasePreliminaryVerdict || forView.State.Verdict == nil {
		t.Fatalf("after ballots phase=%s verdict=%v", forView.State.Phase, forView.State.Verdict)
	}
	v := forView.State.Verdict
	if v.Winner != debate.SideFor || v.Basis != debate.BasisAverageScoreBreak || v.VoteStatus != debate.VoteStatusSplit || v.ScoreLeader != debate.SideFor {
		t.Fatalf("verdict = %+v", v)
	}
	// FOR averages: (90 + 70)/2 = 80; AGAINST averages: (50 + 80)/2 = 65.
	if v.AverageScores[debate.SideFor] != 80 || v.AverageScores[debate.SideAgainst] != 65 {
		t.Fatalf("averages = %v, want FOR=80 AGAINST=65", v.AverageScores)
	}
	if len(v.Dissent) != 1 || v.Dissent[0] != debate.SideFor {
		t.Fatalf("dissent = %v, want [FOR] (the ballot that voted AGAINST)", v.Dissent)
	}
	if len(forView.State.Ballots) != 2 {
		t.Fatalf("ballots revealed = %d, want 2", len(forView.State.Ballots))
	}

	// Verdict must be ratified explicitly; it is not final until both sides answer.
	mustFailCLI(t, sessions, `{"side":"FOR","accept":true,"explanation":""}`, "ratification", "ratify", id)
	if out := mustCLI(t, sessions, "", "advance", id); !strings.Contains(out, "Ratification") {
		t.Fatalf("open ratification output: %s", out)
	}
	rpJSON := mustCLI(t, sessions, "", "packet", id, "--side", "FOR")
	var rp2 debate.RatificationPacket
	mustJSON(t, rpJSON, &rp2)
	if rp2.Kind != "ratification" || rp2.PreliminaryVerdict.Winner != debate.SideFor || len(rp2.Ballots) != 2 {
		t.Fatalf("ratification packet = %+v", rp2)
	}

	// Rejecting requires an explanation.
	mustFailCLI(t, sessions, `{"side":"AGAINST","accept":false,"explanation":"  "}`, "explanation", "ratify", id)
	// Ratification must identify the responding side as FOR or AGAINST.
	mustFailCLI(t, sessions, `{"side":"NEUTRAL","accept":true,"explanation":""}`, "FOR or AGAINST", "ratify", id)
	// Nothing was committed by the rejected attempts.
	var ratNone debate.SessionView
	mustJSON(t, mustCLI(t, sessions, "", "status", id, "--json"), &ratNone)
	if len(ratNone.State.Ratifications) != 0 || ratNone.State.Phase != debate.PhaseRatification {
		t.Fatalf("rejected ratifications left state: phase=%s ratifications=%+v", ratNone.State.Phase, ratNone.State.Ratifications)
	}

	out = mustCLI(t, sessions, `{"side":"FOR","accept":true,"explanation":"I accept the outcome despite my ballot."}`, "ratify", id)
	if !strings.Contains(out, "Ratification accepted") || strings.Contains(out, "Final outcome") {
		t.Fatalf("first ratification output: %s", out)
	}
	mustFailCLI(t, sessions, `{"side":"FOR","accept":true,"explanation":"again"}`, "already", "ratify", id)
	// The partial ratification stays hidden from the other side.
	viewJSON := mustCLI(t, sessions, "", "status", id, "--json", "--side", "AGAINST")
	var ratView debate.SessionView
	mustJSON(t, viewJSON, &ratView)
	if len(ratView.State.Ratifications) != 0 {
		t.Fatalf("AGAINST view leaked partial ratification: %+v", ratView.State.Ratifications)
	}

	out = mustCLI(t, sessions, `{"side":"AGAINST","accept":false,"explanation":"I maintain that the evidence was inconclusive."}`, "ratify", id)
	if !strings.Contains(out, "Final outcome: ONE_SIDED_RATIFICATION") {
		t.Fatalf("final ratification output: %s", out)
	}

	finalStatus := mustCLI(t, sessions, "", "status", id)
	for _, want := range []string{"Phase: Complete", "Preliminary verdict: winner=FOR basis=average_scores_tiebreak vote_status=split", "Final outcome: ONE_SIDED_RATIFICATION", "I maintain that the evidence was inconclusive."} {
		if !strings.Contains(finalStatus, want) {
			t.Errorf("final status missing %q:\n%s", want, finalStatus)
		}
	}

	// Terminal state: no further transitions or submissions.
	mustFailCLI(t, sessions, "", "already complete", "advance", id)
	mustFailCLI(t, sessions, againstBallot, "COMPLETE", "ballot", id)
	mustFailCLI(t, sessions, forSub, "COMPLETE", "submit", id)

	// Config on disk is byte-for-byte unchanged since creation.
	cfgAfter, err := os.ReadFile(filepath.Join(sessions, id, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cfgBefore, cfgAfter) {
		t.Fatal("config.json changed during the debate")
	}

	// Exports: Markdown to stdout and file, JSON to stdout.
	md := mustCLI(t, sessions, "", "export", id, "--format", "md")
	for _, want := range []string{motion, scope, "FOR-R01-E01", againstEvidenceID, "ONE_SIDED_RATIFICATION", "auditor"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown export missing %q\n%s", want, md)
		}
	}
	for _, want := range []string{"preliminary verdict", "winner", "ratification", "structured debate surfaces reasons"} {
		if !strings.Contains(strings.ToLower(md), want) {
			t.Errorf("markdown export missing %q", want)
		}
	}

	exportFile := filepath.Join(t.TempDir(), "cli-flow.md")
	out = mustCLI(t, sessions, "", "export", id, "--format", "md", "--out", exportFile)
	if !strings.Contains(out, "Exported to") {
		t.Fatalf("export --out output: %s", out)
	}
	written, err := os.ReadFile(exportFile)
	if err != nil || string(written) != md {
		t.Fatalf("export file mismatch: err=%v len=%d vs %d", err, len(written), len(md))
	}

	jsonExport := mustCLI(t, sessions, "", "export", id, "--format", "json")
	var doc struct {
		Config debate.Config `json:"config"`
		State  debate.State  `json:"state"`
	}
	if err := json.Unmarshal([]byte(jsonExport), &doc); err != nil {
		t.Fatalf("json export invalid: %v\n%s", err, jsonExport)
	}
	if doc.Config.SessionID != id || doc.State.Phase != debate.PhaseComplete || doc.State.FinalOutcome != debate.RatificationOneSided || doc.State.Verdict == nil {
		t.Fatalf("json export content: session=%q phase=%s outcome=%q verdict=%v", doc.Config.SessionID, doc.State.Phase, doc.State.FinalOutcome, doc.State.Verdict)
	}
	// The exported state round-trips through a legacy-style import as a new session.
	fresh := t.TempDir()
	exportedPath := filepath.Join(t.TempDir(), "exported.json")
	if err := os.WriteFile(exportedPath, []byte(jsonExport), 0o644); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, fresh, "", "import-legacy", exportedPath, "--id", id)
	reimported := mustCLI(t, fresh, "", "status", id, "--json")
	var reView debate.SessionView
	mustJSON(t, reimported, &reView)
	if reView.State.Phase != debate.PhaseComplete || reView.State.FinalOutcome != debate.RatificationOneSided || len(reView.State.Transcript) != 2 {
		t.Fatalf("re-imported completed session = phase %s outcome %s rounds %d", reView.State.Phase, reView.State.FinalOutcome, len(reView.State.Transcript))
	}
	// Round-trip config hash must match the original frozen hash.
	if reView.Config.ConfigHash != doc.Config.ConfigHash {
		t.Fatalf("re-imported config hash changed: %s vs %s", reView.Config.ConfigHash, doc.Config.ConfigHash)
	}
}

func TestCLIAutomatedRunAndDemo(t *testing.T) {
	sessions := t.TempDir()

	// Automated run through an external agents.json (mock provider, offline).
	const runID = "run-cli"
	out := mustCLI(t, sessions, "", "create", "--id", runID, "--motion", "Automated mock debate should complete end to end.", "--rounds", "2")
	if !strings.Contains(out, "Created session "+runID) {
		t.Fatalf("create output: %s", out)
	}
	out = mustCLI(t, sessions, "", "run", runID, "--agents", mockAgents)
	for _, want := range []string{"Phase: Complete", "Final outcome: ONE_SIDED_RATIFICATION", "Preliminary verdict: winner=FOR basis=average_scores_tiebreak vote_status=split"} {
		if !strings.Contains(out, want) {
			t.Errorf("run output missing %q:\n%s", want, out)
		}
	}
	for _, name := range []string{"config.json", "state.json"} {
		if _, err := os.Stat(filepath.Join(sessions, runID, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	stateRaw, _ := os.ReadFile(filepath.Join(sessions, runID, "state.json"))
	var st debate.State
	if err := json.Unmarshal(stateRaw, &st); err != nil {
		t.Fatal(err)
	}
	if st.Phase != debate.PhaseComplete || len(st.Transcript) != 2 {
		t.Fatalf("automated state phase=%s rounds=%d", st.Phase, len(st.Transcript))
	}
	for _, tr := range st.Transcript {
		for _, side := range debate.ValidSides {
			stored, ok := tr.Submissions[side]
			if !ok || len(stored.Raw) == 0 {
				t.Fatalf("round %d %s has no raw payload stored", tr.Round, side)
			}
			if stored.Submission.SessionID != runID || stored.Submission.Round != tr.Round || stored.Submission.Side != side {
				t.Fatalf("stored submission metadata mismatch: %+v", stored.Submission)
			}
		}
	}
	if len(st.EvidenceLedger.Entries) != 2 || !st.EvidenceLedger.Finalized {
		t.Fatalf("automated evidence ledger = %+v", st.EvidenceLedger)
	}
	for _, e := range st.EvidenceLedger.Entries {
		if e.Review == nil || e.Review.Outcome != "unreviewed" {
			t.Fatalf("mock evidence must be honestly unreviewed: %+v", e.Review)
		}
		if !strings.HasPrefix(e.Source, "mock://") {
			t.Fatalf("mock evidence source is not mock://: %q", e.Source)
		}
	}
	// A second run on a complete session is a no-op; the state file is unchanged.
	before, _ := os.ReadFile(filepath.Join(sessions, runID, "state.json"))
	out = mustCLI(t, sessions, "", "run", runID, "--agents", mockAgents)
	after, _ := os.ReadFile(filepath.Join(sessions, runID, "state.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("run on a complete session modified state.json")
	}

	// The built-in offline demo creates a complete, reproducible session.
	out = mustCLI(t, sessions, "", "demo", "--id", "demo-offline-test", "--rounds", "2")
	if !strings.Contains(out, "Demo complete") || !strings.Contains(out, "ONE_SIDED_RATIFICATION") {
		t.Fatalf("demo output:\n%s", out)
	}
	demoJSON := mustCLI(t, sessions, "", "status", "demo-offline-test", "--json")
	var demoView debate.SessionView
	mustJSON(t, demoJSON, &demoView)
	if demoView.State.Phase != debate.PhaseComplete || demoView.Config.ConfigHash == "" || len(demoView.State.Transcript) != 2 {
		t.Fatalf("demo session = phase %s config_hash %q rounds %d", demoView.State.Phase, demoView.Config.ConfigHash, len(demoView.State.Transcript))
	}
	if demoView.State.Verdict == nil || demoView.State.Verdict.Winner != debate.SideFor || demoView.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("demo verdict/outcome = %+v / %s", demoView.State.Verdict, demoView.State.FinalOutcome)
	}

	// Error paths.
	mustFailCLI(t, sessions, "", "no such file", "run", runID, "--agents", filepath.Join(t.TempDir(), "missing.json"))
	mustFailCLI(t, sessions, "", "not found", "run", "missing-session", "--agents", mockAgents)
	mustFailCLI(t, sessions, "", "no agent packet", "packet", "demo-offline-test", "--side", "FOR")
	mustFailCLI(t, sessions, "", "unknown format", "export", runID, "--format", "pdf")
	mustFailCLI(t, sessions, "", "unknown command", "frobnicate")

	// An invalid agents config is rejected before touching any session.
	badAgents := filepath.Join(t.TempDir(), "agents.json")
	if err := os.WriteFile(badAgents, []byte(`{"FOR":{"provider":"unknown"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFailCLI(t, sessions, "", "unknown", "run", runID, "--agents", badAgents)
}

func TestCLIImportLegacyResumeAndValidation(t *testing.T) {
	sessions := t.TempDir()
	const id = "legacy-import-demo"

	// Mismatched target id is rejected before anything is written.
	mustFailCLI(t, sessions, "", "does not match", "import-legacy", legacyFile, "--id", "wrong-id")
	if _, err := os.Stat(filepath.Join(sessions, "wrong-id")); !os.IsNotExist(err) {
		t.Fatalf("failed import left a session directory behind: %v", err)
	}
	mustFailCLI(t, sessions, "", "required", "import-legacy", legacyFile)

	out := mustCLI(t, sessions, "", "import-legacy", legacyFile, "--id", id)
	if !strings.Contains(out, "Imported legacy session as "+id) || !strings.Contains(out, "ROUND_02") {
		t.Fatalf("import output: %s", out)
	}
	// Importing over the same id is refused.
	mustFailCLI(t, sessions, "", "already exists", "import-legacy", legacyFile, "--id", id)

	// On-disk legacy extras are preserved verbatim.
	readMap := func(name string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(sessions, id, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		return m
	}
	cfgDisk := readMap("config.json")
	if cfgDisk["legacy_created_by"] != "legacy-fixture" {
		t.Fatalf("config legacy field missing: %v", cfgDisk["legacy_created_by"])
	}
	meta, _ := cfgDisk["legacy_meta"].(map[string]any)
	if meta == nil || meta["revision"] != float64(3) || meta["source_format"] != "threaded-session-json" {
		t.Fatalf("config legacy_meta not preserved: %v", cfgDisk["legacy_meta"])
	}
	stateDisk := readMap("state.json")
	if stateDisk["legacy_state_version"] != float64(3) {
		t.Fatalf("state legacy_state_version missing: %v", stateDisk["legacy_state_version"])
	}
	if stateDisk["origin"] != "legacy-fixture" || stateDisk["_fixture_note"] == nil {
		t.Fatalf("top-level extras not preserved in state.json: origin=%v note=%v", stateDisk["origin"], stateDisk["_fixture_note"])
	}
	if notes, _ := stateDisk["legacy_round_notes"].([]any); len(notes) != 1 || notes[0] != "opening references audited" {
		t.Fatalf("legacy_round_notes = %v", stateDisk["legacy_round_notes"])
	}

	// The imported session resumes and runs to completion using mock agents.
	// The pre-existing round-1 content and unreviewed legacy evidence remain.
	out = mustCLI(t, sessions, "", "run", id, "--agents", mockAgents)
	if !strings.Contains(out, "Final outcome: ONE_SIDED_RATIFICATION") {
		t.Fatalf("run imported session:\n%s", out)
	}
	stateJSON := mustCLI(t, sessions, "", "status", id, "--json")
	var view debate.SessionView
	mustJSON(t, stateJSON, &view)
	if view.State.Phase != debate.PhaseComplete || len(view.State.Transcript) != view.Config.MaxRounds {
		t.Fatalf("resumed phase=%s rounds=%d max=%d", view.State.Phase, len(view.State.Transcript), view.Config.MaxRounds)
	}
	r1 := view.State.Transcript[0]
	if r1.Submissions[debate.SideFor].Submission.Argument != "Impartial reasoning can reveal some objective moral truths." {
		t.Fatalf("legacy round 1 FOR argument changed: %q", r1.Submissions[debate.SideFor].Submission.Argument)
	}
	if r1.Submissions[debate.SideAgainst].Submission.Argument != "Reason alone relies on an unproven moral premise." {
		t.Fatalf("legacy round 1 AGAINST argument changed: %q", r1.Submissions[debate.SideAgainst].Submission.Argument)
	}
	foundLegacy := false
	for _, e := range view.State.EvidenceLedger.Entries {
		if e.ID == "FOR-R01-E01" {
			foundLegacy = true
			if e.Review == nil || e.Review.Outcome != "unreviewed" {
				t.Fatalf("legacy evidence review = %+v, want unreviewed", e.Review)
			}
		}
	}
	if !foundLegacy {
		t.Fatalf("legacy evidence entry lost: %+v", view.State.EvidenceLedger.Entries)
	}
	// Extras still present after many subsequent state writes.
	stateDisk = readMap("state.json")
	if stateDisk["legacy_state_version"] != float64(3) || stateDisk["origin"] != "legacy-fixture" || stateDisk["_fixture_note"] == nil {
		t.Fatalf("state extras lost after resuming: version=%v origin=%v", stateDisk["legacy_state_version"], stateDisk["origin"])
	}
	cfgDisk = readMap("config.json")
	if cfgDisk["legacy_created_by"] != "legacy-fixture" || cfgDisk["legacy_meta"] == nil {
		t.Fatalf("config extras lost after resuming: %v", cfgDisk)
	}

	// Exported historical content includes the preserved legacy material.
	md := mustCLI(t, sessions, "", "export", id, "--format", "md")
	if !strings.Contains(md, "Impartial reasoning can reveal some objective moral truths.") || !strings.Contains(md, "Unverified legacy claim retained for review.") {
		t.Fatalf("export of resumed legacy session missing original content")
	}

	// Malformed source files fail cleanly.
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustFailCLI(t, sessions, "", "invalid legacy session JSON", "import-legacy", bad, "--id", "bad-import")
	mustFailCLI(t, sessions, "", "no such file", "import-legacy", filepath.Join(t.TempDir(), "missing.json"), "--id", "missing-import")
	if _, err := os.Stat(filepath.Join(sessions, "bad-import")); !os.IsNotExist(err) {
		t.Fatal("invalid import created a session directory")
	}
}

func TestCLIServeDashboardSmoke(t *testing.T) {
	if buildFailed != "" {
		t.Fatalf("forum binary was not built: %s", buildFailed)
	}
	sessions := t.TempDir()

	// Find a free local port, then let the server bind it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cmd := exec.Command(forumBin, "--sessions", sessions, "serve", "--addr", addr, "--agents", mockAgents)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	// done is closed once Wait returns; waitErr is written before close.
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	cleanup := func() {
		select {
		case <-done:
			return
		default:
		}
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	t.Cleanup(cleanup)

	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}
	// Poll until the server is accepting connections.
	deadline := time.Now().Add(8 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/api/config")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		select {
		case <-done:
			t.Fatalf("server exited before becoming ready: %v\nstderr:\n%s", waitErr, errBuf.String())
		default:
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("server did not become ready; stderr:\n%s", errBuf.String())
	}

	httpDo := func(method, path, body string) (int, string, http.Header) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, base+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data), resp.Header
	}

	// Dashboard assets are served and reference each other.
	status, index, hdr := httpDo(http.MethodGet, "/", "")
	if status != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") || !strings.Contains(index, "/dashboard.js") || !strings.Contains(index, "/styles.css") {
		t.Fatalf("GET / status=%d type=%q", status, hdr.Get("Content-Type"))
	}
	for _, path := range []string{"/dashboard.js", "/styles.css"} {
		if status, body, _ := httpDo(http.MethodGet, path, ""); status != http.StatusOK || len(body) < 1000 {
			t.Fatalf("GET %s status=%d len=%d", path, status, len(body))
		}
	}
	// Embedded assets match the files in web/.
	for _, name := range []string{"index.html", "dashboard.js", "styles.css"} {
		disk, err := os.ReadFile(filepath.Join(repoRoot, "web", name))
		if err != nil {
			t.Fatalf("read web/%s: %v", name, err)
		}
		path := "/" + name
		if name == "index.html" {
			path = "/"
		}
		_, served, _ := httpDo(http.MethodGet, path, "")
		if served != string(disk) {
			t.Fatalf("served %s differs from web/%s on disk", path, name)
		}
	}

	// /api/config reports that automated runs are available.
	status, cfg, _ := httpDo(http.MethodGet, "/api/config", "")
	if status != http.StatusOK || !strings.Contains(cfg, `"auto_run": true`) {
		t.Fatalf("GET /api/config status=%d body=%s", status, cfg)
	}

	// Create a session over HTTP and list it.
	const id = "serve-flow"
	createBody := `{"session_id":"serve-flow","motion":"Dashboard smoke-test motion.","scope":"HTTP API.","max_rounds":2,"rubric":"balanced"}`
	status, body, _ := httpDo(http.MethodPost, "/api/sessions", createBody)
	if status != http.StatusCreated {
		t.Fatalf("POST /api/sessions status=%d body=%s", status, body)
	}
	var view debate.SessionView
	mustJSON(t, body, &view)
	if view.Config.SessionID != id || view.State.Phase != debate.PhaseCreated {
		t.Fatalf("created view = %+v", view)
	}
	status, body, _ = httpDo(http.MethodGet, "/api/sessions", "")
	var summaries []debate.SessionSummary
	mustJSON(t, body, &summaries)
	if status != http.StatusOK || len(summaries) != 1 || summaries[0].SessionID != id {
		t.Fatalf("GET /api/sessions status=%d body=%s", status, body)
	}

	// Full automated run triggered through the HTTP endpoint.
	status, body, _ = httpDo(http.MethodPost, "/api/sessions/"+id+"/run?step=complete", "")
	if status != http.StatusOK {
		t.Fatalf("POST run status=%d body=%s", status, body)
	}
	mustJSON(t, body, &view)
	if view.State.Phase != debate.PhaseComplete || view.State.FinalOutcome != debate.RatificationOneSided || view.State.Verdict == nil {
		t.Fatalf("run result phase=%s outcome=%q verdict=%v", view.State.Phase, view.State.FinalOutcome, view.State.Verdict)
	}

	// Exports download as attachments.
	status, md, hdr := httpDo(http.MethodGet, "/api/sessions/"+id+"/export?format=md", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Disposition"), id+".md") || !strings.Contains(md, "Dashboard smoke-test motion.") {
		t.Fatalf("export md status=%d disposition=%q", status, hdr.Get("Content-Disposition"))
	}
	status, js, hdr := httpDo(http.MethodGet, "/api/sessions/"+id+"/export?format=json", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Disposition"), id+".json") {
		t.Fatalf("export json status=%d disposition=%q", status, hdr.Get("Content-Disposition"))
	}
	var doc struct {
		Config debate.Config `json:"config"`
		State  debate.State  `json:"state"`
	}
	if err := json.Unmarshal([]byte(js), &doc); err != nil || doc.State.Phase != debate.PhaseComplete {
		t.Fatalf("export json invalid: %v", err)
	}

	// Unknown static paths and API resources return JSON errors / 404.
	if status, _, _ := httpDo(http.MethodGet, "/api/sessions/absent", ""); status != http.StatusNotFound {
		t.Fatalf("absent session status=%d", status)
	}

	// Graceful shutdown on SIGINT.
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal server: %v", err)
	}
	select {
	case <-done:
		if waitErr != nil {
			t.Fatalf("server did not exit cleanly on SIGINT: %v\nstderr:\n%s", waitErr, errBuf.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("server did not shut down within 8s\nstderr:\n%s", errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "forumctl dashboard listening") {
		t.Errorf("server logs missing listening message:\n%s", errBuf.String())
	}
}

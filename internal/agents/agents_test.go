package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"forum/internal/debate"
	"forum/internal/evidence"
)

// ---------------------------------------------------------------------------
// test helpers

func newTestEngine(t *testing.T, id string, maxRounds int, rubric string) (*debate.Engine, *debate.Session) {
	t.Helper()
	e := debate.NewEngine(t.TempDir())
	cfg := debate.Config{
		SessionID: id,
		Motion:    "Structured debate improves consequential decisions.",
		Scope:     "Policy decisions.",
		MaxRounds: maxRounds,
		Rubric:    rubric,
	}
	s, err := e.Create(cfg)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return e, s
}

func mockAgents() map[string]Agent {
	return map[string]Agent{
		debate.SideFor:     &MockAgent{Side: debate.SideFor},
		debate.SideAgainst: &MockAgent{Side: debate.SideAgainst},
	}
}

type agentFuncs struct {
	name     string
	submit   func(context.Context, debate.RoundPacket) (debate.Submission, error)
	evaluate func(context.Context, debate.BallotPacket) (debate.Ballot, error)
	ratify   func(context.Context, debate.RatificationPacket) (debate.Ratification, error)
}

func (a *agentFuncs) Name() string {
	if a.name == "" {
		return "test-agent"
	}
	return a.name
}

func (a *agentFuncs) Submit(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
	if a.submit != nil {
		return a.submit(ctx, p)
	}
	return (&MockAgent{Side: p.Side}).Submit(ctx, p)
}

func (a *agentFuncs) Evaluate(ctx context.Context, p debate.BallotPacket) (debate.Ballot, error) {
	if a.evaluate != nil {
		return a.evaluate(ctx, p)
	}
	return (&MockAgent{Side: p.Evaluator}).Evaluate(ctx, p)
}

func (a *agentFuncs) Ratify(ctx context.Context, p debate.RatificationPacket) (debate.Ratification, error) {
	if a.ratify != nil {
		return a.ratify(ctx, p)
	}
	return (&MockAgent{Side: p.Side}).Ratify(ctx, p)
}

// ---------------------------------------------------------------------------
// provider construction and adapters

func TestBuildAgentValidation(t *testing.T) {
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{}); err == nil {
		t.Fatal("empty provider accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "unknown"}); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai"}); err == nil {
		t.Fatal("openai without model accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "anthropic"}); err == nil {
		t.Fatal("anthropic without model accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "command"}); err == nil {
		t.Fatal("command without argv accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "mock", TimeoutSeconds: -1}); err == nil {
		t.Fatal("negative timeout accepted")
	}
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "mock", MaxTokens: -1}); err == nil {
		t.Fatal("negative max tokens accepted")
	}

	// Credentials come from the environment; missing variables fail loudly.
	t.Setenv("FORUM_TEST_MISSING_KEY", "")
	if _, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "m", APIKeyEnv: "FORUM_TEST_MISSING_KEY"}); err == nil || !strings.Contains(err.Error(), "FORUM_TEST_MISSING_KEY") {
		t.Fatalf("missing env key: got %v, want error naming the env var", err)
	}
	t.Setenv("FORUM_TEST_OPENAI_KEY", "sk-test")
	a, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "gpt-test", APIKeyEnv: "FORUM_TEST_OPENAI_KEY"})
	if err != nil {
		t.Fatalf("build openai: %v", err)
	}
	if a.Name() != "openai:gpt-test" {
		t.Fatalf("openai name = %q", a.Name())
	}
	// Credentials never appear in serialized configuration.
	pc := ProviderConfig{Provider: "openai", Model: "m", APIKeyEnv: "FORUM_TEST_OPENAI_KEY"}
	raw, _ := json.Marshal(pc)
	if strings.Contains(string(raw), "sk-test") {
		t.Fatal("provider config serialization leaked a credential")
	}

	mock, err := BuildAgent(debate.SideAgainst, ProviderConfig{Provider: "mock"})
	if err != nil || mock.Name() != "mock:AGAINST" {
		t.Fatalf("mock agent = %v, %v", mock, err)
	}

	cfg := AgentsConfig{
		FOR:     ProviderConfig{Provider: "mock"},
		AGAINST: ProviderConfig{Provider: "mock"},
	}
	built, err := BuildAgents(cfg)
	if err != nil || len(built) != 2 || built[debate.SideFor] == nil || built[debate.SideAgainst] == nil {
		t.Fatalf("BuildAgents = %v, %v", built, err)
	}
	if _, err := NewRunner(nil, cfg, nil); err == nil {
		t.Fatal("NewRunner accepted nil engine")
	}
	if _, err := NewRunnerWithAgents(debate.NewEngine(t.TempDir()), map[string]Agent{debate.SideFor: mock}, nil); err == nil {
		t.Fatal("NewRunnerWithAgents accepted a missing side")
	}
}

func TestLoadAgentsConfig(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "agents.json")
	_ = os.WriteFile(good, []byte(`{"FOR":{"provider":"mock"},"AGAINST":{"provider":"mock","model":"m"}}`), 0o644)
	cfg, err := LoadAgentsConfig(good)
	if err != nil {
		t.Fatalf("LoadAgentsConfig: %v", err)
	}
	if cfg.FOR.Provider != "mock" || cfg.AGAINST.Model != "m" {
		t.Fatalf("config = %+v", cfg)
	}
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{nope`), 0o644)
	if _, err := LoadAgentsConfig(bad); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if _, err := LoadAgentsConfig(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing file accepted")
	}
}

type capturedRequest struct {
	Path    string
	Headers http.Header
	Body    map[string]any
}

func captureServer(t *testing.T, respond func(w http.ResponseWriter, r *http.Request, body map[string]any)) (*httptest.Server, *[]capturedRequest) {
	t.Helper()
	var mu sync.Mutex
	var reqs []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		reqs = append(reqs, capturedRequest{Path: r.URL.Path, Headers: r.Header.Clone(), Body: body})
		mu.Unlock()
		respond(w, r, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs
}

func TestOpenAIProviderAdapter(t *testing.T) {
	t.Setenv("FORUM_TEST_OPENAI_KEY", "sk-secret")
	submission := `{"protocol_version":"1.0","session_id":"http","round":1,"side":"FOR","argument":"An OpenAI-shaped argument.","rebuttal":"","evidence":[],"concessions":[],"questions":[],"uncertainties":[],"request_end":false,"improvements":[]}`
	srv, reqs := captureServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "wrong path", http.StatusNotFound)
			return
		}
		// Wrap the JSON in a markdown fence to verify tolerant extraction.
		fenced := "```json\n" + submission + "\n```"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": fenced}}},
		})
	})
	a, err := BuildAgent(debate.SideFor, ProviderConfig{
		Provider: "openai", Model: "gpt-test", Endpoint: srv.URL + "/v1/", APIKeyEnv: "FORUM_TEST_OPENAI_KEY", MaxTokens: 321, TimeoutSeconds: 5,
	})
	if err != nil {
		t.Fatalf("BuildAgent: %v", err)
	}
	packet := debate.RoundPacket{ProtocolVersion: "1.0", Kind: "round", SessionID: "http", Round: 1, Side: debate.SideFor, Motion: "m", ResponseInstructions: "reply json"}
	sub, err := a.Submit(context.Background(), packet)
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if sub.Argument != "An OpenAI-shaped argument." || sub.Side != debate.SideFor {
		t.Fatalf("submission = %+v", sub)
	}
	if len(*reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(*reqs))
	}
	req := (*reqs)[0]
	if req.Headers.Get("Authorization") != "Bearer sk-secret" {
		t.Fatalf("Authorization header = %q", req.Headers.Get("Authorization"))
	}
	if req.Body["model"] != "gpt-test" || req.Body["max_tokens"] != float64(321) {
		t.Fatalf("request body = %v", req.Body)
	}
	msgs, _ := req.Body["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", req.Body["messages"])
	}
	first := msgs[0].(map[string]any)
	if first["role"] != "system" || !strings.Contains(fmt.Sprint(first["content"]), "FOR") {
		t.Fatalf("system message = %v", first)
	}
	second := msgs[1].(map[string]any)
	if second["role"] != "user" || !strings.Contains(fmt.Sprint(second["content"]), `"session_id": "http"`) {
		t.Fatalf("user message = %v", second)
	}
}

func TestAnthropicProviderAdapter(t *testing.T) {
	t.Setenv("FORUM_TEST_ANTHROPIC_KEY", "ak-secret")
	ballot := `{"protocol_version":"1.0","session_id":"http","evaluator":"AGAINST","scores":{"FOR":{"evidence":5,"logic":6,"rebuttal":7,"intellectual_honesty":8},"AGAINST":{"evidence":6,"logic":7,"rebuttal":8,"intellectual_honesty":9}},"vote":"AGAINST","rationale":"Because."}`
	srv, reqs := captureServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		if r.URL.Path != "/v1/messages" {
			http.Error(w, "wrong path", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []any{map[string]any{"type": "text", "text": ballot}},
		})
	})
	a, err := BuildAgent(debate.SideAgainst, ProviderConfig{
		Provider: "anthropic", Model: "claude-test", Endpoint: srv.URL + "/v1/messages", APIKeyEnv: "FORUM_TEST_ANTHROPIC_KEY", MaxTokens: 654,
	})
	if err != nil {
		t.Fatalf("BuildAgent: %v", err)
	}
	pkt := debate.BallotPacket{ProtocolVersion: "1.0", Kind: "ballot", SessionID: "http", Evaluator: debate.SideAgainst}
	b, err := a.Evaluate(context.Background(), pkt)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if b.Vote != debate.VoteAgainst || b.Scores[debate.SideFor].Evidence != 5 || b.Rationale != "Because." {
		t.Fatalf("ballot = %+v", b)
	}
	req := (*reqs)[0]
	if req.Headers.Get("x-api-key") != "ak-secret" || req.Headers.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("anthropic headers = %v", req.Headers)
	}
	if req.Headers.Get("Authorization") != "" {
		t.Fatal("anthropic adapter unexpectedly sent Authorization header")
	}
	if req.Body["model"] != "claude-test" || req.Body["max_tokens"] != float64(654) || req.Body["system"] == "" {
		t.Fatalf("anthropic body = %v", req.Body)
	}
}

func TestHTTPProviderErrors(t *testing.T) {
	t.Setenv("FORUM_TEST_KEY", "k")
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer statusSrv.Close()
	a, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "m", Endpoint: statusSrv.URL, APIKeyEnv: "FORUM_TEST_KEY"})
	if _, err := a.Submit(context.Background(), debate.RoundPacket{}); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("HTTP 429: got %v, want error mentioning 429", err)
	}

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "not json at all"}}}})
	}))
	defer badJSONSrv.Close()
	a2, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "m", Endpoint: badJSONSrv.URL, APIKeyEnv: "FORUM_TEST_KEY"})
	if _, err := a2.Submit(context.Background(), debate.RoundPacket{}); err == nil {
		t.Fatal("non-JSON model content accepted")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{}})
	}))
	defer emptySrv.Close()
	a3, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "m", Endpoint: emptySrv.URL, APIKeyEnv: "FORUM_TEST_KEY"})
	if _, err := a3.Submit(context.Background(), debate.RoundPacket{}); err == nil {
		t.Fatal("empty choices accepted")
	}

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()
	a4, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "openai", Model: "m", Endpoint: slowSrv.URL, APIKeyEnv: "FORUM_TEST_KEY", TimeoutSeconds: 1})
	// TimeoutSeconds is an integer; use a context deadline instead for speed.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := a4.Submit(ctx, debate.RoundPacket{}); err == nil {
		t.Fatal("timed out request returned no error")
	}
}

func TestUnmarshalModelJSON(t *testing.T) {
	var out struct {
		A string `json:"a"`
	}
	if err := unmarshalModelJSON("prefix {\"a\":\"ok\"} suffix", &out); err != nil || out.A != "ok" {
		t.Fatalf("unmarshal = %+v, %v", out, err)
	}
	if err := unmarshalModelJSON("no object", &out); err == nil {
		t.Fatal("text without JSON accepted")
	}
	if err := unmarshalModelJSON("{bad json}", &out); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if truncate("abcdef", 3) != "abc..." || truncate("ab", 5) != "ab" {
		t.Fatal("truncate mismatch")
	}
}

func TestCommandProviderAdapter(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agent.sh")
	body := `#!/bin/sh
input=$(cat)
case "$input" in
  *'"kind": "round"'*)
    echo '{"protocol_version":"1.0","session_id":"cmd","round":1,"side":"FOR","argument":"Command argument.","rebuttal":"","evidence":[],"concessions":[],"questions":[],"uncertainties":[],"request_end":false,"improvements":[]}' ;;
  *'"kind": "ballot"'*)
    echo '{"protocol_version":"1.0","session_id":"cmd","evaluator":"FOR","scores":{"FOR":{"evidence":8,"logic":8,"rebuttal":8,"intellectual_honesty":8},"AGAINST":{"evidence":5,"logic":5,"rebuttal":5,"intellectual_honesty":5}},"vote":"FOR","rationale":"Command rationale."}' ;;
  *'"kind": "ratification"'*)
    echo '{"protocol_version":"1.0","session_id":"cmd","side":"FOR","accept":true,"explanation":"ok"}' ;;
  *)
    echo 'not a packet' >&2; exit 3 ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	a, err := BuildAgent(debate.SideFor, ProviderConfig{Provider: "command", Command: []string{"/bin/sh", script}, TimeoutSeconds: 10})
	if err != nil {
		t.Fatalf("BuildAgent command: %v", err)
	}
	if a.Name() != "command:/bin/sh" {
		t.Fatalf("command name = %q", a.Name())
	}
	sub, err := a.Submit(context.Background(), debate.RoundPacket{Kind: "round", SessionID: "cmd", Round: 1, Side: debate.SideFor})
	if err != nil || sub.Argument != "Command argument." {
		t.Fatalf("command Submit = %+v, %v", sub, err)
	}
	b, err := a.Evaluate(context.Background(), debate.BallotPacket{Kind: "ballot", SessionID: "cmd", Evaluator: debate.SideFor})
	if err != nil || b.Vote != debate.VoteFor || b.Rationale != "Command rationale." {
		t.Fatalf("command Evaluate = %+v, %v", b, err)
	}
	rat, err := a.Ratify(context.Background(), debate.RatificationPacket{Kind: "ratification", SessionID: "cmd", Side: debate.SideFor})
	if err != nil || !rat.Accept {
		t.Fatalf("command Ratify = %+v, %v", rat, err)
	}

	// Failing command surfaces stderr.
	fail, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "command", Command: []string{"/bin/sh", "-c", "echo boom >&2; exit 7"}})
	if _, err := fail.Submit(context.Background(), debate.RoundPacket{}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failing command error = %v, want stderr included", err)
	}
	// Invalid JSON stdout is rejected.
	badOut, _ := BuildAgent(debate.SideFor, ProviderConfig{Provider: "command", Command: []string{"/bin/sh", "-c", "echo not-json"}})
	if _, err := badOut.Submit(context.Background(), debate.RoundPacket{}); err == nil {
		t.Fatal("invalid command output accepted")
	}
}

// ---------------------------------------------------------------------------
// mock agent and reviewer

func TestMockAgentDeterministicAndHonest(t *testing.T) {
	m := &MockAgent{Side: debate.SideFor}
	packet := debate.RoundPacket{ProtocolVersion: "1.0", SessionID: "mock", Round: 1, Side: debate.SideFor, Motion: "M", Scope: "S", Rubric: "balanced"}
	s1, err := m.Submit(context.Background(), packet)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := m.Submit(context.Background(), packet)
	if fmt.Sprintf("%+v", s1) != fmt.Sprintf("%+v", s2) {
		t.Fatal("mock agent output is not deterministic")
	}
	if s1.SessionID != "mock" || s1.Round != 1 || s1.Side != debate.SideFor || s1.ProtocolVersion != "1.0" {
		t.Fatalf("mock submission metadata = %+v", s1)
	}
	if len(s1.Evidence) != 1 || !strings.HasPrefix(s1.Evidence[0].Source, "mock://") {
		t.Fatalf("mock evidence must use non-external mock:// sources: %+v", s1.Evidence)
	}
	// Round 2 includes a rebuttal to the previous opponent submission.
	prev := &debate.Submission{Argument: "opponent argument"}
	p2 := packet
	p2.Round = 2
	p2.PreviousOpponentSubmission = prev
	s3, _ := m.Submit(context.Background(), p2)
	if s3.Rebuttal == "" || !strings.Contains(s3.Rebuttal, "opposing round 1") {
		t.Fatalf("round 2 mock rebuttal missing: %+v", s3)
	}
	if len(s3.Evidence) != 0 {
		t.Fatalf("mock should only attach demo evidence in round 1: %+v", s3.Evidence)
	}

	// Ballots flip with the evaluator side.
	bFor, err := m.Evaluate(context.Background(), debate.BallotPacket{Evaluator: debate.SideFor})
	if err != nil || bFor.Vote != debate.VoteFor {
		t.Fatalf("FOR mock ballot = %+v, %v", bFor, err)
	}
	bAgainst, _ := m.Evaluate(context.Background(), debate.BallotPacket{Evaluator: debate.SideAgainst})
	if bAgainst.Vote != debate.VoteAgainst {
		t.Fatalf("AGAINST mock ballot = %+v", bAgainst)
	}

	// Ratification accepts only the winning side.
	verdictFor := debate.Verdict{Winner: debate.SideFor, Basis: debate.BasisAverageScoreBreak}
	rFor, _ := m.Ratify(context.Background(), debate.RatificationPacket{Side: debate.SideFor, PreliminaryVerdict: verdictFor})
	if !rFor.Accept {
		t.Fatalf("FOR should accept a FOR verdict: %+v", rFor)
	}
	mAgainst := &MockAgent{Side: debate.SideAgainst}
	rAgainst, _ := mAgainst.Ratify(context.Background(), debate.RatificationPacket{Side: debate.SideAgainst, PreliminaryVerdict: verdictFor})
	if rAgainst.Accept || rAgainst.Explanation == "" {
		t.Fatalf("AGAINST should reject a FOR verdict with explanation: %+v", rAgainst)
	}

	// Context cancellation is respected.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Submit(ctx, packet); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Submit = %v", err)
	}
	if _, err := m.Evaluate(ctx, debate.BallotPacket{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Evaluate = %v", err)
	}
	if _, err := m.Ratify(ctx, debate.RatificationPacket{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Ratify = %v", err)
	}
}

func TestUnreviewedReviewer(t *testing.T) {
	rev, err := UnreviewedReviewer{}.Review(context.Background(), evidence.Entry{ID: "E1", Source: "https://example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if rev.ClaimID != "E1" || rev.Outcome != evidence.OutcomeUnreviewed || rev.Source != "https://example.org" || rev.Note == "" || rev.Reviewer == "FOR" || rev.Reviewer == "AGAINST" {
		t.Fatalf("unreviewed reviewer output = %+v", rev)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (UnreviewedReviewer{}).Review(ctx, evidence.Entry{ID: "E1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled reviewer = %v", err)
	}
}

// ---------------------------------------------------------------------------
// runner tests

func TestRunnerRunDebateMockEndToEnd(t *testing.T) {
	e, _ := newTestEngine(t, "run-mock", 2, "balanced")
	r, err := NewRunnerWithAgents(e, mockAgents(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.RunDebate(context.Background(), "run-mock")
	if err != nil {
		t.Fatalf("RunDebate: %v", err)
	}
	if s.State.Phase != debate.PhaseComplete || s.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("phase=%s outcome=%s", s.State.Phase, s.State.FinalOutcome)
	}
	if len(s.State.Transcript) != 2 {
		t.Fatalf("transcript rounds = %d, want 2", len(s.State.Transcript))
	}
	for _, tr := range s.State.Transcript {
		if !tr.Complete() {
			t.Fatalf("round %d incomplete", tr.Round)
		}
		for _, side := range debate.ValidSides {
			stored := tr.Submissions[side]
			if len(stored.Raw) == 0 {
				t.Fatalf("round %d %s raw payload not stored", tr.Round, side)
			}
			if tr.Round > 1 && stored.Submission.Rebuttal == "" {
				t.Fatalf("round %d %s missing rebuttal", tr.Round, side)
			}
		}
	}
	// Evidence from round 1 was reviewed honestly as unreviewed and frozen.
	if len(s.State.EvidenceLedger.Entries) != 2 || !s.State.EvidenceLedger.Finalized {
		t.Fatalf("ledger = %+v", s.State.EvidenceLedger)
	}
	for _, ev := range s.State.EvidenceLedger.Entries {
		if ev.Review == nil || ev.Review.Outcome != evidence.OutcomeUnreviewed {
			t.Fatalf("entry review = %+v, want unreviewed", ev.Review)
		}
	}
	v := s.State.Verdict
	if v == nil {
		t.Fatal("verdict missing")
	}
	// FOR ballot: FOR 78, AGAINST 64; AGAINST ballot: FOR 69, AGAINST 74.
	if v.Basis != debate.BasisAverageScoreBreak || v.VoteStatus != debate.VoteStatusSplit || v.Winner != debate.SideFor {
		t.Fatalf("verdict = %+v", v)
	}
	if v.AverageScores[debate.SideFor] != 73.5 || v.AverageScores[debate.SideAgainst] != 69 {
		t.Fatalf("averages = %v, want FOR 73.5 AGAINST 69", v.AverageScores)
	}
	if s.State.Ratifications[debate.SideFor].Accept != true || s.State.Ratifications[debate.SideAgainst].Accept != false {
		t.Fatalf("ratifications = %+v", s.State.Ratifications)
	}
	if s.State.Ratifications[debate.SideAgainst].Explanation == "" {
		t.Fatal("rejecting side must give an explanation")
	}

	// Running again on a complete debate is a no-op returning the same state.
	again, err := r.RunDebate(context.Background(), "run-mock")
	if err != nil || again.State.FinalOutcome != s.State.FinalOutcome || len(again.State.Audit) != len(s.State.Audit) {
		t.Fatalf("RunDebate on complete session = %v, %v", again, err)
	}

	// A fresh run with the same inputs produces the same verdict deterministically.
	e2, _ := newTestEngine(t, "run-mock", 2, "balanced")
	r2, _ := NewRunnerWithAgents(e2, mockAgents(), nil)
	s2, err := r2.RunDebate(context.Background(), "run-mock")
	if err != nil {
		t.Fatalf("second RunDebate: %v", err)
	}
	if s2.State.FinalOutcome != s.State.FinalOutcome || s2.State.Verdict.Winner != v.Winner ||
		s2.State.Verdict.AverageScores[debate.SideFor] != v.AverageScores[debate.SideFor] ||
		s2.State.Verdict.AverageScores[debate.SideAgainst] != v.AverageScores[debate.SideAgainst] {
		t.Fatalf("mock run not deterministic: %+v vs %+v", s2.State.Verdict, v)
	}
}

func TestRunnerRoundFailureLeavesStateUntouched(t *testing.T) {
	for _, failingSide := range debate.ValidSides {
		t.Run(failingSide+" fails", func(t *testing.T) {
			e, _ := newTestEngine(t, "fail-round", 2, "balanced")
			agents := mockAgents()
			agents[failingSide] = &agentFuncs{
				name: "failing",
				submit: func(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
					return debate.Submission{}, errors.New("upstream model unavailable")
				},
			}
			r, err := NewRunnerWithAgents(e, agents, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Advance("fail-round"); err != nil {
				t.Fatal(err)
			}
			before, _ := e.Load("fail-round")
			if _, err := r.RunRound(context.Background(), "fail-round"); err == nil || !strings.Contains(err.Error(), "upstream model unavailable") {
				t.Fatalf("RunRound error = %v, want agent failure", err)
			}
			after, err := e.Load("fail-round")
			if err != nil {
				t.Fatal(err)
			}
			if after.State.Phase != debate.RoundPhaseName(1) {
				t.Fatalf("phase changed to %s after failed round", after.State.Phase)
			}
			if len(after.State.Transcript) != 1 || len(after.State.Transcript[0].Submissions) != 0 {
				t.Fatalf("failed round left partial submissions: %+v", after.State.Transcript)
			}
			if len(after.State.EvidenceLedger.Entries) != 0 {
				t.Fatal("failed round left evidence entries")
			}
			if after.State.UpdatedAt != before.State.UpdatedAt || len(after.State.Audit) != len(before.State.Audit) {
				t.Fatal("failed round mutated persisted state/audit")
			}
			// RunDebate also must not advance past the failed round.
			if _, err := r.RunDebate(context.Background(), "fail-round"); err == nil {
				t.Fatal("RunDebate succeeded despite failing agent")
			}
			after2, _ := e.Load("fail-round")
			if after2.State.Phase != debate.RoundPhaseName(1) || len(after2.State.Transcript[0].Submissions) != 0 {
				t.Fatalf("RunDebate advanced or partially committed after failure: phase=%s", after2.State.Phase)
			}
			// Once the agent recovers, the round succeeds normally.
			agents[failingSide] = &MockAgent{Side: failingSide}
			r2, _ := NewRunnerWithAgents(e, agents, nil)
			s, err := r2.RunRound(context.Background(), "fail-round")
			if err != nil {
				t.Fatalf("RunRound after recovery: %v", err)
			}
			if s.State.Phase != debate.RoundPhaseName(2) || len(s.State.Transcript[0].Submissions) != 2 {
				t.Fatalf("recovered round state: phase=%s subs=%d", s.State.Phase, len(s.State.Transcript[0].Submissions))
			}
		})
	}
}

func TestRunnerRejectsInvalidAgentOutputWithoutPartialCommit(t *testing.T) {
	e, _ := newTestEngine(t, "invalid-output", 2, "balanced")
	agents := mockAgents()
	agents[debate.SideAgainst] = &agentFuncs{
		name: "bad-output",
		submit: func(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
			// Valid JSON shape, but fails protocol validation (empty argument).
			return debate.Submission{ProtocolVersion: "1.0", SessionID: p.SessionID, Round: p.Round, Side: p.Side, Argument: "   "}, nil
		},
	}
	r, _ := NewRunnerWithAgents(e, agents, nil)
	if _, err := e.Advance("invalid-output"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRound(context.Background(), "invalid-output"); err == nil {
		t.Fatal("RunRound accepted invalid agent output")
	}
	s, _ := e.Load("invalid-output")
	if len(s.State.Transcript[0].Submissions) != 0 || len(s.State.EvidenceLedger.Entries) != 0 || s.State.Phase != debate.RoundPhaseName(1) {
		t.Fatalf("invalid output partially committed: %+v", s.State.Transcript[0])
	}
}

func TestRunnerContextCancellation(t *testing.T) {
	e, _ := newTestEngine(t, "cancel", 2, "balanced")
	started := make(chan struct{}, 2)
	mk := func(side string) Agent {
		return &agentFuncs{
			name: "blocking-" + side,
			submit: func(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
				started <- struct{}{}
				<-ctx.Done()
				return debate.Submission{}, ctx.Err()
			},
		}
	}
	r, _ := NewRunnerWithAgents(e, map[string]Agent{debate.SideFor: mk(debate.SideFor), debate.SideAgainst: mk(debate.SideAgainst)}, nil)
	if _, err := e.Advance("cancel"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := r.RunRound(ctx, "cancel")
	if err == nil || (!errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline exceeded")) {
		t.Fatalf("RunRound with timeout: got %v, want deadline exceeded", err)
	}
	s, _ := e.Load("cancel")
	if s.State.Phase != debate.RoundPhaseName(1) || len(s.State.Transcript[0].Submissions) != 0 {
		t.Fatalf("cancelled round mutated state: phase=%s", s.State.Phase)
	}

	// Already-cancelled context stops RunDebate immediately.
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if _, err := r.RunDebate(cctx, "cancel"); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunDebate cancelled: got %v, want context.Canceled", err)
	}
	// Phase mismatch is an explicit error.
	e2, _ := newTestEngine(t, "nomatch", 2, "balanced")
	r2, _ := NewRunnerWithAgents(e2, mockAgents(), nil)
	if _, err := r2.RunRound(context.Background(), "nomatch"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunRound in CREATED: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r2.RunEvidenceReview(context.Background(), "nomatch"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunEvidenceReview in CREATED: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r2.RunBallots(context.Background(), "nomatch"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunBallots in CREATED: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r2.RunRatification(context.Background(), "nomatch"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunRatification in CREATED: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r2.RunRound(context.Background(), "missing-session"); !errors.Is(err, debate.ErrSessionNotFound) {
		t.Fatalf("RunRound missing session: got %v, want ErrSessionNotFound", err)
	}
}

func TestRunnerBlindConcurrentRounds(t *testing.T) {
	e, _ := newTestEngine(t, "blind-run", 2, "balanced")
	var mu sync.Mutex
	packets := map[string][]debate.RoundPacket{}
	// FOR is slow in round 1; AGAINST returns immediately. The runner must
	// still not show AGAINST's submission to FOR or vice versa.
	forAgent := &agentFuncs{
		name: "spy-FOR",
		submit: func(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
			mu.Lock()
			packets[debate.SideFor+"-"+fmt.Sprint(p.Round)] = append(packets[debate.SideFor+"-"+fmt.Sprint(p.Round)], p)
			mu.Unlock()
			if p.Round == 1 {
				time.Sleep(80 * time.Millisecond)
			}
			sub, err := (&MockAgent{Side: p.Side}).Submit(ctx, p)
			sub.Argument = fmt.Sprintf("FOR round %d argument", p.Round)
			return sub, err
		},
	}
	againstAgent := &agentFuncs{
		name: "spy-AGAINST",
		submit: func(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
			mu.Lock()
			packets[debate.SideAgainst+"-"+fmt.Sprint(p.Round)] = append(packets[debate.SideAgainst+"-"+fmt.Sprint(p.Round)], p)
			mu.Unlock()
			sub, err := (&MockAgent{Side: p.Side}).Submit(ctx, p)
			sub.Argument = fmt.Sprintf("AGAINST round %d argument", p.Round)
			return sub, err
		},
	}
	r, _ := NewRunnerWithAgents(e, map[string]Agent{debate.SideFor: forAgent, debate.SideAgainst: againstAgent}, nil)
	if _, err := e.Advance("blind-run"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRound(context.Background(), "blind-run"); err != nil {
		t.Fatalf("round 1: %v", err)
	}
	if _, err := r.RunRound(context.Background(), "blind-run"); err != nil {
		t.Fatalf("round 2: %v", err)
	}
	// Round 1: neither packet sees any opponent submission.
	for _, side := range debate.ValidSides {
		ps := packets[side+"-1"]
		if len(ps) != 1 {
			t.Fatalf("%s round 1 calls = %d", side, len(ps))
		}
		if ps[0].PreviousOpponentSubmission != nil || ps[0].YourPreviousSubmission != nil {
			t.Fatalf("%s round 1 packet unexpectedly has a prior submission", side)
		}
		raw, _ := json.Marshal(ps[0])
		if strings.Contains(string(raw), "round 1 argument") {
			t.Fatalf("%s round 1 packet leaked a current-round argument", side)
		}
	}
	// Round 2: each packet sees the opponent's round-1 submission and its own,
	// never the opponent's round-2 submission.
	forFor := packets[debate.SideFor+"-2"][0]
	forAgainst := packets[debate.SideAgainst+"-2"][0]
	if forFor.PreviousOpponentSubmission == nil || forFor.PreviousOpponentSubmission.Argument != "AGAINST round 1 argument" {
		t.Fatalf("FOR round 2 previous opponent = %+v", forFor.PreviousOpponentSubmission)
	}
	if forAgainst.PreviousOpponentSubmission == nil || forAgainst.PreviousOpponentSubmission.Argument != "FOR round 1 argument" {
		t.Fatalf("AGAINST round 2 previous opponent = %+v", forAgainst.PreviousOpponentSubmission)
	}
	for _, pkt := range []debate.RoundPacket{forFor, forAgainst} {
		raw, _ := json.Marshal(pkt)
		if strings.Contains(string(raw), "round 2 argument") {
			t.Fatal("round 2 packet leaked a current-round argument")
		}
	}
}

func TestRunnerBallotsAreConcurrentBlindAndAtomic(t *testing.T) {
	e, _ := newTestEngine(t, "ballots", 1, "balanced")
	var mu sync.Mutex
	var captured []debate.BallotPacket
	// Barrier: each Evaluate blocks until the other has also started, so a
	// sequential runner would deadlock until the context timeout.
	var wg sync.WaitGroup
	wg.Add(2)
	release := make(chan struct{})
	go func() {
		wg.Wait()
		close(release)
	}()
	reached := func(side string) Agent {
		return &agentFuncs{
			name: "barrier-" + side,
			evaluate: func(ctx context.Context, p debate.BallotPacket) (debate.Ballot, error) {
				mu.Lock()
				captured = append(captured, p)
				mu.Unlock()
				wg.Done()
				select {
				case <-release:
				case <-ctx.Done():
					return debate.Ballot{}, ctx.Err()
				}
				return (&MockAgent{Side: side}).Evaluate(ctx, p)
			},
		}
	}
	r, _ := NewRunnerWithAgents(e, map[string]Agent{debate.SideFor: reached(debate.SideFor), debate.SideAgainst: reached(debate.SideAgainst)}, nil)
	// Drive to BALLOT manually via runner helpers.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Advance to round 1, run the round, close, open evidence review, finalize.
	s, err := e.Advance("ballots")
	if err != nil {
		t.Fatal(err)
	}
	_ = s
	if _, err := r.RunRound(ctx, "ballots"); err != nil {
		t.Fatalf("round: %v", err)
	}
	// RunRound advances after a complete round; with max_rounds=1 the phase
	// is now DEBATE_CLOSED. One Advance opens EVIDENCE_REVIEW.
	sClosed, _ := e.Load("ballots")
	if sClosed.State.Phase != debate.PhaseDebateClosed {
		t.Fatalf("phase after final round = %s, want DEBATE_CLOSED", sClosed.State.Phase)
	}
	if _, err := e.Advance("ballots"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunEvidenceReview(ctx, "ballots"); err != nil {
		t.Fatalf("evidence review: %v", err)
	}

	s2, err := r.RunBallots(ctx, "ballots")
	if err != nil {
		t.Fatalf("RunBallots (barrier would time out if not concurrent): %v", err)
	}
	if s2.State.Phase != debate.PhasePreliminaryVerdict || len(s2.State.Ballots) != 2 {
		t.Fatalf("after ballots phase=%s ballots=%d", s2.State.Phase, len(s2.State.Ballots))
	}
	if len(captured) != 2 {
		t.Fatalf("captured packets = %d, want 2", len(captured))
	}
	for _, p := range captured {
		if !p.EvidenceLedger.Finalized {
			t.Fatal("ballot packet sent before evidence ledger finalized")
		}
		raw, _ := json.Marshal(p)
		if strings.Contains(string(raw), "Mock evaluator") {
			t.Fatalf("ballot packet leaked a ballot rationale: %s", raw)
		}
		var pktMap map[string]json.RawMessage
		if err := json.Unmarshal(raw, &pktMap); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"ballots", "ballot", "your_ballot", "votes"} {
			if _, exists := pktMap[forbidden]; exists {
				t.Fatalf("ballot packet has forbidden top-level key %q", forbidden)
			}
		}
	}
}

func TestRunnerEvidenceReviewAtomicOnFailureAndCustomReviewers(t *testing.T) {
	e, _ := newTestEngine(t, "review", 1, "balanced")
	r, _ := NewRunnerWithAgents(e, mockAgents(), nil)
	ctx := context.Background()
	if _, err := e.Advance("review"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRound(ctx, "review"); err != nil {
		t.Fatal(err)
	}
	// RunRound advanced the completed round to DEBATE_CLOSED (max_rounds=1);
	// a single Advance opens EVIDENCE_REVIEW.
	if _, err := e.Advance("review"); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.Load("review"); s.State.Phase != debate.PhaseEvidenceReview {
		t.Fatalf("phase = %s, want EVIDENCE_REVIEW", s.State.Phase)
	}

	// Failing reviewer halfway through: no review is committed.
	calls := 0
	failing := ReviewerFunc(func(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
		calls++
		if calls == 2 {
			return evidence.Review{}, errors.New("reviewer crashed")
		}
		return evidence.Review{ClaimID: entry.ID, Outcome: evidence.OutcomeSupports, Source: entry.Source, Note: "ok", Reviewer: "auditor"}, nil
	})
	rFail, _ := NewRunnerWithAgents(e, mockAgents(), failing)
	if _, err := rFail.RunEvidenceReview(ctx, "review"); err == nil || !strings.Contains(err.Error(), "reviewer crashed") {
		t.Fatalf("RunEvidenceReview failure = %v", err)
	}
	s, _ := e.Load("review")
	if s.State.Phase != debate.PhaseEvidenceReview || s.State.EvidenceLedger.Finalized {
		t.Fatalf("failed review advanced state: phase=%s finalized=%v", s.State.Phase, s.State.EvidenceLedger.Finalized)
	}
	for _, entry := range s.State.EvidenceLedger.Entries {
		if entry.Review != nil {
			t.Fatalf("partial review committed on %s despite failure", entry.ID)
		}
	}

	// Reviewer returning a review for the wrong claim is rejected.
	wrong := ReviewerFunc(func(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
		return evidence.Review{ClaimID: "WRONG", Outcome: evidence.OutcomeSupports, Source: entry.Source, Note: "ok", Reviewer: "auditor"}, nil
	})
	rWrong, _ := NewRunnerWithAgents(e, mockAgents(), wrong)
	if _, err := rWrong.RunEvidenceReview(ctx, "review"); err == nil {
		t.Fatal("reviewer with mismatched claim id accepted")
	}

	// Reviewer trying to act as a debating agent is rejected.
	biased := ReviewerFunc(func(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
		return evidence.Review{ClaimID: entry.ID, Outcome: evidence.OutcomeSupports, Source: entry.Source, Note: "ok", Reviewer: "FOR"}, nil
	})
	rBiased, _ := NewRunnerWithAgents(e, mockAgents(), biased)
	if _, err := rBiased.RunEvidenceReview(ctx, "review"); err == nil {
		t.Fatal("reviewer identifying as FOR accepted")
	}
	s, _ = e.Load("review")
	if len(s.State.EvidenceLedger.Pending()) != 2 {
		t.Fatal("rejected reviewer committed reviews")
	}

	// A neutral reviewer returning mixed outcomes (including inconclusive and
	// unreviewed) is accepted; the empty ClaimID is filled from the entry.
	seen := map[string]bool{}
	mixed := ReviewerFunc(func(ctx context.Context, entry evidence.Entry) (evidence.Review, error) {
		seen[entry.ID] = true
		outcome := evidence.OutcomeSupports
		if strings.HasPrefix(entry.ID, "AGAINST") {
			outcome = evidence.OutcomeInconclusive
		}
		return evidence.Review{Outcome: outcome, Source: "audited:" + entry.Source, Note: "checked " + entry.ID, Reviewer: "independent-reviewer"}, nil
	})
	rMixed, _ := NewRunnerWithAgents(e, mockAgents(), mixed)
	s, err := rMixed.RunEvidenceReview(ctx, "review")
	if err != nil {
		t.Fatalf("RunEvidenceReview mixed: %v", err)
	}
	if s.State.Phase != debate.PhaseBallot || !s.State.EvidenceLedger.Finalized || len(seen) != 2 {
		t.Fatalf("after mixed review phase=%s finalized=%v seen=%v", s.State.Phase, s.State.EvidenceLedger.Finalized, seen)
	}
	outcomes := map[string]string{}
	for _, entry := range s.State.EvidenceLedger.Entries {
		if entry.Review == nil || entry.Review.ReviewedAt == "" || entry.Review.ClaimID != entry.ID {
			t.Fatalf("review incomplete: %+v", entry)
		}
		outcomes[entry.Side] = entry.Review.Outcome
	}
	if outcomes[debate.SideFor] != evidence.OutcomeSupports || outcomes[debate.SideAgainst] != evidence.OutcomeInconclusive {
		t.Fatalf("review outcomes = %v", outcomes)
	}
	// Reviewing again is rejected because the phase has moved on.
	if _, err := rMixed.RunEvidenceReview(ctx, "review"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("second RunEvidenceReview: got %v, want ErrInvalidPhase", err)
	}
}

func TestRunnerResumesPartiallyCompletedManualSession(t *testing.T) {
	e, _ := newTestEngine(t, "resume", 2, "balanced")
	// Manually start and complete round 1.
	if _, err := e.Advance("resume"); err != nil {
		t.Fatal(err)
	}
	for _, side := range debate.ValidSides {
		raw, _ := json.Marshal(debate.Submission{
			ProtocolVersion: debate.ProtocolVersion, SessionID: "resume", Round: 1, Side: side,
			Argument: "Manual round 1 " + side, Rebuttal: "",
			Evidence: []debate.EvidenceInput{}, Concessions: []string{}, Questions: []string{}, Uncertainties: []string{}, Improvements: []string{},
		})
		if _, err := e.SubmitRound("resume", raw); err != nil {
			t.Fatal(err)
		}
	}
	// Runner picks up from the completed round and finishes everything.
	r, _ := NewRunnerWithAgents(e, mockAgents(), nil)
	s, err := r.RunDebate(context.Background(), "resume")
	if err != nil {
		t.Fatalf("RunDebate resume: %v", err)
	}
	if s.State.Phase != debate.PhaseComplete || len(s.State.Transcript) != 2 {
		t.Fatalf("resume result phase=%s rounds=%d", s.State.Phase, len(s.State.Transcript))
	}
	// Round 1 manual content is untouched; round 2 was produced by mock agents
	// and rebuts the manual round-1 opponent submission.
	if s.State.Transcript[0].Submissions[debate.SideFor].Submission.Argument != "Manual round 1 FOR" {
		t.Fatal("manual round 1 was overwritten")
	}
	rebuttal := s.State.Transcript[1].Submissions[debate.SideFor].Submission.Rebuttal
	if !strings.Contains(rebuttal, "opposing round 1") {
		t.Fatalf("round 2 rebuttal = %q", rebuttal)
	}
}

func manualSubmission(sessionID string, round int, side, argument string) []byte {
	raw, _ := json.Marshal(debate.Submission{
		ProtocolVersion: debate.ProtocolVersion, SessionID: sessionID, Round: round, Side: side,
		Argument: argument, Evidence: []debate.EvidenceInput{}, Concessions: []string{}, Questions: []string{},
		Uncertainties: []string{}, Improvements: []string{},
	})
	return raw
}

func manualBallot(sessionID, evaluator, vote string) []byte {
	raw, _ := json.Marshal(debate.Ballot{
		ProtocolVersion: debate.ProtocolVersion, SessionID: sessionID, Evaluator: evaluator,
		Scores: map[string]debate.CriteriaScores{
			debate.SideFor:     {Evidence: 6, Logic: 6, Rebuttal: 6, IntellectualHonesty: 6},
			debate.SideAgainst: {Evidence: 6, Logic: 6, Rebuttal: 6, IntellectualHonesty: 6},
		},
		Vote: vote, Rationale: "manual ballot",
	})
	return raw
}

func TestRunnerRefusesManualPartialRoundBallotOrRatification(t *testing.T) {
	ctx := context.Background()

	// A partially manual round is not overwritten or completed by automation.
	e, _ := newTestEngine(t, "partial-round", 2, "balanced")
	r, _ := NewRunnerWithAgents(e, mockAgents(), nil)
	if _, err := e.Advance("partial-round"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SubmitRound("partial-round", manualSubmission("partial-round", 1, debate.SideFor, "manual FOR")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunRound(ctx, "partial-round"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunRound on partially manual round: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r.RunDebate(ctx, "partial-round"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunDebate on partially manual round: got %v, want ErrInvalidPhase", err)
	}
	s, _ := e.Load("partial-round")
	if len(s.State.Transcript[0].Submissions) != 1 || s.State.Phase != debate.RoundPhaseName(1) {
		t.Fatal("manual partial round was modified")
	}

	// A partially manual ballot phase is not completed by automation.
	e2, _ := newTestEngine(t, "partial-ballot", 1, "balanced")
	r2, _ := NewRunnerWithAgents(e2, mockAgents(), nil)
	for _, step := range []func() error{
		func() error { _, err := e2.Advance("partial-ballot"); return err }, // ROUND_01
		func() error {
			_, err := e2.SubmitRound("partial-ballot", manualSubmission("partial-ballot", 1, debate.SideFor, "FOR r1"))
			return err
		},
		func() error {
			_, err := e2.SubmitRound("partial-ballot", manualSubmission("partial-ballot", 1, debate.SideAgainst, "AGAINST r1"))
			return err
		},
		func() error { _, err := e2.Advance("partial-ballot"); return err }, // DEBATE_CLOSED
		func() error { _, err := e2.Advance("partial-ballot"); return err }, // EVIDENCE_REVIEW
		func() error { _, err := e2.FinalizeEvidence("partial-ballot"); return err },
	} {
		if err := step(); err != nil {
			t.Fatalf("setup partial ballot: %v", err)
		}
	}
	if _, err := e2.SubmitBallot("partial-ballot", manualBallot("partial-ballot", debate.SideFor, debate.VoteFor)); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.RunBallots(ctx, "partial-ballot"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunBallots on partially manual ballot phase: got %v, want ErrInvalidPhase", err)
	}
	if _, err := r2.RunDebate(ctx, "partial-ballot"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunDebate on partially manual ballot phase: got %v, want ErrInvalidPhase", err)
	}
	s, _ = e2.Load("partial-ballot")
	if len(s.State.Ballots) != 1 || s.State.Phase != debate.PhaseBallot {
		t.Fatalf("partial ballot phase modified: ballots=%d phase=%s", len(s.State.Ballots), s.State.Phase)
	}
	// Completing the manual ballot ends voting normally.
	if _, err := e2.SubmitBallot("partial-ballot", manualBallot("partial-ballot", debate.SideAgainst, debate.VoteFor)); err != nil {
		t.Fatal(err)
	}
	if _, err := e2.Advance("partial-ballot"); err != nil { // RATIFICATION
		t.Fatal(err)
	}
	rat, _ := json.Marshal(debate.Ratification{ProtocolVersion: debate.ProtocolVersion, SessionID: "partial-ballot", Side: debate.SideFor, Accept: true})
	if _, err := e2.SubmitRatification("partial-ballot", rat); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.RunRatification(ctx, "partial-ballot"); !errors.Is(err, debate.ErrInvalidPhase) {
		t.Fatalf("RunRatification on partially manual ratification: got %v, want ErrInvalidPhase", err)
	}
	s, _ = e2.Load("partial-ballot")
	if len(s.State.Ratifications) != 1 || s.State.Phase != debate.PhaseRatification {
		t.Fatalf("partial ratification modified: %d %s", len(s.State.Ratifications), s.State.Phase)
	}
}

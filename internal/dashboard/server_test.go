package dashboard_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"forum/internal/agents"
	"forum/internal/dashboard"
	"forum/internal/debate"
)

type testClient struct {
	t   *testing.T
	url string
	cli *http.Client
}

func newTestServer(t *testing.T, withRunner bool) (*testClient, *debate.Engine) {
	t.Helper()
	engine := debate.NewEngine(t.TempDir())
	var runner *agents.Runner
	if withRunner {
		var err error
		runner, err = agents.NewRunner(engine, agents.AgentsConfig{
			FOR:     agents.ProviderConfig{Provider: "mock"},
			AGAINST: agents.ProviderConfig{Provider: "mock"},
		}, nil)
		if err != nil {
			t.Fatalf("NewRunner: %v", err)
		}
	}
	srv := httptest.NewServer(dashboard.NewServer(engine, runner).Handler())
	t.Cleanup(srv.Close)
	return &testClient{t: t, url: srv.URL, cli: srv.Client()}, engine
}

func (c *testClient) do(method, path, body string, headers ...string) (int, http.Header, []byte) {
	c.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, c.url+path, rd)
	if err != nil {
		c.t.Fatalf("NewRequest: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := c.cli.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, data
}

func (c *testClient) mustStatus(method, path, body string, want int) []byte {
	c.t.Helper()
	status, _, data := c.do(method, path, body)
	if status != want {
		c.t.Fatalf("%s %s = HTTP %d, want %d; body: %s", method, path, status, want, data)
	}
	return data
}

func (c *testClient) view(path string, want int) debate.SessionView {
	c.t.Helper()
	data := c.mustStatus(http.MethodGet, path, "", want)
	var v debate.SessionView
	if err := json.Unmarshal(data, &v); err != nil {
		c.t.Fatalf("decode view: %v; body: %s", err, data)
	}
	return v
}

func createBody(id string, maxRounds int) string {
	b, _ := json.Marshal(map[string]any{
		"session_id": id,
		"motion":     "Structured debate improves consequential decisions.",
		"scope":      "Policy decisions.",
		"max_rounds": maxRounds,
		"rubric":     "balanced",
	})
	return string(b)
}

func submissionBody(sessionID string, round int, side string) string {
	b, _ := json.Marshal(debate.Submission{
		ProtocolVersion: debate.ProtocolVersion, SessionID: sessionID, Round: round, Side: side,
		Argument:    side + " argument",
		Evidence:    []debate.EvidenceInput{{Claim: side + " claim", Source: "https://example.org/" + strings.ToLower(side), EvidenceType: "empirical"}},
		Concessions: []string{}, Questions: []string{}, Uncertainties: []string{}, Improvements: []string{},
	})
	return string(b)
}

func ballotBody(sessionID, evaluator, vote string, forEvidence float64) string {
	b, _ := json.Marshal(debate.Ballot{
		ProtocolVersion: debate.ProtocolVersion, SessionID: sessionID, Evaluator: evaluator,
		Scores: map[string]debate.CriteriaScores{
			debate.SideFor:     {Evidence: forEvidence, Logic: 7, Rebuttal: 7, IntellectualHonesty: 7},
			debate.SideAgainst: {Evidence: 6, Logic: 6, Rebuttal: 6, IntellectualHonesty: 6},
		},
		Vote: vote, Rationale: evaluator + " rationale",
	})
	return string(b)
}

func TestStaticAssetsAndConfig(t *testing.T) {
	c, _ := newTestServer(t, false)

	status, hdr, body := c.do(http.MethodGet, "/", "")
	if status != http.StatusOK {
		t.Fatalf("GET / = %d", status)
	}
	if !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") {
		t.Fatalf("index content-type = %q", hdr.Get("Content-Type"))
	}
	for _, want := range []string{"FORUM", "/dashboard.js", "/styles.css", "session-list", "create-form"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	status, hdr, js := c.do(http.MethodGet, "/dashboard.js", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "javascript") || len(js) < 500 {
		t.Fatalf("dashboard.js status=%d type=%q len=%d", status, hdr.Get("Content-Type"), len(js))
	}
	for _, want := range []string{"pause-auto", "resume-auto", "Auto-run to completion", "Export transcript", "Export JSON"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("dashboard.js missing %q", want)
		}
	}
	status, hdr, css := c.do(http.MethodGet, "/styles.css", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "text/css") || len(css) < 500 {
		t.Fatalf("styles.css status=%d type=%q len=%d", status, hdr.Get("Content-Type"), len(css))
	}
	if status, _, _ := c.do(http.MethodGet, "/nope", ""); status != http.StatusNotFound {
		t.Fatalf("unknown static path = %d, want 404", status)
	}
	cfg := c.mustStatus(http.MethodGet, "/api/config", "", http.StatusOK)
	if !strings.Contains(string(cfg), `"auto_run": false`) {
		t.Fatalf("/api/config = %s", cfg)
	}
	c2, _ := newTestServer(t, true)
	cfg2 := c2.mustStatus(http.MethodGet, "/api/config", "", http.StatusOK)
	if !strings.Contains(string(cfg2), `"auto_run": true`) {
		t.Fatalf("/api/config with runner = %s", cfg2)
	}
}

func TestCreateListGetAndErrors(t *testing.T) {
	c, _ := newTestServer(t, false)

	// Empty list is an empty JSON array, not null.
	list := c.mustStatus(http.MethodGet, "/api/sessions", "", http.StatusOK)
	var summaries []debate.SessionSummary
	if err := json.Unmarshal(list, &summaries); err != nil || summaries == nil || len(summaries) != 0 {
		t.Fatalf("empty list = %s, %v", list, err)
	}

	status, _, data := c.do(http.MethodPost, "/api/sessions", createBody("api-one", 2))
	if status != http.StatusCreated {
		t.Fatalf("create = %d: %s", status, data)
	}
	var v debate.SessionView
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.Config.SessionID != "api-one" || v.State.Phase != debate.PhaseCreated || v.Config.MaxRounds != 2 || v.Config.ConfigHash == "" {
		t.Fatalf("created view = %+v", v)
	}

	// Duplicate session id -> 409.
	c.mustStatus(http.MethodPost, "/api/sessions", createBody("api-one", 2), http.StatusConflict)
	// Bad requests -> 400.
	c.mustStatus(http.MethodPost, "/api/sessions", "{bad json", http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions", `{"motion":""}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions", `{"motion":"m","max_rounds":11}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions", `{"motion":"m","max_rounds":2,"rubric":"vibes"}`, http.StatusBadRequest)
	// Auto-generated id when omitted.
	status, _, data = c.do(http.MethodPost, "/api/sessions", `{"motion":"Auto id motion","max_rounds":1}`)
	if status != http.StatusCreated {
		t.Fatalf("create auto id = %d: %s", status, data)
	}
	var auto debate.SessionView
	_ = json.Unmarshal(data, &auto)
	if auto.Config.SessionID == "" || !strings.HasPrefix(auto.Config.SessionID, "debate-") {
		t.Fatalf("auto session id = %q", auto.Config.SessionID)
	}

	list = c.mustStatus(http.MethodGet, "/api/sessions", "", http.StatusOK)
	if err := json.Unmarshal(list, &summaries); err != nil || len(summaries) != 2 {
		t.Fatalf("list after creates = %s (%v)", list, err)
	}

	c.view("/api/sessions/api-one", http.StatusOK)
	c.mustStatus(http.MethodGet, "/api/sessions/missing", "", http.StatusNotFound)
	c.mustStatus(http.MethodGet, "/api/sessions/..%2Fescape", "", http.StatusNotFound)
	c.mustStatus(http.MethodGet, "/api/sessions/api-one?side=FOR", "", http.StatusOK)
	c.mustStatus(http.MethodGet, "/api/sessions/api-one?side=NEUTRAL", "", http.StatusBadRequest)
}

func TestManualLifecycleOverHTTP(t *testing.T) {
	c, _ := newTestServer(t, false)
	const id = "http-flow"
	status, _, data := c.do(http.MethodPost, "/api/sessions", createBody(id, 1))
	if status != http.StatusCreated {
		t.Fatalf("create = %d: %s", status, data)
	}

	// Round packet before starting is a conflict.
	c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=FOR", "", http.StatusConflict)
	c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=NOPE", "", http.StatusBadRequest)

	// Start round 1. Advance is POST-only; a GET does not match any route.
	c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/advance", "", http.StatusNotFound)
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/advance", "")
	if status != http.StatusOK {
		t.Fatalf("advance = %d: %s", status, data)
	}
	var sv debate.SessionView
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.RoundPhaseName(1) {
		t.Fatalf("phase after advance = %s", sv.State.Phase)
	}

	// Packet endpoint returns the round packet for a side.
	pdata := c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=FOR", "", http.StatusOK)
	var pkt debate.RoundPacket
	if err := json.Unmarshal(pdata, &pkt); err != nil || pkt.Kind != "round" || pkt.Round != 1 || pkt.Side != debate.SideFor {
		t.Fatalf("packet = %s (%v)", pdata, err)
	}

	// Advance before both submit -> 409.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/advance", "", http.StatusConflict)
	// Invalid submissions -> 400; unknown session -> 404.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", "{bad", http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", "", http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", `{"protocol_version":"1.0","session_id":"http-flow","round":1,"side":"FOR","argument":""}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/missing/submit", submissionBody("missing", 1, "FOR"), http.StatusNotFound)

	// FOR submits; AGAINST view must not see it, FOR view does.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", submissionBody(id, 1, debate.SideFor), http.StatusOK)
	viewAgainst := c.view("/api/sessions/"+id+"?side=AGAINST", http.StatusOK)
	if _, leaked := viewAgainst.State.Transcript[0].Submissions[debate.SideFor]; leaked {
		t.Fatal("side=AGAINST view leaked FOR's current-round submission")
	}
	viewFor := c.view("/api/sessions/"+id+"?side=FOR", http.StatusOK)
	if _, ok := viewFor.State.Transcript[0].Submissions[debate.SideFor]; !ok {
		t.Fatal("side=FOR view missing its own submission")
	}
	// Duplicate FOR submission -> 409.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", submissionBody(id, 1, debate.SideFor), http.StatusConflict)
	// Submit AGAINST and advance to close the debate (max_rounds=1).
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/submit", submissionBody(id, 1, debate.SideAgainst), http.StatusOK)
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/advance", "")
	if status != http.StatusOK {
		t.Fatalf("close debate = %d: %s", status, data)
	}
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseDebateClosed {
		t.Fatalf("phase = %s, want DEBATE_CLOSED", sv.State.Phase)
	}
	if sv.State.EvidenceLedger.Entries[0].Review != nil {
		t.Fatal("evidence reviewed before review phase")
	}

	// Open evidence review.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/advance", "", http.StatusOK)
	// No packet exists in EVIDENCE_REVIEW.
	c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=FOR", "", http.StatusConflict)
	// Ballots/finalize-order gates: finalize is blocked until every entry is reviewed.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/finalize-evidence", "", http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ballot", ballotBody(id, "FOR", "FOR", 8), http.StatusConflict)
	// Advance cannot skip finalization.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/advance", "", http.StatusConflict)
	// Invalid reviews.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{bad`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"FOR-R01-E01","outcome":"supports","source":"s","note":"n","reviewer":"FOR"}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"FOR-R01-E01","outcome":"certain","source":"s","note":"n","reviewer":"auditor"}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"NOPE","outcome":"supports","source":"s","note":"n","reviewer":"auditor"}`, http.StatusNotFound)
	// Review each entry.
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"FOR-R01-E01","outcome":"supports","source":"https://example.org/for","note":"verified","reviewer":"auditor"}`)
	if status != http.StatusOK {
		t.Fatalf("review 1 = %d: %s", status, data)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"FOR-R01-E01","outcome":"supports","source":"s","note":"again","reviewer":"auditor"}`, http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/finalize-evidence", "", http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"AGAINST-R01-E01","outcome":"unreviewed","source":"https://example.org/against","note":"could not verify","reviewer":"auditor"}`, http.StatusOK)
	// Finalize -> BALLOT.
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/finalize-evidence", "")
	if status != http.StatusOK {
		t.Fatalf("finalize = %d: %s", status, data)
	}
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseBallot || !sv.State.EvidenceLedger.Finalized {
		t.Fatalf("after finalize phase=%s finalized=%v", sv.State.Phase, sv.State.EvidenceLedger.Finalized)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/finalize-evidence", "", http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/review", `{"claim_id":"FOR-R01-E01","outcome":"supports","source":"s","note":"late","reviewer":"auditor"}`, http.StatusConflict)

	// Ballot packet has no ballots; invalid ballots are 400.
	bp := c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=AGAINST", "", http.StatusOK)
	var bpacket debate.BallotPacket
	if err := json.Unmarshal(bp, &bpacket); err != nil || bpacket.Kind != "ballot" || !bpacket.EvidenceLedger.Finalized {
		t.Fatalf("ballot packet = %s (%v)", bp, err)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ballot", "{bad", http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ballot", `{"evaluator":"FOR","scores":{"FOR":{"evidence":11,"logic":5,"rebuttal":5,"intellectual_honesty":5},"AGAINST":{"evidence":5,"logic":5,"rebuttal":5,"intellectual_honesty":5}},"vote":"FOR","rationale":"x"}`, http.StatusBadRequest)
	// Ratification before voting completes -> 409.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"FOR","accept":true,"explanation":""}`, http.StatusConflict)

	// FOR ballots (score favors FOR); AGAINST can't see it yet.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ballot", ballotBody(id, "FOR", "AGAINST", 9), http.StatusOK)
	vAgainst := c.view("/api/sessions/"+id+"?side=AGAINST", http.StatusOK)
	if len(vAgainst.State.Ballots) != 0 {
		t.Fatalf("AGAINST view leaked partial ballots: %+v", vAgainst.State.Ballots)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ballot", ballotBody(id, "FOR", "AGAINST", 9), http.StatusConflict)
	// AGAINST ballots; votes split 1-1, FOR has higher average -> FOR wins via tiebreak.
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/ballot", ballotBody(id, "AGAINST", "FOR", 5))
	if status != http.StatusOK {
		t.Fatalf("AGAINST ballot = %d: %s", status, data)
	}
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhasePreliminaryVerdict || sv.State.Verdict == nil {
		t.Fatalf("after ballots phase=%s verdict=%v", sv.State.Phase, sv.State.Verdict)
	}
	if sv.State.Verdict.Winner != debate.SideFor || sv.State.Verdict.Basis != debate.BasisAverageScoreBreak || sv.State.Verdict.VoteStatus != debate.VoteStatusSplit {
		t.Fatalf("verdict = %+v", sv.State.Verdict)
	}
	// Both ballots revealed once both exist.
	if len(c.view("/api/sessions/"+id+"?side=AGAINST", http.StatusOK).State.Ballots) != 2 {
		t.Fatal("ballots not revealed after both submitted")
	}

	// Ratification cannot happen until phase advances.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"FOR","accept":true,"explanation":""}`, http.StatusConflict)
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/advance", "")
	if status != http.StatusOK {
		t.Fatalf("open ratification = %d: %s", status, data)
	}
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseRatification {
		t.Fatalf("phase = %s, want RATIFICATION", sv.State.Phase)
	}
	rp := c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/packet?side=FOR", "", http.StatusOK)
	var rpacket debate.RatificationPacket
	if err := json.Unmarshal(rp, &rpacket); err != nil || rpacket.Kind != "ratification" || len(rpacket.Ballots) != 2 {
		t.Fatalf("ratification packet = %s (%v)", rp, err)
	}
	// Rejection without explanation -> 400.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"AGAINST","accept":false,"explanation":"  "}`, http.StatusBadRequest)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"FOR","accept":true,"explanation":"accepted"}`, http.StatusOK)
	if len(c.view("/api/sessions/"+id+"?side=AGAINST", http.StatusOK).State.Ratifications) != 0 {
		t.Fatal("AGAINST view leaked FOR's partial ratification")
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"FOR","accept":true,"explanation":"again"}`, http.StatusConflict)
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"AGAINST","accept":false,"explanation":"I still dissent on logic."}`)
	if status != http.StatusOK {
		t.Fatalf("AGAINST ratify = %d: %s", status, data)
	}
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseComplete || sv.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("final phase=%s outcome=%q", sv.State.Phase, sv.State.FinalOutcome)
	}
	// Terminal state rejects further mutations with 409.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/advance", "", http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/ratify", `{"side":"FOR","accept":true,"explanation":"x"}`, http.StatusConflict)

	// Exports.
	status, hdr, md := c.do(http.MethodGet, "/api/sessions/"+id+"/export?format=md", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "text/markdown") {
		t.Fatalf("export md status=%d type=%q", status, hdr.Get("Content-Type"))
	}
	if !strings.Contains(hdr.Get("Content-Disposition"), id+".md") {
		t.Fatalf("export md content-disposition = %q", hdr.Get("Content-Disposition"))
	}
	if !strings.Contains(string(md), "Structured debate improves consequential decisions.") || !strings.Contains(string(md), "ONE_SIDED_RATIFICATION") {
		t.Fatalf("markdown export missing content")
	}
	// Default format is markdown.
	_, hdr2, _ := c.do(http.MethodGet, "/api/sessions/"+id+"/export", "")
	if !strings.Contains(hdr2.Get("Content-Type"), "text/markdown") {
		t.Fatalf("default export content-type = %q", hdr2.Get("Content-Type"))
	}
	status, hdr, js := c.do(http.MethodGet, "/api/sessions/"+id+"/export?format=json", "")
	if status != http.StatusOK || !strings.Contains(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("export json status=%d type=%q", status, hdr.Get("Content-Type"))
	}
	var doc debate.ExportDocument
	if err := json.Unmarshal(js, &doc); err != nil || doc.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("export json invalid: %v", err)
	}
	c.mustStatus(http.MethodGet, "/api/sessions/"+id+"/export?format=pdf", "", http.StatusBadRequest)
	c.mustStatus(http.MethodGet, "/api/sessions/missing/export?format=md", "", http.StatusNotFound)
}

func TestAutoRunEndpoints(t *testing.T) {
	c, _ := newTestServer(t, true)
	const id = "auto"
	status, _, data := c.do(http.MethodPost, "/api/sessions", createBody(id, 2))
	if status != http.StatusCreated {
		t.Fatalf("create = %d: %s", status, data)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/run?step=bogus", "", http.StatusBadRequest)
	// step=round in CREATED is a conflict (needs ROUND_01).
	c.mustStatus(http.MethodPost, "/api/sessions/"+id+"/run?step=round", "", http.StatusConflict)
	status, _, data = c.do(http.MethodPost, "/api/sessions/"+id+"/run?step=complete", "")
	if status != http.StatusOK {
		t.Fatalf("auto run = %d: %s", status, data)
	}
	var sv debate.SessionView
	if err := json.Unmarshal(data, &sv); err != nil {
		t.Fatal(err)
	}
	if sv.State.Phase != debate.PhaseComplete || sv.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("auto run phase=%s outcome=%q", sv.State.Phase, sv.State.FinalOutcome)
	}
	if len(sv.State.Transcript) != 2 || sv.State.Verdict == nil {
		t.Fatalf("auto run transcript=%d verdict=%v", len(sv.State.Transcript), sv.State.Verdict)
	}

	// Step-by-step automation on a second session.
	const id2 = "auto-steps"
	c.mustStatus(http.MethodPost, "/api/sessions", createBody(id2, 1), http.StatusCreated)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/advance", "", http.StatusOK) // ROUND_01
	data = c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/run?step=round", "", http.StatusOK)
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseDebateClosed {
		t.Fatalf("after step=round phase=%s, want DEBATE_CLOSED", sv.State.Phase)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/advance", "", http.StatusOK) // EVIDENCE_REVIEW
	data = c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/run?step=evidence", "", http.StatusOK)
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseBallot || !sv.State.EvidenceLedger.Finalized {
		t.Fatalf("after step=evidence phase=%s finalized=%v", sv.State.Phase, sv.State.EvidenceLedger.Finalized)
	}
	for _, ev := range sv.State.EvidenceLedger.Entries {
		if ev.Review == nil || ev.Review.Outcome != "unreviewed" {
			t.Fatalf("auto evidence review not honestly unreviewed: %+v", ev.Review)
		}
	}
	data = c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/run?step=ballots", "", http.StatusOK)
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhasePreliminaryVerdict {
		t.Fatalf("after step=ballots phase=%s", sv.State.Phase)
	}
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/advance", "", http.StatusOK) // RATIFICATION
	data = c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/run?step=ratification", "", http.StatusOK)
	_ = json.Unmarshal(data, &sv)
	if sv.State.Phase != debate.PhaseComplete || sv.State.FinalOutcome != debate.RatificationOneSided {
		t.Fatalf("after step=ratification phase=%s outcome=%s", sv.State.Phase, sv.State.FinalOutcome)
	}
	// A complete session is idempotent under run: no error, no state change.
	before := c.view("/api/sessions/"+id2, http.StatusOK)
	data = c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/run?step=complete", "", http.StatusOK)
	var after debate.SessionView
	_ = json.Unmarshal(data, &after)
	if after.State.Phase != debate.PhaseComplete || len(after.State.Audit) != len(before.State.Audit) || after.State.UpdatedAt != before.State.UpdatedAt {
		t.Fatalf("run on complete session mutated state: phase=%s audit=%d->%d", after.State.Phase, len(before.State.Audit), len(after.State.Audit))
	}
	// Terminal state still rejects state-changing endpoints with 409.
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/advance", "", http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/submit", submissionBody(id2, 1, "FOR"), http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/ballot", ballotBody(id2, "FOR", "FOR", 8), http.StatusConflict)
	c.mustStatus(http.MethodPost, "/api/sessions/"+id2+"/ratify", `{"side":"FOR","accept":true,"explanation":"x"}`, http.StatusConflict)

	// Manual-only server (no runner) returns 503 for run.
	c3, _ := newTestServer(t, false)
	c3.mustStatus(http.MethodPost, "/api/sessions", createBody("manual-only", 1), http.StatusCreated)
	c3.mustStatus(http.MethodPost, "/api/sessions/manual-only/run?step=complete", "", http.StatusServiceUnavailable)
}

func TestRequestBodyLimitsAndContentType(t *testing.T) {
	c, _ := newTestServer(t, false)
	// Oversized payload is truncated by the 4 MiB limit and rejected as invalid JSON.
	huge := `{"motion":"` + strings.Repeat("a", 4<<20) + `"}`
	c.mustStatus(http.MethodPost, "/api/sessions", huge, http.StatusBadRequest)

	// Every JSON error response is a JSON object with an "error" string.
	status, hdr, data := c.do(http.MethodGet, "/api/sessions/missing", "")
	if status != http.StatusNotFound || !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") {
		t.Fatalf("error response status=%d type=%q", status, hdr.Get("Content-Type"))
	}
	var e map[string]string
	if err := json.Unmarshal(bytes.TrimSpace(data), &e); err != nil || e["error"] == "" {
		t.Fatalf("error body = %s", data)
	}
}

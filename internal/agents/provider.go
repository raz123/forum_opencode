package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"forum/internal/debate"
)

// ProviderConfig configures one agent. Credentials are never stored here:
// APIKeyEnv names the environment variable holding the provider key.
type ProviderConfig struct {
	Provider       string   `json:"provider"` // mock | openai | anthropic | command
	Model          string   `json:"model,omitempty"`
	Endpoint       string   `json:"endpoint,omitempty"`
	APIKeyEnv      string   `json:"api_key_env,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	MaxTokens      int      `json:"max_tokens,omitempty"`
	Temperature    *float64 `json:"temperature,omitempty"`
	Command        []string `json:"command,omitempty"`
}

// AgentsConfig maps the two debating sides to provider configurations. The
// optional REVIEWER section configures the neutral evidence reviewer used by
// the automated runner; when it is absent the runner falls back to
// UnreviewedReviewer.
type AgentsConfig struct {
	FOR      ProviderConfig  `json:"FOR"`
	AGAINST  ProviderConfig  `json:"AGAINST"`
	Reviewer *ProviderConfig `json:"REVIEWER,omitempty"`
}

// LoadAgentsConfig reads an agents.json file.
func LoadAgentsConfig(path string) (AgentsConfig, error) {
	var cfg AgentsConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse agents config %s: %w", path, err)
	}
	return cfg, nil
}

// BuildAgents constructs both side agents from configuration.
func BuildAgents(cfg AgentsConfig) (map[string]Agent, error) {
	out := map[string]Agent{}
	for _, side := range debate.ValidSides {
		pc := cfg.FOR
		if side == debate.SideAgainst {
			pc = cfg.AGAINST
		}
		a, err := BuildAgent(side, pc)
		if err != nil {
			return nil, fmt.Errorf("%s agent: %w", side, err)
		}
		out[side] = a
	}
	return out, nil
}

// BuildAgent constructs a single provider-independent agent. Supported
// providers: "mock", "openai" (OpenAI-compatible chat completions),
// "anthropic" (Messages API) and "command" (external process speaking JSON on
// stdin/stdout).
func BuildAgent(side string, cfg ProviderConfig) (Agent, error) {
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		return nil, errors.New("provider is required")
	}
	if cfg.TimeoutSeconds < 0 {
		return nil, errors.New("timeout_seconds must be >= 0")
	}
	if cfg.MaxTokens < 0 {
		return nil, errors.New("max_tokens must be >= 0")
	}
	if cfg.TimeoutSeconds == 0 {
		cfg.TimeoutSeconds = 90
	}
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 2000
	}
	switch provider {
	case "mock":
		return &MockAgent{Side: side}, nil
	case "openai", "openai-compatible":
		if cfg.Model == "" {
			return nil, errors.New("model is required for openai provider")
		}
		if cfg.Endpoint == "" {
			cfg.Endpoint = "https://api.openai.com/v1"
		}
		if cfg.APIKeyEnv == "" {
			cfg.APIKeyEnv = "OPENAI_API_KEY"
		}
		return newHTTPAgent(side, "openai", cfg)
	case "anthropic":
		if cfg.Model == "" {
			return nil, errors.New("model is required for anthropic provider")
		}
		if cfg.Endpoint == "" {
			cfg.Endpoint = "https://api.anthropic.com/v1/messages"
		}
		if cfg.APIKeyEnv == "" {
			cfg.APIKeyEnv = "ANTHROPIC_API_KEY"
		}
		return newHTTPAgent(side, "anthropic", cfg)
	case "command":
		if len(cfg.Command) == 0 {
			return nil, errors.New("command is required for command provider")
		}
		return &commandAgent{side: side, argv: cfg.Command, timeout: time.Duration(cfg.TimeoutSeconds) * time.Second}, nil
	default:
		return nil, fmt.Errorf("unknown provider %q (supported: mock, openai, anthropic, command)", cfg.Provider)
	}
}

// ---------------------------------------------------------------------------
// HTTP providers

type httpAgent struct {
	side     string
	kind     string
	cfg      ProviderConfig
	apiKey   string
	endpoint string
	client   *http.Client
}

func newHTTPAgent(side, kind string, cfg ProviderConfig) (*httpAgent, error) {
	key := os.Getenv(cfg.APIKeyEnv)
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("environment variable %s is not set (credentials are read from the environment, never hardcoded)", cfg.APIKeyEnv)
	}
	endpoint := strings.TrimRight(cfg.Endpoint, "/")
	if kind == "openai" && !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint += "/chat/completions"
	}
	return &httpAgent{
		side:     side,
		kind:     kind,
		cfg:      cfg,
		apiKey:   key,
		endpoint: endpoint,
		client:   &http.Client{},
	}, nil
}

func (a *httpAgent) Name() string {
	return a.kind + ":" + a.cfg.Model
}

func (a *httpAgent) Submit(ctx context.Context, packet debate.RoundPacket) (debate.Submission, error) {
	var out debate.Submission
	prompt, err := marshalPacket(packet)
	if err != nil {
		return out, err
	}
	text, err := a.complete(ctx, systemPrompt(a.side, "debater"), prompt)
	if err != nil {
		return out, err
	}
	if err := unmarshalModelJSON(text, &out); err != nil {
		return out, fmt.Errorf("%s Submit: %w", a.Name(), err)
	}
	return out, nil
}

func (a *httpAgent) Evaluate(ctx context.Context, packet debate.BallotPacket) (debate.Ballot, error) {
	var out debate.Ballot
	prompt, err := marshalPacket(packet)
	if err != nil {
		return out, err
	}
	text, err := a.complete(ctx, systemPrompt(a.side, "evaluator"), prompt)
	if err != nil {
		return out, err
	}
	if err := unmarshalModelJSON(text, &out); err != nil {
		return out, fmt.Errorf("%s Evaluate: %w", a.Name(), err)
	}
	return out, nil
}

func (a *httpAgent) Ratify(ctx context.Context, packet debate.RatificationPacket) (debate.Ratification, error) {
	var out debate.Ratification
	prompt, err := marshalPacket(packet)
	if err != nil {
		return out, err
	}
	text, err := a.complete(ctx, systemPrompt(a.side, "ratifier"), prompt)
	if err != nil {
		return out, err
	}
	if err := unmarshalModelJSON(text, &out); err != nil {
		return out, fmt.Errorf("%s Ratify: %w", a.Name(), err)
	}
	return out, nil
}

func systemPrompt(side, role string) string {
	return fmt.Sprintf("You are the %s agent in a Forum multi-agent debate. Your role is %s. "+
		"The user message is a JSON protocol packet. Follow its response_instructions exactly and reply with ONLY a single JSON object, no markdown fences or commentary.", side, role)
}

func marshalPacket(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return "Debate packet (protocol 1.0):\n" + string(b), nil
}

func (a *httpAgent) complete(ctx context.Context, system, user string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, time.Duration(a.cfg.TimeoutSeconds)*time.Second)
	defer cancel()

	var body any
	headers := map[string]string{"Content-Type": "application/json"}
	switch a.kind {
	case "openai":
		req := map[string]any{
			"model":      a.cfg.Model,
			"max_tokens": a.cfg.MaxTokens,
			"messages":   []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}},
		}
		if a.cfg.Temperature != nil {
			req["temperature"] = *a.cfg.Temperature
		}
		body = req
		headers["Authorization"] = "Bearer " + a.apiKey
	case "anthropic":
		req := map[string]any{
			"model":      a.cfg.Model,
			"max_tokens": a.cfg.MaxTokens,
			"system":     system,
			"messages":   []map[string]string{{"role": "user", "content": user}},
		}
		if a.cfg.Temperature != nil {
			req["temperature"] = *a.cfg.Temperature
		}
		body = req
		headers["x-api-key"] = a.apiKey
		headers["anthropic-version"] = "2023-06-01"
	default:
		return "", fmt.Errorf("unsupported provider kind %q", a.kind)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	httpReq, err := http.NewRequestWithContext(cctx, http.MethodPost, a.endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("%s request failed: %w", a.kind, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s returned HTTP %d: %s", a.kind, resp.StatusCode, truncate(string(respBody), 500))
	}
	switch a.kind {
	case "openai":
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil {
			return "", fmt.Errorf("parse openai response: %w", err)
		}
		if len(out.Choices) == 0 {
			return "", errors.New("openai response contained no choices")
		}
		return out.Choices[0].Message.Content, nil
	case "anthropic":
		var out struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.Unmarshal(respBody, &out); err != nil {
			return "", fmt.Errorf("parse anthropic response: %w", err)
		}
		var sb strings.Builder
		for _, c := range out.Content {
			if c.Type == "text" {
				sb.WriteString(c.Text)
			}
		}
		if sb.Len() == 0 {
			return "", errors.New("anthropic response contained no text content")
		}
		return sb.String(), nil
	}
	return "", errors.New("unreachable provider kind")
}

// unmarshalModelJSON extracts the first JSON object from model text (tolerating
// markdown code fences) and unmarshals it into dst.
func unmarshalModelJSON(text string, dst any) error {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return fmt.Errorf("model response did not contain a JSON object: %s", truncate(text, 200))
	}
	raw := []byte(text[start : end+1])
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("model response JSON invalid: %w (payload: %s)", err, truncate(string(raw), 300))
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// ---------------------------------------------------------------------------
// Command provider (external coding agents, local scripts)

type commandAgent struct {
	side    string
	argv    []string
	timeout time.Duration
}

func (a *commandAgent) Name() string { return "command:" + a.argv[0] }

func (a *commandAgent) run(ctx context.Context, packet any, dst any) error {
	cctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	prompt, err := marshalPacket(packet)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(cctx, a.argv[0], a.argv[1:]...)
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("command agent failed: %w (stderr: %s)", err, truncate(stderr.String(), 300))
	}
	if err := unmarshalModelJSON(stdout.String(), dst); err != nil {
		return fmt.Errorf("command agent output: %w", err)
	}
	return nil
}

func (a *commandAgent) Submit(ctx context.Context, packet debate.RoundPacket) (debate.Submission, error) {
	var out debate.Submission
	err := a.run(ctx, packet, &out)
	return out, err
}

func (a *commandAgent) Evaluate(ctx context.Context, packet debate.BallotPacket) (debate.Ballot, error) {
	var out debate.Ballot
	err := a.run(ctx, packet, &out)
	return out, err
}

func (a *commandAgent) Ratify(ctx context.Context, packet debate.RatificationPacket) (debate.Ratification, error) {
	var out debate.Ratification
	err := a.run(ctx, packet, &out)
	return out, err
}

// ---------------------------------------------------------------------------
// Deterministic offline mock agent

// MockAgent is a deterministic offline agent used for tests and for the
// bundled demo session. It makes no external calls and invents no real
// citations: its evidence sources use the clearly non-external mock:// scheme.
type MockAgent struct {
	Side string
}

func (m *MockAgent) Name() string { return "mock:" + m.Side }

func (m *MockAgent) Submit(ctx context.Context, p debate.RoundPacket) (debate.Submission, error) {
	if err := ctx.Err(); err != nil {
		return debate.Submission{}, err
	}
	side := p.Side
	if side == "" {
		side = m.Side
	}
	stake := "The proposition should be upheld"
	if side == debate.SideAgainst {
		stake = "The proposition should be rejected"
	}
	arg := fmt.Sprintf("Round %d (%s): %s. In this offline mock debate, the %s side argues from its assigned position on %q by weighing the scope (%s) and applying the %s rubric. Stated position: %s",
		p.Round, side, stake, side, p.Motion, p.Scope, p.Rubric, p.Position)
	rebuttal := ""
	if p.PreviousOpponentSubmission != nil {
		opp := p.PreviousOpponentSubmission
		rebuttal = fmt.Sprintf("Responding to the opposing round %d argument (%q): the %s side maintains its assigned position and identifies where the opposing case still depends on its own unproven premises.",
			p.Round-1, truncate(opp.Argument, 160), side)
	}
	ev := []debate.EvidenceInput{}
	if p.Round == 1 {
		ev = append(ev, debate.EvidenceInput{
			ID:           fmt.Sprintf("%s-R%02d-E01", side, p.Round),
			Claim:        "Offline mock evidence entry for demonstration only; it is not a real citation or empirical finding.",
			Source:       fmt.Sprintf("mock://offline-demo/%s/round-%d/evidence-1", strings.ToLower(side), p.Round),
			EvidenceType: "illustrative",
		})
	}
	return debate.Submission{
		ProtocolVersion: debate.ProtocolVersion,
		SessionID:       p.SessionID,
		Round:           p.Round,
		Side:            side,
		Argument:        arg,
		Rebuttal:        rebuttal,
		Evidence:        ev,
		Concessions:     []string{},
		Questions:       []string{},
		Uncertainties:   []string{"Offline mock agent: no external research was performed."},
		RequestEnd:      false,
		Improvements:    []string{},
	}, nil
}

func (m *MockAgent) Evaluate(ctx context.Context, p debate.BallotPacket) (debate.Ballot, error) {
	if err := ctx.Err(); err != nil {
		return debate.Ballot{}, err
	}
	eval := p.Evaluator
	if eval == "" {
		eval = m.Side
	}
	var scores map[string]debate.CriteriaScores
	var vote string
	var rationale string
	if eval == debate.SideFor {
		scores = map[string]debate.CriteriaScores{
			debate.SideFor:     {Evidence: 8, Logic: 8, Rebuttal: 7, IntellectualHonesty: 8},
			debate.SideAgainst: {Evidence: 6, Logic: 7, Rebuttal: 6, IntellectualHonesty: 7},
		}
		vote = debate.VoteFor
		rationale = "Mock evaluator: the FOR side is judged stronger on evidence and logic in this offline demonstration."
	} else {
		scores = map[string]debate.CriteriaScores{
			debate.SideFor:     {Evidence: 7, Logic: 7, Rebuttal: 6, IntellectualHonesty: 8},
			debate.SideAgainst: {Evidence: 7, Logic: 8, Rebuttal: 7, IntellectualHonesty: 8},
		}
		vote = debate.VoteAgainst
		rationale = "Mock evaluator: the AGAINST side is judged stronger on logic and rebuttal in this offline demonstration."
	}
	return debate.Ballot{
		ProtocolVersion: debate.ProtocolVersion,
		SessionID:       p.SessionID,
		Evaluator:       eval,
		Scores:          scores,
		Vote:            vote,
		Rationale:       rationale,
	}, nil
}

func (m *MockAgent) Ratify(ctx context.Context, p debate.RatificationPacket) (debate.Ratification, error) {
	if err := ctx.Err(); err != nil {
		return debate.Ratification{}, err
	}
	side := p.Side
	if side == "" {
		side = m.Side
	}
	accept := p.PreliminaryVerdict.Winner == side
	expl := ""
	if accept {
		expl = fmt.Sprintf("Mock agent accepts the preliminary verdict (%s) even though consensus was not assumed.", p.PreliminaryVerdict.Winner)
	} else {
		expl = fmt.Sprintf("Mock agent rejects the preliminary verdict (%s via %s): this side's own ballot favored %s, so the disagreement is recorded rather than forced into consensus.",
			p.PreliminaryVerdict.Winner, p.PreliminaryVerdict.Basis, side)
	}
	return debate.Ratification{
		ProtocolVersion: debate.ProtocolVersion,
		SessionID:       p.SessionID,
		Side:            side,
		Accept:          accept,
		Explanation:     expl,
	}, nil
}

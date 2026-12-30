// Package dashboard serves the Forum HTTP API and embedded browser dashboard
// using only net/http and the standard library.
package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"forum/internal/agents"
	"forum/internal/debate"
	"forum/internal/evidence"
	"forum/web"
)

// Server wires the debate engine (and optional automated runner) to HTTP.
type Server struct {
	Engine *debate.Engine
	Runner *agents.Runner
	mux    *http.ServeMux
}

// NewServer constructs the HTTP handler. runner may be nil to expose manual
// mode only; the auto-run endpoint then returns 503.
func NewServer(engine *debate.Engine, runner *agents.Runner) *Server {
	s := &Server{Engine: engine, Runner: runner, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler returns the http.Handler for the dashboard and API.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleStatic)
	s.mux.HandleFunc("GET /api/config", s.handleConfig)
	s.mux.HandleFunc("GET /api/sessions", s.handleListSessions)
	s.mux.HandleFunc("POST /api/sessions", s.handleCreateSession)
	s.mux.HandleFunc("GET /api/sessions/{id}", s.handleGetSession)
	s.mux.HandleFunc("POST /api/sessions/{id}/advance", s.handleAdvance)
	s.mux.HandleFunc("POST /api/sessions/{id}/submit", s.handleSubmitRound)
	s.mux.HandleFunc("POST /api/sessions/{id}/review", s.handleReviewEvidence)
	s.mux.HandleFunc("POST /api/sessions/{id}/finalize-evidence", s.handleFinalizeEvidence)
	s.mux.HandleFunc("POST /api/sessions/{id}/ballot", s.handleSubmitBallot)
	s.mux.HandleFunc("POST /api/sessions/{id}/ratify", s.handleSubmitRatification)
	s.mux.HandleFunc("GET /api/sessions/{id}/packet", s.handlePacket)
	s.mux.HandleFunc("GET /api/sessions/{id}/export", s.handleExport)
	s.mux.HandleFunc("POST /api/sessions/{id}/run", s.handleRun)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	name := ""
	switch r.URL.Path {
	case "/", "/index.html":
		name = "index.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case "/dashboard.js":
		name = "dashboard.js"
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	case "/styles.css":
		name = "styles.css"
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		http.NotFound(w, r)
		return
	}
	data, err := web.Files.ReadFile(name)
	if err != nil {
		http.Error(w, "embedded asset missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"auto_run": s.Runner != nil})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Engine.List()
	if err != nil {
		writeErr(w, err)
		return
	}
	if list == nil {
		list = []debate.SessionSummary{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var cfg debate.Config
	if err := decodeBody(r, &cfg); err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	cfg.SessionID = strings.TrimSpace(cfg.SessionID)
	if cfg.SessionID == "" {
		cfg.SessionID = s.generateSessionID()
	}
	session, err := s.Engine.Create(cfg)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, session.View(""))
}

func (s *Server) generateSessionID() string {
	base := "debate-" + time.Now().UTC().Format("20060102-150405")
	id := base
	for i := 2; s.Engine.Store.Exists(id); i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	session, err := s.Engine.Load(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	side := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("side")))
	if side != "" && !debate.ValidSide(side) {
		writeErr(w, fmt.Errorf("%w: side must be FOR or AGAINST", errBadRequest))
		return
	}
	writeJSON(w, http.StatusOK, session.View(side))
}

func (s *Server) handleAdvance(w http.ResponseWriter, r *http.Request) {
	session, err := s.Engine.Advance(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handleSubmitRound(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	session, err := s.Engine.SubmitRound(r.PathValue("id"), raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handleReviewEvidence(w http.ResponseWriter, r *http.Request) {
	var rev evidence.Review
	if err := decodeBody(r, &rev); err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	session, err := s.Engine.ReviewEvidence(r.PathValue("id"), rev)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handleFinalizeEvidence(w http.ResponseWriter, r *http.Request) {
	session, err := s.Engine.FinalizeEvidence(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handleSubmitBallot(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	session, err := s.Engine.SubmitBallot(r.PathValue("id"), raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handleSubmitRatification(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	session, err := s.Engine.SubmitRatification(r.PathValue("id"), raw)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

func (s *Server) handlePacket(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	side := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("side")))
	if !debate.ValidSide(side) {
		writeErr(w, fmt.Errorf("%w: side query parameter must be FOR or AGAINST", errBadRequest))
		return
	}
	session, err := s.Engine.Load(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if _, ok := debate.ParseRoundPhase(session.State.Phase); ok {
		packet, err := session.BuildRoundPacket(side)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, packet)
		return
	}
	switch session.State.Phase {
	case debate.PhaseBallot:
		packet, err := session.BuildBallotPacket(side)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, packet)
	case debate.PhaseRatification:
		packet, err := session.BuildRatificationPacket(side)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, packet)
	default:
		writeErr(w, fmt.Errorf("%w: no agent packet exists in phase %s", debate.ErrInvalidPhase, session.State.Phase))
	}
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := debate.ValidateSessionID(id); err != nil {
		writeErr(w, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "md"
	}
	var data []byte
	var err error
	var ctype, ext string
	switch format {
	case "md", "markdown":
		data, err = s.Engine.ExportMarkdown(id)
		ctype, ext = "text/markdown; charset=utf-8", "md"
	case "json":
		data, err = s.Engine.ExportJSON(id)
		ctype, ext = "application/json; charset=utf-8", "json"
	default:
		writeErr(w, fmt.Errorf("%w: format must be md or json", errBadRequest))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", id+"."+ext))
	_, _ = w.Write(data)
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if s.Runner == nil {
		writeErr(w, fmt.Errorf("%w: automated execution is not configured; start the server with --agents agents.json", errUnavailable))
		return
	}
	id := r.PathValue("id")
	step := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("step")))
	var session *debate.Session
	var err error
	switch step {
	case "", "complete":
		session, err = s.Runner.RunDebate(r.Context(), id)
	case "round":
		session, err = s.Runner.RunRound(r.Context(), id)
	case "evidence", "evidence-review":
		session, err = s.Runner.RunEvidenceReview(r.Context(), id)
	case "ballots", "ballot":
		session, err = s.Runner.RunBallots(r.Context(), id)
	case "ratification", "ratify":
		session, err = s.Runner.RunRatification(r.Context(), id)
	default:
		writeErr(w, fmt.Errorf("%w: unknown run step %q", errBadRequest, step))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session.View(""))
}

// ---------------------------------------------------------------------------
// helpers

var (
	errBadRequest  = errors.New("bad request")
	errUnavailable = errors.New("service unavailable")
)

func decodeBody(r *http.Request, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return errors.New("request body is empty")
	}
	return json.Unmarshal(body, dst)
}

func readBody(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil, errors.New("request body is empty")
	}
	return body, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, errBadRequest), debate.IsValidationError(err), errors.Is(err, evidence.ErrInvalidReview):
		status = http.StatusBadRequest
	case errors.Is(err, debate.ErrSessionNotFound), errors.Is(err, evidence.ErrEvidenceNotFound):
		status = http.StatusNotFound
	case errors.Is(err, debate.ErrSessionExists),
		errors.Is(err, debate.ErrDuplicateSubmission),
		errors.Is(err, debate.ErrDuplicateBallot),
		errors.Is(err, debate.ErrDuplicateRatification),
		errors.Is(err, debate.ErrRoundIncomplete),
		errors.Is(err, debate.ErrInvalidPhase),
		errors.Is(err, debate.ErrComplete),
		errors.Is(err, evidence.ErrLedgerFinalized),
		errors.Is(err, evidence.ErrLedgerIncomplete),
		errors.Is(err, evidence.ErrDuplicateEvidence),
		errors.Is(err, evidence.ErrAlreadyReviewed):
		status = http.StatusConflict
	case errors.Is(err, errUnavailable):
		status = http.StatusServiceUnavailable
	}
	msg := err.Error()
	if status == http.StatusInternalServerError && msg == "" {
		msg = "internal server error"
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

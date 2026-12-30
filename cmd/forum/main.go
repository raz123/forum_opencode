// Command forum builds the forumctl executable for the Forum debate
// platform. It provides manual CLI control, an HTTP dashboard, automated
// agent execution and export/import tools.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"forum/internal/agents"
	"forum/internal/dashboard"
	"forum/internal/debate"
	"forum/internal/evidence"
)

var sessionsDir = envOr("FORUM_SESSIONS", "sessions")

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	// Support a global --sessions DIR before the subcommand for every command.
	args := os.Args[1:]
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--sessions" && i+1 < len(args) {
			sessionsDir = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(a, "--sessions=") {
			sessionsDir = strings.TrimPrefix(a, "--sessions=")
			continue
		}
		rest = append(rest, a)
	}
	if len(rest) == 0 {
		usage()
		os.Exit(0)
	}
	cmd, cmdArgs := rest[0], rest[1:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(cmdArgs)
	case "create":
		err = cmdCreate(cmdArgs)
	case "list":
		err = cmdList(cmdArgs)
	case "status":
		err = cmdStatus(cmdArgs)
	case "advance":
		err = cmdAdvance(cmdArgs)
	case "submit":
		err = cmdSubmit(cmdArgs)
	case "review":
		err = cmdReview(cmdArgs)
	case "finalize-evidence":
		err = cmdFinalizeEvidence(cmdArgs)
	case "ballot":
		err = cmdBallot(cmdArgs)
	case "ratify":
		err = cmdRatify(cmdArgs)
	case "packet":
		err = cmdPacket(cmdArgs)
	case "run":
		err = cmdRun(cmdArgs)
	case "demo":
		err = cmdDemo(cmdArgs)
	case "export":
		err = cmdExport(cmdArgs)
	case "import-legacy":
		err = cmdImportLegacy(cmdArgs)
	case "help", "-h", "--help":
		usage()
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`forumctl — multi-agent debate and deliberation platform (Go)

Usage: forumctl [--sessions DIR] <command> [flags]
(Sessions directory defaults to $FORUM_SESSIONS or ./sessions)

Manual control:
  create            Create a debate with a frozen config
  list              List sessions
  status ID         Show a session (add --json, --side FOR|AGAINST)
  advance ID        Advance the state machine
  submit ID         Submit a round JSON payload (--file or stdin)
  review ID         Record a neutral evidence review
  finalize-evidence ID  Freeze the evidence ledger and open ballots
  ballot ID         Submit an independent ballot JSON
  ratify ID         Submit a ratification JSON
  packet ID --side  Print the current agent packet for a side

Automation and serving:
  run ID --agents agents.json   Run a debate to completion with agents
  demo              Create and run an offline mock demo debate
  serve             Serve the browser dashboard and HTTP API

Records:
  export ID         Export transcript (md or json)
  import-legacy FILE --id ID    Import a historical session JSON losslessly

Run "forumctl <command> -h" for command flags.
`)
}

func eng() *debate.Engine { return debate.NewEngine(sessionsDir) }

func printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func readPayload(file string) ([]byte, error) {
	if file != "" {
		return os.ReadFile(file)
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, errors.New("no payload provided (use --file or pipe JSON on stdin)")
	}
	return data, nil
}

// parseFlags parses command flags that may appear before or after positional
// arguments ("packet ID --side FOR" and "packet --side FOR ID" both work).
// Go's flag package stops at the first positional argument, so flags are
// moved in front of positionals first; "--" ends flag parsing explicitly.
func parseFlags(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			positional = append(positional, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		hasValue := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[:eq]
			hasValue = true
		}
		flags = append(flags, a)
		f := fs.Lookup(name)
		if f == nil || hasValue {
			continue
		}
		// A non-boolean flag consumes the following argument as its value.
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return fs.Parse(append(flags, positional...))
}

func cmdCreate(args []string) error {
	fs := flag.NewFlagSet("create", flag.ContinueOnError)
	id := fs.String("id", "", "session id (generated if empty)")
	motion := fs.String("motion", "", "debate motion (required)")
	scope := fs.String("scope", "", "scope of the debate")
	defs := fs.String("defs", "", "definitions separated by ';'")
	forPos := fs.String("for-position", "", "FOR position")
	againstPos := fs.String("against-position", "", "AGAINST position")
	rounds := fs.Int("rounds", 0, "maximum rounds (1-10, default 10)")
	rubric := fs.String("rubric", "balanced", "scoring rubric: balanced or logical")
	instr := fs.String("instructions", "", "special instructions")
	forProvider := fs.String("for-provider", "", "FOR agent provider (recorded in config only)")
	forModel := fs.String("for-model", "", "FOR agent model (recorded in config only)")
	againstProvider := fs.String("against-provider", "", "AGAINST agent provider")
	againstModel := fs.String("against-model", "", "AGAINST agent model")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*motion) == "" {
		return errors.New("--motion is required")
	}
	if strings.TrimSpace(*id) == "" {
		*id = "debate-" + time.Now().UTC().Format("20060102-150405")
	}
	var definitions []string
	for _, d := range strings.Split(*defs, ";") {
		if d = strings.TrimSpace(d); d != "" {
			definitions = append(definitions, d)
		}
	}
	cfg := debate.Config{
		SessionID:           *id,
		Motion:              *motion,
		Scope:               *scope,
		Definitions:         definitions,
		ForPosition:         *forPos,
		AgainstPosition:     *againstPos,
		MaxRounds:           *rounds,
		Rubric:              *rubric,
		SpecialInstructions: *instr,
	}
	if *forProvider != "" || *forModel != "" {
		cfg.Agents = map[string]debate.AgentConfig{}
		cfg.Agents[debate.SideFor] = debate.AgentConfig{Provider: *forProvider, Model: *forModel}
	}
	if *againstProvider != "" || *againstModel != "" {
		if cfg.Agents == nil {
			cfg.Agents = map[string]debate.AgentConfig{}
		}
		cfg.Agents[debate.SideAgainst] = debate.AgentConfig{Provider: *againstProvider, Model: *againstModel}
	}
	s, err := eng().Create(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Created session %s (%s, max %d rounds, rubric %s)\nconfig_hash: %s\nstate dir: %s\n",
		s.Config.SessionID, s.State.Phase, s.Config.MaxRounds, s.Config.Rubric, s.Config.ConfigHash, s.Dir())
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	list, err := eng().List()
	if err != nil {
		return err
	}
	if *asJSON {
		if list == nil {
			list = []debate.SessionSummary{}
		}
		return printJSON(list)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tPHASE\tROUND\tOUTCOME\tMOTION")
	for _, s := range list {
		outcome := s.FinalOutcome
		if outcome == "" {
			outcome = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%d/%d\t%s\t%s\n", s.SessionID, s.Phase, s.CurrentRound, s.MaxRounds, outcome, truncate(s.Motion, 70))
	}
	return tw.Flush()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print full JSON view")
	side := fs.String("side", "", "masked view for FOR or AGAINST")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("status requires a session id")
	}
	id := fs.Arg(0)
	s, err := eng().Load(id)
	if err != nil {
		return err
	}
	sideVal := strings.ToUpper(strings.TrimSpace(*side))
	if sideVal != "" && !debate.ValidSide(sideVal) {
		return errors.New("--side must be FOR or AGAINST")
	}
	if *asJSON {
		return printJSON(s.View(sideVal))
	}
	printStatus(s)
	return nil
}

func printStatus(s *debate.Session) {
	cfg := s.Config
	st := s.State
	fmt.Printf("Session: %s\n", cfg.SessionID)
	fmt.Printf("Motion: %s\n", cfg.Motion)
	if cfg.Scope != "" {
		fmt.Printf("Scope: %s\n", cfg.Scope)
	}
	for _, d := range cfg.Definitions {
		fmt.Printf("  Definition: %s\n", d)
	}
	fmt.Printf("Phase: %s (round %d of %d, rubric %s)\n", debate.PhaseLabel(st.Phase), st.CurrentRound, cfg.MaxRounds, cfg.Rubric)
	if st.EndedEarly {
		fmt.Println("Ended early: both sides requested termination")
	}
	fmt.Printf("FOR: %s\n", cfg.ForPosition)
	fmt.Printf("AGAINST: %s\n", cfg.AgainstPosition)
	fmt.Println("Transcript:")
	if len(st.Transcript) == 0 {
		fmt.Println("  (not started)")
	}
	for _, tr := range st.Transcript {
		fmt.Printf("  Round %d:\n", tr.Round)
		for _, side := range debate.ValidSides {
			if sub, ok := tr.Submissions[side]; ok {
				fmt.Printf("    %s: %s\n", side, truncate(sub.Submission.Argument, 140))
				if sub.Submission.Rebuttal != "" {
					fmt.Printf("      rebuttal: %s\n", truncate(sub.Submission.Rebuttal, 140))
				}
				for _, ev := range sub.Submission.Evidence {
					fmt.Printf("      evidence %s [%s]: %s — %s\n", ev.ID, ev.EvidenceType, truncate(ev.Claim, 100), ev.Source)
				}
				if sub.Submission.RequestEnd {
					fmt.Printf("      request_end: true\n")
				}
			} else {
				fmt.Printf("    %s: (no submission)\n", side)
			}
		}
	}
	ledger := st.EvidenceLedger
	fmt.Printf("Evidence ledger: finalized=%t entries=%d\n", ledger.Finalized, len(ledger.Entries))
	for _, ev := range ledger.Entries {
		outcome, note := "pending", ""
		if ev.Review != nil {
			outcome, note = ev.Review.Outcome, ev.Review.Note
		}
		fmt.Printf("  [%s] %s — %s (%s) review=%s %s\n", ev.Side, ev.ID, truncate(ev.Claim, 90), truncate(ev.Source, 60), outcome, truncate(note, 90))
	}
	if len(st.Ballots) > 0 {
		fmt.Println("Ballots:")
		for _, side := range debate.ValidSides {
			b, ok := st.Ballots[side]
			if !ok {
				continue
			}
			fmt.Printf("  %s: vote=%s FOR=%.2f AGAINST=%.2f — %s\n", side, b.Vote,
				weightedOrZero(b.Scores[debate.SideFor], cfg.Weights), weightedOrZero(b.Scores[debate.SideAgainst], cfg.Weights), truncate(b.Rationale, 100))
		}
	}
	if st.Verdict != nil {
		v := st.Verdict
		fmt.Printf("Preliminary verdict: winner=%s basis=%s vote_status=%s averages FOR=%.2f AGAINST=%.2f score_leader=%s",
			v.Winner, v.Basis, v.VoteStatus, v.AverageScores[debate.SideFor], v.AverageScores[debate.SideAgainst], v.ScoreLeader)
		if len(v.Dissent) > 0 {
			fmt.Printf(" dissent=%s", strings.Join(v.Dissent, ","))
		}
		fmt.Println()
	}
	if len(st.Ratifications) > 0 {
		fmt.Println("Ratifications:")
		for _, side := range debate.ValidSides {
			r, ok := st.Ratifications[side]
			if !ok {
				continue
			}
			dec := "rejected"
			if r.Accept {
				dec = "accepted"
			}
			fmt.Printf("  %s: %s — %s\n", side, dec, truncate(r.Explanation, 120))
		}
	}
	if st.FinalOutcome != "" {
		fmt.Printf("Final outcome: %s\n", st.FinalOutcome)
	}
}

func weightedOrZero(sc debate.CriteriaScores, w debate.Weights) float64 {
	return debate.WeightedScore(sc, w)
}

func cmdAdvance(args []string) error {
	fs := flag.NewFlagSet("advance", flag.ContinueOnError)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("advance requires a session id")
	}
	s, err := eng().Advance(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("Session %s advanced to %s (round %d)\n", s.Config.SessionID, debate.PhaseLabel(s.State.Phase), s.State.CurrentRound)
	return nil
}

func cmdSubmit(args []string) error {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	file := fs.String("file", "", "submission JSON file (default stdin)")
	side := fs.String("side", "", "expected side FOR or AGAINST (optional sanity check)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("submit requires a session id")
	}
	raw, err := readPayload(*file)
	if err != nil {
		return err
	}
	if *side != "" {
		var probe struct {
			Side string `json:"side"`
		}
		if err := json.Unmarshal(raw, &probe); err == nil && probe.Side != "" && probe.Side != strings.ToUpper(*side) {
			return fmt.Errorf("payload side %q does not match --side %q", probe.Side, strings.ToUpper(*side))
		}
	}
	s, err := eng().SubmitRound(fs.Arg(0), raw)
	if err != nil {
		return err
	}
	fmt.Printf("Submission accepted for session %s (phase %s, round %d)\n", s.Config.SessionID, s.State.Phase, s.State.CurrentRound)
	return nil
}

func cmdReview(args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	claim := fs.String("claim-id", "", "evidence claim id (required)")
	outcome := fs.String("outcome", "", "supports | contradicts | inconclusive | unreviewed (required)")
	source := fs.String("source", "", "exact source reference checked (required)")
	note := fs.String("note", "", "verification explanation (required)")
	reviewer := fs.String("reviewer", "operator", "reviewer identity (not FOR or AGAINST)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("review requires a session id")
	}
	s, err := eng().ReviewEvidence(fs.Arg(0), evidence.Review{
		ClaimID: *claim, Outcome: *outcome, Source: *source, Note: *note, Reviewer: *reviewer,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Review recorded for %s; finalized=%t\n", *claim, s.State.EvidenceLedger.Finalized)
	return nil
}

func cmdFinalizeEvidence(args []string) error {
	fs := flag.NewFlagSet("finalize-evidence", flag.ContinueOnError)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("finalize-evidence requires a session id")
	}
	s, err := eng().FinalizeEvidence(fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Printf("Evidence ledger finalized; phase=%s\n", s.State.Phase)
	return nil
}

func cmdBallot(args []string) error {
	fs := flag.NewFlagSet("ballot", flag.ContinueOnError)
	file := fs.String("file", "", "ballot JSON file (default stdin)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("ballot requires a session id")
	}
	raw, err := readPayload(*file)
	if err != nil {
		return err
	}
	s, err := eng().SubmitBallot(fs.Arg(0), raw)
	if err != nil {
		return err
	}
	fmt.Printf("Ballot accepted; ballots=%d phase=%s\n", len(s.State.Ballots), s.State.Phase)
	if s.State.Verdict != nil {
		fmt.Printf("Preliminary verdict: winner=%s basis=%s vote_status=%s\n", s.State.Verdict.Winner, s.State.Verdict.Basis, s.State.Verdict.VoteStatus)
	}
	return nil
}

func cmdRatify(args []string) error {
	fs := flag.NewFlagSet("ratify", flag.ContinueOnError)
	file := fs.String("file", "", "ratification JSON file (default stdin)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("ratify requires a session id")
	}
	raw, err := readPayload(*file)
	if err != nil {
		return err
	}
	s, err := eng().SubmitRatification(fs.Arg(0), raw)
	if err != nil {
		return err
	}
	fmt.Printf("Ratification accepted; ratifications=%d phase=%s\n", len(s.State.Ratifications), s.State.Phase)
	if s.State.FinalOutcome != "" {
		fmt.Printf("Final outcome: %s\n", s.State.FinalOutcome)
	}
	return nil
}

func cmdPacket(args []string) error {
	fs := flag.NewFlagSet("packet", flag.ContinueOnError)
	side := fs.String("side", "", "FOR or AGAINST (required)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("packet requires a session id")
	}
	sideVal := strings.ToUpper(strings.TrimSpace(*side))
	if !debate.ValidSide(sideVal) {
		return errors.New("--side FOR or AGAINST is required")
	}
	s, err := eng().Load(fs.Arg(0))
	if err != nil {
		return err
	}
	if _, ok := debate.ParseRoundPhase(s.State.Phase); ok {
		p, err := s.BuildRoundPacket(sideVal)
		if err != nil {
			return err
		}
		return printJSON(p)
	}
	switch s.State.Phase {
	case debate.PhaseBallot:
		p, err := s.BuildBallotPacket(sideVal)
		if err != nil {
			return err
		}
		return printJSON(p)
	case debate.PhaseRatification:
		p, err := s.BuildRatificationPacket(sideVal)
		if err != nil {
			return err
		}
		return printJSON(p)
	default:
		return fmt.Errorf("no agent packet exists in phase %s", s.State.Phase)
	}
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	agentsPath := fs.String("agents", "agents.json", "agents configuration JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("run requires a session id")
	}
	cfg, err := agents.LoadAgentsConfig(*agentsPath)
	if err != nil {
		return err
	}
	engine := eng()
	reviewer, err := agents.BuildReviewer(cfg)
	if err != nil {
		return err
	}
	runner, err := agents.NewRunner(engine, cfg, reviewer)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s, err := runner.RunDebate(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	printStatus(s)
	return nil
}

func cmdDemo(args []string) error {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	id := fs.String("id", "demo-offline", "session id")
	motion := fs.String("motion", "Institutions should adopt structured multi-agent debate for consequential policy questions.", "motion")
	rounds := fs.Int("rounds", 2, "maximum rounds")
	rubric := fs.String("rubric", "balanced", "rubric")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	engine := eng()
	cfg := debate.Config{
		SessionID: *id,
		Motion:    *motion,
		Scope:     "Offline demonstration of the Forum protocol using deterministic mock agents; no external research or real citations.",
		Definitions: []string{
			"Structured multi-agent debate: blind simultaneous rounds followed by neutral evidence review, independent ballots and explicit ratification.",
		},
		MaxRounds: *rounds,
		Rubric:    *rubric,
		Agents: map[string]debate.AgentConfig{
			debate.SideFor:     {Provider: "mock", Model: "offline-demo-v1"},
			debate.SideAgainst: {Provider: "mock", Model: "offline-demo-v1"},
		},
		SpecialInstructions: "This is an offline engine demonstration. Mock evidence uses mock:// sources and is reviewed as unreviewed.",
	}
	if _, err := engine.Create(cfg); err != nil {
		return err
	}
	agentsMap, err := agents.BuildAgents(agents.AgentsConfig{
		FOR:     agents.ProviderConfig{Provider: "mock"},
		AGAINST: agents.ProviderConfig{Provider: "mock"},
	})
	if err != nil {
		return err
	}
	runner, err := agents.NewRunnerWithAgents(engine, agentsMap, nil)
	if err != nil {
		return err
	}
	s, err := runner.RunDebate(context.Background(), *id)
	if err != nil {
		return err
	}
	fmt.Printf("Demo complete. Session directory: %s\n", engine.Store.SessionDir(*id))
	printStatus(s)
	return nil
}

func cmdExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	format := fs.String("format", "md", "md or json")
	out := fs.String("out", "", "output file (default stdout)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("export requires a session id")
	}
	engine := eng()
	var data []byte
	var err error
	switch strings.ToLower(*format) {
	case "md", "markdown":
		data, err = engine.ExportMarkdown(fs.Arg(0))
	case "json":
		data, err = engine.ExportJSON(fs.Arg(0))
	default:
		return fmt.Errorf("unknown format %q (use md or json)", *format)
	}
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("Exported to %s\n", *out)
	return nil
}

func cmdImportLegacy(args []string) error {
	fs := flag.NewFlagSet("import-legacy", flag.ContinueOnError)
	id := fs.String("id", "", "new session id (required)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("import-legacy requires a source JSON file")
	}
	if strings.TrimSpace(*id) == "" {
		return errors.New("--id is required")
	}
	s, err := eng().ImportLegacySession(fs.Arg(0), *id)
	if err != nil {
		return err
	}
	fmt.Printf("Imported legacy session as %s (phase %s, round %d)\n", s.Config.SessionID, s.State.Phase, s.State.CurrentRound)
	return nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "listen address")
	agentsPath := fs.String("agents", "", "optional agents.json enabling automated runs from the dashboard")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	engine := eng()
	var runner *agents.Runner
	if *agentsPath != "" {
		cfg, err := agents.LoadAgentsConfig(*agentsPath)
		if err != nil {
			return err
		}
		reviewer, err := agents.BuildReviewer(cfg)
		if err != nil {
			return err
		}
		runner, err = agents.NewRunner(engine, cfg, reviewer)
		if err != nil {
			return err
		}
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           dashboard.NewServer(engine, runner).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	logger.Info("forumctl dashboard listening", "addr", *addr, "sessions", sessionsDir, "auto_run", runner != nil)
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

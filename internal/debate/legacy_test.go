package debate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func legacyFixture(sessionID string) map[string]any {
	round1 := map[string]any{
		"round":     1,
		"opened_at": "2026-12-20T10:00:00Z",
		"closed_at": "2026-12-20T10:05:00Z",
		"submissions": map[string]any{
			SideFor: map[string]any{
				"submission": map[string]any{
					"protocol_version": ProtocolVersion,
					"session_id":       sessionID,
					"round":            1,
					"side":             SideFor,
					"argument":         "Impartial reasoning can reveal some objective moral truths.",
					"rebuttal":         "",
					"evidence":         []any{},
					"concessions":      []any{},
					"questions":        []any{},
					"uncertainties":    []any{},
					"request_end":      false,
					"improvements":     []any{},
				},
				"submitted_at": "2026-12-20T10:02:00Z",
			},
			SideAgainst: map[string]any{
				"submission": map[string]any{
					"protocol_version": ProtocolVersion,
					"session_id":       sessionID,
					"round":            1,
					"side":             SideAgainst,
					"argument":         "Reason alone relies on an unproven moral premise.",
					"rebuttal":         "",
					"evidence":         []any{},
					"concessions":      []any{},
					"questions":        []any{},
					"uncertainties":    []any{},
					"request_end":      false,
					"improvements":     []any{},
				},
				"submitted_at": "2026-12-20T10:03:00Z",
			},
		},
	}
	return map[string]any{
		"config": map[string]any{
			"protocol_version":     ProtocolVersion,
			"session_id":           sessionID,
			"motion":               "Reason can independently establish moral truths without divine revelation.",
			"scope":                "Epistemic access, not ontological independence.",
			"definitions":          []any{"Reason: discursive rational inquiry."},
			"for_position":         "Defends rational moral knowledge.",
			"against_position":     "Challenges rational moral knowledge.",
			"max_rounds":           10,
			"rubric":               "balanced",
			"special_instructions": "Represent Mu'tazilite and Ash'ari positions accurately.",
			"legacy_created_by":    "python-prototype",
			"custom_meta":          map[string]any{"revision": 3, "tags": []any{"legacy", "import"}},
		},
		"state": map[string]any{
			"protocol_version": ProtocolVersion,
			"session_id":       sessionID,
			"phase":            "ROUND_02",
			"current_round":    2,
			"transcript": []any{
				round1,
				map[string]any{"round": 2, "opened_at": "2026-12-20T10:05:00Z", "submissions": map[string]any{}},
			},
			"evidence_ledger": map[string]any{
				"entries": []any{
					map[string]any{
						"id": "FOR-R01-E01", "session_id": sessionID, "round": 1, "side": SideFor,
						"claim": "Unverified legacy claim", "source": "https://example.org/legacy",
						"evidence_type": "empirical", "review": nil,
					},
				},
				"finalized": false,
			},
			"ballots":       map[string]any{},
			"ratifications": map[string]any{},
			"audit": []any{
				map[string]any{"event": "legacy_import_origin", "at": "2026-12-20T10:00:00Z"},
			},
			"python_state_version": 3,
			"legacy_round_notes":   []any{"opening references audited"},
		},
		"migration_note": map[string]any{"source": "python prototype", "lossless": true},
		"origin":         "python",
	}
}

func writeFixture(t *testing.T, dir, name string, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readMap(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return m
}

func TestImportLegacySessionPreservesEverything(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := writeFixture(t, srcDir, "legacy.json", legacyFixture("debate-05"))

	sessions := filepath.Join(root, "sessions")
	e := NewEngine(sessions)
	s, err := e.ImportLegacySession(src, "debate-05")
	if err != nil {
		t.Fatalf("ImportLegacySession: %v", err)
	}
	if s.Config.ConfigHash == "" || s.Config.ConfigHash != s.Config.ComputeHash() {
		t.Fatalf("imported config hash not set correctly: %q", s.Config.ConfigHash)
	}
	if s.Config.Weights != (Weights{Evidence: 0.40, Logic: 0.30, Rebuttal: 0.20, IntellectualHonesty: 0.10}) {
		t.Fatalf("weights not filled from rubric: %+v", s.Config.Weights)
	}
	if s.State.Phase != Phase("ROUND_02") || s.State.CurrentRound != 2 {
		t.Fatalf("imported state phase=%s round=%d", s.State.Phase, s.State.CurrentRound)
	}
	if !s.State.Transcript[0].Complete() {
		t.Fatal("round 1 transcript not preserved as complete")
	}

	// The source file is untouched.
	if after := readMap(t, src); after["config"].(map[string]any)["config_hash"] != nil {
		t.Fatal("import modified the original legacy source file")
	}

	// Extras present on disk right after import.
	cfgPath := filepath.Join(sessions, "debate-05", "config.json")
	statePath := filepath.Join(sessions, "debate-05", "state.json")
	cfgDisk := readMap(t, cfgPath)
	stateDisk := readMap(t, statePath)
	if cfgDisk["legacy_created_by"] != "python-prototype" {
		t.Fatalf("config extra missing after import: %v", cfgDisk["legacy_created_by"])
	}
	if !reflect.DeepEqual(cfgDisk["custom_meta"], map[string]any{"revision": float64(3), "tags": []any{"legacy", "import"}}) {
		t.Fatalf("config custom_meta not preserved: %v", cfgDisk["custom_meta"])
	}
	if stateDisk["python_state_version"] != float64(3) {
		t.Fatalf("state extra missing: %v", stateDisk["python_state_version"])
	}
	if !reflect.DeepEqual(stateDisk["legacy_round_notes"], []any{"opening references audited"}) {
		t.Fatalf("state legacy_round_notes missing: %v", stateDisk["legacy_round_notes"])
	}
	if !reflect.DeepEqual(stateDisk["migration_note"], map[string]any{"source": "python prototype", "lossless": true}) {
		t.Fatalf("top-level extra not preserved in state: %v", stateDisk["migration_note"])
	}
	if stateDisk["origin"] != "python" {
		t.Fatalf("top-level origin extra missing: %v", stateDisk["origin"])
	}

	// Continue the imported debate and verify extras survive further writes.
	forSub := subFor("debate-05", 2, SideFor, false)
	if _, err := e.SubmitRound("debate-05", subJSON(t, forSub)); err != nil {
		t.Fatalf("submit FOR round 2 after import: %v", err)
	}
	againstSub := subFor("debate-05", 2, SideAgainst, false)
	if _, err := e.SubmitRound("debate-05", subJSON(t, againstSub)); err != nil {
		t.Fatalf("submit AGAINST round 2 after import: %v", err)
	}
	if _, err := e.Advance("debate-05"); err != nil {
		t.Fatalf("advance after import: %v", err)
	}
	stateDisk = readMap(t, statePath)
	if stateDisk["python_state_version"] != float64(3) || stateDisk["origin"] != "python" {
		t.Fatalf("state extras lost after mutation: version=%v origin=%v", stateDisk["python_state_version"], stateDisk["origin"])
	}
	if stateDisk["phase"] != "ROUND_03" {
		t.Fatalf("phase after advance = %v, want ROUND_03", stateDisk["phase"])
	}
	// Round 1 original submission is still intact.
	reloaded, err := e.Load("debate-05")
	if err != nil {
		t.Fatalf("Load after continue: %v", err)
	}
	if reloaded.State.Transcript[0].Submissions[SideFor].Submission.Argument != "Impartial reasoning can reveal some objective moral truths." {
		t.Fatal("legacy round 1 submission altered")
	}
	if len(reloaded.State.EvidenceLedger.Entries) != 1 || reloaded.State.EvidenceLedger.Entries[0].ID != "FOR-R01-E01" {
		t.Fatalf("legacy evidence ledger altered: %+v", reloaded.State.EvidenceLedger.Entries)
	}
}

func TestImportLegacyFlatDocument(t *testing.T) {
	root := t.TempDir()
	fx := legacyFixture("flat-legacy")
	cfg := fx["config"].(map[string]any)
	state := fx["state"].(map[string]any)
	flat := map[string]any{}
	for k, v := range state {
		flat[k] = v
	}
	for k, v := range cfg {
		flat[k] = v
	}
	flat["flat_only_extra"] = "preserved"
	flat["session_id"] = "flat-legacy"
	src := writeFixture(t, root, "flat.json", flat)

	e := NewEngine(filepath.Join(root, "sessions"))
	s, err := e.ImportLegacySession(src, "flat-legacy")
	if err != nil {
		t.Fatalf("ImportLegacySession flat: %v", err)
	}
	if s.Config.Motion == "" || s.State.Phase != Phase("ROUND_02") {
		t.Fatalf("flat import wrong: motion=%q phase=%s", s.Config.Motion, s.State.Phase)
	}
	stateDisk := readMap(t, filepath.Join(root, "sessions", "flat-legacy", "state.json"))
	if stateDisk["flat_only_extra"] != "preserved" {
		t.Fatalf("flat extra not preserved: %v", stateDisk["flat_only_extra"])
	}
	if stateDisk["legacy_round_notes"] == nil {
		t.Fatal("flat state extra lost")
	}
}

func TestImportLegacyRejections(t *testing.T) {
	root := t.TempDir()
	e := NewEngine(filepath.Join(root, "sessions"))

	// Conflicting frozen config hash in the legacy state.
	fx := legacyFixture("conflict")
	fx["state"].(map[string]any)["config_hash"] = "deadbeef"
	src := writeFixture(t, root, "conflict.json", fx)
	if _, err := e.ImportLegacySession(src, "conflict"); err == nil || !strings.Contains(err.Error(), "config_hash") {
		t.Fatalf("conflicting hash: got %v, want config_hash error", err)
	}

	// Session id mismatch between config and requested import id.
	fx = legacyFixture("one-id")
	src = writeFixture(t, root, "mismatch.json", fx)
	if _, err := e.ImportLegacySession(src, "other-id"); err == nil {
		t.Fatal("import accepted mismatched session id")
	}

	// No config object.
	src = writeFixture(t, root, "noconfig.json", map[string]any{"state": map[string]any{"phase": "CREATED"}})
	if _, err := e.ImportLegacySession(src, "noconfig"); err == nil {
		t.Fatal("import accepted document without config")
	}

	// Structurally invalid state (round exceeds max_rounds).
	fx = legacyFixture("badstate")
	fx["config"].(map[string]any)["max_rounds"] = 1
	// config_hash is absent so it is recomputed; state says ROUND_02 > max 1.
	src = writeFixture(t, root, "badstate.json", fx)
	if _, err := e.ImportLegacySession(src, "badstate"); err == nil {
		t.Fatal("import accepted invalid legacy state")
	}

	// Invalid JSON.
	bad := filepath.Join(root, "bad.json")
	_ = os.WriteFile(bad, []byte("{not json"), 0o644)
	if _, err := e.ImportLegacySession(bad, "bad"); err == nil {
		t.Fatal("import accepted invalid JSON")
	}

	// Missing source file.
	if _, err := e.ImportLegacySession(filepath.Join(root, "absent.json"), "absent"); err == nil {
		t.Fatal("import accepted missing file")
	}

	// Importing over an existing session is rejected, not overwritten.
	fx = legacyFixture("dupe")
	src = writeFixture(t, root, "dupe.json", fx)
	if _, err := e.ImportLegacySession(src, "dupe"); err != nil {
		t.Fatalf("first import: %v", err)
	}
	if _, err := e.ImportLegacySession(src, "dupe"); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("second import: got %v, want ErrSessionExists", err)
	}
	// Invalid target id is rejected before touching disk.
	if _, err := e.ImportLegacySession(src, "../escape"); err == nil {
		t.Fatal("import accepted invalid target id")
	}
}

func TestLegacySummaryLosslessRoundTrip(t *testing.T) {
	original := `{
  "schema_version": "forum-history-1",
  "debate_number": 5,
  "id": "debate-05",
  "motion": "Reason can independently establish moral truths without divine revelation.",
  "status": "continuation_pending_missing_source_state",
  "winner": null,
  "reported_average_scores": {"FOR": 82, "AGAINST": 77},
  "scope": ["first", "second"],
  "provenance": {"source": "handoff brief", "nested": {"deep": [1, 2.5, true, null, "x"]}},
  "unknown_future_field": {"kept": true}
}`
	parsed, err := ParseLegacySummary([]byte(original))
	if err != nil {
		t.Fatalf("ParseLegacySummary: %v", err)
	}
	if parsed.DebateNumber != 5 || parsed.ID != "debate-05" || parsed.Winner != "" {
		t.Fatalf("parsed summary = %+v", parsed)
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	checkLossless := func(t *testing.T, wantJSON, gotJSON []byte) {
		t.Helper()
		var want, got map[string]any
		if err := json.Unmarshal(wantJSON, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(gotJSON, &got); err != nil {
			t.Fatalf("output is not valid JSON: %v\n%s", err, gotJSON)
		}
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("round trip lost or changed fields:\nwant: %s\ngot:  %s", wantJSON, gotJSON)
		}
	}
	checkLossless(t, []byte(original), out)

	// Re-parsing and re-marshaling again is stable and still lossless.
	reparsed, err := ParseLegacySummary(out)
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	out2, _ := json.Marshal(reparsed)
	checkLossless(t, []byte(original), out2)

	// Updating a known field keeps the unknown fields.
	parsed.Winner = "FOR"
	updated, _ := json.Marshal(parsed)
	var m map[string]any
	_ = json.Unmarshal(updated, &m)
	if m["winner"] != "FOR" {
		t.Fatalf("updated winner not written: %v", m["winner"])
	}
	if _, ok := m["unknown_future_field"]; !ok {
		t.Fatal("unknown field lost after updating a known field")
	}
	if _, ok := m["provenance"]; !ok {
		t.Fatal("provenance field lost after updating a known field")
	}
	names := LegacyFieldNames()
	if !names["motion"] || !names["winner"] || names["unknown_future_field"] {
		t.Fatalf("LegacyFieldNames unexpected: %v", names)
	}
	if NormalizeLegacyID("  Debate-05 ") != "debate-05" {
		t.Fatal("NormalizeLegacyID failed")
	}
}

func TestViewMaskingBoundaries(t *testing.T) {
	e := NewEngine(t.TempDir())
	cfg := testConfig("view")
	cfg.MaxRounds = 2
	mustCreate(t, e, cfg)
	mustAdvance(t, e, "view", RoundPhaseName(1))

	// In CREATED and round phases with no submissions, side views are identical.
	s, _ := e.Load("view")
	if len(s.View(SideFor).State.Transcript) != 1 || len(s.View(SideAgainst).State.Transcript) != 1 {
		t.Fatal("unexpected transcript in views")
	}

	// Rate: view returns a deep copy; mutating it must not mutate the session.
	v := s.View("")
	if len(v.State.Transcript) > 0 && len(v.State.Transcript[0].Submissions) > 0 {
		t.Fatal("unexpected submissions before start")
	}

	// Submit FOR; AGAINST's masked view has the current round's FOR submission removed.
	if _, err := e.SubmitRound("view", subJSON(t, subFor("view", 1, SideFor, false))); err != nil {
		t.Fatal(err)
	}
	s, _ = e.Load("view")
	if _, ok := s.View(SideAgainst).State.Transcript[0].Submissions[SideFor]; ok {
		t.Fatal("AGAINST view leaked FOR submission")
	}
	if _, ok := s.View(SideFor).State.Transcript[0].Submissions[SideFor]; !ok {
		t.Fatal("FOR should see its own submission")
	}
	// Operator view shows everything and is independent of the session copy.
	op := s.View("")
	if len(op.State.Transcript[0].Submissions) != 1 {
		t.Fatal("operator view missing submission")
	}
	delete(op.State.Transcript[0].Submissions, SideFor)
	if len(s.State.Transcript[0].Submissions) != 1 {
		t.Fatal("view mutation leaked back into session state")
	}

	// Complete round 1 and close the debate (max_rounds=2? no, round 1 -> round 2).
	if _, err := e.SubmitRound("view", subJSON(t, subFor("view", 1, SideAgainst, false))); err != nil {
		t.Fatal(err)
	}
	mustAdvance(t, e, "view", RoundPhaseName(2))
	submitBoth(t, e, "view", 2, false)
	mustAdvance(t, e, "view", PhaseDebateClosed)
	// In DEBATE_CLOSED no current-round submission exists; prior rounds are public.
	s, _ = e.Load("view")
	if len(s.View(SideAgainst).State.Transcript) != 2 {
		t.Fatal("closed debate should expose full transcript to sides")
	}
}

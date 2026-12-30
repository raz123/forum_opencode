package debate

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// ImportLegacySession imports a historical session JSON document into the
// current store without losing unknown fields. It accepts either
//
//	{"config": {...}, "state": {...}, ...}
//
// or a flat document containing config fields alongside state fields. Unknown
// keys in the config and state objects are preserved as extras and written
// back out on every save. Missing protocol metadata is filled in; conflicting
// frozen config hashes are rejected rather than silently rewritten.
func (e *Engine) ImportLegacySession(srcPath, id string) (*Session, error) {
	if err := ValidateSessionID(id); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("invalid legacy session JSON: %w", err)
	}

	var cfgRaw, stateRaw []byte
	topExtras := map[string]json.RawMessage{}
	if c, ok := top["config"]; ok {
		cfgRaw = []byte(c)
		if s, ok := top["state"]; ok {
			stateRaw = []byte(s)
			for k, v := range top {
				if k != "config" && k != "state" {
					topExtras[k] = v
				}
			}
		} else {
			// Flat document: everything except "config" belongs to state.
			stateObj := map[string]json.RawMessage{}
			for k, v := range top {
				if k != "config" {
					stateObj[k] = v
				}
			}
			stateRaw, err = json.Marshal(stateObj)
			if err != nil {
				return nil, err
			}
		}
	} else {
		// Flat document: known config fields live alongside state fields at
		// the top level. Shared envelope fields (protocol_version, session_id)
		// belong to both; config_hash belongs only to state.
		cfgObj := map[string]json.RawMessage{}
		stateObj := map[string]json.RawMessage{}
		for k, v := range top {
			if configKnownKeys[k] && k != "config_hash" {
				cfgObj[k] = v
			}
			stateObj[k] = v
		}
		if _, ok := cfgObj["motion"]; !ok {
			return nil, fmt.Errorf("legacy session has neither a \"config\" object nor flat config fields (motion is missing)")
		}
		cfgRaw, err = json.Marshal(cfgObj)
		if err != nil {
			return nil, err
		}
		stateRaw, err = json.Marshal(stateObj)
		if err != nil {
			return nil, err
		}
	}

	var cfg Config
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		return nil, fmt.Errorf("legacy config: %w", err)
	}
	if cfg.ProtocolVersion == "" {
		cfg.ProtocolVersion = ProtocolVersion
	}
	if cfg.SessionID == "" {
		cfg.SessionID = id
	}
	if cfg.SessionID != id {
		return nil, fmt.Errorf("legacy config session_id %q does not match import id %q", cfg.SessionID, id)
	}
	if cfg.Rubric == "" {
		cfg.Rubric = RubricBalanced
	}
	if cfg.MaxRounds == 0 {
		cfg.MaxRounds = DefaultMaxRounds
	}
	if (cfg.Weights == Weights{}) {
		if w, ok := RubricWeights(cfg.Rubric); ok {
			cfg.Weights = w
		}
	}
	if err := NormalizeConfig(&cfg); err != nil {
		return nil, fmt.Errorf("legacy config: %w", err)
	}
	cfg.ConfigHash = cfg.ComputeHash()
	cfgExtras, err := splitExtras(cfgRaw, configKnownKeys)
	if err != nil {
		return nil, err
	}

	var st State
	if err := json.Unmarshal(stateRaw, &st); err != nil {
		return nil, fmt.Errorf("legacy state: %w", err)
	}
	if st.ProtocolVersion == "" {
		st.ProtocolVersion = ProtocolVersion
	}
	if st.SessionID == "" {
		st.SessionID = id
	}
	if st.SessionID != id {
		return nil, fmt.Errorf("legacy state session_id %q does not match import id %q", st.SessionID, id)
	}
	if st.ConfigHash == "" {
		st.ConfigHash = cfg.ConfigHash
	} else if st.ConfigHash != cfg.ConfigHash {
		return nil, fmt.Errorf("legacy state config_hash %q does not match the imported frozen config", st.ConfigHash)
	}
	if st.Transcript == nil {
		st.Transcript = []RoundTranscript{}
	}
	for i := range st.Transcript {
		if st.Transcript[i].Submissions == nil {
			st.Transcript[i].Submissions = map[string]StoredSubmission{}
		}
	}
	if st.Ballots == nil {
		st.Ballots = map[string]Ballot{}
	}
	if st.Ratifications == nil {
		st.Ratifications = map[string]Ratification{}
	}
	if st.Audit == nil {
		st.Audit = []AuditEntry{}
	}
	if st.Phase == "" {
		return nil, fmt.Errorf("legacy state has no phase")
	}
	if st.UpdatedAt == "" {
		st.UpdatedAt = st.CreatedAt
	}
	if err := ValidateState(&st, cfg); err != nil {
		return nil, fmt.Errorf("legacy state: %w", err)
	}
	stateExtras, err := splitExtras(stateRaw, stateKnownKeys)
	if err != nil {
		return nil, err
	}
	for k, v := range topExtras {
		if _, exists := stateExtras[k]; !exists {
			stateExtras[k] = v
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Store.Exists(id) {
		return nil, fmt.Errorf("%w: %s", ErrSessionExists, id)
	}
	return e.Store.create(cfg, st, cfgExtras, stateExtras)
}

// LegacySummary is a minimal tolerant view of a historical debate record
// (such as the reported outcomes of the original Python prototype). Unknown
// fields are preserved in Extra so reading and re-saving is lossless.
type LegacySummary struct {
	DebateNumber int                        `json:"debate_number,omitempty"`
	ID           string                     `json:"id,omitempty"`
	Motion       string                     `json:"motion,omitempty"`
	Status       string                     `json:"status,omitempty"`
	Winner       string                     `json:"winner,omitempty"`
	Raw          json.RawMessage            `json:"-"`
	Extra        map[string]json.RawMessage `json:"-"`
}

var legacySummaryKnown = jsonFieldNames(LegacySummary{})

// ParseLegacySummary reads a historical record preserving every unknown
// top-level field. Marshal re-emits all original fields plus any updates.
func ParseLegacySummary(data []byte) (*LegacySummary, error) {
	var l LegacySummary
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, err
	}
	extras, err := splitExtras(data, legacySummaryKnown)
	if err != nil {
		return nil, err
	}
	l.Extra = extras
	l.Raw = append(json.RawMessage(nil), data...)
	return &l, nil
}

// MarshalJSON re-emits the parsed record with every original field preserved
// (including explicit nulls and unknown top-level fields). Known fields whose
// in-memory value was changed are written over the original values.
func (l LegacySummary) MarshalJSON() ([]byte, error) {
	if len(l.Raw) == 0 {
		type alias LegacySummary
		return json.Marshal(alias(l))
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(l.Raw, &m); err != nil {
		return nil, err
	}
	set := func(key string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		m[key] = b
		return nil
	}
	if l.DebateNumber != 0 {
		if err := set("debate_number", l.DebateNumber); err != nil {
			return nil, err
		}
	}
	if l.ID != "" {
		if err := set("id", l.ID); err != nil {
			return nil, err
		}
	}
	if l.Motion != "" {
		if err := set("motion", l.Motion); err != nil {
			return nil, err
		}
	}
	if l.Status != "" {
		if err := set("status", l.Status); err != nil {
			return nil, err
		}
	}
	if l.Winner != "" {
		if err := set("winner", l.Winner); err != nil {
			return nil, err
		}
	}
	for k, v := range l.Extra {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// LegacyFieldNames is exposed for compatibility tests.
func LegacyFieldNames() map[string]bool {
	out := map[string]bool{}
	for k := range legacySummaryKnown {
		out[k] = true
	}
	return out
}

// NormalizeLegacyID lowercases and trims a historical debate identifier.
func NormalizeLegacyID(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

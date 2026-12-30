package debate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"forum/internal/storage"
)

// Session file names inside sessions/<id>/.
const (
	configFileName = "config.json"
	stateFileName  = "state.json"
	lockFileName   = ".lock"
)

// Store persists sessions as directories of JSON files under a root folder.
type Store struct {
	Dir string
}

// NewStore creates a Store rooted at dir.
func NewStore(dir string) *Store { return &Store{Dir: dir} }

// SessionDir returns the directory of a session.
func (st *Store) SessionDir(id string) string { return filepath.Join(st.Dir, id) }

// Exists reports whether a session directory with config and state exists.
func (st *Store) Exists(id string) bool {
	if ValidateSessionID(id) != nil {
		return false
	}
	dir := st.SessionDir(id)
	return storage.Exists(filepath.Join(dir, configFileName)) && storage.Exists(filepath.Join(dir, stateFileName))
}

// ListIDs returns session ids sorted by name.
func (st *Store) ListIDs() ([]string, error) {
	entries, err := os.ReadDir(st.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if ValidateSessionID(e.Name()) != nil {
			continue
		}
		if storage.Exists(filepath.Join(st.Dir, e.Name(), configFileName)) {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// parsedState is the intermediate value used by recovery parsing.
type parsedState struct {
	state  State
	extras map[string]json.RawMessage
}

func jsonFieldNames(v any) map[string]bool {
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	keys := map[string]bool{}
	if t.Kind() != reflect.Struct {
		return keys
	}
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		if tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = t.Field(i).Name
		}
		keys[name] = true
	}
	return keys
}

func splitExtras(data []byte, known map[string]bool) (map[string]json.RawMessage, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	extras := map[string]json.RawMessage{}
	for k, v := range all {
		if !known[k] {
			extras[k] = v
		}
	}
	return extras, nil
}

func mergeExtras(knownJSON []byte, extras map[string]json.RawMessage) ([]byte, error) {
	if len(extras) == 0 {
		return knownJSON, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(knownJSON, &m); err != nil {
		return nil, err
	}
	for k, v := range extras {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return json.MarshalIndent(m, "", "  ")
}

var (
	configKnownKeys = jsonFieldNames(Config{})
	stateKnownKeys  = jsonFieldNames(State{})
)

// Load reads a session from disk, verifying the frozen config hash and
// validating structural invariants. If state.json is corrupt or invalid, it
// recovers from state.json.bak or a leftover atomic temp file.
func (st *Store) Load(id string) (*Session, error) {
	if err := ValidateSessionID(id); err != nil {
		// An id that cannot name a session directory cannot name an existing
		// session, so report it as not found (while keeping the detail).
		return nil, fmt.Errorf("%w: %v", ErrSessionNotFound, err)
	}
	dir := st.SessionDir(id)
	if !storage.Exists(dir) {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}

	cfgPath := filepath.Join(dir, configFileName)
	cfgDoc, recoveredCfg, cfgSrc, err := storage.RecoverJSON(cfgPath, func(data []byte) (struct {
		cfg    Config
		extras map[string]json.RawMessage
	}, error) {
		var out struct {
			cfg    Config
			extras map[string]json.RawMessage
		}
		if err := json.Unmarshal(data, &out.cfg); err != nil {
			return out, err
		}
		if err := validateLoadedConfig(out.cfg, id); err != nil {
			return out, err
		}
		extras, err := splitExtras(data, configKnownKeys)
		if err != nil {
			return out, err
		}
		out.extras = extras
		return out, nil
	})
	if err != nil {
		return nil, fmt.Errorf("load config for %s: %w", id, err)
	}

	statePath := filepath.Join(dir, stateFileName)
	stDoc, recoveredState, stateSrc, err := storage.RecoverJSON(statePath, func(data []byte) (parsedState, error) {
		var out parsedState
		if err := json.Unmarshal(data, &out.state); err != nil {
			return out, err
		}
		extras, err := splitExtras(data, stateKnownKeys)
		if err != nil {
			return out, err
		}
		out.extras = extras
		if err := ValidateState(&out.state, cfgDoc.cfg); err != nil {
			return out, err
		}
		return out, nil
	})
	if err != nil {
		return nil, fmt.Errorf("load state for %s: %w", id, err)
	}

	s := &Session{
		Config:       cfgDoc.cfg,
		State:        stDoc.state,
		dir:          dir,
		configExtras: cfgDoc.extras,
		stateExtras:  stDoc.extras,
	}
	if recoveredCfg || recoveredState {
		from := cfgSrc
		if recoveredState {
			from = stateSrc
		}
		at := time.Now().UTC().Format(time.RFC3339)
		s.State.AddAudit(at, "recovery", "recovered from "+filepath.Base(from))
		s.State.UpdatedAt = at
		if err := st.SaveState(s); err != nil {
			return nil, fmt.Errorf("persist recovery audit for %s: %w", id, err)
		}
	}
	return s, nil
}

// SaveState atomically persists state.json, preserving unknown top-level
// fields that were present in a historical/imported record.
func (st *Store) SaveState(s *Session) error {
	if s.dir == "" {
		return errors.New("session has no directory; use Store.Create or Store.Load")
	}
	raw, err := json.MarshalIndent(s.State, "", "  ")
	if err != nil {
		return err
	}
	raw, err = mergeExtras(raw, s.stateExtras)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return storage.WriteBytesAtomic(filepath.Join(s.dir, stateFileName), raw)
}

// SaveConfig writes config.json. Configs are written once at creation; this
// method exists for imports and tests.
func (st *Store) SaveConfig(s *Session) error {
	if s.dir == "" {
		return errors.New("session has no directory")
	}
	raw, err := json.MarshalIndent(s.Config, "", "  ")
	if err != nil {
		return err
	}
	raw, err = mergeExtras(raw, s.configExtras)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return storage.WriteBytesAtomic(filepath.Join(s.dir, configFileName), raw)
}

// create writes a brand new session directory. It refuses to overwrite an
// existing session.
func (st *Store) create(cfg Config, state State, cfgExtras, stateExtras map[string]json.RawMessage) (*Session, error) {
	dir := st.SessionDir(cfg.SessionID)
	if storage.Exists(filepath.Join(dir, stateFileName)) || storage.Exists(filepath.Join(dir, configFileName)) {
		return nil, fmt.Errorf("%w: %s", ErrSessionExists, cfg.SessionID)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Session{
		Config:       cfg,
		State:        state,
		dir:          dir,
		configExtras: cfgExtras,
		stateExtras:  stateExtras,
	}
	if err := st.SaveConfig(s); err != nil {
		return nil, err
	}
	if err := st.SaveState(s); err != nil {
		return nil, err
	}
	return s, nil
}

// Lock acquires the per-session advisory file lock.
func (st *Store) Lock(id string) (*storage.FileLock, error) {
	return storage.AcquireLock(filepath.Join(st.SessionDir(id), lockFileName))
}

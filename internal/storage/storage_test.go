package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriteJSONAtomicAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "value.json")

	type doc struct {
		N int    `json:"n"`
		S string `json:"s"`
	}
	if err := WriteJSON(path, doc{N: 1, S: "first"}); err != nil {
		t.Fatalf("WriteJSON first: %v", err)
	}
	if Exists(path + ".bak") {
		t.Fatal("backup should not exist after first write")
	}
	var got doc
	if err := ReadJSON(path, &got); err != nil || got.N != 1 || got.S != "first" {
		t.Fatalf("ReadJSON first = %+v, %v", got, err)
	}

	if err := WriteJSON(path, doc{N: 2, S: "second"}); err != nil {
		t.Fatalf("WriteJSON second: %v", err)
	}
	if !Exists(path + ".bak") {
		t.Fatal("backup not created on second write")
	}
	var bak doc
	if err := ReadJSON(path+".bak", &bak); err != nil || bak.N != 1 || bak.S != "first" {
		t.Fatalf("backup = %+v, %v; want first version", bak, err)
	}
	if err := ReadJSON(path, &got); err != nil || got.N != 2 {
		t.Fatalf("primary after second write = %+v, %v", got, err)
	}

	// No temp files may be left behind after successful atomic writes.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}

	// A corrupt (non-JSON) primary is never rotated into .bak: the last valid
	// backup is preserved.
	if err := os.WriteFile(path, []byte("corrupt not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, doc{N: 3, S: "third"}); err != nil {
		t.Fatalf("WriteJSON over corrupt primary: %v", err)
	}
	if err := ReadJSON(path+".bak", &bak); err != nil || bak.N != 1 {
		t.Fatalf("backup overwritten by corrupt primary: %+v, %v", bak, err)
	}
}

func TestWriteBytesAtomicContentExact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.bin")
	data := []byte("hello\x00world\n")
	if err := WriteBytesAtomic(path, data); err != nil {
		t.Fatalf("WriteBytesAtomic: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(data) {
		t.Fatalf("content = %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("permissions = %o, want 644", perm)
	}
}

func TestRecoverJSONOrderingAndRestore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	parse := func(b []byte) (map[string]any, error) {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		if _, ok := m["v"]; !ok {
			return nil, errors.New("missing v")
		}
		return m, nil
	}

	// Only primary exists and is valid -> no recovery.
	_ = os.WriteFile(path, []byte(`{"v":1}`), 0o644)
	m, recovered, src, err := RecoverJSON(path, parse)
	if err != nil || recovered || src != path || m["v"] != float64(1) {
		t.Fatalf("primary valid: m=%v recovered=%v src=%s err=%v", m, recovered, src, err)
	}

	// Primary corrupt, backup valid -> recover from backup and restore primary.
	_ = os.WriteFile(path, []byte(`{broken`), 0o644)
	_ = os.WriteFile(path+".bak", []byte(`{"v":2}`), 0o644)
	m, recovered, src, err = RecoverJSON(path, parse)
	if err != nil || !recovered || src != path+".bak" || m["v"] != float64(2) {
		t.Fatalf("backup recovery: m=%v recovered=%v src=%s err=%v", m, recovered, src, err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != `{"v":2}` {
		t.Fatalf("primary not restored from backup: %q", restored)
	}
	// After restore, the next call finds a valid primary and does not recover.
	if _, rec, _, err := RecoverJSON(path, parse); err != nil || rec {
		t.Fatalf("second recovery call: recovered=%v err=%v", rec, err)
	}

	// Primary and backup parse as JSON but fail validation; temp files are
	// tried newest first and one that fails validation is skipped.
	_ = os.WriteFile(path, []byte(`{"nov":0}`), 0o644)
	_ = os.WriteFile(path+".bak", []byte(`{"also":"invalid"}`), 0o644)
	older := filepath.Join(dir, ".state.json.tmp-older")
	newer := filepath.Join(dir, ".state.json.tmp-newer")
	// A valid older temp and an invalid newer temp: older must win because
	// the newer fails validation.
	_ = os.WriteFile(older, []byte(`{"v":"older-valid"}`), 0o644)
	_ = os.WriteFile(newer, []byte(`{"v":3,"invalid":true}`), 0o644)
	// Make invalid newer have a newer mtime than older.
	now := time.Now()
	_ = os.Chtimes(older, now.Add(-time.Hour), now.Add(-time.Hour))
	_ = os.Chtimes(newer, now, now)
	// parse only validates presence of "v"; mark invalid newer via sentinel.
	parseStrict := func(b []byte) (map[string]any, error) {
		m, err := parse(b)
		if err != nil {
			return nil, err
		}
		if _, bad := m["invalid"]; bad {
			return nil, errors.New("sentinel invalid")
		}
		return m, nil
	}
	m, recovered, src, err = RecoverJSON(path, parseStrict)
	if err != nil || !recovered || src != older || m["v"] != "older-valid" {
		t.Fatalf("temp recovery: m=%v recovered=%v src=%s err=%v", m, recovered, src, err)
	}
	// Both temps can be candidates; ordering should be newest-first.
	cands := Candidates(path)
	if len(cands) < 2 {
		t.Fatalf("expected candidates, got %d", len(cands))
	}

	// All candidates invalid -> ErrNoValidCandidate.
	_ = os.WriteFile(path, []byte(`nope`), 0o644)
	_ = os.Remove(path + ".bak")
	_ = os.Remove(older)
	_ = os.Remove(newer)
	if _, _, _, err := RecoverJSON(path, parse); !errors.Is(err, ErrNoValidCandidate) {
		t.Fatalf("no valid candidates: got %v, want ErrNoValidCandidate", err)
	}
	// Missing file at all -> ErrNoValidCandidate.
	if _, _, _, err := RecoverJSON(filepath.Join(dir, "absent.json"), parse); !errors.Is(err, ErrNoValidCandidate) {
		t.Fatalf("missing file: got %v, want ErrNoValidCandidate", err)
	}
}

func TestCandidatesNewestTempFirst(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	_ = os.WriteFile(path, []byte(`{}`), 0o644)
	_ = os.WriteFile(path+".bak", []byte(`{}`), 0o644)
	a := filepath.Join(dir, ".s.json.tmp-a")
	b := filepath.Join(dir, ".s.json.tmp-b")
	_ = os.WriteFile(a, []byte(`{"which":"a"}`), 0o644)
	_ = os.WriteFile(b, []byte(`{"which":"b"}`), 0o644)
	base := time.Now()
	_ = os.Chtimes(a, base.Add(-time.Minute), base.Add(-time.Minute))
	_ = os.Chtimes(b, base, base)
	cands := Candidates(path)
	if len(cands) != 4 {
		t.Fatalf("candidates = %d, want 4", len(cands))
	}
	if !cands[0].Primary || !cands[1].Backup {
		t.Fatalf("expected primary then backup first: %+v", cands[:2])
	}
	if !cands[2].TempFile || cands[2].Path != b || cands[3].Path != a {
		t.Fatalf("temp candidates not newest-first: %+v", cands[2:])
	}
}

func TestFileLockSerializes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".lock")

	first, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("AcquireLock first: %v", err)
	}
	acquired := make(chan *FileLock, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		l, err := AcquireLock(path)
		if err != nil {
			t.Errorf("AcquireLock second: %v", err)
			return
		}
		acquired <- l
	}()

	select {
	case <-acquired:
		t.Fatal("second lock acquired while first was held")
	case <-time.After(80 * time.Millisecond):
	}
	if err := first.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	select {
	case l := <-acquired:
		_ = l.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("second lock not acquired after release")
	}
	wg.Wait()

	// Released lock is idempotent and nil-safe.
	if err := first.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}
	var nilLock *FileLock
	if err := nilLock.Release(); err != nil {
		t.Fatalf("nil Release: %v", err)
	}
}

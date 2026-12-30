// Package storage provides crash-safe JSON file persistence built only on
// the standard library: atomic temp-file + fsync + rename writes, a previous
// good .bak copy, recovery from leftover temp files, and advisory file locks.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// WriteJSON marshals v with indentation and writes it atomically.
func WriteJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", path, err)
	}
	data = append(data, '\n')
	return WriteBytesAtomic(path, data)
}

// WriteBytesAtomic writes data to a temp file in the same directory, fsyncs
// it, keeps a backup of the previous valid file at path+".bak", and renames
// the temp file over path. A crash never leaves a partially written path.
func WriteBytesAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Keep the last valid file as a backup before overwriting it.
	if prev, err := os.ReadFile(path); err == nil && json.Valid(prev) {
		_ = writeFileSynced(path+".bak", prev)
	}
	return writeFileAtomic(path, data)
}

// writeFileAtomic writes data via temp file + fsync + rename without
// touching an existing .bak file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	base := filepath.Base(path)
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	syncDir(dir)
	return nil
}

func writeFileSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// RestorePrimary writes data to path atomically without rotating .bak. Used
// when recovering path from its backup or from a leftover temp file.
func RestorePrimary(path string, data []byte) error {
	return writeFileAtomic(path, data)
}

// Candidate is one possible source of a JSON document, in priority order.
type Candidate struct {
	Path     string
	Data     []byte
	Primary  bool
	Backup   bool
	TempFile bool
}

// Candidates returns the primary file (if readable), its .bak backup (if
// readable), and any leftover temp files from interrupted writes, newest
// first. Callers unmarshal and validate each candidate in order.
func Candidates(path string) []Candidate {
	var out []Candidate
	if data, err := os.ReadFile(path); err == nil {
		out = append(out, Candidate{Path: path, Data: data, Primary: true})
	}
	if data, err := os.ReadFile(path + ".bak"); err == nil && len(data) > 0 {
		out = append(out, Candidate{Path: path + ".bak", Data: data, Backup: true})
	}
	dir := filepath.Dir(path)
	prefix := "." + filepath.Base(path) + ".tmp-"
	if entries, err := os.ReadDir(dir); err == nil {
		type tmpEntry struct {
			name string
			mod  int64
		}
		var tmps []tmpEntry
		for _, e := range entries {
			if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			tmps = append(tmps, tmpEntry{name: e.Name(), mod: info.ModTime().UnixNano()})
		}
		sort.Slice(tmps, func(i, j int) bool {
			if tmps[i].mod != tmps[j].mod {
				return tmps[i].mod > tmps[j].mod
			}
			return tmps[i].name > tmps[j].name
		})
		for _, t := range tmps {
			p := filepath.Join(dir, t.name)
			if data, err := os.ReadFile(p); err == nil {
				out = append(out, Candidate{Path: p, Data: data, TempFile: true})
			}
		}
	}
	return out
}

// ReadJSON reads and unmarshals path without recovery.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

// ErrNoValidCandidate is returned when neither the primary file nor any
// backup/temp candidate parses and validates.
var ErrNoValidCandidate = errors.New("no valid state file or recovery candidate")

// RecoverJSON tries the primary file, its .bak and leftover temp files in
// order. parse receives the raw bytes and returns the unmarshaled value and
// an error; the first candidate with a nil error wins. If the winning
// candidate is not the primary file, path is restored atomically from it.
// It returns whether a recovery occurred and from which path.
func RecoverJSON[T any](path string, parse func([]byte) (T, error)) (T, bool, string, error) {
	var zero T
	cands := Candidates(path)
	if len(cands) == 0 {
		return zero, false, "", fmt.Errorf("%w: %s", ErrNoValidCandidate, path)
	}
	var firstErr error
	for _, c := range cands {
		v, err := parse(c.Data)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !c.Primary {
			if rerr := RestorePrimary(path, c.Data); rerr != nil {
				return v, true, c.Path, fmt.Errorf("recovered from %s but could not restore %s: %w", c.Path, path, rerr)
			}
			return v, true, c.Path, nil
		}
		return v, false, c.Path, nil
	}
	if firstErr == nil {
		firstErr = errors.New("all candidates failed to parse")
	}
	return zero, false, "", fmt.Errorf("%w: %v", ErrNoValidCandidate, firstErr)
}

// FileLock is an advisory exclusive lock on a lock file. It protects session
// mutations both across goroutines (in combination with the engine mutex)
// and across processes.
type FileLock struct {
	f *os.File
}

// AcquireLock blocks until an exclusive flock is held on path.
func AcquireLock(path string) (*FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &FileLock{f: f}, nil
}

// Release unlocks and closes the lock file.
func (l *FileLock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err1 := syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	err2 := l.f.Close()
	l.f = nil
	if err1 != nil {
		return err1
	}
	return err2
}

// Exists reports whether path exists.
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/bc-aeps-agent-till-commission/internal/till"
)

// Store keeps the till's append-only log in memory and on disk in one plain
// JSON file.
//
// There is no database and no server. The file sits wherever the operator
// points -data at, so it can live in a folder that is already being backed up.
// Writes go to a temporary file in the same directory and are then renamed over
// the old one, so a crash, a full disk or a closed laptop leaves the previous
// good file intact rather than half of a new one.
//
// THE FILE IS NOT TAMPER-EVIDENT and this tool never says it is. There is no
// hash chain here. Anybody who can read the file can edit it with a text
// editor; what the tool does guarantee is that nothing IT does ever edits or
// deletes an entry, and that an inconsistency introduced from outside is
// reported by name when the log is replayed.
type Store struct {
	mu     sync.RWMutex
	path   string
	ledger *till.Ledger
}

// OpenStore loads the data file, or starts an empty log if there is not one
// yet. It does not create the file until something is saved, so running the
// tool to look at it leaves nothing behind.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, ledger: till.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	loaded := till.New()
	if err := json.Unmarshal(raw, loaded); err != nil {
		// A parse failure stops the tool rather than starting an empty till:
		// an empty till on top of a file full of somebody's transactions is
		// the worst possible answer.
		return nil, fmt.Errorf("the data file %s is not valid JSON, so this tool will not start on top of it: %w", absolute, err)
	}
	loaded.Normalise()
	s.ledger = loaded
	return s, nil
}

// Path is where the data file lives, printed at startup and shown in the
// interface so the operator always knows which file they are writing to.
func (s *Store) Path() string { return s.path }

// Read runs fn against the ledger under a read lock.
func (s *Store) Read(fn func(l *till.Ledger)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.ledger)
}

// Write runs fn against the ledger under a write lock and saves the file if fn
// succeeds. Nothing is saved if fn fails, and the domain validates every entry
// before it is appended, so a rejected entry leaves memory untouched too.
func (s *Store) Write(fn func(l *till.Ledger) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.ledger); err != nil {
		return err
	}
	return s.save()
}

// save writes the data file atomically: a temporary file in the same
// directory, flushed to disk, then renamed over the target.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.ledger, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the till: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// This file holds a record of other people's money passing over a counter.
	// It is readable by its owner and nobody else.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/bc-aeps-agent-till-commission/internal/till"
)

func TestStoreRoundTripAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "till.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Fatal("opening a till must not create the file until something is saved")
	}

	now := time.Date(2026, time.December, 15, 9, 0, 0, 0, time.UTC)
	if err := store.Write(func(l *till.Ledger) error {
		if _, err := l.Append(till.Entry{Kind: till.CashTopUp, AmountPaise: 500000}, now); err != nil {
			return err
		}
		_, err := l.Append(till.Entry{Kind: till.FloatTopUp, AmountPaise: 500000}, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	// This file records other people's money. Owner only.
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("data file mode = %o, want 600", mode)
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	var cash, float int64
	reopened.Read(func(l *till.Ledger) {
		state := l.Replay()
		cash, float = state.CashPaise, state.FloatPaise
	})
	if cash != 500000 || float != 500000 {
		t.Fatalf("reloaded balances = %d / %d", cash, float)
	}
}

// A refused entry must leave both the file and memory exactly as they were.
func TestARefusedEntryChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "till.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.December, 15, 9, 0, 0, 0, time.UTC)
	if err := store.Write(func(l *till.Ledger) error {
		_, err := l.Append(till.Entry{Kind: till.CashTopUp, AmountPaise: 500000}, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// No e-value, so this one cannot be recorded.
	if err := store.Write(func(l *till.Ledger) error {
		_, err := l.Append(till.Entry{Kind: till.AePSDeposit, AmountPaise: 100000}, now)
		return err
	}); err == nil {
		t.Fatal("should have been refused")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("a refused entry must not touch the data file")
	}
	store.Read(func(l *till.Ledger) {
		if len(l.Entries) != 1 {
			t.Fatalf("a refused entry must not reach memory either: %d entries", len(l.Entries))
		}
	})
}

// A data file that will not parse stops the tool. Starting an empty till on top
// of a file full of somebody's transactions is the worst possible answer.
func TestABrokenDataFileStopsTheTool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "till.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Fatal("a broken data file must stop the tool, not be started over")
	}

	// An empty file, on the other hand, is simply a till nobody has used yet.
	empty := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(empty); err != nil {
		t.Fatalf("an empty file is an unused till: %v", err)
	}
}

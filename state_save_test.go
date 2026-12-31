package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStateRejectsStaleCredentialWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	read := func() *State {
		t.Helper()
		st, err := loadStateFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	// Two first-time setups may both observe a missing file.
	first, second := read(), read()
	first.SS = testSingleSS(22222)
	if err := first.saveLocked(path); err != nil {
		t.Fatal(err)
	}
	if err := second.saveLocked(path); err == nil {
		t.Fatal("an older session replaced the initial configuration")
	}

	// Another menu rotates a password while the first one is open.
	other := read()
	old := first.SS.Password
	other.SS.Password = newSSPassword(other.SS.Method)
	if err := other.saveLocked(path); err != nil {
		t.Fatal(err)
	}
	other.Disguise.Seed = 42
	if err := other.saveLocked(path); err != nil {
		t.Fatalf("same session could not save a second change: %v", err)
	}
	first.Disguise.Seed = 123
	err := first.saveLocked(path)
	if err == nil || strings.Contains(err.Error(), old) || strings.Contains(err.Error(), other.SS.Password) {
		t.Fatal("stale state accepted or credential leaked in error")
	}
	got := read()
	if got.SS == nil || got.SS.Password != other.SS.Password || got.Disguise.Seed != 42 {
		t.Fatal("stale menu restored revoked credentials or lost a later change")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.MarshalIndent(&State{SS: other.SS, Disguise: other.Disguise}, "", "  ")
	if err != nil || !bytes.Equal(body, want) {
		t.Fatal("state revision leaked into persisted data")
	}
}

func TestStateRejectsMissingOrDamagedSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st := &State{SS: testSingleSS(22222)}
	if err := st.saveLocked(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.saveLocked(path); err == nil {
		t.Fatal("silently replaced damaged state")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := st.saveLocked(path); err == nil {
		t.Fatal("restored a removed state file")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := st.saveLocked(path); err == nil {
		t.Fatal("failed to read the current state but allowed the write")
	}
}

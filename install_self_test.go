package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSelfKeepsExistingBinary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dun")
	source := filepath.Join(dir, "download")
	if err := os.WriteFile(target, []byte("helper.5"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("new version"), 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Link(target, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, alias} {
		if err := installSelf(path, target); err != nil {
			t.Fatal(err)
		}
	}
	if err := installSelf(source, target); err == nil || !strings.Contains(err.Error(), "dun upgrade") {
		t.Fatal("external binary did not direct the administrator to the installed updater")
	}
	original, err := os.Stat(alias)
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(target)
	if err != nil || !os.SameFile(original, current) {
		t.Fatal("replaced installed binary")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "helper.5" {
		t.Fatal("modified installed binary")
	}
}

func TestInstallSelfExclusivePublication(t *testing.T) {
	source := filepath.Join(t.TempDir(), "download")
	if err := os.WriteFile(source, []byte("first installation"), 0700); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "dun")
	start := make(chan struct{})
	results := make(chan error, 8)
	for range cap(results) {
		go func() {
			<-start
			results <- installSelf(source, target)
		}()
	}
	close(start)
	succeeded := 0
	for range cap(results) {
		if err := <-results; err == nil {
			succeeded++
		} else if !strings.Contains(err.Error(), "dun upgrade") {
			t.Error(err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("got %d successful installations, want one", succeeded)
	}
	if err := os.WriteFile(source, []byte("changed download"), 0700); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "first installation" {
		t.Fatal("installed binary is incomplete or still linked to the download")
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0755 {
		t.Fatal("installed binary must be executable with mode 0755")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("temporary installation files left behind")
	}
}

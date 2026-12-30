package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveStoragePathsOverride(t *testing.T) {
	root := filepath.Join(t.TempDir(), "portable-data")
	paths, err := ResolveStoragePaths(root)
	if err != nil {
		t.Fatalf("ResolveStoragePaths(override) error = %v", err)
	}
	if paths.DataDir != root {
		t.Fatalf("DataDir = %q, want %q", paths.DataDir, root)
	}
	if paths.DBPath != filepath.Join(root, "hostshare.db") {
		t.Fatalf("DBPath = %q, want %q", paths.DBPath, filepath.Join(root, "hostshare.db"))
	}
	if paths.TSNetStateDir != filepath.Join(root, "tsnet") {
		t.Fatalf("TSNetStateDir = %q, want %q", paths.TSNetStateDir, filepath.Join(root, "tsnet"))
	}
	if paths.ThumbCacheDir != filepath.Join(root, "cache", "thumbs") {
		t.Fatalf("ThumbCacheDir = %q, want %q", paths.ThumbCacheDir, filepath.Join(root, "cache", "thumbs"))
	}
}

func TestResolveStoragePathsDefaultUsesOSDirs(t *testing.T) {
	paths, err := ResolveStoragePaths("")
	if err != nil {
		t.Fatalf("ResolveStoragePaths(\"\") error = %v", err)
	}
	if filepath.Base(paths.DataDir) != "HostShare" {
		t.Fatalf("expected DataDir to end in HostShare, got %q", paths.DataDir)
	}
	if !strings.HasSuffix(paths.ThumbCacheDir, filepath.Join("HostShare", "thumbs")) {
		t.Fatalf("expected ThumbCacheDir to end in HostShare/thumbs, got %q", paths.ThumbCacheDir)
	}
}

func TestMigrateLegacyStateOneTimeAndNonDestructive(t *testing.T) {
	legacyDir := filepath.Join(t.TempDir(), "legacy")
	if err := os.MkdirAll(filepath.Join(legacyDir, ".hostshare-tsnet"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "hostshare.db"), []byte("legacy-db-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "hostshare.db-wal"), []byte("legacy-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, ".hostshare-tsnet", "tailscaled.state"), []byte("node-key"), 0o600); err != nil {
		t.Fatal(err)
	}

	targetRoot := filepath.Join(t.TempDir(), "permanent")
	target, err := ResolveStoragePaths(targetRoot)
	if err != nil {
		t.Fatal(err)
	}

	actions, err := MigrateLegacyState(target, legacyDir)
	if err != nil {
		t.Fatalf("MigrateLegacyState error = %v", err)
	}
	if len(actions) != 2 {
		t.Fatalf("expected 2 migration actions, got %d (%v)", len(actions), actions)
	}

	gotDB, err := os.ReadFile(target.DBPath)
	if err != nil || string(gotDB) != "legacy-db-bytes" {
		t.Fatalf("migrated DB mismatch: %q, err=%v", string(gotDB), err)
	}
	gotWAL, err := os.ReadFile(target.DBPath + "-wal")
	if err != nil || string(gotWAL) != "legacy-wal" {
		t.Fatalf("migrated WAL mismatch: %q, err=%v", string(gotWAL), err)
	}
	gotTSNet, err := os.ReadFile(filepath.Join(target.TSNetStateDir, "tailscaled.state"))
	if err != nil || string(gotTSNet) != "node-key" {
		t.Fatalf("migrated tsnet state mismatch: %q, err=%v", string(gotTSNet), err)
	}

	// Modify target DB and re-run migration; existing permanent state must never be overwritten.
	if err := os.WriteFile(target.DBPath, []byte("new-permanent-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	actions2, err := MigrateLegacyState(target, legacyDir)
	if err != nil {
		t.Fatalf("second MigrateLegacyState error = %v", err)
	}
	if len(actions2) != 0 {
		t.Fatalf("expected no migrations on second run, got %v", actions2)
	}
	gotDB2, _ := os.ReadFile(target.DBPath)
	if string(gotDB2) != "new-permanent-db" {
		t.Fatalf("existing permanent DB was overwritten: %q", string(gotDB2))
	}
}

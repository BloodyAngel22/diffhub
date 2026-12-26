package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// newTestEnv points the configuration at a temporary directory so tests never
// touch the user's real configuration.
func newTestEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "diffhub", "config.json")
}

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadFirstLaunchMissingFile(t *testing.T) {
	newTestEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("first launch must not fail, got error: %v", err)
	}
	if len(cfg.Repositories) != 0 {
		t.Fatalf("expected empty repository list, got %d entries", len(cfg.Repositories))
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := newTestEnv(t)
	cfg := Config{Repositories: []Repository{
		{Path: "/home/user/projects/pushpop", Selected: true},
		{Path: "/home/user/my repo with spaces", Selected: false},
	}}

	if err := Save(cfg); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file was not created: %v", err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if len(loaded.Repositories) != 2 {
		t.Fatalf("expected 2 repositories, got %d", len(loaded.Repositories))
	}
	if loaded.Repositories[0].Path != "/home/user/projects/pushpop" || !loaded.Repositories[0].Selected {
		t.Errorf("first repository mismatch: %+v", loaded.Repositories[0])
	}
	if loaded.Repositories[1].Path != "/home/user/my repo with spaces" || loaded.Repositories[1].Selected {
		t.Errorf("second repository mismatch: %+v", loaded.Repositories[1])
	}
}

func TestSelectionPersistenceAndOrder(t *testing.T) {
	newTestEnv(t)
	cfg := Config{Repositories: []Repository{
		{Path: "/repos/alpha", Selected: false},
		{Path: "/repos/beta", Selected: true},
		{Path: "/repos/gamma", Selected: true},
	}}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	// Order must be preserved.
	want := []string{"/repos/alpha", "/repos/beta", "/repos/gamma"}
	for i, r := range loaded.Repositories {
		if r.Path != want[i] {
			t.Errorf("order broken at %d: got %s, want %s", i, r.Path, want[i])
		}
	}

	sel := loaded.Selected()
	if len(sel) != 2 || sel[0].Path != "/repos/beta" || sel[1].Path != "/repos/gamma" {
		t.Errorf("selected repositories mismatch: %+v", sel)
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	path := newTestEnv(t)
	writeConfigFile(t, path, "{not valid json")

	_, err := Load()
	if err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("error must wrap ErrInvalid, got: %v", err)
	}

	// The invalid file must not be silently overwritten.
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != "{not valid json" {
		t.Error("invalid configuration file was overwritten")
	}
}

func TestAddDuplicateRepository(t *testing.T) {
	cfg := Config{}
	if !cfg.Add("/repos/alpha", true) {
		t.Fatal("first add must succeed")
	}
	if cfg.Add("/repos/alpha", false) {
		t.Error("duplicate add must be rejected")
	}
	if len(cfg.Repositories) != 1 {
		t.Errorf("expected 1 repository, got %d", len(cfg.Repositories))
	}
}

func TestPathsContainingSpaces(t *testing.T) {
	path := newTestEnv(t)
	cfg := Config{Repositories: []Repository{
		{Path: "/home/user/my project with spaces", Selected: true},
	}}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file not created: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Repositories[0].Path != "/home/user/my project with spaces" {
		t.Errorf("path with spaces mismatch: %q", loaded.Repositories[0].Path)
	}
}

func TestSaveAtomicReplacesFile(t *testing.T) {
	path := newTestEnv(t)
	if err := Save(Config{Repositories: []Repository{{Path: "/a", Selected: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := Save(Config{Repositories: []Repository{{Path: "/b", Selected: false}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Repositories) != 1 || loaded.Repositories[0].Path != "/b" {
		t.Errorf("save did not replace previous content: %+v", loaded.Repositories)
	}

	// No temporary files left behind.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("temporary config file left behind: %s", e.Name())
		}
	}
}

func TestRemoveAndToggle(t *testing.T) {
	cfg := Config{Repositories: []Repository{
		{Path: "/a", Selected: true},
		{Path: "/b", Selected: false},
		{Path: "/c", Selected: false},
	}}
	cfg.Remove(1)
	if len(cfg.Repositories) != 2 || cfg.Repositories[1].Path != "/c" {
		t.Fatalf("remove produced wrong list: %+v", cfg.Repositories)
	}
	cfg.Toggle(0)
	if cfg.Repositories[0].Selected {
		t.Error("toggle must flip selection")
	}
}

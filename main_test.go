package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"diffhub/internal/config"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}
	return dir
}

func TestCLIAddWithAndWithoutGroup(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)

	repoA := initTempGitRepo(t)
	repoB := initTempGitRepo(t)

	// Add without group (default selected = true).
	if code := runAdd([]string{repoA}); code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}

	// Create group in config and register second repo into it via --group.
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	g, err := cfg.CreateGroup("Mobivion")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	// Test relative path resolution via "." from inside repoB.
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repoB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	if code := runAdd([]string{".", "--group", "Mobivion"}); code != 0 {
		t.Fatalf("expected exit 0 for relative add with group, got %d", code)
	}

	loaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Repositories) != 2 {
		t.Fatalf("expected 2 repos, got %d", len(loaded.Repositories))
	}
	if loaded.Repositories[0].Path != repoA || !loaded.Repositories[0].Selected || loaded.Repositories[0].GroupID != "" {
		t.Errorf("repoA mismatch: %+v", loaded.Repositories[0])
	}
	if loaded.Repositories[1].Path != repoB || !loaded.Repositories[1].Selected || loaded.Repositories[1].GroupID != g.ID {
		t.Errorf("repoB mismatch: %+v", loaded.Repositories[1])
	}
}

func TestCLIAddMissingGroupFailsWithoutCreatingGroup(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	repo := initTempGitRepo(t)

	if code := runAdd([]string{repo, "--group", "DoesNotExist"}); code == 0 {
		t.Fatal("expected nonzero exit when requested group does not exist")
	}

	loaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Groups) != 0 {
		t.Errorf("missing group must not be created silently, got %+v", loaded.Groups)
	}
	if len(loaded.Repositories) != 0 {
		t.Errorf("repository must not be added when group is missing, got %+v", loaded.Repositories)
	}
}

func TestCLIAddDuplicateAndInvalidConfig(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgDir)
	repo := initTempGitRepo(t)

	if code := runAdd([]string{repo}); code != 0 {
		t.Fatalf("first add must succeed, got %d", code)
	}
	if code := runAdd([]string{repo}); code == 0 {
		t.Fatal("duplicate add must fail")
	}

	// Corrupt config must not be overwritten.
	cfgPath := filepath.Join(cfgDir, "diffhub", "config.json")
	if err := os.WriteFile(cfgPath, []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := runAdd([]string{repo}); code == 0 {
		t.Fatal("invalid config must fail")
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "{bad json" {
		t.Errorf("invalid config was modified: %q", string(data))
	}
}

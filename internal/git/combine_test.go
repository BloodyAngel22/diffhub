package git

import (
	"path/filepath"
	"strings"
	"testing"
)

func fakeDiff(root, name, patch string) RepoDiff {
	return RepoDiff{
		RepoInfo: RepoInfo{
			Root:   root,
			Name:   name,
			Branch: "main",
			Head:   "a1b2c3d",
		},
		Patch: patch,
	}
}

func TestCombineMultipleRepositories(t *testing.T) {
	diffs := []RepoDiff{
		fakeDiff("/r/backend", "backend", "diff --git a/example.php b/example.php\n+first\n"),
		fakeDiff("/r/monorepo", "monorepo", "diff --git a/example.go b/example.go\n+second\n"),
	}

	combined := Combine(diffs)

	// Every repository must be introduced by its header.
	if !strings.Contains(combined, "# Repository: backend\n# Branch: main\n# HEAD: a1b2c3d") {
		t.Errorf("missing backend header:\n%s", combined)
	}
	if !strings.Contains(combined, "# Repository: monorepo\n# Branch: main\n# HEAD: a1b2c3d") {
		t.Errorf("missing monorepo header:\n%s", combined)
	}

	// Patches must stay complete and in configuration order.
	first := strings.Index(combined, "+first")
	second := strings.Index(combined, "+second")
	if first < 0 || second < 0 || first > second {
		t.Errorf("patches missing or out of order:\n%s", combined)
	}

	// No Markdown fences or colors.
	if strings.Contains(combined, "```") || strings.Contains(combined, "\x1b[") {
		t.Errorf("combined output contains fences or escape codes")
	}
}

func TestCombineSkipsRepositoriesWithoutChanges(t *testing.T) {
	diffs := []RepoDiff{
		fakeDiff("/r/clean", "clean", ""),
		fakeDiff("/r/dirty", "dirty", "diff --git a/f b/f\n+change\n"),
	}

	combined := Combine(diffs)
	if strings.Contains(combined, "# Repository: clean") {
		t.Errorf("unchanged repository must be skipped:\n%s", combined)
	}
	if !strings.Contains(combined, "# Repository: dirty") {
		t.Errorf("changed repository missing:\n%s", combined)
	}
}

func TestCombineNoChangesAtAll(t *testing.T) {
	diffs := []RepoDiff{
		fakeDiff("/r/a", "a", ""),
		fakeDiff("/r/b", "b", ""),
	}
	if got := Combine(diffs); got != "" {
		t.Errorf("expected empty result, got:\n%s", got)
	}
}

func TestCombineDeterministicOrder(t *testing.T) {
	diffs := []RepoDiff{
		fakeDiff("/r/alpha", "alpha", "diff --git a/1 b/1\n+1\n"),
		fakeDiff("/r/beta", "beta", "diff --git a/2 b/2\n+2\n"),
	}
	first := Combine(diffs)
	second := Combine(diffs)
	if first != second {
		t.Errorf("combine is not deterministic")
	}
}

func TestCollectAllStopsAtFirstFailure(t *testing.T) {
	ok := newRepo(t) // a real repository that collects fine
	bad := t.TempDir()

	diffs, err := CollectAll([]string{ok, bad})
	if err == nil {
		t.Fatal("expected an error for the invalid repository")
	}
	if diffs != nil {
		t.Errorf("no partial result may be returned, got %d diffs", len(diffs))
	}
	if !strings.Contains(err.Error(), filepath.Base(bad)) {
		t.Errorf("error must name the failing repository: %v", err)
	}
}

func TestCollectAllSuccess(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "committed.txt", "changed\n")

	diffs, err := CollectAll([]string{repo})
	if err != nil {
		t.Fatalf("collect all failed: %v", err)
	}
	if len(diffs) != 1 || diffs[0].Patch == "" {
		t.Fatalf("unexpected result: %+v", diffs)
	}
	if diffs[0].ChangedPaths == nil {
		t.Error("ChangedPaths must be populated")
	}
}

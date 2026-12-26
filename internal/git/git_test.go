package git

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitIdentity keeps test commits independent of the host's Git configuration.
var gitIdentity = []string{
	"GIT_AUTHOR_NAME=DiffHub Test",
	"GIT_AUTHOR_EMAIL=test@diffhub.local",
	"GIT_COMMITTER_NAME=DiffHub Test",
	"GIT_COMMITTER_EMAIL=test@diffhub.local",
}

// run executes a git command that must succeed. The environment is
// sanitized like the production one, so tests can set GIT_DIR and
// friends with t.Setenv without redirecting the helper itself.
func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(sanitizedEnv(), gitIdentity...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed in %s: %v\n%s", args, dir, err, out)
	}
	return string(out)
}

// newRepo creates a clean repository with one committed file.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init")
	write(t, dir, "committed.txt", "initial content\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-m", "initial")
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeBinary(t *testing.T, dir, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoState captures the real index bytes, the staged diff and the full
// status so tests can prove that Collect changes none of them.
func repoState(t *testing.T, dir string) (string, string, string) {
	t.Helper()
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		// Linked worktrees keep the index elsewhere; resolve via git.
		gitDir := strings.TrimSpace(run(t, dir, "rev-parse", "--absolute-git-dir"))
		index, err = os.ReadFile(filepath.Join(gitDir, "index"))
		if err != nil {
			t.Fatal(err)
		}
	}
	indexHash := fmt.Sprintf("%x", sha256.Sum256(index))
	staged := run(t, dir, "diff", "--cached")
	status := run(t, dir, "status", "--porcelain")
	return indexHash, staged, status
}

func requirePatchContains(t *testing.T, patch, want string) {
	t.Helper()
	if !strings.Contains(patch, want) {
		t.Errorf("patch missing %q\npatch:\n%s", want, patch)
	}
}

func requirePatchNotContains(t *testing.T, patch, want string) {
	t.Helper()
	if strings.Contains(patch, want) {
		t.Errorf("patch unexpectedly contains %q", want)
	}
}

func TestValidateNormalizesToRoot(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := Validate(sub)
	if err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	if root != dir {
		t.Errorf("expected root %s, got %s", dir, root)
	}
}

func TestValidateInvalidRepository(t *testing.T) {
	dir := t.TempDir()
	if _, err := Validate(dir); err == nil {
		t.Fatal("expected an error for a directory without Git")
	}
}

func TestValidateMissingDirectory(t *testing.T) {
	if _, err := Validate(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a missing directory")
	}
}

func TestValidateLinkedWorktree(t *testing.T) {
	dir := newRepo(t)
	run(t, dir, "branch", "feature")
	wt := filepath.Join(t.TempDir(), "worktree")
	run(t, dir, "worktree", "add", wt, "feature")

	root, err := Validate(wt)
	if err != nil {
		t.Fatalf("worktree validate failed: %v", err)
	}
	if root != wt {
		t.Errorf("expected worktree root %s, got %s", wt, root)
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	got := ExpandHome("~/projects")
	if want := filepath.Join(home, "projects"); got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	if got := ExpandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("absolute path changed: %s", got)
	}
}

func TestCollectModifiedTrackedFile(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "committed.txt", "changed content\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "diff --git a/committed.txt b/committed.txt")
	requirePatchContains(t, diff.Patch, "-initial content")
	requirePatchContains(t, diff.Patch, "+changed content")
	if diff.Stats.ChangedFiles != 1 || diff.Stats.Additions != 1 || diff.Stats.Deletions != 1 {
		t.Errorf("unexpected stats: %+v", diff.Stats)
	}
	if diff.Detached {
		t.Error("expected a branch, got detached HEAD")
	}
}

func TestCollectStagedChanges(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "committed.txt", "staged content\n")
	run(t, dir, "add", "committed.txt")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "+staged content")
}

func TestCollectPartiallyStagedFile(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "committed.txt", "staged line\n")
	run(t, dir, "add", "committed.txt")
	write(t, dir, "committed.txt", "staged line\nunstaged line\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "+staged line")
	requirePatchContains(t, diff.Patch, "+unstaged line")

	// The change must appear once, not twice (no separate staged+unstaged patches).
	count := strings.Count(diff.Patch, "+unstaged line")
	if count != 1 {
		t.Errorf("unstaged line appears %d times, want 1", count)
	}
}

func TestCollectUntrackedFile(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "new_file.txt", "brand new\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "new file mode")
	requirePatchContains(t, diff.Patch, "+brand new")
	if diff.Stats.ChangedFiles != 1 || diff.Stats.Additions != 1 {
		t.Errorf("untracked file not counted: %+v", diff.Stats)
	}
}

func TestCollectIgnoredFileExcluded(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, ".gitignore", "ignored.txt\n")
	write(t, dir, "ignored.txt", "secret stuff\n")
	write(t, dir, "normal.txt", "normal\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	// The ignore rule itself appears in the patch (it is a new file),
	// but the ignored file must not have its own patch section.
	requirePatchNotContains(t, diff.Patch, "diff --git a/ignored.txt b/ignored.txt")
	requirePatchContains(t, diff.Patch, "diff --git a/normal.txt b/normal.txt")
}

func TestCollectDeletedFile(t *testing.T) {
	dir := newRepo(t)
	if err := os.Remove(filepath.Join(dir, "committed.txt")); err != nil {
		t.Fatal(err)
	}

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "deleted file mode")
	requirePatchContains(t, diff.Patch, "-initial content")
	if diff.Stats.Deletions != 1 {
		t.Errorf("unexpected stats: %+v", diff.Stats)
	}
}

func TestCollectStagedDeletionWithRecreatedFile(t *testing.T) {
	dir := newRepo(t)
	run(t, dir, "rm", "--cached", "committed.txt")
	// The file still exists in the working tree.

	before := run(t, dir, "status", "--porcelain")
	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	after := run(t, dir, "status", "--porcelain")

	if before != after {
		t.Errorf("repository state changed\nbefore: %q\nafter:  %q", before, after)
	}

	// The combined diff reproduces the user's manual workflow result:
	// the file is re-registered as intent-to-add by "git add -N ." and
	// its content matches HEAD, so the patch shows no change for it.
	if strings.Contains(diff.Patch, "committed.txt") {
		t.Errorf("unexpected patch content:\n%s", diff.Patch)
	}
}

func TestCollectPreservesIntentToAddEntries(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "iadd.txt", "intent to add content\n")
	run(t, dir, "add", "-N", "iadd.txt")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "new file mode")
	requirePatchContains(t, diff.Patch, "+intent to add content")
}

func TestCollectBinaryChange(t *testing.T) {
	dir := newRepo(t)
	writeBinary(t, dir, "blob.bin", []byte{0x00, 0x01, 0x02, 0x00, 0x03})

	run(t, dir, "add", "blob.bin")
	run(t, dir, "commit", "-m", "binary")
	writeBinary(t, dir, "blob.bin", []byte{0x00, 0x09, 0x08, 0x00, 0x07})

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "GIT binary patch")
	// Binary files must not produce invented line counts.
	if diff.Stats.ChangedFiles != 1 {
		t.Errorf("expected 1 changed file, got %d", diff.Stats.ChangedFiles)
	}
	if diff.Stats.Additions != 0 || diff.Stats.Deletions != 0 {
		t.Errorf("binary change produced line counts: %+v", diff.Stats)
	}
}

func TestCollectCleanRepository(t *testing.T) {
	dir := newRepo(t)

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	if diff.Patch != "" {
		t.Errorf("clean repository produced a patch:\n%s", diff.Patch)
	}
	if diff.Stats != (Stats{}) {
		t.Errorf("clean repository produced stats: %+v", diff.Stats)
	}
}

func TestCollectLinkedWorktree(t *testing.T) {
	dir := newRepo(t)
	run(t, dir, "branch", "feature")
	wt := filepath.Join(t.TempDir(), "worktree")
	run(t, dir, "worktree", "add", wt, "feature")
	write(t, wt, "committed.txt", "worktree change\n")

	diff, err := Collect(wt)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "+worktree change")
	if diff.Branch != "feature" {
		t.Errorf("unexpected branch: %q", diff.Branch)
	}
}

func TestCollectInvalidRepository(t *testing.T) {
	dir := t.TempDir()
	if _, err := Collect(dir); err == nil {
		t.Fatal("expected an error for a non-repository")
	}
}

func TestCollectRepositoryWithoutHead(t *testing.T) {
	dir := t.TempDir()
	run(t, dir, "init")

	_, err := Collect(dir)
	if err == nil {
		t.Fatal("expected an error for a repository without HEAD")
	}
	if !strings.Contains(err.Error(), "no HEAD") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestCollectUnmergedIndexConflicts(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "committed.txt", "base\n")
	run(t, dir, "add", "committed.txt")
	run(t, dir, "commit", "-m", "base")

	// Create a real merge conflict in an isolated repository.
	base := strings.TrimSpace(run(t, dir, "branch", "--show-current"))
	run(t, dir, "checkout", "-b", "other")
	write(t, dir, "committed.txt", "other change\n")
	run(t, dir, "commit", "-a", "-m", "other")
	run(t, dir, "checkout", base)
	write(t, dir, "committed.txt", "master change\n")
	run(t, dir, "commit", "-a", "-m", "master")

	cmd := exec.Command("git", "merge", "other")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitIdentity...)
	_ = cmd.Run() // expected to fail with a conflict

	_, err := Collect(dir)
	if err == nil {
		t.Fatal("expected an error for unresolved conflicts")
	}
	if !strings.Contains(err.Error(), "conflict") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestCollectDetachedHead(t *testing.T) {
	dir := newRepo(t)
	run(t, dir, "checkout", "--detach")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	if !diff.Detached {
		t.Error("expected detached HEAD state")
	}
	if !strings.Contains(diff.Branch, "detached HEAD") {
		t.Errorf("unexpected branch label: %q", diff.Branch)
	}
}

// dirtyRepo builds a repository with a realistic mix of changes:
// modified tracked file, staged change, partial stage, new untracked file,
// deleted file, binary file, ignored file and an intent-to-add entry.
func dirtyRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)

	write(t, dir, "modified.txt", "modified content\n")
	write(t, dir, "staged.txt", "staged content\n")
	run(t, dir, "add", "staged.txt")
	write(t, dir, "partial.txt", "staged part\n")
	run(t, dir, "add", "partial.txt")
	write(t, dir, "partial.txt", "staged part\nunstaged part\n")
	write(t, dir, "untracked.txt", "untracked content\n")
	writeBinary(t, dir, "image.bin", []byte{0x00, 0x01, 0x00, 0x02})
	write(t, dir, "iadd.txt", "iadd content\n")
	run(t, dir, "add", "-N", "iadd.txt")
	if err := os.Remove(filepath.Join(dir, "committed.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, ".gitignore", "ignored.txt\n")
	write(t, dir, "ignored.txt", "ignored content\n")
	return dir
}

func TestCollectMatchesUserWorkflow(t *testing.T) {
	// Two identical repositories: one uses the user's original manual
	// workflow, the other uses DiffHub's index-safe collection.
	userRepo := dirtyRepo(t)
	dhRepo := dirtyRepo(t)

	run(t, userRepo, "add", "-N", ".")
	userCmd := exec.Command("git", "diff", "HEAD", "--binary")
	userCmd.Dir = userRepo
	userOut, err := userCmd.Output()
	if err != nil {
		t.Fatalf("user workflow failed: %v", err)
	}

	diff, err := Collect(dhRepo)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}

	if diff.Patch != string(userOut) {
		t.Errorf("DiffHub patch differs from the user's manual workflow\nuser:\n%s\ndiffhub:\n%s",
			userOut, diff.Patch)
	}
}

func TestCollectPreservesRealIndex(t *testing.T) {
	dir := dirtyRepo(t)

	indexBefore, stagedBefore, statusBefore := repoState(t, dir)

	diff, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	if diff.Patch == "" {
		t.Fatal("expected a non-empty patch for a dirty repository")
	}

	indexAfter, stagedAfter, statusAfter := repoState(t, dir)

	if indexBefore != indexAfter {
		t.Error("the real index file was modified")
	}
	if stagedBefore != stagedAfter {
		t.Errorf("staged state changed\nbefore:\n%s\nafter:\n%s", stagedBefore, stagedAfter)
	}
	if statusBefore != statusAfter {
		t.Errorf("working tree status changed\nbefore:\n%s\nafter:\n%s", statusBefore, statusAfter)
	}
}

func TestCollectCleanWorktreeUntrackedPreserved(t *testing.T) {
	// A clean repository with only an untracked file: collecting must not
	// turn the untracked file into a staged or intent-to-add entry.
	dir := newRepo(t)
	write(t, dir, "untracked.txt", "untracked content\n")

	_, _, statusBefore := repoState(t, dir)
	_, err := Collect(dir)
	if err != nil {
		t.Fatalf("collect failed: %v", err)
	}
	_, _, statusAfter := repoState(t, dir)

	if statusBefore != statusAfter {
		t.Errorf("untracked file state changed\nbefore: %q\nafter: %q", statusBefore, statusAfter)
	}
}

func TestParseNumstat(t *testing.T) {
	out := "3\t1\tmodified.txt\n" +
		"10\t0\tnew file.txt\n" +
		"-\t-\tblob.bin\n" +
		"2\t5\told name => new name\n"

	stats := ParseNumstat(out)
	if stats.ChangedFiles != 4 {
		t.Errorf("expected 4 changed files, got %d", stats.ChangedFiles)
	}
	if stats.Additions != 15 {
		t.Errorf("expected 15 additions, got %d", stats.Additions)
	}
	if stats.Deletions != 6 {
		t.Errorf("expected 6 deletions, got %d", stats.Deletions)
	}
}

func TestParseNameStatus(t *testing.T) {
	out := "M\x00src/main.go\x00" +
		"A\x00new dir/file with spaces.txt\x00" +
		"R100\x00old name.pem\x00new name.pem\x00" +
		"D\x00gone file.txt\x00"

	paths := parseNameStatus(out)
	want := []string{"src/main.go", "new dir/file with spaces.txt", "old name.pem", "new name.pem", "gone file.txt"}
	if len(paths) != len(want) {
		t.Fatalf("expected %d paths, got %v", len(want), paths)
	}
	for i, p := range want {
		if paths[i] != p {
			t.Errorf("path %d: expected %q, got %q", i, p, paths[i])
		}
	}
}

func TestSensitiveFiles(t *testing.T) {
	paths := []string{
		"src/main.go",
		".env",
		"config/.env.production",
		"keys/id_rsa",
		"certs/server.pem",
		"private.key",
		"store.p12",
		"backup.pfx",
		"notes.txt",
	}
	sensitive := SensitiveFiles(paths)

	want := []string{".env", "config/.env.production", "keys/id_rsa",
		"certs/server.pem", "private.key", "store.p12", "backup.pfx"}
	if len(sensitive) != len(want) {
		t.Fatalf("expected %d sensitive paths, got %v", len(want), sensitive)
	}
	for i, p := range want {
		if sensitive[i] != p {
			t.Errorf("sensitive[%d] = %s, want %s", i, sensitive[i], p)
		}
	}
}

func TestGitCommandsIgnoreInheritedEnvironment(t *testing.T) {
	repoA := newRepo(t)
	repoB := newRepo(t)
	write(t, repoA, "committed.txt", "repoA change\n")
	write(t, repoB, "committed.txt", "repoB change\n")

	idxA, stagedA, statusA := repoState(t, repoA)
	idxB, stagedB, statusB := repoState(t, repoB)

	// Hostile inherited environment pointing at the wrong repository.
	t.Setenv("GIT_DIR", filepath.Join(repoB, ".git"))
	t.Setenv("GIT_WORK_TREE", repoB)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(repoB, ".git", "index"))

	root, err := Validate(repoA)
	if err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if root != repoA && root != filepath.Clean(repoA) {
		t.Fatalf("Validate returned %q, want repoA %q", root, repoA)
	}

	info, err := Info(repoA)
	if err != nil {
		t.Fatalf("Info failed: %v", err)
	}
	if info.Stats.ChangedFiles != 1 {
		t.Errorf("Info stats belong to the wrong repo: %+v", info.Stats)
	}

	diff, err := Collect(repoA)
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	requirePatchContains(t, diff.Patch, "repoA change")
	requirePatchNotContains(t, diff.Patch, "repoB change")
	if diff.Stats.ChangedFiles != 1 {
		t.Errorf("Collect stats belong to the wrong repo: %+v", diff.Stats)
	}

	idxA2, stagedA2, statusA2 := repoState(t, repoA)
	if idxA != idxA2 || stagedA != stagedA2 || statusA != statusA2 {
		t.Error("repoA index or working tree changed")
	}
	idxB2, stagedB2, statusB2 := repoState(t, repoB)
	if idxB != idxB2 || stagedB != stagedB2 || statusB != statusB2 {
		t.Error("repoB index or working tree changed")
	}
}

func TestValidateQuotedTildePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	dir := filepath.Join(home, "project with spaces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "init")
	write(t, dir, "committed.txt", "content\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-m", "initial")

	for _, input := range []string{`"~/project with spaces"`, `'~/project with spaces'`} {
		root, err := Validate(input)
		if err != nil {
			t.Fatalf("Validate(%q) failed: %v", input, err)
		}
		if root != dir {
			t.Errorf("Validate(%q) = %q, want %q", input, root, dir)
		}
	}
}

func TestCollectSensitiveFileInDirectoryWithSpaces(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "folder with spaces/.env", "SECRET=1\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "folder with spaces/.env"
	found := false
	for _, p := range diff.ChangedPaths {
		if p == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("ChangedPaths missing %q, got %v", want, diff.ChangedPaths)
	}
	sensitive := SensitiveFiles(diff.ChangedPaths)
	if len(sensitive) != 1 || sensitive[0] != want {
		t.Errorf("SensitiveFiles = %v, want [%s]", sensitive, want)
	}
}

func TestCollectChangedPathsUnicodeAndRename(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "old name.pem", "key material\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-m", "initial")
	run(t, dir, "mv", "old name.pem", "new name.pem")
	write(t, dir, "папка с пробелами/.env", "SECRET=1\n")

	diff, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}

	has := func(want string) bool {
		for _, p := range diff.ChangedPaths {
			if p == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"old name.pem", "new name.pem", "папка с пробелами/.env"} {
		if !has(want) {
			t.Errorf("ChangedPaths missing %q, got %v", want, diff.ChangedPaths)
		}
	}
	sensitive := SensitiveFiles(diff.ChangedPaths)
	if len(sensitive) != 3 {
		t.Errorf("SensitiveFiles = %v, want 3 entries", sensitive)
	}
}

func TestCollectSplitIndexRepository(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "staged.txt", "staged content\n")
	run(t, dir, "add", "staged.txt")
	write(t, dir, "committed.txt", "modified\n")
	run(t, dir, "update-index", "--split-index")

	gitDir := strings.TrimSpace(run(t, dir, "rev-parse", "--absolute-git-dir"))
	sharedBefore := sharedIndexFiles(t, gitDir)
	if len(sharedBefore) == 0 {
		t.Fatal("expected a shared index file before collecting")
	}

	idxBefore, stagedBefore, statusBefore := repoState(t, dir)

	diff, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	requirePatchContains(t, diff.Patch, "staged content")
	requirePatchContains(t, diff.Patch, "modified")

	idxAfter, stagedAfter, statusAfter := repoState(t, dir)
	if idxBefore != idxAfter || stagedBefore != stagedAfter || statusBefore != statusAfter {
		t.Error("real index or working tree changed during split-index collection")
	}
	sharedAfter := sharedIndexFiles(t, gitDir)
	if len(sharedAfter) != len(sharedBefore) {
		t.Errorf("shared index files changed: before %v, after %v", sharedBefore, sharedAfter)
	}
}

func sharedIndexFiles(t *testing.T, gitDir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(gitDir, "sharedindex.*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestInfoMatchesCollectStatistics(t *testing.T) {
	dir := dirtyRepo(t)

	info, err := Info(dir)
	if err != nil {
		t.Fatal(err)
	}
	diff, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}

	if info.Stats != diff.Stats {
		t.Errorf("Info stats %+v do not match Collect stats %+v", info.Stats, diff.Stats)
	}
	if info.Branch != diff.Branch || info.Head != diff.Head || info.Detached != diff.Detached {
		t.Errorf("metadata mismatch: Info %+v, Collect %+v", info, diff.RepoInfo)
	}
}

func TestCollectRejectsMovedRepositoryRoot(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Collect(sub)
	if err == nil {
		t.Fatal("expected an error for a non-root directory")
	}
	if !strings.Contains(err.Error(), "repository root") {
		t.Errorf("error should mention repository root, got: %v", err)
	}
}

func TestCollectIgnoresCleanFilterWarnings(t *testing.T) {
	dir := newRepo(t)
	// Clean-фильтр репозитория: содержимое файла проходит через cat
	// без изменений, но фильтр пишет предупреждение в stderr.
	run(t, dir, "config", "filter.warn.clean", "sh -c 'echo warning: clean filter ran >&2; cat'")
	write(t, dir, ".gitattributes", "*.txt filter=warn\n")
	run(t, dir, "add", ".gitattributes")
	run(t, dir, "commit", "-m", "attributes")
	write(t, dir, "committed.txt", "changed with filter\n")

	idxBefore, stagedBefore, statusBefore := repoState(t, dir)

	diff, err := Collect(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Предупреждение из stderr не должно попасть в патч.
	requirePatchContains(t, diff.Patch, "changed with filter")
	requirePatchNotContains(t, diff.Patch, "clean filter ran")

	// Машинный вывод также не должен быть повреждён.
	if diff.Stats.ChangedFiles != 1 {
		t.Errorf("numstat polluted by filter output: %+v", diff.Stats)
	}
	found := false
	for _, p := range diff.ChangedPaths {
		if p == "committed.txt" {
			found = true
		}
	}
	if !found {
		t.Errorf("name-status polluted by filter output: %v", diff.ChangedPaths)
	}

	idxAfter, stagedAfter, statusAfter := repoState(t, dir)
	if idxBefore != idxAfter || stagedBefore != stagedAfter || statusBefore != statusAfter {
		t.Error("filter warning collection must not change the repository")
	}
}

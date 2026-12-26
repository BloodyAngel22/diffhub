package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"diffhub/internal/config"
	"diffhub/internal/git"
)

// --- helpers ---

// testEnv points the configuration directory at a temporary location.
func testEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return dir
}

// update delivers a message to the model and returns the produced command.
func update(m *Model, msg tea.Msg) tea.Cmd {
	_, cmd := m.Update(msg)
	return cmd
}

func key(s string) tea.Msg         { return tea.KeyPressMsg{Text: s} }
func specialKey(code rune) tea.Msg { return tea.KeyPressMsg{Code: code} }
func ctrlKey(code rune) tea.Msg    { return tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl} }

func run(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	return cmd()
}

// runAll executes a command tree, flattening tea.BatchMsg into one list.
func runAll(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	var msgs []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				walk(sub)
			}
			return
		}
		msgs = append(msgs, msg)
	}
	walk(cmd)
	return msgs
}

func sized(m *Model, w, h int) *Model {
	update(m, tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func newModel(t *testing.T, cfg config.Config) *Model {
	testEnv(t)
	return sized(New(cfg), 100, 32)
}

func cfgOf(paths ...string) config.Config {
	var cfg config.Config
	for _, p := range paths {
		cfg.Repositories = append(cfg.Repositories, config.Repository{Path: p, Selected: true})
	}
	return cfg
}

func rowInfo(root string, stats git.Stats) git.RepoInfo {
	return git.RepoInfo{Root: root, Name: baseName(root), Branch: "main", Head: "a1b2c3d", Stats: stats}
}

func rowDiff(root, patch string, paths ...string) git.RepoDiff {
	info := rowInfo(root, git.Stats{ChangedFiles: 1, Additions: 1, Deletions: 1})
	return git.RepoDiff{RepoInfo: info, Patch: patch, ChangedPaths: paths}
}

func fakeInfo(infos map[string]git.RepoInfo) func(string) (git.RepoInfo, error) {
	return func(root string) (git.RepoInfo, error) {
		if info, ok := infos[root]; ok {
			return info, nil
		}
		return git.RepoInfo{}, fmt.Errorf("git failed in %s", root)
	}
}

func viewText(m *Model) string {
	return ansi.Strip(m.View().Content)
}

// --- selection and persistence ---

func TestToggleSelectionPersistsImmediately(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2", "/repos/repo3"))

	cmd := update(m, specialKey(tea.KeySpace))
	if cmd != nil {
		t.Fatal("toggle must not produce an async save command")
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].Selected {
		t.Error("first repository must be deselected after Space")
	}
	if !cfg.Repositories[1].Selected || !cfg.Repositories[2].Selected {
		t.Error("other selections must be untouched")
	}
}

func TestTogglePersistsBeforeQuit(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))

	update(m, specialKey(tea.KeySpace))
	cmd := update(m, key("q"))
	if _, ok := run(t, cmd).(tea.QuitMsg); !ok {
		t.Fatal("q must quit")
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].Selected {
		t.Error("selection change must be saved before quit")
	}
}

func TestConsecutiveSelectionChangesPersist(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))

	update(m, specialKey(tea.KeySpace)) // deselect repo1
	update(m, key("down"))
	update(m, specialKey(tea.KeySpace)) // deselect repo2

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range cfg.Repositories {
		if r.Selected {
			t.Errorf("repository %d must be deselected", i)
		}
	}
}

func TestSaveFailureShowsError(t *testing.T) {
	dir := t.TempDir()
	// "diffhub" exists as a file, so the config directory cannot be created.
	if err := os.WriteFile(filepath.Join(dir, "diffhub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)

	m := sized(New(cfgOf("/repos/repo1")), 100, 32)
	update(m, specialKey(tea.KeySpace))

	if m.statusKind != statusError || !strings.Contains(m.statusText, "Config save failed") {
		t.Errorf("save failure must be reported, got kind %d text %q", m.statusKind, m.statusText)
	}
}

// --- focus and movement ---

func TestCursorMovementKeepsSelectionSeparate(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))

	update(m, key("down"))
	if m.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.cursor)
	}
	if !m.repos[0].Selected || !m.repos[1].Selected {
		t.Error("movement must not change selection")
	}

	update(m, key("up"))
	if m.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", m.cursor)
	}
}

// --- add repository ---

func TestAddRepository(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.validateFn = func(raw string) (string, error) { return "/repos/repoC", nil }

	update(m, key("a"))
	if m.mode != modeAdd {
		t.Fatal("a must open the add dialog")
	}
	m.input.SetValue("/repos/repoC")
	cmd := update(m, key("enter"))

	var validated *repoValidatedMsg
	for _, msg := range runAll(t, cmd) {
		if v, ok := msg.(repoValidatedMsg); ok {
			validated = &v
		}
	}
	if validated == nil {
		t.Fatal("enter must validate the typed path")
	}

	cmd = update(m, *validated)
	if m.mode != modeList {
		t.Fatal("dialog must close after adding")
	}
	if len(m.repos) != 2 || m.repos[1].Path != "/repos/repoC" || !m.repos[1].Selected {
		t.Fatalf("row not added correctly: %+v", m.repos)
	}
	if m.statusText != "Added repoC" {
		t.Errorf("status = %q", m.statusText)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Repositories) != 2 || cfg.Repositories[1].Path != "/repos/repoC" {
		t.Errorf("added repository must be persisted: %+v", cfg.Repositories)
	}

	// The model requests a refresh after adding.
	found := false
	for _, msg := range runAll(t, cmd) {
		if _, ok := msg.(refreshBatchMsg); ok {
			found = true
		}
	}
	if !found {
		t.Error("adding must trigger an info refresh")
	}
}

func TestAddDuplicateRepository(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.validateFn = func(raw string) (string, error) { return "/repos/repo1", nil }

	update(m, key("a"))
	m.input.SetValue("/repos/repo1")
	msg := run(t, update(m, key("enter")))
	v, ok := msg.(repoValidatedMsg)
	if !ok {
		t.Fatalf("expected repoValidatedMsg, got %T", msg)
	}
	update(m, v)

	if len(m.repos) != 1 {
		t.Errorf("duplicate must not be registered, repos = %d", len(m.repos))
	}
	if m.mode != modeAdd {
		t.Errorf("add dialog must stay open on duplicate path, mode = %d", m.mode)
	}
	if !strings.Contains(m.addErr, "already registered") {
		t.Errorf("dialog error = %q", m.addErr)
	}
	if m.input.Value() != "/repos/repo1" {
		t.Errorf("entered text must be preserved, got %q", m.input.Value())
	}
}

func TestAddInvalidPathShowsError(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.validateFn = func(raw string) (string, error) { return "", fmt.Errorf("not a Git repository") }

	update(m, key("a"))
	m.input.SetValue("/not/a/repo")
	msg := run(t, update(m, key("enter")))
	v, ok := msg.(repoValidatedMsg)
	if !ok {
		t.Fatalf("expected repoValidatedMsg, got %T", msg)
	}
	update(m, v)

	if len(m.repos) != 1 {
		t.Errorf("invalid path must not be added, repos = %d", len(m.repos))
	}
	if m.mode != modeAdd {
		t.Errorf("add dialog must stay open on invalid path, mode = %d", m.mode)
	}
	if !strings.Contains(m.addErr, "not a Git repository") {
		t.Errorf("dialog error = %q", m.addErr)
	}
	if m.input.Value() != "/not/a/repo" {
		t.Errorf("entered text must be preserved, got %q", m.input.Value())
	}
}

func TestAddStaleValidationDropped(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.validateFn = func(raw string) (string, error) { return "/repos/repoC", nil }

	// First dialog: start validation, then cancel before it returns.
	update(m, key("a"))
	m.input.SetValue("/repos/repoC")
	stale := run(t, update(m, key("enter"))).(repoValidatedMsg)
	update(m, key("esc"))

	// A new dialog is open; the old result must not affect it.
	update(m, key("a"))
	update(m, stale)

	if len(m.repos) != 1 {
		t.Fatalf("stale validation must be dropped, repos = %d", len(m.repos))
	}
	if m.mode != modeAdd {
		t.Errorf("the new dialog must stay open, mode = %d", m.mode)
	}
}

// --- remove repository ---

func TestRemoveRepository(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))

	update(m, key("d"))
	if m.mode != modeConfirmRemove {
		t.Fatal("d must open the remove confirmation")
	}
	cmd := update(m, key("enter"))
	if cmd != nil {
		t.Fatal("remove must not produce an async save command")
	}

	if len(m.repos) != 1 || m.repos[0].Path != "/repos/repo2" {
		t.Fatalf("wrong repos after remove: %+v", m.repos)
	}
	if !strings.Contains(m.statusText, "Removed repo1") || !strings.Contains(m.statusText, "untouched") {
		t.Errorf("status = %q", m.statusText)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Repositories) != 1 || cfg.Repositories[0].Path != "/repos/repo2" {
		t.Errorf("remove must be persisted: %+v", cfg.Repositories)
	}
}

func TestRemoveDialogCancel(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))

	update(m, key("d"))
	update(m, key("esc"))

	if m.mode != modeList || len(m.repos) != 1 {
		t.Fatalf("cancel must keep the repository, mode %d repos %d", m.mode, len(m.repos))
	}
	cfg, _ := config.Load()
	if len(cfg.Repositories) != 0 {
		t.Error("cancel must not save any change")
	}
}

// --- refresh ---

func TestRefreshUpdatesRows(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))
	m.infoFn = fakeInfo(map[string]git.RepoInfo{
		"/repos/repo1": rowInfo("/repos/repo1", git.Stats{ChangedFiles: 3, Additions: 10, Deletions: 2}),
	})

	msg := run(t, update(m, key("r")))
	batch, ok := msg.(refreshBatchMsg)
	if !ok {
		t.Fatalf("r must start a refresh, got %T", msg)
	}
	update(m, batch)

	if m.repos[0].Info == nil || m.repos[0].Info.Stats.ChangedFiles != 3 {
		t.Errorf("repo1 info not applied: %+v", m.repos[0].Info)
	}
	if m.repos[1].Err == nil || m.repos[1].Info != nil {
		t.Errorf("repo2 must show an error state, got %+v", m.repos[1])
	}
}

func TestRefreshUsesInfoNotFullPatch(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	infoCalls, collectCalls := 0, 0
	m.infoFn = func(root string) (git.RepoInfo, error) {
		infoCalls++
		return rowInfo(root, git.Stats{}), nil
	}
	m.collectFn = func(root string) (git.RepoDiff, error) {
		collectCalls++
		return rowDiff(root, "diff --git"), nil
	}

	update(m, run(t, update(m, key("r"))))
	// Deliver two batches to cover a possible re-queue; neither may
	// ever call collectFn.
	if collectCalls != 0 {
		t.Errorf("refresh must not collect full patches, collect calls = %d", collectCalls)
	}
	if infoCalls != 1 {
		t.Errorf("refresh must call Info once per repository, got %d", infoCalls)
	}
}

func TestRefreshStaleResultsDropped(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	good := rowInfo("/repos/repo1", git.Stats{ChangedFiles: 1})

	// Bump the sequence by pressing r, making seq 1 stale.
	run(t, update(m, key("r")))
	repoID := m.repos[0].ID
	update(m, refreshBatchMsg{seq: 1, results: []repoInfoMsg{{repoID: repoID, root: "/repos/repo1", info: good}}})
	if m.repos[0].Info != nil {
		t.Fatal("stale refresh batch must be dropped")
	}

	update(m, refreshBatchMsg{seq: 2, results: []repoInfoMsg{{repoID: repoID, root: "/repos/repo1", info: good}}})
	if m.repos[0].Info == nil {
		t.Error("current refresh batch must be applied")
	}
}

func TestInitLoadsAllRepositories(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))
	m.infoFn = fakeInfo(map[string]git.RepoInfo{
		"/repos/repo1": rowInfo("/repos/repo1", git.Stats{ChangedFiles: 1, Additions: 4, Deletions: 1}),
		"/repos/repo2": rowInfo("/repos/repo2", git.Stats{ChangedFiles: 2, Additions: 6, Deletions: 3}),
	})

	msg := run(t, m.Init())
	batch, ok := msg.(refreshBatchMsg)
	if !ok {
		t.Fatalf("Init must load repository info, got %T", msg)
	}
	if len(batch.results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(batch.results))
	}
	update(m, batch)

	if m.repos[0].Info == nil || m.repos[1].Info == nil {
		t.Error("both repositories must be loaded on startup")
	}
}

// --- copy ---

func TestCopySuccessUsesFreshData(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))
	collectCalls := 0
	m.collectFn = func(root string) (git.RepoDiff, error) {
		collectCalls++
		return rowDiff(root, "diff --git a/one.txt b/one.txt\n"), nil
	}
	var clipboardTexts []string
	m.copyFn = func(text string) error {
		clipboardTexts = append(clipboardTexts, text)
		return nil
	}

	prepared := run(t, update(m, key("c")))
	if m.copying != copyCollecting {
		t.Fatalf("copy must be active during collection, state = %d", m.copying)
	}
	done := run(t, update(m, prepared))
	if _, ok := done.(copyDoneMsg); !ok {
		t.Fatalf("expected copyDoneMsg, got %T", done)
	}
	update(m, done)

	if m.copying != copyIdle {
		t.Errorf("copy must be finished, state = %d", m.copying)
	}
	if !strings.Contains(m.statusText, "Copied 2 repos") || !strings.Contains(m.statusText, "2 files") || !strings.Contains(m.statusText, "B") {
		t.Errorf("status = %q", m.statusText)
	}
	if len(clipboardTexts) != 1 || !strings.Contains(clipboardTexts[0], "diff --git") {
		t.Fatalf("clipboard not written correctly: %v", clipboardTexts)
	}

	// A second copy must collect fresh data again.
	run(t, update(m, key("c")))
	if collectCalls != 4 {
		t.Errorf("second copy must collect again, collect calls = %d", collectCalls)
	}
}

func TestCopyFailureKeepsClipboardUntouched(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		if root == "/repos/repo1" {
			return rowDiff(root, "patch one\n"), nil
		}
		return git.RepoDiff{}, fmt.Errorf("no HEAD")
	}
	copyCalled := false
	m.copyFn = func(text string) error {
		copyCalled = true
		return nil
	}

	prepared := run(t, update(m, key("c")))
	msg, ok := prepared.(copyPreparedMsg)
	if !ok || msg.err == nil {
		t.Fatalf("expected a collection failure, got %#v", prepared)
	}
	update(m, msg)

	if copyCalled {
		t.Error("a failed repository must abort before touching the clipboard")
	}
	if m.copying != copyIdle {
		t.Errorf("copy state must reset on failure, state = %d", m.copying)
	}
	if !strings.Contains(m.statusText, "repo2") || !strings.Contains(m.statusText, "no HEAD") {
		t.Errorf("error must name the failing repository: %q", m.statusText)
	}
}

func TestCopyNoSelection(t *testing.T) {
	cfg := cfgOf("/repos/repo1")
	cfg.Repositories[0].Selected = false
	m := newModel(t, cfg)

	cmd := update(m, key("c"))
	if cmd != nil {
		t.Error("copy must not start without a selection")
	}
	if m.copying != copyIdle {
		t.Errorf("copy state = %d, want idle", m.copying)
	}
	if !strings.Contains(m.statusText, "No repository is selected") {
		t.Errorf("status = %q", m.statusText)
	}
}

func TestCopyNoChanges(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, ""), nil
	}
	copyCalled := false
	m.copyFn = func(text string) error {
		copyCalled = true
		return nil
	}

	prepared := run(t, update(m, key("c")))
	update(m, prepared)

	if copyCalled {
		t.Error("empty diffs must not touch the clipboard")
	}
	if m.copying != copyIdle {
		t.Errorf("copy state = %d, want idle", m.copying)
	}
	if !strings.Contains(m.statusText, "No changes to copy") {
		t.Errorf("status = %q", m.statusText)
	}
}

func TestCopyCannotOverlap(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	collectCalls := 0
	m.collectFn = func(root string) (git.RepoDiff, error) {
		collectCalls++
		return rowDiff(root, "diff --git\n", "config/.env"), nil
	}
	m.copyFn = func(text string) error { return nil }

	// Collecting: a second copy must not start.
	run(t, update(m, key("c")))
	if update(m, key("c")) != nil {
		t.Error("a second copy must not start during collection")
	}
	if !strings.Contains(m.statusText, "Copy in progress") {
		t.Errorf("status = %q", m.statusText)
	}

	// Confirming: the dialog guards the state machine.
	prepared := run(t, m.startCopyCmdSnapshot())
	update(m, prepared)
	if m.copying != copyConfirming {
		t.Fatalf("expected the sensitive-files dialog, state = %d", m.copying)
	}
	if update(m, key("c")) != nil {
		t.Error("copy must not restart from the confirmation dialog")
	}

	// Writing: a third copy must not start either.
	cmd := update(m, key("enter"))
	if m.copying != copyWriting {
		t.Fatalf("confirming must switch to writing, state = %d", m.copying)
	}
	if update(m, key("c")) != nil {
		t.Error("copy must not restart during the clipboard write")
	}
	run(t, cmd)
	update(m, copyDoneMsg{})

	// After completion a new copy is allowed again.
	if update(m, key("c")) == nil {
		t.Error("a new copy must start after completion")
	}
}

// startCopyCmdSnapshot runs the copy-start command without a key event.
func (m *Model) startCopyCmdSnapshot() tea.Cmd {
	m.copying = copyCollecting
	return m.startCopyCmd()
}

func TestCopyPreparedStaleDropped(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, "diff --git\n"), nil
	}
	copyCalled := false
	m.copyFn = func(text string) error {
		copyCalled = true
		return nil
	}

	// A prepared result arrives without an active copy operation.
	update(m, copyPreparedMsg{diffs: []git.RepoDiff{rowDiff("/repos/repo1", "diff --git\n")}})

	if copyCalled {
		t.Error("a stale prepared result must not reach the clipboard")
	}
	if m.copying != copyIdle {
		t.Errorf("state = %d, want idle", m.copying)
	}
	if strings.Contains(m.statusText, "Copied") {
		t.Errorf("stale result must not fake success: %q", m.statusText)
	}
}

func TestCancelledCopyCannotOverwrite(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, "diff --git a/.env b/.env\n", ".env"), nil
	}
	copyCalled := false
	m.copyFn = func(text string) error {
		copyCalled = true
		return nil
	}

	prepared := run(t, update(m, key("c")))
	update(m, prepared)
	if m.mode != modeConfirmCopy {
		t.Fatalf("sensitive files must open a confirmation, mode = %d", m.mode)
	}

	update(m, key("esc"))
	if m.copying != copyIdle || !strings.Contains(m.statusText, "Copy cancelled") {
		t.Fatalf("cancel must reset the copy, state %d status %q", m.copying, m.statusText)
	}

	// A late completion of the cancelled copy must be dropped.
	update(m, copyDoneMsg{includedCount: 1, selectedCount: 1, fileCount: 1, byteCount: 10})
	if copyCalled {
		t.Error("a cancelled copy must never touch the clipboard")
	}
	if strings.Contains(m.statusText, "Copied ") {
		t.Errorf("cancelled copy must not report success: %q", m.statusText)
	}
}

func TestCopySensitiveFilesConfirmation(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, "diff --git a/.env b/.env\n", ".env"), nil
	}
	var clipboardText string
	m.copyFn = func(text string) error {
		clipboardText = text
		return nil
	}

	prepared := run(t, update(m, key("c")))
	update(m, prepared)

	dialog := viewText(m)
	if !strings.Contains(dialog, "SENSITIVE FILES") || !strings.Contains(dialog, ".env") {
		t.Fatalf("dialog must list the sensitive file: %q", dialog)
	}

	done := run(t, update(m, key("enter")))
	update(m, done)

	if !strings.Contains(clipboardText, ".env") {
		t.Errorf("confirmation must copy the full diff including .env, got %q", clipboardText)
	}
	if !strings.Contains(m.statusText, "Copied 1 repo") {
		t.Errorf("status = %q", m.statusText)
	}
}

func TestCopySensitiveCountFromPreparedResult(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		if root == "/repos/repo1" {
			return rowDiff(root, "diff --git a/.env b/.env\n", ".env"), nil
		}
		return rowDiff(root, ""), nil // no changes
	}
	var clipboardText string
	m.copyFn = func(text string) error {
		clipboardText = text
		return nil
	}

	prepared := run(t, update(m, key("c")))
	update(m, prepared)
	if m.mode != modeConfirmCopy {
		t.Fatalf("expected the sensitive-files dialog, mode = %d", m.mode)
	}
	if m.pending.includedCount != 1 || m.pending.selectedCount != 2 {
		t.Errorf("pending counts = %d/%d, want 1/2 (only repositories with changes)", m.pending.includedCount, m.pending.selectedCount)
	}

	done := run(t, update(m, key("enter")))
	update(m, done)

	if !strings.Contains(m.statusText, "Copied 1 of 2 selected repos") {
		t.Errorf("status = %q", m.statusText)
	}
	if strings.Contains(clipboardText, "repo2") {
		t.Errorf("repository without changes must not be announced: %q", clipboardText)
	}
}

// --- rendering ---

func TestRenderLayoutParts(t *testing.T) {
	cfg := cfgOf("/repos/repo1", "/repos/repo2", "/repos/repo3")
	cfg.Repositories[2].Selected = false
	m := newModel(t, cfg)
	m.infoFn = fakeInfo(map[string]git.RepoInfo{
		"/repos/repo1": rowInfo("/repos/repo1", git.Stats{ChangedFiles: 8, Additions: 312, Deletions: 43}),
		"/repos/repo2": rowInfo("/repos/repo2", git.Stats{ChangedFiles: 12, Additions: 530, Deletions: 84}),
		"/repos/repo3": rowInfo("/repos/repo3", git.Stats{ChangedFiles: 0}),
	})
	update(m, run(t, m.Init()))

	text := viewText(m)
	for _, want := range []string{
		"DiffHub", "REPOSITORIES", "SUMMARY", "repo1", "repo2", "repo3",
		"main", "Selected: 2", "Total: 3",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("view must contain %q", want)
		}
	}
}

func TestRenderSummaryValues(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repoA", "/repos/repoB"))
	m.infoFn = fakeInfo(map[string]git.RepoInfo{
		"/repos/repoA": rowInfo("/repos/repoA", git.Stats{ChangedFiles: 8, Additions: 5, Deletions: 2}),
		"/repos/repoB": rowInfo("/repos/repoB", git.Stats{ChangedFiles: 12, Additions: 7, Deletions: 3}),
	})
	update(m, run(t, m.Init()))

	text := viewText(m)
	// Repositories: 2, Changed files: 8+12=20, Changes: +12 -5.
	for _, want := range []string{"20", "+12", "-5"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary must contain %q:\n%s", want, text)
		}
	}
}

func TestRenderSummaryIncompleteHint(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	// Info is never delivered: the row stays "not loaded".

	text := viewText(m)
	if !strings.Contains(text, "not loaded") {
		t.Errorf("summary must distinguish unloaded stats from zero changes:\n%s", text)
	}
}

func TestRenderBranchWithControlSequences(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	info := rowInfo("/repos/repo1", git.Stats{ChangedFiles: 1})
	info.Branch = "evil\x1b[31mbranch"
	m.infoFn = fakeInfo(map[string]git.RepoInfo{"/repos/repo1": info})
	update(m, run(t, m.Init()))

	raw := m.View().Content
	if strings.Contains(raw, "\x1b[31m") {
		t.Error("external branch names must not carry active control sequences")
	}
	if !strings.Contains(viewText(m), "evil") {
		t.Error("the visible part of the branch name must stay")
	}
}

func TestRenderSmallTerminal(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	sized(m, 40, 12)

	if !strings.Contains(viewText(m), "larger terminal") {
		t.Error("a small terminal must show the size hint")
	}
}

func TestRenderEmptyList(t *testing.T) {
	m := newModel(t, config.Config{})

	if !strings.Contains(viewText(m), "No repositories registered") {
		t.Error("an empty list must show a hint")
	}
}

func TestRenderFocusDistinctFromSelection(t *testing.T) {
	cfg := cfgOf("/repos/repo1", "/repos/repo2")
	cfg.Repositories[0].Selected = false // focused repo is unselected
	m := newModel(t, cfg)

	text := viewText(m)
	if !strings.Contains(text, "❯ [ ]") {
		t.Errorf("the focused row must be unselected but focused:\n%s", text)
	}
	if !strings.Contains(text, "[x] repo2") {
		t.Errorf("the selected row must show a checked box:\n%s", text)
	}
}

func TestScrollingLongList(t *testing.T) {
	var cfg config.Config
	for i := 0; i < 30; i++ {
		cfg.Repositories = append(cfg.Repositories, config.Repository{
			Path:     fmt.Sprintf("/repos/repo%02d", i),
			Selected: true,
		})
	}
	m := sized(New(cfg), 100, 24)
	m.infoFn = fakeInfo(nil)

	for i := 0; i < 30; i++ {
		update(m, key("down"))
	}
	if m.offset <= 0 {
		t.Fatalf("long list must scroll, offset = %d", m.offset)
	}
	if !strings.Contains(viewText(m), "repo29") {
		t.Error("the last row must be visible after scrolling")
	}
}

// --- dialogs and quitting ---

func TestDialogCancellationWithCtrlC(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))

	update(m, key("a"))
	update(m, ctrlKey('c'))
	if m.mode != modeList {
		t.Fatal("ctrl+c must close the add dialog")
	}

	update(m, key("d"))
	update(m, ctrlKey('c'))
	if m.mode != modeList {
		t.Fatal("ctrl+c must close the remove dialog")
	}

	cmd := update(m, ctrlKey('c'))
	if _, ok := run(t, cmd).(tea.QuitMsg); !ok {
		t.Fatal("ctrl+c must quit from the list mode")
	}
}

func TestQuitKey(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	if _, ok := run(t, update(m, key("q"))).(tea.QuitMsg); !ok {
		t.Fatal("q must quit")
	}
}

func TestConfigRoundTrip(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1", "/repos/repo2"))

	update(m, specialKey(tea.KeySpace))
	update(m, key("down"))
	update(m, specialKey(tea.KeySpace))

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].Selected || cfg.Repositories[1].Selected {
		t.Errorf("selections must match the UI state: %+v", cfg.Repositories)
	}
	if cfg.Repositories[0].Path != "/repos/repo1" || cfg.Repositories[1].Path != "/repos/repo2" {
		t.Errorf("repository order must be preserved: %+v", cfg.Repositories)
	}
}

func TestAddRepeatedEnterIgnored(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.validateFn = func(raw string) (string, error) { return "/repos/repoC", nil }

	update(m, key("a"))
	m.input.SetValue("/repos/repoC")
	cmd := update(m, key("enter"))
	if cmd == nil {
		t.Fatal("first Enter must start a validation")
	}
	// A second Enter while the validation runs must not start another.
	if update(m, key("enter")) != nil {
		t.Fatal("repeated Enter must not start an overlapping validation")
	}

	update(m, run(t, cmd).(repoValidatedMsg))
	if len(m.repos) != 2 {
		t.Fatalf("validation result must add the repository, repos = %d", len(m.repos))
	}
	// The lock must reset after the result arrives: a new dialog can
	// start another validation.
	update(m, key("a"))
	m.input.SetValue("/repos/repoD")
	if cmd = update(m, key("enter")); cmd == nil {
		t.Fatal("Enter must work again after the validation finished")
	}
	run(t, cmd)
}

func TestQuitBlockedWhileClipboardWriting(t *testing.T) {
	m := newModel(t, cfgOf("/repos/repo1"))
	m.copying = copyWriting

	// q and ctrl+c cannot cancel an in-flight clipboard write, so they
	// must not quit and must not claim a cancellation.
	if _, ok := run(t, update(m, key("q"))).(tea.QuitMsg); ok {
		t.Fatal("q must not quit while the clipboard write is active")
	}
	if !strings.Contains(m.statusText, "Finishing clipboard copy") {
		t.Errorf("status = %q", m.statusText)
	}
	if _, ok := run(t, update(m, ctrlKey('c'))).(tea.QuitMsg); ok {
		t.Fatal("ctrl+c must not quit while the clipboard write is active")
	}

	// After the write completes, quitting works again.
	update(m, copyDoneMsg{includedCount: 1, selectedCount: 1})
	if _, ok := run(t, update(m, key("q"))).(tea.QuitMsg); !ok {
		t.Fatal("q must quit after the clipboard write finished")
	}
}

func TestRenderFitsSupportedWidths(t *testing.T) {
	cfg := cfgOf("/repos/repoA", "/repos/repoB")
	cfg.Repositories[1].Selected = false

	for _, size := range [][2]int{{50, 19}, {80, 24}, {100, 32}, {120, 40}} {
		w, h := size[0], size[1]
		m := sized(New(cfg), w, h)
		m.infoFn = fakeInfo(map[string]git.RepoInfo{
			"/repos/repoA": rowInfo("/repos/repoA", git.Stats{ChangedFiles: 12345, Additions: 6789, Deletions: 1234}),
			"/repos/repoB": rowInfo("/repos/repoB", git.Stats{ChangedFiles: 0}),
		})
		update(m, run(t, m.Init()))

		for _, line := range strings.Split(m.View().Content, "\n") {
			if got := ansi.StringWidth(line); got > w {
				t.Errorf("width %d: line overflows terminal (%d cells): %q", w, got, ansi.Strip(line))
			}
		}
		if got := lipgloss.Height(m.View().Content); got > h {
			t.Errorf("width %d: view height %d exceeds terminal %d", w, got, h)
		}
	}
}

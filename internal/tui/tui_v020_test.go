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

func groupedTestConfig() config.Config {
	return config.Config{
		Groups: []config.Group{
			{ID: "grp-1", Name: "Platform"},
			{ID: "grp-2", Name: "Tools"},
		},
		Repositories: []config.Repository{
			{Path: "/work/platform/api", Selected: true, GroupID: "grp-1"},
			{Path: "/work/platform/web", Selected: false, GroupID: "grp-1"},
			{Path: "/work/tools/cli", Selected: true, GroupID: "grp-2"},
			{Path: "/work/misc/notes", Selected: true, GroupID: ""},
		},
	}
}

func TestGroupSelectionPartialAllAndNone(t *testing.T) {
	m := newModel(t, groupedTestConfig())

	// Cursor 0 is Platform (1/2 selected -> partial).
	if got := m.groupSelectionState("grp-1"); got != groupSelPartial {
		t.Fatalf("expected partial state, got %d", got)
	}
	if !strings.Contains(viewText(m), "[-]") {
		t.Fatalf("partial group must render [-]:\n%s", viewText(m))
	}

	// Space on partial group selects all its repositories in one save.
	update(m, specialKey(tea.KeySpace))
	if got := m.groupSelectionState("grp-1"); got != groupSelAll {
		t.Fatalf("space on partial group must select all, got %d", got)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Repositories[0].Selected || !cfg.Repositories[1].Selected {
		t.Errorf("both Platform repos must be persisted as selected: %+v", cfg.Repositories)
	}

	// Space on fully selected group deselects all its repositories.
	update(m, specialKey(tea.KeySpace))
	if got := m.groupSelectionState("grp-1"); got != groupSelNone {
		t.Fatalf("space on fully selected group must deselect all, got %d", got)
	}
	cfg, err = config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].Selected || cfg.Repositories[1].Selected {
		t.Errorf("both Platform repos must be persisted as deselected: %+v", cfg.Repositories)
	}
}

func TestGroupCollapseAndExpandPreserveSelection(t *testing.T) {
	m := newModel(t, groupedTestConfig())

	// Focus Platform header and collapse it with Left arrow.
	update(m, specialKey(tea.KeyLeft))
	if !m.collapsed["grp-1"] {
		t.Fatal("left arrow must collapse focused group")
	}
	if strings.Contains(viewText(m), "api") {
		t.Error("collapsed group children must be hidden")
	}
	// Selection state must be untouched.
	if !m.repos[0].Selected || m.repos[1].Selected {
		t.Errorf("collapse must not change selection: %+v", m.repos)
	}

	// Expand again with Right arrow.
	update(m, specialKey(tea.KeyRight))
	if m.collapsed["grp-1"] {
		t.Fatal("right arrow must expand focused group")
	}
	if !strings.Contains(viewText(m), "api") {
		t.Error("expanded group children must be visible")
	}
}

func TestGroupCreateRenameAndDeleteReassignsToUngrouped(t *testing.T) {
	m := newModel(t, groupedTestConfig())

	// Create group using Russian key 'п'.
	update(m, key("п"))
	if m.mode != modeCreateGroup {
		t.Fatal("Russian п must open create-group dialog")
	}
	m.groupInput.SetValue("Клиенты")
	update(m, key("enter"))
	if m.mode != modeList || len(m.groups) != 3 {
		t.Fatalf("group must be created with Cyrillic name, mode=%d groups=%+v", m.mode, m.groups)
	}
	if m.groups[2].Name != "Клиенты" {
		t.Fatalf("Cyrillic group name must not be normalized, got %q", m.groups[2].Name)
	}

	// Rename focused group with F2.
	update(m, specialKey(tea.KeyF2))
	if m.mode != modeRenameGroup {
		t.Fatal("F2 must open rename-group dialog on focused group")
	}
	m.groupInput.SetValue("Clients")
	update(m, key("enter"))
	if m.groups[2].Name != "Clients" {
		t.Errorf("expected renamed group Clients, got %q", m.groups[2].Name)
	}

	// Delete Platform group: its two repos must move to Ungrouped.
	m.focusGroup("grp-1")
	update(m, key("d"))
	if m.mode != modeConfirmDeleteGroup {
		t.Fatal("d on group must open delete confirmation")
	}
	update(m, key("enter"))
	if len(m.groups) != 2 {
		t.Fatalf("expected 2 groups after delete, got %d", len(m.groups))
	}
	if m.repos[0].GroupID != ungroupedID || m.repos[1].GroupID != ungroupedID {
		t.Errorf("deleted group repos must move to Ungrouped: %+v", m.repos)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].GroupID != "" || cfg.Repositories[1].GroupID != "" {
		t.Errorf("reassignment must persist: %+v", cfg.Repositories)
	}
}

func TestMoveRepositoryBetweenGroups(t *testing.T) {
	m := newModel(t, groupedTestConfig())
	apiID := m.repos[0].ID
	if !m.focusRepo(apiID) {
		t.Fatal("api repo must be visible")
	}

	// Open move dialog with Russian key 'ь'.
	update(m, key("ь"))
	if m.mode != modeMoveRepo {
		t.Fatal("Russian ь must open move-repository dialog")
	}
	// Move selection down to Tools (index 2: Ungrouped=0, Platform=1, Tools=2).
	update(m, key("down"))
	update(m, key("enter"))

	repo, _ := m.repoByID(apiID)
	if repo.GroupID != "grp-2" {
		t.Fatalf("repo must move to grp-2 (Tools), got %q", repo.GroupID)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repositories[0].GroupID != "grp-2" {
		t.Errorf("move must persist: %+v", cfg.Repositories[0])
	}
}

func TestSearchFiltersKeepsHiddenSelectionAndRestoresCollapse(t *testing.T) {
	m := newModel(t, groupedTestConfig())
	// Collapse Tools before search.
	m.collapsed["grp-2"] = true
	m.rebuildItems()

	// Start search with Russian layout key '.'.
	update(m, key("."))
	if m.mode != modeSearch {
		t.Fatal("Russian layout '.' must open search")
	}
	m.searchInput.SetValue("cli")
	m.applySearch("cli")

	text := viewText(m)
	if !strings.Contains(text, "Tools") || !strings.Contains(text, "cli") {
		t.Fatalf("matching collapsed group and repo must be visible while searching:\n%s", text)
	}
	if !strings.Contains(text, "2 selected hidden by filter") {
		t.Errorf("must show hidden selected count (api + notes):\n%s", text)
	}

	// Keep filter active with Enter, then copy: hidden selected repos must be collected in stored order.
	update(m, key("enter"))
	var collected []string
	m.collectFn = func(root string) (git.RepoDiff, error) {
		collected = append(collected, root)
		return rowDiff(root, "diff --git a/f b/f\n+1\n"), nil
	}
	m.copyFn = func(string) error { return nil }
	prepared := run(t, update(m, key("c")))
	done := run(t, update(m, prepared))
	update(m, done)

	want := []string{"/work/platform/api", "/work/tools/cli", "/work/misc/notes"}
	if strings.Join(collected, ",") != strings.Join(want, ",") {
		t.Fatalf("copy must include hidden selected repos in stored order: got %v want %v", collected, want)
	}

	// Exit & clear search with Esc: collapsed state must be restored.
	update(m, specialKey(tea.KeyEscape))
	if m.searchQuery != "" {
		t.Errorf("Esc must clear search query, got %q", m.searchQuery)
	}
	if !m.collapsed["grp-2"] {
		t.Error("previous collapsed state must be restored after search ends")
	}
}

func TestSearchGroupSelectionActsOnEntireGroup(t *testing.T) {
	m := newModel(t, groupedTestConfig())
	update(m, key("/"))
	m.searchInput.SetValue("api")
	m.applySearch("api")

	// Focus Platform group header during search.
	m.focusGroup("grp-1")
	update(m, key("enter")) // apply filter and return to list
	if !strings.Contains(viewText(m), "not only matches") {
		t.Errorf("focus bar must clarify group toggle scope during search:\n%s", viewText(m))
	}

	// Space must select ALL of Platform (api + hidden web).
	update(m, specialKey(tea.KeySpace))
	if !m.repos[0].Selected || !m.repos[1].Selected {
		t.Errorf("group toggle during search must affect entire group: %+v", m.repos)
	}
}

func TestRussianCommandKeysAndUnmodifiedCyrillicInput(t *testing.T) {
	m := newModel(t, cfgOf("/repos/one", "/repos/two"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, "diff --git\n"), nil
	}
	m.copyFn = func(string) error { return nil }

	// Navigation with о (down) and л (up).
	update(m, key("о"))
	if m.cursor != 1 {
		t.Fatalf("Russian о must move down, cursor=%d", m.cursor)
	}
	update(m, key("л"))
	if m.cursor != 0 {
		t.Fatalf("Russian л must move up, cursor=%d", m.cursor)
	}

	// Add dialog with ф: Cyrillic text must stay untouched.
	update(m, key("ф"))
	if m.mode != modeAdd {
		t.Fatal("Russian ф must open add dialog")
	}
	update(m, tea.KeyPressMsg{Text: "ф"})
	update(m, tea.KeyPressMsg{Text: "с"})
	update(m, tea.KeyPressMsg{Text: "й"})
	if m.input.Value() != "~/фсй" {
		t.Fatalf("Cyrillic input must not be normalized, got %q", m.input.Value())
	}
	update(m, key("esc"))

	// Copy with с.
	prepared := run(t, update(m, key("с")))
	if m.copying != copyCollecting {
		t.Fatal("Russian с must start copy")
	}
	done := run(t, update(m, prepared))
	update(m, done)
	if m.statusKind != statusSuccess {
		t.Fatalf("expected copy success, got kind=%d text=%q", m.statusKind, m.statusText)
	}

	// Cursor movement must not clear last copy result.
	update(m, key("down"))
	if m.statusKind != statusSuccess || !strings.Contains(m.statusText, "Copied") {
		t.Errorf("cursor movement must keep last operation result visible, got %q", m.statusText)
	}

	// Quit with й.
	if _, ok := run(t, update(m, key("й"))).(tea.QuitMsg); !ok {
		t.Fatal("Russian й must quit")
	}
}

func TestAddPathCompletionPasteAndStaleResults(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"alpha-one", "alpha-two", "beta"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	m := newModel(t, config.Config{})
	m.pasteFn = func() (string, error) { return base + "/\n", nil }

	// Opening Add dialog must start with ~/ and immediately request home directory listing.
	openMsgs := runAll(t, update(m, key("a")))
	if m.input.Value() != "~/" {
		t.Fatalf("expected initial path ~/, got %q", m.input.Value())
	}
	foundInitial := false
	for _, om := range openMsgs {
		if dc, ok := om.(dirCompleteMsg); ok {
			foundInitial = true
			update(m, dc)
		}
	}
	if !foundInitial {
		t.Fatal("opening Add dialog must immediately trigger directory listing")
	}

	m.input.SetValue(filepath.Join(base, "a"))
	msg := run(t, update(m, specialKey(tea.KeyTab)))
	comp, ok := msg.(dirCompleteMsg)
	if !ok {
		t.Fatalf("Tab must trigger dirCompleteMsg, got %T", msg)
	}
	update(m, comp)
	if len(m.completeMatches) != 3 {
		t.Fatalf("expected parent + 2 matching dirs, got %+v", m.completeMatches)
	}
	if !strings.HasSuffix(m.input.Value(), "alpha-") {
		t.Errorf("common prefix must be filled, got %q", m.input.Value())
	}
	plain := viewText(m)
	if !strings.Contains(plain, "alpha-one/") || !strings.Contains(plain, "../ (parent)") {
		t.Errorf("completion list must show relative names and parent entry:\n%s", plain)
	}

	// Stale completion message must be ignored.
	staleComp := dirCompleteMsg{seq: comp.seq - 1, result: completionResult{MatchCount: 1, SingleMatch: "/stale/"}}
	update(m, staleComp)
	if strings.Contains(m.input.Value(), "stale") {
		t.Error("stale completion must be dropped")
	}

	// Clipboard paste via Ctrl+V updates path and refreshes directory list immediately.
	m.input.SetValue("")
	pasteMsg := run(t, update(m, ctrlKey('v')))
	readMsg, ok := pasteMsg.(clipboardReadMsg)
	if !ok {
		t.Fatalf("Ctrl+V must trigger clipboardReadMsg, got %T", pasteMsg)
	}
	// Stale paste message ignored.
	update(m, clipboardReadMsg{seq: readMsg.seq - 1, text: "/wrong"})
	if m.input.Value() != "" {
		t.Error("stale clipboard read must be ignored")
	}
	pasteCompleteCmd := update(m, readMsg)
	if m.input.Value() != base+"/" {
		t.Errorf("pasted path mismatch: %q", m.input.Value())
	}
	if pasteCompleteCmd == nil {
		t.Fatal("paste must trigger live directory refresh")
	}
	update(m, run(t, pasteCompleteCmd))
	if len(m.completeMatches) != 4 { // ../ + 3 dirs
		t.Errorf("expected refreshed listing after Ctrl+V paste, got %+v", m.completeMatches)
	}

	// Terminal PasteMsg event works and refreshes directory list.
	m.input.SetValue("")
	termCmd := update(m, tea.PasteMsg{Content: base + "/\r\n"})
	if m.input.Value() != base+"/" {
		t.Errorf("terminal paste mismatch: %q", m.input.Value())
	}
	if termCmd == nil {
		t.Fatal("terminal paste must trigger live directory refresh")
	}

	// Paste failure keeps dialog open and shows error inside dialog.
	m.pasteFn = func() (string, error) { return "", fmt.Errorf("wl-paste missing") }
	update(m, run(t, update(m, ctrlKey('v'))))
	if m.mode != modeAdd || !strings.Contains(m.addErr, "wl-paste missing") {
		t.Errorf("paste failure must stay in dialog with error, mode=%d err=%q", m.mode, m.addErr)
	}
}

func TestCompletionSingleMatchKeepsListOpenAndMarksGitRepos(t *testing.T) {
	base := t.TempDir()
	parent := filepath.Join(base, "projects")
	apiDir := filepath.Join(parent, "api")
	webDir := filepath.Join(parent, "web")
	emptyDir := filepath.Join(parent, "empty")
	cmdDir := filepath.Join(apiDir, "cmd")
	for _, p := range []string{cmdDir, webDir, emptyDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// api has a .git directory; web has a .git file (worktree style).
	if err := os.Mkdir(filepath.Join(apiDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, ".git"), []byte("gitdir: /somewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := newModel(t, groupedTestConfig())
	update(m, key("a"))

	// Open parent directory listing: Git repos must show [git] marker, empty dir must not.
	m.input.SetValue(parent + "/")
	update(m, run(t, update(m, specialKey(tea.KeyTab))))
	if len(m.completeMatches) != 4 { // ../, api/, empty/, web/
		t.Fatalf("expected 4 entries, got %+v", m.completeMatches)
	}
	gitCount := 0
	for _, e := range m.completeMatches {
		if e.IsGitRepo {
			gitCount++
		}
	}
	if gitCount != 2 {
		t.Fatalf("expected 2 entries marked as git repos (dir + worktree file), got %+v", m.completeMatches)
	}
	if !strings.Contains(viewText(m), "[git]") {
		t.Errorf("dialog must display [git] marker:\n%s", viewText(m))
	}

	// Single match with Tab completes path AND returns a command to load its contents while keeping the list open.
	m.input.SetValue(filepath.Join(parent, "ap"))
	dcMsg := run(t, update(m, specialKey(tea.KeyTab)))
	followCmd := update(m, dcMsg)
	update(m, run(t, followCmd))
	wantAPI := apiDir + "/"
	if m.input.Value() != wantAPI {
		t.Fatalf("single match must complete to %q, got %q", wantAPI, m.input.Value())
	}
	if len(m.completeMatches) != 2 || m.completeMatches[1].Name != "cmd/" {
		t.Fatalf("list must stay open showing api/ contents (../ and cmd/), got %+v", m.completeMatches)
	}

	// Navigating into an empty directory must still offer ../ and never set addErr.
	m.input.SetValue(emptyDir + "/")
	update(m, run(t, m.startCompleteCmd(emptyDir+"/", false)))
	if len(m.completeMatches) != 1 || !m.completeMatches[0].IsParent {
		t.Fatalf("empty directory must still offer ../, got %+v", m.completeMatches)
	}
	if m.addErr != "" {
		t.Errorf("browsing empty directory must not set validation error: %q", m.addErr)
	}
	if !strings.Contains(viewText(m), "(empty directory)") {
		t.Errorf("expected quiet empty-directory hint:\n%s", viewText(m))
	}

	// Pressing Tab on ../ moves back up to parent/.
	update(m, run(t, update(m, specialKey(tea.KeyTab))))
	if m.input.Value() != parent+"/" {
		t.Fatalf("Tab on ../ must navigate to %q, got %q", parent+"/", m.input.Value())
	}

	// Non-existent path shows quiet directory note, not red validation error.
	m.input.SetValue(filepath.Join(parent, "missing-dir") + "/")
	update(m, run(t, m.startCompleteCmd(m.input.Value(), false)))
	if m.addErr != "" || m.completeNote != "Directory not found." {
		t.Errorf("expected quiet note instead of validation error: addErr=%q note=%q", m.addErr, m.completeNote)
	}
	// Tilde trailing slash ("~/" and "~/sub/") must list contents of that directory, not its parent.
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	if err := os.Mkdir(filepath.Join(fakeHome, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(fakeHome, "beta"), 0o755); err != nil {
		t.Fatal(err)
	}
	tildeRes, err := completeDirs("~/")
	if err != nil {
		t.Fatalf("completeDirs(~/) failed: %v", err)
	}
	if tildeRes.MatchCount != 2 || tildeRes.Entries[1].Path != "~/alpha/" {
		t.Fatalf("~/' must list home directory contents, got %+v", tildeRes)
	}
}

func TestAddDialogShiftTabFocusAndSingleEscClose(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"dir-a", "dir-b"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	m := newModel(t, groupedTestConfig())
	update(m, key("a"))
	if m.addFocus != addFocusPath {
		t.Fatal("add dialog must start focused on path input")
	}

	m.input.SetValue(base + "/")
	update(m, run(t, update(m, specialKey(tea.KeyTab))))
	if len(m.completeMatches) != 3 {
		t.Fatalf("expected visible directory list, got %+v", m.completeMatches)
	}

	// Shift+Tab moves focus to Group selector while keeping list visible.
	startGroup := m.addGroupIdx
	startComp := m.completeIndex
	update(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.addFocus != addFocusGroup {
		t.Fatal("Shift+Tab must switch focus to group selector")
	}
	if !strings.Contains(viewText(m), "dir-a/") {
		t.Error("directory list must stay visible when group selector is focused")
	}
	update(m, specialKey(tea.KeyDown))
	if m.addGroupIdx == startGroup {
		t.Error("Down arrow on group focus must switch target group")
	}
	if m.completeIndex != startComp {
		t.Error("Down arrow on group focus must not move completion cursor")
	}

	// Shift+Tab returns focus to Path input.
	update(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.addFocus != addFocusPath {
		t.Fatal("Shift+Tab must switch focus back to path input")
	}

	// Single Esc closes the entire Add dialog immediately.
	update(m, specialKey(tea.KeyEscape))
	if m.mode != modeList {
		t.Fatalf("single Esc must close add dialog, mode=%d", m.mode)
	}
}

func TestCompletionScrollsLongListWithSpacesAndCyrillic(t *testing.T) {
	base := t.TempDir()
	names := []string{
		"01 project one",
		"02 мой проект",
		"03 repo alpha",
		"04 repo beta",
		"05 repo gamma",
		"06 repo delta",
		"07 repo epsilon",
		"08 repo zeta",
		"09 repo eta",
		"10 repo theta",
	}
	for _, n := range names {
		if err := os.Mkdir(filepath.Join(base, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	m := sized(New(config.Config{}), 80, 24)
	update(m, key("a"))
	m.input.SetValue(base + "/")
	update(m, run(t, update(m, specialKey(tea.KeyTab))))

	if len(m.completeMatches) != len(names)+1 {
		t.Fatalf("expected parent + %d dirs, got %d", len(names), len(m.completeMatches))
	}
	for i := 0; i < len(names)-1; i++ {
		update(m, specialKey(tea.KeyDown))
	}
	if m.completeOffset == 0 {
		t.Fatal("long completion list must scroll offset > 0")
	}
	rendered := m.View().Content
	plain := ansi.Strip(rendered)
	if !strings.Contains(plain, "10 repo theta/") || !strings.Contains(plain, "┃") {
		t.Errorf("last item and scrollbar must be visible after scrolling:\n%s", plain)
	}
	if lipgloss.Height(rendered) > 24 {
		t.Errorf("add dialog with scrolled completion overflows 24 rows: %d", lipgloss.Height(rendered))
	}

	// Typing Cyrillic prefix with space updates list and Tab opens it while keeping list open.
	m.input.SetValue(filepath.Join(base, "02 м"))
	dcMsg := run(t, update(m, specialKey(tea.KeyTab)))
	followCmd := update(m, dcMsg)
	update(m, run(t, followCmd))
	want := filepath.Join(base, "02 мой проект") + "/"
	if m.input.Value() != want {
		t.Errorf("Cyrillic/space path completion mismatch: got %q want %q", m.input.Value(), want)
	}
	if len(m.completeMatches) != 1 || !m.completeMatches[0].IsParent {
		t.Errorf("empty Cyrillic dir must stay open with ../ option, got %+v", m.completeMatches)
	}
}

func TestTreeHierarchyGuidesFullWidthFocusAndCounters(t *testing.T) {
	testEnv(t)
	cfg := groupedTestConfig()
	for _, size := range [][2]int{{80, 24}, {100, 30}, {132, 40}} {
		w, h := size[0], size[1]
		m := sized(New(cfg), w, h)
		m.infoFn = fakeInfo(map[string]git.RepoInfo{
			"/work/platform/api": rowInfo("/work/platform/api", git.Stats{ChangedFiles: 2, Additions: 10, Deletions: 3}),
			"/work/platform/web": rowInfo("/work/platform/web", git.Stats{ChangedFiles: 0}),
			"/work/tools/cli":    rowInfo("/work/tools/cli", git.Stats{ChangedFiles: 5, Additions: 40, Deletions: 1}),
			"/work/misc/notes":   rowInfo("/work/misc/notes", git.Stats{ChangedFiles: 1, Additions: 2, Deletions: 0}),
		})
		update(m, run(t, m.Init()))
		m.focusRepo(m.repos[0].ID) // api (first child in Platform)

		rendered := m.View().Content
		plain := ansi.Strip(rendered)

		for _, want := range []string{"├─", "└─", "│", "Total: 4 repos", "Items: 1-7/7"} {
			if !strings.Contains(plain, want) {
				t.Errorf("%dx%d: expected %q in view:\n%s", w, h, want, plain)
			}
		}

		// Verify focused repo row keeps background color on the right-hand stats too.
		foundStyledAPI := false
		for _, line := range strings.Split(rendered, "\n") {
			if strings.Contains(ansi.Strip(line), "api") && strings.Contains(ansi.Strip(line), "+10 -3") {
				foundStyledAPI = true
				idx := strings.Index(line, "+10")
				prefix := line[:idx]
				if !strings.Contains(prefix, "48;2;38;50;71") && !strings.Contains(prefix, "48;5;") {
					t.Errorf("%dx%d: focused row lost background before +10 stats: %q", w, h, line)
				}
			}
		}
		if !foundStyledAPI {
			t.Errorf("%dx%d: did not find focused api row with stats", w, h)
		}

		for _, line := range strings.Split(rendered, "\n") {
			if got := ansi.StringWidth(line); got > w {
				t.Errorf("%dx%d: line overflows (%d cells): %q", w, h, got, ansi.Strip(line))
			}
		}
		if got := lipgloss.Height(rendered); got > h {
			t.Errorf("%dx%d: view height %d exceeds %d", w, h, got, h)
		}
	}
}

func TestNavigationHomeEndPageAndMouseWheel(t *testing.T) {
	var cfg config.Config
	for i := 0; i < 20; i++ {
		cfg.Repositories = append(cfg.Repositories, config.Repository{
			Path:     fmt.Sprintf("/repos/r%02d", i),
			Selected: true,
		})
	}
	m := sized(New(cfg), 80, 24)

	update(m, specialKey(tea.KeyEnd))
	if m.cursor != 19 {
		t.Fatalf("End must move to last item, got %d", m.cursor)
	}
	if !strings.Contains(viewText(m), "r19") {
		t.Error("last item must be visible after End")
	}
	// Vertical scrollbar must appear on long lists.
	if !strings.Contains(viewText(m), "┃") {
		t.Error("vertical scrollbar thumb must be rendered for overflowing list")
	}

	update(m, specialKey(tea.KeyHome))
	if m.cursor != 0 || m.offset != 0 {
		t.Fatalf("Home must return to top, cursor=%d offset=%d", m.cursor, m.offset)
	}

	update(m, specialKey(tea.KeyPgDown))
	if m.cursor == 0 {
		t.Fatal("PageDown must advance cursor")
	}
	update(m, specialKey(tea.KeyPgUp))
	if m.cursor != 0 {
		t.Fatalf("PageUp must return to top, got %d", m.cursor)
	}

	update(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.offset == 0 {
		t.Error("mouse wheel down must scroll list")
	}
	update(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.offset != 0 {
		t.Error("mouse wheel up must scroll back")
	}
}

func TestCopyFailureDoesNotShowSuccessAndHelpOpens(t *testing.T) {
	m := newModel(t, cfgOf("/repos/a"))
	m.collectFn = func(root string) (git.RepoDiff, error) {
		return rowDiff(root, "diff --git a/f b/f\n+line\n", "f"), nil
	}
	m.copyFn = func(string) error { return fmt.Errorf("xclip crashed") }

	prepared := run(t, update(m, key("c")))
	done := run(t, update(m, prepared))
	update(m, done)
	if m.statusKind != statusError || strings.Contains(m.statusText, "Copied") {
		t.Fatalf("failed copy must never show success: kind=%d text=%q", m.statusKind, m.statusText)
	}
	if !strings.Contains(viewText(m), "ERROR") {
		t.Error("status bar must show ERROR badge")
	}

	// Open and close help dialog with '?'.
	update(m, key("?"))
	if m.mode != modeHelp || !strings.Contains(viewText(m), "KEYBOARD SHORTCUTS") {
		t.Fatalf("? must open help dialog, mode=%d", m.mode)
	}
	update(m, key("?"))
	if m.mode != modeList {
		t.Fatal("? must close help dialog")
	}
}

func TestRenderV020SizesAndFocusedPath(t *testing.T) {
	cfg := groupedTestConfig()
	for _, size := range [][2]int{{80, 24}, {100, 30}, {132, 40}} {
		w, h := size[0], size[1]
		m := sized(New(cfg), w, h)
		m.infoFn = fakeInfo(map[string]git.RepoInfo{
			"/work/platform/api": rowInfo("/work/platform/api", git.Stats{ChangedFiles: 2, Additions: 10, Deletions: 3}),
			"/work/platform/web": rowInfo("/work/platform/web", git.Stats{ChangedFiles: 0}),
			"/work/tools/cli":    rowInfo("/work/tools/cli", git.Stats{ChangedFiles: 5, Additions: 40, Deletions: 1}),
			"/work/misc/notes":   rowInfo("/work/misc/notes", git.Stats{ChangedFiles: 1, Additions: 2, Deletions: 0}),
		})
		update(m, run(t, m.Init()))
		// Focus first repo to verify separate full path display.
		m.focusRepo(m.repos[0].ID)

		rendered := m.View().Content
		plain := ansi.Strip(rendered)
		if !strings.Contains(plain, "Path: /work/platform/api") {
			t.Errorf("%dx%d: focused repo path must be shown separately:\n%s", w, h, plain)
		}
		for _, line := range strings.Split(rendered, "\n") {
			if got := ansi.StringWidth(line); got > w {
				t.Errorf("%dx%d: line overflows (%d cells): %q", w, h, got, ansi.Strip(line))
			}
		}
		if got := lipgloss.Height(rendered); got > h {
			t.Errorf("%dx%d: view height %d exceeds terminal height", w, h, got)
		}
	}
}

func TestSelectionPersistenceAfterRestartAndResize(t *testing.T) {
	testEnv(t)
	cfg := groupedTestConfig()
	m := sized(New(cfg), 100, 30)

	// Toggle Platform to all-selected and save atomically.
	update(m, specialKey(tea.KeySpace))
	reloaded, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	m2 := sized(New(reloaded), 100, 30)
	if m2.groupSelectionState("grp-1") != groupSelAll {
		t.Fatalf("selection state must survive restart, got %d", m2.groupSelectionState("grp-1"))
	}

	// Move to last item, then shrink and grow terminal height.
	update(m2, specialKey(tea.KeyEnd))
	lastID := m2.items[m2.cursor].repoID
	sized(m2, 80, 19)
	if cur, ok := m2.currentItem(); !ok || cur.repoID != lastID {
		t.Errorf("resize must preserve logical cursor item, got %+v", cur)
	}
	sized(m2, 120, 40)
	if m2.offset != 0 {
		t.Errorf("expanding terminal should pull offset back to 0 when everything fits, got %d", m2.offset)
	}
}

func TestDialogsFit80x24WithManyGroups(t *testing.T) {
	testEnv(t)
	var cfg config.Config
	for i := 0; i < 25; i++ {
		cfg.Groups = append(cfg.Groups, config.Group{
			ID:   fmt.Sprintf("grp-%02d", i),
			Name: fmt.Sprintf("Group %02d", i),
		})
	}
	cfg.Repositories = append(cfg.Repositories, config.Repository{
		Path:     "/work/sample-repo",
		Selected: true,
		GroupID:  "grp-00",
	})

	m := sized(New(cfg), 80, 24)
	m.focusRepo(m.repos[0].ID)

	modes := []func(){
		func() { update(m, key("a")) },
		func() { update(m, key("g")) },
		func() { update(m, key("m")) },
		func() { update(m, key("?")) },
	}
	for idx, open := range modes {
		m.mode = modeList
		open()
		rendered := m.View().Content
		if got := lipgloss.Height(rendered); got > 24 {
			t.Errorf("dialog %d height %d exceeds 24", idx, got)
		}
		for _, line := range strings.Split(rendered, "\n") {
			if got := ansi.StringWidth(line); got > 80 {
				t.Errorf("dialog %d line overflows 80 (%d): %q", idx, got, ansi.Strip(line))
			}
		}
	}
}

func TestSearchBarFitsWithHiddenCountAt80x24(t *testing.T) {
	testEnv(t)
	m := sized(New(groupedTestConfig()), 80, 24)
	update(m, key("/"))
	m.searchInput.SetValue("web")
	m.applySearch("web")

	rendered := m.View().Content
	plain := ansi.Strip(rendered)
	if !strings.Contains(plain, "3 selected hidden by filter") {
		t.Fatalf("search bar must show full hidden selected indicator at 80x24:\n%s", plain)
	}
	for _, line := range strings.Split(rendered, "\n") {
		if got := ansi.StringWidth(line); got > 80 {
			t.Errorf("search mode line overflows 80 (%d): %q", got, ansi.Strip(line))
		}
	}
}

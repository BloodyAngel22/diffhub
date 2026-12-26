# DiffHub — project notes for agents

## Purpose

DiffHub is a small Linux TUI utility. The user registers several local Git
repositories (optionally organized into single-level groups), selects the ones
needed for current work, and copies the complete uncommitted changes of all
selected repositories into the system clipboard in one action. It replaces the
manual `git add -N . && git diff HEAD --binary` workflow, without touching the
real Git index.

## Technology stack

- Go, standard library where possible.
- `charm.land/bubbletea/v2` (TUI runtime, v2 API: `Model.View()` returns
  `tea.View`, keys arrive as `tea.KeyPressMsg`, mouse wheel as
  `tea.MouseWheelMsg`, terminal paste as `tea.PasteMsg`).
- `charm.land/lipgloss/v2` (styling, borders, `Layer`/`Compositor` overlays).
- `charm.land/bubbles/v2` (`textinput` only).
- Git and clipboard tools are executed through `os/exec` with separate
  arguments — never through a shell.

## Package responsibilities

- `internal/config` — JSON configuration at `<UserConfigDir>/diffhub/config.json`.
  Stores optional single-level `groups` (stable ID + display name), repository
  paths, selection state, and optional `group_id`, in order. Existing configs
  without groups load without manual migration. Saves are atomic (temp file +
  rename). A missing file means first launch; invalid JSON is an error and must
  not be overwritten.
- `internal/git` — repository validation (`rev-parse --show-toplevel` with
  home expansion, relative path support and quote stripping), lightweight `Info`
  (branch/HEAD/numstat for the list), diff collection with the temporary-index
  procedure, `IncludeCount` (repositories whose patches are non-empty),
  `Combine` (the combined clipboard output) and `CollectAll` (abort-on-failure
  collection).
- `internal/clipboard` — backend selection (`wl-copy`/`wl-paste` for Wayland,
  `xclip -selection clipboard` / `xclip -selection clipboard -o` for X11), text
  through stdin on writes, no shell, no clipboard content logging, `FormatError`
  (install hints only for a missing backend) and `DependencyHelp` for the CLI.
- `internal/tui` — Bubble Tea model, rendering and dialogs:
  - `keys.go` — centralized command-mode key map with English and Russian
    equivalents (never applied in text input modes).
  - `complete.go` — non-recursive live directory picker/completion for the Add
    dialog (starts at `~/`, relative entry labels, common prefix, always-present
    `../` outside `/`, lightweight `.git` marker without spawning `git`).
  - `tree.go` — visible tree construction separating canonical `repos` storage
    from visible `treeItem` rows, stable repo/group ID lookups, last-child
    guide detection (`├─`/`└─`/`│`), group selection states, search filtering,
    and collapse-state restoration.
  - `tui.go` — model state machine, Add dialog with always-visible directory
    list, live refresh on input/paste, `Shift+Tab` path/group focus switching,
    single-`Esc` close, async `tea.Cmd` operations with sequence counters
    (`refreshSeq`, `addSeq`, `completeSeq`, `pasteSeq`) and `copyState` to drop
    stale results. Clipboard, validation, info, collection, paste and
    completion functions are injectable for tests.
  - `view.go` — Catppuccin-inspired rendering: compact two-line repo rows with
    tree guides, distinct single-line group headers, full-width focus highlight
    without ANSI reset gaps, scrollbar + unambiguous `repos` / `Items` counts,
    separate focused path bar, summary panel, distinct copy status badge bar,
    footer, and modal dialogs (add, remove, create/rename/delete group, move
    repo, sensitive-file confirm, help).
- `main.go` — CLI: `diffhub` (TUI), `diffhub add <path> [--group <name>]`,
  `diffhub copy` (headless), `diffhub --help`. Missing `--group` fails without
  creating a group. Failed commands exit nonzero.

## Testing

```sh
gofmt -l .
go vet ./...
go test ./...
go build -o /tmp/diffhub-v020 .
git diff --check
```

Tests create their own temporary Git repositories and use
`t.Setenv("XDG_CONFIG_HOME", ...)` plus fake clipboard executables.
Never run state-changing tests against the user's real repositories,
configuration or clipboard.

Key test areas: configuration round-trips (including old v0.1 files and group
lifecycle), the full diff matrix (staged, unstaged, partial, untracked,
ignored, deleted, intent-to-add, binary, worktrees, no-HEAD, conflicts), output
equivalence against the user's manual workflow, index preservation, combined
output, clipboard write/read backend selection, CLI `add`, and TUI model
transitions (groups, search, hidden selected repos, EN/RU shortcuts, Cyrillic
input, completion, paste, stale async results, copy states, layout sizes).

## Git index preservation (critical invariant)

The real index must remain byte-identical after every collection. The
procedure: resolve the absolute git dir, copy `<gitdir>/index` to a temp
directory, run `git add -N .` and `git diff HEAD --binary` with
`GIT_INDEX_FILE` pointing at the copy, then delete the temp directory.
Sanitize inherited `GIT_*` environment variables first (centralized in
`runGitEnv` — every Git call goes through it). A fresh empty index is
**not** equivalent to the real index — always copy it. Temp-index
commands must run with `-c core.splitIndex=false`: without it, writing a
copied split-index link file creates a new `sharedindex.*` inside the
real `.git` directory. Refuse repos with no HEAD or with unmerged index
entries instead of producing partial patches. Before collecting, verify
that the registered path still resolves to itself as the repository root.
`TestCollectPreservesRealIndex` and `TestCollectSplitIndexRepository` are
the acceptance tests; never weaken them.

## Trust boundary

DiffHub runs Git inside repositories the user registered, so it is meant
for **trusted local repositories** only. Repository-configured clean
filters (`.gitattributes`) may execute during diff collection;
`--no-ext-diff`/`--no-textconv` disable external diff and textconv
helpers, not all filters. Do not disable filters indiscriminately — that
would change the intended patch. Do not claim stronger isolation than
this in docs or code comments.

## Safety rules

- Never run state-changing Git commands (`add`, `reset`, `checkout`,
  `stash`) against a real repository.
- Removing a repository in the TUI only removes the configuration entry.
- Deleting a group moves its repositories to Ungrouped after confirmation.
- If any selected repository fails during a copy, abort: no partial result
  may reach the clipboard.
- Copies always collect fresh data, never cached UI summaries, and include
  hidden selected repositories in stored repository order.
- Automated tests must not touch the user's real config, repositories or
  clipboard (inject fakes).

## Approved v0.2.0 scope

Repository list (compact two-line rows, separate focused path bar, scrollbar,
visible range, Home/End/PgUp/PgDn, mouse wheel, resize), one-level logical
groups (create/rename/delete/move/expand/collapse, Ungrouped, three selection
states), search/filter with `/` (hidden selected indicator, collapse-state
restore), improved add dialog (relative/`~` paths, non-recursive Tab completion,
Ctrl+V and terminal paste, group picker, inline errors), CLI `diffhub add`,
centralized EN/RU command-mode shortcuts, contextual help (`?`), distinct copy
status area with repo/file/byte counts, clipboard read support (`wl-paste` /
`xclip`), config persistence, `diffhub copy`, and combined plain-text clipboard
output.

Out of scope: recursive group nesting, Git branch management, commit history,
diff preview, file-level selection, remote operations, background polling,
filesystem indexing, database storage, and theme management.

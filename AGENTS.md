# DiffHub — project notes for agents

## Purpose

DiffHub is a small Linux TUI utility. The user registers several local Git
repositories, selects the ones needed for current work, and copies the
complete uncommitted changes of all selected repositories into the system
clipboard in one action. It replaces the manual
`git add -N . && git diff HEAD --binary` workflow, without touching the real
Git index.

## Technology stack

- Go, standard library where possible.
- `charm.land/bubbletea/v2` (TUI runtime, v2 API: `Model.View()` returns
  `tea.View`, keys arrive as `tea.KeyPressMsg`).
- `charm.land/lipgloss/v2` (styling, borders, `Layer`/`Compositor` overlays).
- `charm.land/bubbles/v2` (`textinput` only).
- Git and clipboard tools are executed through `os/exec` with separate
  arguments — never through a shell.

## Package responsibilities

- `internal/config` — JSON configuration at `<UserConfigDir>/diffhub/config.json`.
  Stores only repository paths and selection state, in order. Saves are
  atomic (temp file + rename). A missing file means first launch; invalid
  JSON is an error and must not be overwritten.
- `internal/git` — repository validation (`rev-parse --show-toplevel`),
  lightweight `Info` (branch/HEAD/numstat for the list), diff collection
  with the temporary-index procedure, `IncludeCount` (repositories whose
  patches are non-empty), `Combine` (the combined clipboard output) and
  `CollectAll` (abort-on-failure collection).
- `internal/clipboard` — backend selection (`wl-copy` for Wayland,
  `xclip -selection clipboard` for X11), text through stdin,
  `FormatError` (install hints only for a missing backend) and
  `DependencyHelp` for the CLI.
- `internal/tui` — Bubble Tea model, rendering and dialogs. Git commands
  run inside `tea.Cmd` functions and never block the event loop. Stale
  async results are dropped via sequence counters (`refreshSeq`, `addSeq`)
  and the `copyState` machine. Configuration saving is synchronous and
  atomic. Clipboard, validation, info and collection functions are
  injectable for tests.
- `main.go` — CLI: `diffhub` (TUI), `diffhub copy` (headless),
  `diffhub --help`. Failed copies exit nonzero.

## Testing

```sh
gofmt -l .
go vet ./...
go test ./...
go build -o diffhub .
```

Tests create their own temporary Git repositories and use
`t.Setenv("XDG_CONFIG_HOME", ...)` plus fake clipboard executables.
Never run state-changing tests against the user's real repositories,
configuration or clipboard.

Key test areas: configuration round-trips, the full diff matrix (staged,
unstaged, partial, untracked, ignored, deleted, intent-to-add, binary,
worktrees, no-HEAD, conflicts), output equivalence against the user's manual
workflow, index preservation, combined output, backend selection, and TUI
model transitions.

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
- If any selected repository fails during a copy, abort: no partial result
  may reach the clipboard.
- Copies always collect fresh data, never cached UI summaries.
- Automated tests must not touch the user's real config, repositories or
  clipboard (inject fakes).

## Approved MVP scope

One list screen, add/remove/select/refresh/copy, config persistence,
`diffhub copy`, combined plain-text clipboard output. No profiles, diff
preview, file-level selection, commit history, branch management, remote
operations, network, database, themes or background polling.

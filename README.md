# DiffHub

DiffHub is a small Linux terminal utility for working with several local Git
repositories at once. Register your repositories once, select the ones you
are currently working on, and copy their **complete uncommitted changes** to
the system clipboard in one action.

It replaces the manual workflow of running, in every repository:

```sh
git add -N .
git diff HEAD --binary
```

and then stitching the outputs together by hand — without ever touching the
repositories' real Git index.

## Requirements

- Linux with Go 1.27 or newer (build only).
- Git.
- A clipboard tool:
  - Wayland: `wl-clipboard` (provides `wl-copy`)
  - X11: `xclip`

DiffHub picks the tool that matches your session and never installs packages
for you.

## Build

```sh
go build -o diffhub .
```

## Install / run

Run it directly from the build directory:

```sh
./diffhub        # interactive TUI
./diffhub copy   # headless copy of the saved selection
```

Or copy the binary into a directory on your `PATH`, for example
`~/.local/bin`:

```sh
cp diffhub ~/.local/bin/
```

## Keyboard shortcuts (TUI)

| Key | Action |
| --- | --- |
| `↑` / `↓` (or `k` / `j`) | move the cursor |
| `Space` | select / deselect the focused repository |
| `a` | add a repository (type or paste a path, then `Enter`) |
| `d` | remove the focused repository (asks for confirmation) |
| `r` | refresh repository information |
| `c` | collect fresh changes from all selected repositories and copy them |
| `Enter` | confirm the current dialog |
| `Esc` | cancel the current dialog |
| `q` / `Ctrl+C` | quit (or cancel the open dialog first) |

The list scrolls when it does not fit the terminal, and the layout adapts to
terminal resizing.

## `diffhub copy`

```sh
diffhub copy
```

Collects fresh changes from all repositories that are marked **selected** in
the configuration and copies the combined diff to the clipboard without
opening the TUI. Exits with code 0 on success or "no changes", and with a
nonzero code when nothing is selected, a repository fails, or the clipboard
tool is missing or errors.

## Configuration file

`$XDG_CONFIG_HOME/diffhub/config.json` (usually `~/.config/diffhub/config.json`):

```json
{
  "repositories": [
    { "path": "/home/user/projects/pushpop", "selected": true },
    { "path": "/home/user/projects/side project", "selected": false }
  ]
}
```

Only paths and selection state are stored. The file is written atomically
(temporary file + rename). An invalid JSON file is reported, never silently
overwritten. Repository paths are normalized to the repository root that Git
reports, so workspaces and linked worktrees can be registered separately, and
duplicates of the same root are rejected.

## Git diff behavior

For every selected repository DiffHub collects the complete working-tree diff
relative to the current `HEAD`:

- staged changes and unstaged changes as one combined patch (never twice),
- new non-ignored untracked files (via intent-to-add),
- deleted files, file mode changes, renames and binary patches.

It matches `git diff HEAD --binary` exactly, respects `.gitignore`, and
includes nothing from previous commits. Repositories without a `HEAD` or with
unresolved merge conflicts are reported as errors instead of producing a
broken patch.

Repositories without changes are skipped in the combined output. If nothing
changed at all, DiffHub reports "no changes to copy" and does not touch the
clipboard. If any selected repository fails, the whole copy is aborted so a
partial result never reaches the clipboard.

## Git index safety

DiffHub **never modifies your real index or working tree**. The staging step
(`git add -N .`) runs against a temporary **copy** of your real index
(`GIT_INDEX_FILE`), which preserves staged files, partially staged files,
staged deletions and existing intent-to-add entries. Repositories with a
split index are handled too: the copy is written as a full index
(`core.splitIndex=false`), so no new shared-index file appears in your
repository. The temporary index is deleted afterwards. No `git add`,
`reset`, `checkout` or `stash` is ever run against the repository itself,
and Git environment overrides inherited from your shell are removed first.

DiffHub is intended for **trusted local repositories**. One caveat: Git
"clean" filters configured by a repository itself (for example in
`.gitattributes`) may execute while the diff is collected —
`--no-ext-diff` and `--no-textconv` only disable external diff tools and
text conversion helpers, not every filter. Disabling all filters would
change the patch compared to what Git would normally produce, so DiffHub
does not do that. Do not register repositories you do not trust.

## Sensitive files

Before copying, DiffHub checks changed file names for obvious secret
carriers such as `.env*`, `id_rsa`/`id_dsa`/`id_ecdsa`/`id_ed25519`, and
`*.pem`, `*.key`, `*.p12`, `*.pfx`. If it finds one, it asks for
confirmation before copying. This is a simple filename check: it cannot
detect secrets stored under innocent names, and it never excludes files from
the diff.

## Clipboard backends

- Wayland sessions use `wl-copy` (package `wl-clipboard`).
- X11 sessions use `xclip -selection clipboard` (package `xclip`).
- If the session type is unknown, whichever tool is installed is used.

The text is piped through standard input; no temporary export file is
created. Both tools keep serving the clipboard after DiffHub exits, so the
data stays available.

## Known limitations

- Linux only; Wayland and X11 clipboards only.
- The sensitive-file check looks at file names only.
- Diffs are always relative to `HEAD`; repositories without a `HEAD` and
  repositories with unresolved merge conflicts are unsupported.
- The configuration stores paths and selection state only — no tasks,
  profiles, branch names or diff history.
- A terminal of roughly 80x24 or larger is recommended for the TUI.

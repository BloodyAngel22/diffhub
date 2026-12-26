# DiffHub

DiffHub is a small Linux terminal utility for working with several local Git
repositories at once. Register your repositories once (optionally organized
into single-level groups), select the ones you are currently working on, and
copy their **complete uncommitted changes** to the system clipboard in one
action.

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
  - Wayland: `wl-clipboard` (provides `wl-copy` and `wl-paste`)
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
./diffhub                              # interactive TUI
./diffhub add .                        # register current repository
./diffhub add /path/to/repository      # register repository by path
./diffhub add . --group Mobivion       # register into an existing group
./diffhub copy                         # headless copy of the saved selection
```

Or copy the binary into a directory on your `PATH`, for example
`~/.local/bin`:

```sh
cp diffhub ~/.local/bin/
```

## Repository groups

DiffHub supports one level of logical groups (no nested groups):

- Create (`g`), rename (`F2`), and delete (`d` on a group) groups.
- Move repositories between groups and `Ungrouped` (`m`).
- Expand and collapse groups (`←` / `→`, or `Enter` on a group header).
  Collapsing a group does not change repository selection.
- Group checkboxes show three states: `[ ]` none, `[-]` partial, `[x]` all.
  Pressing `Space` on an unselected or partially selected group selects all
  its repositories; pressing `Space` on a fully selected group deselects all
  of them. Group selection changes are saved atomically in one write.
- Deleting a group asks for confirmation and moves its repositories to
  `Ungrouped`. Files on disk are never deleted.
- Repositories keep their canonical stored order for combined diff output.

## Keyboard shortcuts (TUI)

Command-mode shortcuts work in both English and Russian keyboard layouts.
Characters typed inside text inputs (search, add path, group name) are never
normalized.

| Key (EN / RU) | Action |
| --- | --- |
| `↑` / `↓`, `k` / `j` (`л` / `о`) | move focus |
| `PgUp` / `PgDn`, `Home` / `End` | page or jump to start / end |
| `Mouse wheel` | scroll the list |
| `←` / `→` | collapse / expand group (or jump from repo to its group) |
| `Space` | toggle selection for focused repository or entire group |
| `a` (`ф`) | add a repository |
| `d` (`в`) | remove focused repository or delete focused group (confirmation) |
| `g` (`п`) | create a group |
| `F2` | rename focused group |
| `m` (`ь`) | move focused repository to a group |
| `/` (`.`) | filter by repository name, path, or group name |
| `r` (`к`) | refresh repository information |
| `c` (`с`) | collect fresh changes from all selected repositories and copy them |
| `?` | toggle keyboard shortcuts help dialog |
| `Enter` | confirm dialog / apply search filter / toggle group expansion |
| `Esc` | cancel dialog / clear and exit search |
| `q` (`й`) / `Ctrl+C` | quit (or cancel the open dialog first) |

Inside the **Add repository** dialog:

- Opens at your home directory (`~/`) with an always-visible, scrollable list
  of relative directory names. Directories containing a `.git` file or folder
  are marked with `[git]` (without launching `git` per entry).
- Typing, deleting, or pasting automatically refreshes the list.
- `↑` / `↓` move through the directory list; `Tab` completes a single match or
  common prefix, or opens the selected directory (keeping the list visible and
  showing its contents immediately).
- `../ (parent)` is always available outside `/`, including in empty
  directories. Normal directories are not errors while browsing.
- `Shift+Tab` switches focus between the path input and the target group
  selector. When the group selector is focused, `↑` / `↓` (or `←` / `→`)
  choose `Ungrouped` or an existing group.
- `Ctrl+V` pastes from the system clipboard (`wl-paste` or `xclip`). Terminal
  bracketed paste events are also supported.
- `Enter` validates and adds the repository at the current path; validation
  errors stay inside the dialog and keep the entered text.
- `Esc` closes the dialog in one keypress.

## Search behavior

- Press `/` (or `.` on a Russian layout) to filter repositories by name, full
  path, or group name.
- Groups containing matches are automatically shown and expanded during search.
- Hidden selected repositories stay selected and are still included when
  copying. The search bar shows how many selected repositories are hidden by
  the current filter.
- Group selection (`Space`) always applies to the **entire** group, not only
  the filtered matches. The focus bar explains this scope clearly.
- Pressing `Esc` clears the filter and restores the previous group expansion
  state.

## CLI commands

### `diffhub add <path> [--group <name>]`

Registers a local Git repository using the same validation and configuration
rules as the TUI (home expansion, relative paths, Git root normalization,
duplicate rejection, and default `selected: true`). If `--group` points to a
group that does not exist, DiffHub exits with an error and does not create the
group.

### `diffhub copy`

Collects fresh changes from all repositories that are marked **selected** in
the configuration (in stored repository order) and copies the combined diff to
the clipboard without opening the TUI. Exits with code 0 on success or "no
changes", and with a nonzero code when nothing is selected, a repository fails,
or the clipboard tool is missing or errors.

## Configuration file

`$XDG_CONFIG_HOME/diffhub/config.json` (usually `~/.config/diffhub/config.json`):

```json
{
  "groups": [
    { "id": "grp-0123456789abcdef", "name": "Mobivion" }
  ],
  "repositories": [
    {
      "path": "/home/user/projects/pushpop",
      "selected": true,
      "group_id": "grp-0123456789abcdef"
    },
    {
      "path": "/home/user/projects/side project",
      "selected": false
    }
  ]
}
```

Existing v0.1 configuration files (without `groups` or `group_id`) load without
manual migration; repositories without a `group_id` belong to `Ungrouped`. The
file is written atomically (temporary file + rename). An invalid JSON file is
reported and never silently overwritten.

## Copy feedback

The TUI shows a dedicated status bar with distinct badges:

- `READY`, `INFO`
- `NO SELECTION`, `NO CHANGES`, `CANCELLED`
- `COLLECTING`, `CONFIRM`, `WRITING`
- `SUCCESS` (only after the clipboard backend succeeds — shows included vs.
  selected repositories, changed file count, and combined payload byte size)
- `ERROR` (collection or clipboard failure)

The last operation result remains visible until another meaningful action
replaces it; cursor movement does not clear it.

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

- Wayland sessions use `wl-copy` (write) and `wl-paste` (read).
- X11 sessions use `xclip -selection clipboard` (write) and
  `xclip -selection clipboard -o` (read).
- If the session type is unknown, whichever tool is installed is used.

Writes send text through standard input; no temporary export file is created.
Clipboard tools are never invoked through a shell, and clipboard contents are
never logged.

## Known limitations

- Linux only; Wayland and X11 clipboards only.
- Groups are single-level (no nested groups).
- The sensitive-file check looks at file names only.
- Diffs are always relative to `HEAD`; repositories without a `HEAD` and
  repositories with unresolved merge conflicts are unsupported.
- A terminal of roughly 80x24 or larger is recommended for the TUI.

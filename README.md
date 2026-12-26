<p align="center">
  <img src="docs/assets/header.svg" alt="DiffHub — Multiple repositories. One clipboard." width="100%">
</p>

<p align="center">
  <a href="https://github.com/BloodyAngel22/diffhub/releases"><img src="https://img.shields.io/badge/release-v0.2.0-8AADF4?style=flat-square&labelColor=1E222E" alt="Release v0.2.0"></a>
  <img src="https://img.shields.io/badge/platform-Linux-A6DA95?style=flat-square&labelColor=1E222E" alt="Platform Linux">
  <img src="https://img.shields.io/badge/go-1.27.4%2B-C6A0F6?style=flat-square&labelColor=1E222E" alt="Go 1.27.4+">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-EED49F?style=flat-square&labelColor=1E222E" alt="MIT License"></a>
</p>

**Multiple repositories. One clipboard.**

DiffHub is a lightweight Linux TUI for collecting uncommitted Git changes across multiple local repositories into a single clipboard payload.

Instead of running `git add -N .` and `git diff HEAD --binary` in each repository and stitching patches together by hand, select your repositories once and copy the combined diff in one action—without modifying your real Git index.

---

## Demo

<p align="center">
  <img src="docs/assets/demo.gif" alt="DiffHub interactive demo showing group navigation, adding a repository with live directory filtering, searching, and copying a combined diff" width="820">
</p>

<details>
<summary>Static screenshots</summary>

<p align="center">
  <img src="docs/assets/screenshot-main.png" alt="DiffHub main interface with repository groups, tree guides, stats, and summary panel" width="760">
</p>
<p align="center">
  <img src="docs/assets/screenshot-add-dialog.png" alt="DiffHub Add repository dialog with live directory picker and git indicator" width="760">
</p>

</details>

---

## Why DiffHub?

- **Multi-repository work:** Track changes across related services, libraries, or config repositories in one view.
- **Code reviews and handoffs:** Copy complete working-tree diffs for sharing with teammates or attaching to review notes.
- **AI coding assistants:** Provide accurate multi-repository context in a single paste without manual shell commands.
- **Index safety:** Keep staged files, partial staging, and untracked files untouched in your real Git index.

---

## Features

- **Single-level repository groups:** Create, rename, delete, expand, and collapse groups with three-state checkboxes (`[ ]` none, `[-]` partial, `[x]` all).
- **Compact tree view:** Two-line repository rows show name, checkbox, branch, changed file count, and `+A -D` stats with tree guides (`├─`, `└─`, `│`).
- **Live search and filtering:** Filter by repository name, full path, or group name while keeping hidden selected repositories included on copy.
- **Interactive Add repository dialog:** Browse directories live from `~/`, filter as you type, jump with `Tab`, spot Git repositories with `[git]`, paste paths via `Ctrl+V` or terminal paste, and pick a target group with `Shift+Tab`.
- **Combined plain-text output:** Collect staged, unstaged, untracked, deleted, renamed, mode-change, and binary changes relative to `HEAD` in stored order.
- **Headless CLI:** Register repositories with `diffhub add` and copy the saved selection with `diffhub copy`.
- **Status feedback:** Distinct badges (`READY`, `COLLECTING`, `CONFIRM`, `WRITING`, `SUCCESS`, `NO SELECTION`, `NO CHANGES`, `CANCELLED`, `ERROR`, `INFO`) report repo count, changed files, and byte size.
- **Sensitive-file warning:** Prompts for confirmation before copying diffs containing filenames that often store secrets.
- **Bilingual command shortcuts:** Command-mode keys work in both English and Russian keyboard layouts. Text inputs are never normalized.

---

## Installation

### Requirements

- **OS:** Linux (Wayland or X11). macOS and Windows are not supported.
- **Runtime:** `git` and a clipboard tool:
  - Wayland: `wl-clipboard` (`wl-copy` and `wl-paste`)
  - X11: `xclip`
- **Build only:** Go 1.27.4 or newer.

DiffHub detects your session type and picks the matching clipboard tool. It does not install packages for you.

### Option 1: Prebuilt release binary (Linux amd64 / arm64)

Download the archive for your architecture and `SHA256SUMS` from the [GitHub Releases](https://github.com/BloodyAngel22/diffhub/releases) page, then run:

```sh
# Verify the checksum (replace amd64 with arm64 if needed)
sha256sum -c SHA256SUMS --ignore-missing

# Extract and install
tar -xzf diffhub_0.2.0_linux_amd64.tar.gz
install -m 0755 diffhub ~/.local/bin/diffhub
```

Make sure `~/.local/bin` is on your `PATH`.

### Option 2: Build from source

```sh
git clone https://github.com/BloodyAngel22/diffhub.git
cd diffhub
go build -trimpath -ldflags="-s -w" -o diffhub .
install -m 0755 diffhub ~/.local/bin/diffhub
```

---

## Quick start

1. Register one or more local Git repositories:

   ```sh
   diffhub add /path/to/backend
   diffhub add /path/to/frontend
   ```

2. Open the interactive TUI:

   ```sh
   diffhub
   ```

3. Select repositories with `Space` and press `c` to copy their combined diff.

   To copy your saved selection later without opening the TUI, run:

   ```sh
   diffhub copy
   ```

---

## Keyboard shortcuts

Command-mode shortcuts work in both English and Russian layouts. Text typed inside inputs (search, repository path, group name) is never altered.

| Key (EN / RU) | Action |
| --- | --- |
| `↑` / `↓`, `k` / `j` (`л` / `о`) | Move cursor |
| `PgUp` / `PgDn`, `Home` / `End` | Page or jump to start / end |
| `Mouse wheel` | Scroll the repository list |
| `←` / `→` | Collapse / expand group (or jump from repo to its group) |
| `Space` | Toggle selection for focused repository or entire group |
| `a` (`ф`) | Open Add repository dialog |
| `d` (`в`) | Remove focused repository or delete focused group (confirmation) |
| `g` (`п`) | Create a group |
| `F2` | Rename focused group |
| `m` (`ь`) | Move focused repository to a group |
| `/` (`.`) | Filter by repository name, path, or group name |
| `r` (`к`) | Refresh repository stats |
| `c` (`с`) | Collect fresh changes from selected repositories and copy |
| `?` | Toggle keyboard shortcuts help |
| `Enter` | Confirm dialog / keep search filter / toggle group expansion |
| `Esc` | Cancel dialog / clear and exit search |
| `q` (`й`) / `Ctrl+C` | Quit (or close active dialog first) |

### Add repository dialog

- Starts at `~/` with a scrollable directory picker. Directories containing a `.git` entry display `[git]`.
- `↑` / `↓` move through entries; `../ (parent)` is always shown outside `/`.
- `Tab` completes a match or opens the selected directory.
- `Shift+Tab` switches focus between the path input and the target group selector (`↑` / `↓` or `←` / `→` choose a group).
- `Ctrl+V` pastes from the system clipboard (`wl-paste` or `xclip`). Terminal bracketed paste is also supported.
- `Enter` validates and registers the repository. Errors stay inside the dialog without clearing your input.
- `Esc` closes the dialog in one keypress.

### Search behavior

- Press `/` (or `.` on a Russian layout) to filter repositories by name, full path, or group name.
- Matching groups open automatically while a filter is active.
- Hidden selected repositories remain selected and are still copied. The search bar shows how many selected repositories are hidden.
- Pressing `Space` on a group selects or deselects the **entire** group, not only visible matches.
- Pressing `Esc` clears the filter and restores the previous collapsed state.

---

## CLI usage

| Command | Description |
| --- | --- |
| `diffhub` | Open the interactive TUI |
| `diffhub add <path> [--group <name>]` | Register a repository (supports `~`, relative paths, and optional existing group) |
| `diffhub copy` | Collect fresh changes from saved selected repositories and copy to clipboard |
| `diffhub --help` | Show CLI usage |

Examples:

```sh
diffhub add .                                # register current repository
diffhub add ../frontend --group "Web Platform"
diffhub copy                                 # headless copy of saved selection
```

Notes:

- If `--group` references a group that does not exist, `diffhub add` exits with an error and does not create the group.
- `diffhub copy` exits with code `0` on success or when there are no changes to copy. It exits nonzero when nothing is selected, a repository fails, or no clipboard backend is available.

### Configuration file

Stored at `$XDG_CONFIG_HOME/diffhub/config.json` (typically `~/.config/diffhub/config.json`):

```json
{
  "groups": [
    {
      "id": "grp-0123456789abcdef",
      "name": "Web Platform"
    }
  ],
  "repositories": [
    {
      "path": "/home/user/workspace/web-platform/backend",
      "selected": true,
      "group_id": "grp-0123456789abcdef"
    },
    {
      "path": "/home/user/workspace/experiments/playground",
      "selected": false
    }
  ]
}
```

- Existing v0.1 configuration files (without `groups` or `group_id`) load without migration.
- Repositories without `group_id` appear under `Ungrouped`.
- Saves are atomic (write to a temporary file, then rename).
- Invalid JSON is reported as an error and is never silently overwritten.
- Removing a repository or deleting a group never deletes files on disk. Deleting a group moves its repositories to `Ungrouped`.

---

## How it works

### Combined diff output

For each selected repository with changes, DiffHub writes a plain-text header followed by its unmodified `git diff HEAD --binary` patch:

```text
# Repository: backend
# Branch: feat/auth-middleware
# HEAD: 1a2b3c4

diff --git a/main.go b/main.go
...
```

- Includes staged, unstaged, untracked (non-ignored), deleted, renamed, mode-change, and binary changes.
- Matches `git diff HEAD --binary` without duplicating staged changes.
- Skips repositories with no changes.
- Always collects fresh diffs from disk in canonical stored order (never from cached TUI summaries).
- Aborts the entire copy if any selected repository fails so a partial diff never reaches the clipboard.

### Git index safety

DiffHub runs `git add -N .` and `git diff HEAD --binary` against a temporary **copy** of `<gitdir>/index` using `GIT_INDEX_FILE`, then deletes the temporary directory.

- Preserves staged files, partially staged files, staged deletions, and existing intent-to-add entries.
- Runs temporary-index commands with `-c core.splitIndex=false` so no new `sharedindex.*` file is created in split-index repositories.
- Sanitizes inherited `GIT_*` environment variables before every Git command.
- Verifies each registered path still resolves to itself as a repository root before collecting.
- Never runs `git add`, `reset`, `checkout`, or `stash` against the real repository index.

### Clipboard handling

- Wayland sessions use `wl-copy` (write) and `wl-paste` (read).
- X11 sessions use `xclip -selection clipboard` (write) and `xclip -selection clipboard -o` (read).
- Writes pass data through standard input without temporary export files.
- Clipboard and Git tools are invoked directly via `os/exec` without a shell.
- Clipboard contents are never logged.

---

## Privacy and limitations

- **Trusted repositories only:** DiffHub executes Git inside repositories you register. Repository-configured clean filters (for example in `.gitattributes`) may run during diff collection. `--no-ext-diff` and `--no-textconv` disable external diff and text conversion helpers, not all Git filters. Do not register untrusted repositories.
- **Sensitive-file check:** Before copying, DiffHub checks changed filenames for `.env`, `.env.*`, `id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, `*.pem`, `*.key`, `*.p12`, and `*.pfx`, and asks for confirmation if any match. It does not inspect file contents and never silently excludes files.
- **Platform support:** Linux only (Wayland / X11 clipboards).
- **Groups:** Single-level only (no nested groups).
- **Diff scope:** Always relative to `HEAD`. Repositories without a `HEAD` commit or with unresolved merge conflicts are reported as errors.
- **Terminal size:** Recommended `80x24` or larger (minimum `50x19`).
- **Telemetry:** None. DiffHub makes no network requests.

---

## License

MIT License. See [LICENSE](LICENSE).

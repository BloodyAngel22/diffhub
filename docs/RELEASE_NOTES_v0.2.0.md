# DiffHub v0.2.0

**Multiple repositories. One clipboard.**

DiffHub v0.2.0 introduces single-level repository groups, live search, an interactive directory picker, and improved CLI and status feedback for collecting uncommitted Git changes across multiple local repositories on Linux.

## Highlights

- **Repository groups:** Organize repositories into single-level logical groups with create (`g`), rename (`F2`), delete (`d`), move (`m`), expand/collapse (`←`/`→` or `Enter`), and three-state checkboxes (`[ ]`, `[-]`, `[x]`). Deleting a group moves its repositories to `Ungrouped` without touching files on disk.
- **Tree navigation and layout:** Compact two-line repository rows with tree guides (`├─`, `└─`, `│`), full-width focus highlight, separate full-path bar, scrollbar, visible item range (`Items: x-y/z`), `Home`/`End`/`PgUp`/`PgDn`, mouse wheel scrolling, and terminal resize support.
- **Search and filtering:** Press `/` (or `.` on a Russian layout) to filter by repository name, full path, or group name. Matching groups open automatically, hidden selected repositories remain included when copying, and `Esc` restores the previous collapsed state.
- **Interactive Add repository dialog:** Opens at `~/` with an always-visible scrollable directory list, live filtering on typing or paste, `Tab` completion and directory traversal, `../ (parent)` navigation, lightweight `[git]` repository indicators, `Shift+Tab` group selection, and `Ctrl+V` / terminal paste support.
- **CLI improvements:** Register repositories directly with `diffhub add <path> [--group <name>]`. Missing groups fail without being created automatically. `diffhub copy` collects fresh diffs from the saved selection headlessly.
- **Clear copy feedback:** Dedicated status bar badges (`READY`, `INFO`, `NO SELECTION`, `NO CHANGES`, `CANCELLED`, `COLLECTING`, `CONFIRM`, `WRITING`, `SUCCESS`, `ERROR`) display included repository counts, changed files, and payload size in bytes.
- **Bilingual command shortcuts:** Command-mode shortcuts work in both English and Russian keyboard layouts without altering text typed into input fields. Press `?` for the shortcuts dialog.
- **Configuration compatibility:** Existing v0.1 `config.json` files (without `groups` or `group_id`) load without manual migration. Repositories without a `group_id` belong to `Ungrouped`.

## Installation

Download the Linux archive matching your architecture and `SHA256SUMS` from the release assets:

```sh
sha256sum -c SHA256SUMS --ignore-missing
tar -xzf diffhub_0.2.0_linux_amd64.tar.gz
install -m 0755 diffhub ~/.local/bin/diffhub
```

For ARM64, replace `amd64` with `arm64`.

Or build from source with Go 1.27.4+:

```sh
go build -trimpath -ldflags="-s -w" -o diffhub .
install -m 0755 diffhub ~/.local/bin/diffhub
```

### Runtime requirements

- Linux (Wayland or X11)
- `git`
- `wl-clipboard` (`wl-copy` / `wl-paste`) on Wayland, or `xclip` on X11

## Known limitations

- Linux only (Wayland and X11 clipboards only).
- Groups are single-level (no nesting).
- Diffs are always relative to `HEAD`; repositories without `HEAD` or with unresolved merge conflicts are rejected.
- Sensitive-file confirmation checks filenames only (`.env`, `.env.*`, `id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, `*.pem`, `*.key`, `*.p12`, `*.pfx`).
- Intended for trusted local repositories (repository-configured Git clean filters may run during diff collection).
- No `--version` CLI flag yet (the version `v0.2.0` is shown inside the TUI header).

## Release artifacts

- `diffhub_0.2.0_linux_amd64.tar.gz` — verified natively on Linux amd64
- `diffhub_0.2.0_linux_arm64.tar.gz` — cross-compiled (not runtime-tested on ARM64 hardware)
- `SHA256SUMS`

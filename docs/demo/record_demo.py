#!/usr/bin/env python3
"""Record an authentic DiffHub demo GIF and screenshots inside an isolated PTY.

Creates synthetic Git repositories under /tmp/diffhub-demo, runs the real
diffhub binary with an isolated HOME, XDG_CONFIG_HOME, Git config, and fake
clipboard helper, then renders captured PTY frames into:
  - docs/assets/demo.gif
  - docs/assets/screenshot-main.png
  - docs/assets/screenshot-add-dialog.png

Never touches the user's real repositories, configuration, or clipboard.
"""

from __future__ import annotations

import fcntl
import json
import os
import pty
import re
import select
import shutil
import stat
import struct
import subprocess
import sys
import termios
import time
from dataclasses import dataclass
from pathlib import Path
from typing import Dict, List, Optional, Tuple

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[2]
ASSETS_DIR = ROOT / "docs" / "assets"
BINARY_DEFAULT = Path("/tmp/diffhub-v020")
DEMO_BASE = Path("/tmp/diffhub-demo")

COLS = 96
ROWS = 28

FONT_REG_PATH = "/usr/local/share/fonts/j/JetBrainsMonoNLNerdFontMono_Regular.ttf"
FONT_BOLD_PATH = "/usr/local/share/fonts/j/JetBrainsMonoNLNerdFontMono_Bold.ttf"
FONT_SIZE = 15

DEFAULT_FG = (202, 211, 245)  # #CAD3F5
DEFAULT_BG = (21, 24, 32)     # #151820
CHROME_BG = (30, 34, 46)      # #1E222E
CHROME_BORDER = (54, 61, 78)  # #363D4E

ANSI_16 = {
    0: (30, 34, 46),
    1: (237, 135, 150),
    2: (166, 218, 149),
    3: (238, 212, 159),
    4: (138, 173, 244),
    5: (198, 160, 246),
    6: (139, 213, 202),
    7: (202, 211, 245),
    8: (147, 154, 183),
    9: (237, 135, 150),
    10: (166, 218, 149),
    11: (238, 212, 159),
    12: (138, 173, 244),
    13: (198, 160, 246),
    14: (139, 213, 202),
    15: (240, 244, 255),
}


def xterm_256_color(idx: int) -> Tuple[int, int, int]:
    if idx < 16:
        return ANSI_16.get(idx, DEFAULT_FG)
    if idx < 232:
        idx -= 16
        r = (idx // 36) % 6
        g = (idx // 6) % 6
        b = idx % 6
        levels = [0, 95, 135, 175, 215, 255]
        return (levels[r], levels[g], levels[b])
    v = 8 + (idx - 232) * 10
    return (v, v, v)


@dataclass
class Cell:
    ch: str = " "
    fg: Tuple[int, int, int] = DEFAULT_FG
    bg: Tuple[int, int, int] = DEFAULT_BG
    bold: bool = False
    reverse: bool = False

    def copy(self) -> "Cell":
        return Cell(self.ch, self.fg, self.bg, self.bold, self.reverse)


class Screen:
    """Minimal ANSI/VT/24-bit color terminal grid for Bubble Tea output."""

    def __init__(self, cols: int, rows: int) -> None:
        self.cols = cols
        self.rows = rows
        self.grid: List[List[Cell]] = [
            [Cell() for _ in range(cols)] for _ in range(rows)
        ]
        self.cx = 0
        self.cy = 0
        self.fg = DEFAULT_FG
        self.bg = DEFAULT_BG
        self.bold = False
        self.reverse = False
        self.scroll_top = 0
        self.scroll_bottom = rows - 1
        self.buf = ""

    def clear_all(self) -> None:
        for y in range(self.rows):
            for x in range(self.cols):
                self.grid[y][x] = Cell(" ", DEFAULT_FG, DEFAULT_BG, False, False)
        self.cx = 0
        self.cy = 0
        self.scroll_top = 0
        self.scroll_bottom = self.rows - 1

    def scroll_up(self, count: int = 1) -> None:
        top, bot = self.scroll_top, self.scroll_bottom
        for _ in range(count):
            for y in range(top, bot):
                self.grid[y] = self.grid[y + 1]
            self.grid[bot] = [Cell(" ", self.fg, self.bg) for _ in range(self.cols)]

    def scroll_down(self, count: int = 1) -> None:
        top, bot = self.scroll_top, self.scroll_bottom
        for _ in range(count):
            for y in range(bot, top, -1):
                self.grid[y] = self.grid[y - 1]
            self.grid[top] = [Cell(" ", self.fg, self.bg) for _ in range(self.cols)]

    def reset_sgr(self) -> None:
        self.fg = DEFAULT_FG
        self.bg = DEFAULT_BG
        self.bold = False
        self.reverse = False

    def apply_sgr(self, params: List[int]) -> None:
        if not params:
            self.reset_sgr()
            return
        i = 0
        while i < len(params):
            p = params[i]
            if p == 0:
                self.reset_sgr()
            elif p == 1:
                self.bold = True
            elif p == 22:
                self.bold = False
            elif p == 7:
                self.reverse = True
            elif p == 27:
                self.reverse = False
            elif 30 <= p <= 37:
                self.fg = ANSI_16[p - 30]
            elif p == 39:
                self.fg = DEFAULT_FG
            elif 40 <= p <= 47:
                self.bg = ANSI_16[p - 40]
            elif p == 49:
                self.bg = DEFAULT_BG
            elif 90 <= p <= 97:
                self.fg = ANSI_16[p - 90 + 8]
            elif 100 <= p <= 107:
                self.bg = ANSI_16[p - 100 + 8]
            elif p == 38 and i + 1 < len(params):
                mode = params[i + 1]
                if mode == 2 and i + 4 < len(params):
                    self.fg = (params[i + 2], params[i + 3], params[i + 4])
                    i += 4
                elif mode == 5 and i + 2 < len(params):
                    self.fg = xterm_256_color(params[i + 2])
                    i += 2
            elif p == 48 and i + 1 < len(params):
                mode = params[i + 1]
                if mode == 2 and i + 4 < len(params):
                    self.bg = (params[i + 2], params[i + 3], params[i + 4])
                    i += 4
                elif mode == 5 and i + 2 < len(params):
                    self.bg = xterm_256_color(params[i + 2])
                    i += 2
            i += 1

    def feed(self, text: str) -> None:
        self.buf += text
        data = self.buf
        i = 0
        n = len(data)
        while i < n:
            ch = data[i]
            if ch == "\x1b":
                if i + 1 >= n:
                    break
                nxt = data[i + 1]
                if nxt == "[":
                    m = re.match(r"\x1b\[([?>=<]?)([0-9;:]*)([A-Za-z@])", data[i:])
                    if not m:
                        if n - i < 32:
                            break
                        i += 1
                        continue
                    prefix, param_str, cmd = m.groups()
                    raw_parts = [p for p in param_str.split(";") if p != ""]
                    params: List[int] = []
                    for p in raw_parts:
                        try:
                            params.append(int(p.split(":")[0]))
                        except ValueError:
                            params.append(0)
                    self._handle_csi(prefix, params, cmd)
                    i += m.end()
                    continue
                if nxt == "]":
                    end_bel = data.find("\x07", i + 2)
                    end_st = data.find("\x1b\\", i + 2)
                    if end_bel == -1 and end_st == -1:
                        break
                    if end_bel != -1 and (end_st == -1 or end_bel < end_st):
                        i = end_bel + 1
                    else:
                        i = end_st + 2
                    continue
                if nxt in ("(", ")", "*", "+"):
                    if i + 2 >= n:
                        break
                    i += 3
                    continue
                if nxt == "M":
                    if self.cy == self.scroll_top:
                        self.scroll_down(1)
                    elif self.cy > 0:
                        self.cy -= 1
                    i += 2
                    continue
                if nxt == "D":
                    if self.cy == self.scroll_bottom:
                        self.scroll_up(1)
                    elif self.cy < self.rows - 1:
                        self.cy += 1
                    i += 2
                    continue
                if nxt == "E":
                    self.cx = 0
                    if self.cy == self.scroll_bottom:
                        self.scroll_up(1)
                    elif self.cy < self.rows - 1:
                        self.cy += 1
                    i += 2
                    continue
                if nxt in ("=", ">", "7", "8", "c"):
                    i += 2
                    continue
                i += 2
                continue
            if ch == "\r":
                self.cx = 0
            elif ch == "\n":
                if self.cy == self.scroll_bottom:
                    self.scroll_up(1)
                elif self.cy < self.rows - 1:
                    self.cy += 1
            elif ch == "\b":
                self.cx = max(0, self.cx - 1)
            elif ch == "\t":
                self.cx = min(self.cols - 1, ((self.cx // 8) + 1) * 8)
            elif ord(ch) >= 32:
                if 0 <= self.cy < self.rows and 0 <= self.cx < self.cols:
                    self.grid[self.cy][self.cx] = Cell(
                        ch, self.fg, self.bg, self.bold, self.reverse
                    )
                if self.cx < self.cols - 1:
                    self.cx += 1
            i += 1
        self.buf = data[i:]

    def _handle_csi(self, prefix: str, params: List[int], cmd: str) -> None:
        if prefix:
            if cmd == "h" and any(p in (1049, 1047, 47) for p in params):
                self.clear_all()
            return
        if cmd == "m":
            self.apply_sgr(params)
        elif cmd in ("H", "f"):
            row = (params[0] if len(params) >= 1 and params[0] > 0 else 1) - 1
            col = (params[1] if len(params) >= 2 and params[1] > 0 else 1) - 1
            self.cy = max(0, min(self.rows - 1, row))
            self.cx = max(0, min(self.cols - 1, col))
        elif cmd == "A":
            self.cy = max(0, self.cy - (params[0] if params else 1))
        elif cmd == "B":
            self.cy = min(self.rows - 1, self.cy + (params[0] if params else 1))
        elif cmd == "C":
            self.cx = min(self.cols - 1, self.cx + (params[0] if params else 1))
        elif cmd == "D":
            self.cx = max(0, self.cx - (params[0] if params else 1))
        elif cmd == "G":
            col = (params[0] if params and params[0] > 0 else 1) - 1
            self.cx = max(0, min(self.cols - 1, col))
        elif cmd == "d":
            row = (params[0] if params and params[0] > 0 else 1) - 1
            self.cy = max(0, min(self.rows - 1, row))
        elif cmd == "J":
            mode = params[0] if params else 0
            if mode in (2, 3):
                self.clear_all()
            elif mode == 0:
                for x in range(self.cx, self.cols):
                    self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
                for y in range(self.cy + 1, self.rows):
                    for x in range(self.cols):
                        self.grid[y][x] = Cell(" ", self.fg, self.bg)
            elif mode == 1:
                for y in range(0, self.cy):
                    for x in range(self.cols):
                        self.grid[y][x] = Cell(" ", self.fg, self.bg)
                for x in range(0, self.cx + 1):
                    self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
        elif cmd == "K":
            mode = params[0] if params else 0
            if mode == 0:
                for x in range(self.cx, self.cols):
                    self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
            elif mode == 1:
                for x in range(0, self.cx + 1):
                    self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
            elif mode == 2:
                for x in range(self.cols):
                    self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
        elif cmd == "X":
            count = params[0] if params else 1
            for x in range(self.cx, min(self.cols, self.cx + count)):
                self.grid[self.cy][x] = Cell(" ", self.fg, self.bg)
        elif cmd == "P":
            # Delete Character (DCH): shift cells left from cursor
            count = params[0] if params else 1
            row = self.grid[self.cy]
            for x in range(self.cx, self.cols):
                src = x + count
                if src < self.cols:
                    row[x] = row[src].copy()
                else:
                    row[x] = Cell(" ", self.fg, self.bg)
        elif cmd == "@":
            # Insert Character (ICH): shift cells right from cursor
            count = params[0] if params else 1
            row = self.grid[self.cy]
            for x in range(self.cols - 1, self.cx - 1, -1):
                src = x - count
                if src >= self.cx:
                    row[x] = row[src].copy()
                else:
                    row[x] = Cell(" ", self.fg, self.bg)
        elif cmd == "r":
            # DECSTBM: set top and bottom scrolling margins (1-indexed, inclusive)
            top = (params[0] if len(params) >= 1 and params[0] > 0 else 1) - 1
            bot = (params[1] if len(params) >= 2 and params[1] > 0 else self.rows) - 1
            top = max(0, min(self.rows - 1, top))
            bot = max(0, min(self.rows - 1, bot))
            if top < bot:
                self.scroll_top = top
                self.scroll_bottom = bot
            self.cx = 0
            self.cy = 0
        elif cmd == "S":
            self.scroll_up(params[0] if params else 1)
        elif cmd == "T":
            self.scroll_down(params[0] if params else 1)
        elif cmd == "L":
            # Insert Line (IL) within scrolling region
            count = params[0] if params else 1
            if self.scroll_top <= self.cy <= self.scroll_bottom:
                saved = self.scroll_top
                self.scroll_top = self.cy
                self.scroll_down(count)
                self.scroll_top = saved
        elif cmd == "M":
            # Delete Line (DL) within scrolling region
            count = params[0] if params else 1
            if self.scroll_top <= self.cy <= self.scroll_bottom:
                saved = self.scroll_top
                self.scroll_top = self.cy
                self.scroll_up(count)
                self.scroll_top = saved

    def plain_text(self) -> str:
        return "\n".join("".join(c.ch for c in row).rstrip() for row in self.grid)

    def snapshot(self) -> List[List[Cell]]:
        return [[c.copy() for c in row] for row in self.grid]


def run_git(cwd: Path, env: Dict[str, str], *args: str) -> None:
    subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        env=env,
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
    )


def init_repo(
    path: Path,
    env: Dict[str, str],
    branch: str,
    files: Dict[str, str],
    commit_msg: str,
) -> None:
    path.mkdir(parents=True, exist_ok=True)
    run_git(path, env, "init", "-b", branch)
    for rel, content in files.items():
        fp = path / rel
        fp.parent.mkdir(parents=True, exist_ok=True)
        fp.write_text(content, encoding="utf-8")
    run_git(path, env, "add", ".")
    run_git(path, env, "commit", "-m", commit_msg)


def setup_isolated_env() -> Tuple[Dict[str, str], Path]:
    if DEMO_BASE.exists():
        shutil.rmtree(DEMO_BASE)
    DEMO_BASE.mkdir(parents=True)

    xdg_config = DEMO_BASE / ".config"
    bin_dir = DEMO_BASE / "bin"
    ws = DEMO_BASE / "workspace"
    clip_file = DEMO_BASE / "clipboard.txt"
    gitconfig = DEMO_BASE / ".gitconfig"
    xdg_config.mkdir()
    bin_dir.mkdir()
    ws.mkdir()

    gitconfig.write_text(
        "[user]\n\tname = Demo Developer\n\temail = demo@example.com\n"
        "[core]\n\tautocrlf = false\n"
        "[init]\n\tdefaultBranch = main\n",
        encoding="utf-8",
    )

    wl_copy = bin_dir / "wl-copy"
    wl_copy.write_text(f"#!/bin/sh\ncat > {clip_file}\n", encoding="utf-8")
    wl_copy.chmod(wl_copy.stat().st_mode | stat.S_IEXEC)

    wl_paste = bin_dir / "wl-paste"
    wl_paste.write_text(f"#!/bin/sh\n[ -f {clip_file} ] && cat {clip_file}\n", encoding="utf-8")
    wl_paste.chmod(wl_paste.stat().st_mode | stat.S_IEXEC)

    env = {
        "HOME": str(DEMO_BASE),
        "XDG_CONFIG_HOME": str(xdg_config),
        "XDG_SESSION_TYPE": "wayland",
        "WAYLAND_DISPLAY": "wayland-demo",
        "GIT_CONFIG_GLOBAL": str(gitconfig),
        "GIT_CONFIG_NOSYSTEM": "1",
        "PATH": f"{bin_dir}:{os.environ.get('PATH', '/usr/bin:/bin')}",
        "TERM": "xterm-256color",
        "COLORTERM": "truecolor",
        "LANG": "C.UTF-8",
    }

    # web-platform/backend (staged + unstaged + untracked)
    backend = ws / "web-platform" / "backend"
    init_repo(
        backend,
        env,
        "feat/auth-middleware",
        {
            "main.go": "package main\n\nfunc main() {\n\t// start HTTP server\n}\n",
            "auth/token.go": "package auth\n\nfunc Verify(token string) bool {\n\treturn token != \"\"\n}\n",
        },
        "chore: initial backend service",
    )
    (backend / "auth" / "token.go").write_text(
        "package auth\n\nimport \"strings\"\n\n"
        "func Verify(token string) bool {\n"
        "\ttrimmed := strings.TrimSpace(token)\n"
        "\treturn len(trimmed) >= 16\n"
        "}\n",
        encoding="utf-8",
    )
    run_git(backend, env, "add", "auth/token.go")
    (backend / "main.go").write_text(
        "package main\n\nimport \"net/http\"\n\n"
        "func main() {\n"
        "\tmux := http.NewServeMux()\n"
        "\tmux.HandleFunc(\"/health\", func(w http.ResponseWriter, _ *http.Request) {\n"
        "\t\tw.WriteHeader(http.StatusOK)\n"
        "\t})\n"
        "\t_ = http.ListenAndServe(\":8080\", mux)\n"
        "}\n",
        encoding="utf-8",
    )
    (backend / "auth" / "middleware.go").write_text(
        "package auth\n\nimport \"net/http\"\n\n"
        "func RequireToken(next http.Handler) http.Handler {\n"
        "\treturn http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n"
        "\t\tif !Verify(r.Header.Get(\"Authorization\")) {\n"
        "\t\t\thttp.Error(w, \"unauthorized\", http.StatusUnauthorized)\n"
        "\t\t\treturn\n"
        "\t\t}\n"
        "\t\tnext.ServeHTTP(w, r)\n"
        "\t})\n"
        "}\n",
        encoding="utf-8",
    )

    # web-platform/frontend (unstaged)
    frontend = ws / "web-platform" / "frontend"
    init_repo(
        frontend,
        env,
        "feat/nav-menu",
        {
            "src/nav.ts": "export const links = [\n  { label: 'Home', href: '/' },\n];\n",
            "src/theme.css": ":root {\n  --bg: #151820;\n  --fg: #cad3f5;\n}\n",
        },
        "chore: initial frontend app",
    )
    (frontend / "src" / "nav.ts").write_text(
        "export const links = [\n"
        "  { label: 'Home', href: '/' },\n"
        "  { label: 'Projects', href: '/projects' },\n"
        "  { label: 'Settings', href: '/settings' },\n"
        "];\n",
        encoding="utf-8",
    )
    (frontend / "src" / "theme.css").write_text(
        ":root {\n"
        "  --bg: #151820;\n"
        "  --surface: #1e222e;\n"
        "  --accent: #8aadf4;\n"
        "  --fg: #cad3f5;\n"
        "}\n",
        encoding="utf-8",
    )

    # web-platform/gateway (unstaged)
    gateway = ws / "web-platform" / "gateway"
    init_repo(
        gateway,
        env,
        "main",
        {
            "routes.yaml": "routes:\n  - path: /api\n    target: backend:8080\n",
        },
        "chore: initial gateway config",
    )
    (gateway / "routes.yaml").write_text(
        "routes:\n"
        "  - path: /api\n"
        "    target: backend:8080\n"
        "    timeout: 15s\n"
        "  - path: /assets\n"
        "    target: frontend:3000\n",
        encoding="utf-8",
    )

    # developer-tools/log-analyzer (clean)
    log_analyzer = ws / "developer-tools" / "log-analyzer"
    init_repo(
        log_analyzer,
        env,
        "fix/json-parser",
        {
            "parser.go": "package parser\n\nfunc Parse(line string) string { return line }\n",
        },
        "chore: initial parser",
    )

    # developer-tools/task-runner (unstaged + untracked)
    task_runner = ws / "developer-tools" / "task-runner"
    init_repo(
        task_runner,
        env,
        "main",
        {
            "runner.go": "package runner\n\nfunc Run(name string) error { return nil }\n",
        },
        "chore: initial task runner",
    )
    (task_runner / "runner.go").write_text(
        "package runner\n\nimport \"errors\"\n\n"
        "func Run(name string) error {\n"
        "\tif name == \"\" {\n"
        "\t\treturn errors.New(\"task name is required\")\n"
        "\t}\n"
        "\treturn nil\n"
        "}\n",
        encoding="utf-8",
    )
    (task_runner / "README.md").write_text("# Task Runner\n\nRuns local tasks.\n", encoding="utf-8")

    # experiments/playground (not initially registered — added during demo)
    playground = ws / "experiments" / "playground"
    init_repo(
        playground,
        env,
        "main",
        {
            "hello.go": "package main\n\nfunc main() {}\n",
        },
        "chore: initial playground",
    )
    (playground / "hello.go").write_text(
        "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello from playground\")\n}\n",
        encoding="utf-8",
    )

    # Write initial DiffHub config
    cfg_dir = xdg_config / "diffhub"
    cfg_dir.mkdir(parents=True, exist_ok=True)
    cfg = {
        "groups": [
            {"id": "grp-web-platform", "name": "Web Platform"},
            {"id": "grp-dev-tools", "name": "Developer Tools"},
        ],
        "repositories": [
            {"path": str(backend), "selected": True, "group_id": "grp-web-platform"},
            {"path": str(frontend), "selected": True, "group_id": "grp-web-platform"},
            {"path": str(gateway), "selected": False, "group_id": "grp-web-platform"},
            {"path": str(log_analyzer), "selected": False, "group_id": "grp-dev-tools"},
            {"path": str(task_runner), "selected": True, "group_id": "grp-dev-tools"},
        ],
    }
    (cfg_dir / "config.json").write_text(json.dumps(cfg, indent=2) + "\n", encoding="utf-8")
    return env, clip_file


class Renderer:
    def __init__(self) -> None:
        self.font_reg = ImageFont.truetype(FONT_REG_PATH, FONT_SIZE)
        self.font_bold = ImageFont.truetype(FONT_BOLD_PATH, FONT_SIZE)
        bbox = self.font_reg.getbbox("M")
        self.cell_w = int(self.font_reg.getlength("M"))
        ascent, descent = self.font_reg.getmetrics()
        # Notice lipgloss renders ❯ nicely; keep 96x28 slightly tighter line spacing
        self.cell_h = ascent + descent + 3
        self.ascent = ascent
        self.pad_x = 18
        self.pad_y = 14
        self.header_h = 38
        self.img_w = COLS * self.cell_w + self.pad_x * 2
        self.img_h = ROWS * self.cell_h + self.pad_y * 2 + self.header_h
        self.title_font = ImageFont.truetype(FONT_BOLD_PATH, 13)
        self._base = self._make_chrome()
        _ = bbox

    def _make_chrome(self) -> Image.Image:
        img = Image.new("RGB", (self.img_w, self.img_h), DEFAULT_BG)
        draw = ImageDraw.Draw(img)
        # Header bar
        draw.rectangle([0, 0, self.img_w, self.header_h], fill=CHROME_BG)
        draw.line([0, self.header_h - 1, self.img_w, self.header_h - 1], fill=CHROME_BORDER, width=1)
        # Minimal window dots
        dots = [(20, (237, 135, 150)), (40, (238, 212, 159)), (60, (166, 218, 149))]
        for x, color in dots:
            draw.ellipse([x - 5, self.header_h // 2 - 5, x + 5, self.header_h // 2 + 5], fill=color)
        title = "diffhub — 96x28"
        tw = draw.textlength(title, font=self.title_font)
        draw.text(
            ((self.img_w - tw) / 2, (self.header_h - 14) / 2),
            title,
            font=self.title_font,
            fill=(147, 154, 183),
        )
        return img

    def render(self, grid: List[List[Cell]]) -> Image.Image:
        img = self._base.copy()
        draw = ImageDraw.Draw(img)
        y0 = self.header_h + self.pad_y
        x0 = self.pad_x
        cw, ch = self.cell_w, self.cell_h

        for r, row in enumerate(grid):
            py = y0 + r * ch
            # Draw background spans
            c = 0
            while c < len(row):
                cell = row[c]
                bg = cell.fg if cell.reverse else cell.bg
                if bg != DEFAULT_BG:
                    end = c + 1
                    while end < len(row):
                        nc = row[end]
                        nbg = nc.fg if nc.reverse else nc.bg
                        if nbg != bg:
                            break
                        end += 1
                    draw.rectangle([x0 + c * cw, py, x0 + end * cw, py + ch], fill=bg)
                    c = end
                else:
                    c += 1

            # Draw glyphs (draw box-drawing characters edge-to-edge like real terminals)
            for c, cell in enumerate(row):
                if cell.ch == " ":
                    continue
                fg = cell.bg if cell.reverse else cell.fg
                px = x0 + c * cw
                if not self._draw_box_glyph(draw, cell.ch, px, py, cw, ch, fg):
                    font = self.font_bold if cell.bold else self.font_reg
                    draw.text((px, py + 2), cell.ch, font=font, fill=fg)
        return img

    @staticmethod
    def _draw_box_glyph(
        draw: ImageDraw.ImageDraw,
        ch: str,
        x: int,
        y: int,
        w: int,
        h: int,
        color: Tuple[int, int, int],
    ) -> bool:
        mx = x + w // 2
        my = y + h // 2
        if ch == "─":
            draw.line([x, my, x + w, my], fill=color, width=1)
            return True
        if ch == "│":
            draw.line([mx, y, mx, y + h], fill=color, width=1)
            return True
        if ch == "┃":
            draw.rectangle([mx - 1, y, mx + 1, y + h], fill=color)
            return True
        if ch == "├":
            draw.line([mx, y, mx, y + h], fill=color, width=1)
            draw.line([mx, my, x + w, my], fill=color, width=1)
            return True
        if ch == "└":
            draw.line([mx, y, mx, my], fill=color, width=1)
            draw.line([mx, my, x + w, my], fill=color, width=1)
            return True
        if ch == "╭":
            draw.arc([mx, my, x + w + (mx - x), y + h + (my - y)], 180, 270, fill=color, width=1)
            return True
        if ch == "╮":
            draw.arc([x - (mx - x), my, mx, y + h + (my - y)], 270, 360, fill=color, width=1)
            return True
        if ch == "╰":
            draw.arc([mx, y - (my - y), x + w + (mx - x), my], 90, 180, fill=color, width=1)
            return True
        if ch == "╯":
            draw.arc([x - (mx - x), y - (my - y), mx, my], 0, 90, fill=color, width=1)
            return True
        return False


def pump_pty(master_fd: int, screen: Screen, duration: float) -> None:
    deadline = time.monotonic() + duration
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            break
        rlist, _, _ = select.select([master_fd], [], [], min(0.05, remaining))
        if master_fd in rlist:
            try:
                chunk = os.read(master_fd, 65536)
            except OSError:
                break
            if not chunk:
                break
            screen.feed(chunk.decode("utf-8", errors="replace"))


def wait_for_text(master_fd: int, screen: Screen, needle: str, timeout: float = 5.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if needle in screen.plain_text():
            return True
        pump_pty(master_fd, screen, 0.05)
    return needle in screen.plain_text()


def main() -> int:
    binary = Path(sys.argv[1]) if len(sys.argv) > 1 else BINARY_DEFAULT
    if not binary.exists():
        print(f"Binary not found: {binary}", file=sys.stderr)
        return 1

    ASSETS_DIR.mkdir(parents=True, exist_ok=True)
    env, clip_file = setup_isolated_env()
    renderer = Renderer()
    screen = Screen(COLS, ROWS)

    master_fd, slave_fd = pty.openpty()
    fcntl.ioctl(slave_fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))

    proc = subprocess.Popen(
        [str(binary)],
        cwd=str(DEMO_BASE / "workspace"),
        env=env,
        stdin=slave_fd,
        stdout=slave_fd,
        stderr=slave_fd,
        close_fds=True,
    )
    os.close(slave_fd)

    frames: List[Tuple[List[List[Cell]], int]] = []  # (grid_snapshot, duration_ms)

    def snap(ms: int) -> None:
        frames.append((screen.snapshot(), ms))

    def send(data: bytes, wait_ms: int = 250, hold_ms: Optional[int] = None) -> None:
        os.write(master_fd, data)
        pump_pty(master_fd, screen, wait_ms / 1000.0)
        snap(hold_ms if hold_ms is not None else max(wait_ms, 220))

    try:
        # 1. Launch and wait until repo stats finish loading
        if not wait_for_text(master_fd, screen, "feat/auth-middleware", timeout=5.0):
            print("Warning: backend branch not yet visible at launch", file=sys.stderr)
        wait_for_text(master_fd, screen, "task-runner", timeout=3.0)
        deadline = time.monotonic() + 3.0
        while "loading…" in screen.plain_text() and time.monotonic() < deadline:
            pump_pty(master_fd, screen, 0.05)
        pump_pty(master_fd, screen, 0.25)
        snap(1400)

        # 2. Navigate down to backend so focused Path bar shines, capture main screenshot
        send(b"\x1b[B", 180, 900)
        main_shot = renderer.render(screen.snapshot())
        main_shot.save(ASSETS_DIR / "screenshot-main.png", optimize=True)

        # 3. Navigate to gateway and select it (Web Platform becomes [x] 3/3)
        send(b"\x1b[B", 180, 320)
        send(b"\x1b[B", 180, 420)
        send(b" ", 220, 900)

        # 4. Open Add repository dialog
        send(b"a", 300, 800)

        # 5. Live filter & Tab completion into workspace/ -> experiments/ -> playground
        for ch in "work":
            send(ch.encode("utf-8"), 120, 150)
        wait_for_text(master_fd, screen, "workspace/", timeout=2.0)
        send(b"\t", 300, 650)

        # Type "exp" to filter experiments, press Tab
        for ch in "exp":
            send(ch.encode("utf-8"), 120, 150)
        wait_for_text(master_fd, screen, "experiments/", timeout=2.0)
        send(b"\t", 350, 750)
        wait_for_text(master_fd, screen, "playground/", timeout=2.0)

        # playground/ [git] is automatically highlighted; capture Add dialog screenshot
        pump_pty(master_fd, screen, 0.25)
        snap(1400)
        add_shot = renderer.render(screen.snapshot())
        add_shot.save(ASSETS_DIR / "screenshot-add-dialog.png", optimize=True)

        # Enter playground/ with Tab, then press Enter to validate and add it
        send(b"\t", 300, 750)
        send(b"\r", 550, 1100)

        # Wait until newly added repo finishes loading
        wait_for_text(master_fd, screen, "playground", timeout=3.0)
        deadline = time.monotonic() + 2.0
        while "loading…" in screen.plain_text() and time.monotonic() < deadline:
            pump_pty(master_fd, screen, 0.05)
        snap(1000)

        # Navigate up to backend before filtering
        send(b"\x1b[A", 140, 220)
        send(b"\x1b[A", 140, 220)
        send(b"\x1b[A", 160, 320)

        # 6. Search/filter demo ("backend")
        send(b"/", 200, 300)
        for ch in "back":
            send(ch.encode("utf-8"), 120, 160)
        snap(1100)
        send(b"\x1b", 220, 750)

        # 7. Collect and copy combined diff
        os.write(master_fd, b"c")
        if wait_for_text(master_fd, screen, "SUCCESS", timeout=6.0):
            pump_pty(master_fd, screen, 0.15)
        else:
            print("Warning: SUCCESS badge not detected!", file=sys.stderr)
            print(screen.plain_text(), file=sys.stderr)
        snap(2800)

        # Quit cleanly
        os.write(master_fd, b"q")
        proc.wait(timeout=3.0)
    finally:
        try:
            os.close(master_fd)
        except OSError:
            pass
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=3.0)

    # Render frames to temporary PNGs and build optimized GIF with ffmpeg
    frame_dir = DEMO_BASE / "frames"
    frame_dir.mkdir(parents=True, exist_ok=True)
    concat_lines: List[str] = []
    total_ms = 0
    for idx, (grid, ms) in enumerate(frames):
        fp = frame_dir / f"frame_{idx:03d}.png"
        renderer.render(grid).save(fp)
        dur_s = ms / 1000.0
        total_ms += ms
        concat_lines.append(f"file '{fp}'")
        concat_lines.append(f"duration {dur_s:.3f}")
    # ffmpeg concat demuxer requires repeating the final file without duration
    concat_lines.append(f"file '{frame_dir / f'frame_{len(frames)-1:03d}.png'}'")
    concat_path = frame_dir / "list.txt"
    concat_path.write_text("\n".join(concat_lines) + "\n", encoding="utf-8")

    out_gif = ASSETS_DIR / "demo.gif"
    palette = frame_dir / "palette.png"
    subprocess.run(
        [
            "ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(concat_path),
            "-vf", "palettegen=max_colors=128:stats_mode=diff",
            str(palette),
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    subprocess.run(
        [
            "ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(concat_path),
            "-i", str(palette),
            "-lavfi", "paletteuse=dither=bayer:bayer_scale=3:diff_mode=rectangle",
            "-loop", "0",
            str(out_gif),
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )

    clip_text = clip_file.read_text(encoding="utf-8") if clip_file.exists() else ""
    repos_in_clip = re.findall(r"^# Repository: (.+)$", clip_text, flags=re.M)
    print(f"Frames: {len(frames)}, Total duration: {total_ms / 1000.0:.2f}s")
    print(f"GIF size: {out_gif.stat().st_size / 1024:.1f} KB")
    print(f"Main screenshot: {(ASSETS_DIR / 'screenshot-main.png').stat().st_size / 1024:.1f} KB")
    print(f"Add screenshot: {(ASSETS_DIR / 'screenshot-add-dialog.png').stat().st_size / 1024:.1f} KB")
    print(f"Clipboard bytes: {len(clip_text.encode('utf-8'))}")
    print(f"Repositories in clipboard: {repos_in_clip}")

    # Clean up isolated temporary workspace
    shutil.rmtree(DEMO_BASE, ignore_errors=True)
    return 0 if repos_in_clip else 1


if __name__ == "__main__":
    raise SystemExit(main())

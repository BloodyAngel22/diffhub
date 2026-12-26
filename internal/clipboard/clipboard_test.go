package clipboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func setSession(t *testing.T, waylandDisplay, sessionType, display string) {
	t.Helper()
	t.Setenv("WAYLAND_DISPLAY", waylandDisplay)
	t.Setenv("XDG_SESSION_TYPE", sessionType)
	t.Setenv("DISPLAY", display)
}

func TestSelectWaylandSessionPrefersWlCopy(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")

	// Both tools available: the Wayland tool must win.
	backend, err := Select(func(string) bool { return true })
	if err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if backend.Name != "wl-copy" {
		t.Errorf("expected wl-copy, got %s", backend.Name)
	}
}

func TestSelectWaylandSessionFallsBackToXclip(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")

	backend, err := Select(func(name string) bool { return name == "xclip" })
	if err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if backend.Name != "xclip" {
		t.Errorf("expected xclip fallback, got %s", backend.Name)
	}
	if strings.Join(backend.Args, " ") != "-selection clipboard" {
		t.Errorf("xclip must use the clipboard selection, args: %v", backend.Args)
	}
}

func TestSelectX11SessionPrefersXclip(t *testing.T) {
	setSession(t, "", "x11", ":0")

	backend, err := Select(func(string) bool { return true })
	if err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if backend.Name != "xclip" {
		t.Errorf("expected xclip, got %s", backend.Name)
	}
}

func TestSelectUnknownSessionUsesAnyAvailable(t *testing.T) {
	setSession(t, "", "", ":0")

	backend, err := Select(func(name string) bool { return name == "wl-copy" })
	if err != nil {
		t.Fatalf("select failed: %v", err)
	}
	if backend.Name != "wl-copy" {
		t.Errorf("expected wl-copy, got %s", backend.Name)
	}
}

func TestSelectNoBackendAvailable(t *testing.T) {
	setSession(t, "", "", ":0")

	_, err := Select(func(string) bool { return false })
	if err == nil {
		t.Fatal("expected an error when no backend is available")
	}
	if !strings.Contains(err.Error(), ErrNoBackend.Error()) {
		t.Errorf("unexpected error: %v", err)
	}
}

// fakeClipboardTool creates an executable that writes its stdin to a file,
// so tests can verify what Copy would send to the real clipboard without
// touching it.
func fakeClipboardTool(t *testing.T, name string) (binDir, outFile string) {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "output.txt")

	script := "#!/bin/sh\ncat > \"" + out + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, out
}

// prependPath makes binDir the first PATH entry while keeping system
// commands such as cat available.
func prependPath(t *testing.T, binDir string) {
	t.Helper()
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
}

func TestCopySendsTextThroughStdin(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")
	binDir, outFile := fakeClipboardTool(t, "wl-copy")

	// Point PATH at the fake tool first; system commands stay available.
	prependPath(t, binDir)

	if err := Copy("hello clipboard"); err != nil {
		t.Fatalf("copy failed: %v", err)
	}
	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello clipboard" {
		t.Errorf("clipboard received %q", string(data))
	}
}

func TestCopyFailingCommandReportsError(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'clipboard broken' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "wl-copy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	prependPath(t, dir)

	err := Copy("payload")
	if err == nil {
		t.Fatal("expected an error from a failing clipboard command")
	}
	if !strings.Contains(err.Error(), "clipboard broken") {
		t.Errorf("error must include the tool message: %v", err)
	}
}

// writeClipboardTool creates an executable fake clipboard command.
func writeClipboardTool(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// stopChildFromFile kills the background process recorded in path.
// It runs from t.Cleanup, so the child is stopped even when a test fails.
func stopChildFromFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Kill()
}

func TestCopyReturnsWhileBackgroundProcessRuns(t *testing.T) {
	tests := []struct {
		name           string
		tool           string
		waylandDisplay string
		sessionType    string
	}{
		{name: "wl-copy", tool: "wl-copy", waylandDisplay: "wayland-1", sessionType: "wayland"},
		{name: "xclip", tool: "xclip", waylandDisplay: "", sessionType: "x11"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			outFile := filepath.Join(dir, "output.txt")
			pidFile := filepath.Join(dir, "child.pid")
			script := "#!/bin/sh\n" +
				"cat > \"" + outFile + "\"\n" +
				"sleep 30 &\n" +
				"echo $! > \"" + pidFile + "\"\n" +
				"exit 0\n"
			writeClipboardTool(t, dir, tt.tool, script)
			t.Cleanup(func() { stopChildFromFile(pidFile) })

			prependPath(t, dir)
			setSession(t, tt.waylandDisplay, tt.sessionType, ":0")

			tmpDir := t.TempDir()
			t.Setenv("TMPDIR", tmpDir)

			done := make(chan error, 1)
			go func() { done <- Copy("payload") }()

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("copy failed: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("copy did not return while the background process was running")
			}

			data, err := os.ReadFile(outFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != "payload" {
				t.Errorf("clipboard received %q", data)
			}

			entries, err := os.ReadDir(tmpDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("temporary stderr file was not removed: %v", entries)
			}
		})
	}
}

func TestCopyKeepsStderrForBothBackends(t *testing.T) {
	tests := []struct {
		name           string
		tool           string
		waylandDisplay string
		sessionType    string
	}{
		{name: "wl-copy", tool: "wl-copy", waylandDisplay: "wayland-1", sessionType: "wayland"},
		{name: "xclip", tool: "xclip", waylandDisplay: "", sessionType: "x11"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\ncat > /dev/null\necho 'clipboard broken' >&2\nexit 1\n"
			writeClipboardTool(t, dir, tt.tool, script)

			prependPath(t, dir)
			setSession(t, tt.waylandDisplay, tt.sessionType, ":0")

			err := Copy("payload")
			if err == nil {
				t.Fatal("expected an error from a failing clipboard command")
			}
			if !strings.Contains(err.Error(), "clipboard broken") {
				t.Errorf("error must include the tool message: %v", err)
			}
		})
	}
}

func TestCopyWithoutBackendReturnsHelpfulError(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")
	t.Setenv("PATH", t.TempDir()) // empty PATH: nothing is available

	err := Copy("payload")
	if err == nil {
		t.Fatal("expected an error when no clipboard tool exists")
	}
	if !errors.Is(err, ErrNoBackend) {
		t.Errorf("error must be ErrNoBackend: %v", err)
	}
	// Hints live in FormatError, not inside the raw error.
	if !strings.Contains(FormatError(err), "wl-clipboard") {
		t.Errorf("FormatError must include the wl-clipboard hint: %q", FormatError(err))
	}
}

func TestFormatErrorNoHintsForExecutionError(t *testing.T) {
	execErr := fmt.Errorf("wl-copy failed: clipboard broken")
	if got := FormatError(execErr); strings.Contains(got, "install") {
		t.Errorf("execution errors must not carry install hints: %q", got)
	}
}

func TestSelectReadBackends(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")
	b, err := SelectRead(func(string) bool { return true })
	if err != nil {
		t.Fatalf("SelectRead failed: %v", err)
	}
	if b.Command != "wl-paste" {
		t.Errorf("Wayland must prefer wl-paste, got %+v", b)
	}

	setSession(t, "", "x11", ":0")
	b, err = SelectRead(func(string) bool { return true })
	if err != nil {
		t.Fatalf("SelectRead X11 failed: %v", err)
	}
	if b.Command != "xclip" || strings.Join(b.Args, " ") != "-selection clipboard -o" {
		t.Errorf("X11 must use xclip -selection clipboard -o, got %+v", b)
	}

	setSession(t, "", "", ":0")
	if _, err := SelectRead(func(string) bool { return false }); !errors.Is(err, ErrNoBackend) {
		t.Errorf("missing read backend must return ErrNoBackend, got %v", err)
	}
}

func TestReadFromClipboardTools(t *testing.T) {
	tests := []struct {
		name           string
		tool           string
		waylandDisplay string
		sessionType    string
		want           string
	}{
		{name: "wl-paste", tool: "wl-paste", waylandDisplay: "wayland-1", sessionType: "wayland", want: "/home/user/repo\n"},
		{name: "xclip", tool: "xclip", waylandDisplay: "", sessionType: "x11", want: "/home/user/my repo\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\nprintf '%s' '" + tt.want + "'\n"
			writeClipboardTool(t, dir, tt.tool, script)
			prependPath(t, dir)
			setSession(t, tt.waylandDisplay, tt.sessionType, ":0")

			got, err := Read()
			if err != nil {
				t.Fatalf("Read failed: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadFailureReportsErrorWithoutContent(t *testing.T) {
	setSession(t, "wayland-1", "wayland", ":0")
	dir := t.TempDir()
	script := "#!/bin/sh\necho 'secret-clipboard-text'\necho 'nothing copied' >&2\nexit 1\n"
	writeClipboardTool(t, dir, "wl-paste", script)
	prependPath(t, dir)

	_, err := Read()
	if err == nil {
		t.Fatal("expected error from failing wl-paste")
	}
	if !strings.Contains(err.Error(), "nothing copied") {
		t.Errorf("error must include stderr message: %v", err)
	}
	if strings.Contains(err.Error(), "secret-clipboard-text") {
		t.Errorf("error must never expose clipboard stdout content: %v", err)
	}
}

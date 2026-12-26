// Package clipboard copies and reads plain text using the Linux system clipboard.
//
// Wayland sessions use wl-copy/wl-paste, X11 sessions use xclip. Writes send
// text through standard input; no temporary export files are created. Both
// tools keep serving the clipboard after they exit, so the data remains
// available after DiffHub closes.
package clipboard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Backend describes one supported clipboard tool.
type Backend struct {
	Name    string   // display name
	Command string   // executable name
	Args    []string // extra arguments
}

var (
	waylandBackend     = Backend{Name: "wl-copy", Command: "wl-copy"}
	x11Backend         = Backend{Name: "xclip", Command: "xclip", Args: []string{"-selection", "clipboard"}}
	waylandReadBackend = Backend{Name: "wl-paste", Command: "wl-paste"}
	x11ReadBackend     = Backend{Name: "xclip", Command: "xclip", Args: []string{"-selection", "clipboard", "-o"}}
)

// ErrNoBackend is returned when no supported clipboard tool is installed.
var ErrNoBackend = errors.New("no clipboard tool found")

// Detector reports whether a command is available on PATH.
// It is a variable so tests can simulate missing tools.
type Detector func(string) bool

// DefaultDetector looks the command up in PATH.
func DefaultDetector(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// Select chooses the clipboard write backend for the current session.
//
// The backend matching the session type is preferred; when the session
// cannot be determined or its tool is missing, the other supported tool
// is used.
func Select(detector Detector) (Backend, error) {
	return selectPair(detector, waylandBackend, x11Backend)
}

// SelectRead выбирает бэкенд чтения системного буфера обмена с учётом
// типа сессии (Wayland: wl-paste, X11: xclip -selection clipboard -o).
func SelectRead(detector Detector) (Backend, error) {
	return selectPair(detector, waylandReadBackend, x11ReadBackend)
}

func selectPair(detector Detector, wayland, x11 Backend) (Backend, error) {
	if detector == nil {
		detector = DefaultDetector
	}

	waylandAvailable := detector(wayland.Command)
	x11Available := detector(x11.Command)

	if isWayland() && waylandAvailable {
		return wayland, nil
	}
	if x11Available {
		return x11, nil
	}
	if waylandAvailable {
		return wayland, nil
	}
	return Backend{}, ErrNoBackend
}

func isWayland() bool {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return true
	}
	return os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

// Copy отправляет текст в системный буфер обмена через выбранный
// бэкенд. Текст передаётся через стандартный ввод; временный файл
// используется только для сбора stderr. Подсказки по установке не
// встраиваются в ошибку — для них есть FormatError и DependencyHelp.
func Copy(text string) error {
	backend, err := Select(DefaultDetector)
	if err != nil {
		return err
	}
	return copyWith(backend, text)
}

// Read читает текст из системного буфера обмена через wl-paste (Wayland)
// или xclip (X11). Содержимое буфера никогда не записывается в логи или
// тексты ошибок.
func Read() (string, error) {
	backend, err := SelectRead(DefaultDetector)
	if err != nil {
		return "", err
	}
	return readWith(backend)
}

// readWith запускает утилиту чтения буфера без shell и возвращает stdout.
func readWith(backend Backend) (string, error) {
	cmd := exec.Command(backend.Command, backend.Args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s failed: %s", backend.Name, msg)
	}
	return stdout.String(), nil
}

// FormatError готовит ошибку копирования для показа пользователю.
// Подсказка об установке добавляется только когда бэкенд отсутствует.
func FormatError(err error) string {
	if errors.Is(err, ErrNoBackend) {
		return "no clipboard tool found — install wl-clipboard (Wayland) or xclip (X11)"
	}
	return err.Error()
}

// copyWith запускает команду бэкенда и передаёт текст в её стандартный
// ввод. stderr пишется во временный файл, а не в pipe: wl-copy и xclip
// оставляют фоновый процесс, который наследует fd stderr и не даёт
// cmd.Wait дождаться EOF. Ошибка выполнения содержит имя бэкенда и его
// вывод в stderr.
func copyWith(backend Backend, text string) error {
	cmd := exec.Command(backend.Command, backend.Args...)
	cmd.Stdin = strings.NewReader(text)

	stderrFile, err := os.CreateTemp("", "diffhub-clipboard-*.stderr")
	if err != nil {
		return fmt.Errorf("%s failed: %w", backend.Name, err)
	}
	stderrPath := stderrFile.Name()
	defer func() {
		_ = stderrFile.Close()
		_ = os.Remove(stderrPath)
	}()

	cmd.Stderr = stderrFile

	runErr := cmd.Run()
	if runErr == nil {
		return nil
	}

	msg := ""
	if data, readErr := os.ReadFile(stderrPath); readErr == nil {
		msg = strings.TrimSpace(string(data))
	}
	if msg == "" {
		msg = runErr.Error()
	}
	return fmt.Errorf("%s failed: %s", backend.Name, msg)
}

// DependencyHelp печатает подсказку по установке бэкендов. Используется
// только в CLI-режиме, когда бэкенд не найден.
func DependencyHelp(w io.Writer) {
	fmt.Fprintln(w, "No supported clipboard tool was found.")
	fmt.Fprintln(w, "Install one of:")
	fmt.Fprintln(w, "  Wayland: wl-clipboard (provides wl-copy)")
	fmt.Fprintln(w, "  X11:     xclip")
}

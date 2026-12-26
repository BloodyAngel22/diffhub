// Command diffhub collects the complete uncommitted changes of several
// registered local Git repositories and copies them, combined, to the
// system clipboard.
//
// Usage:
//
//	diffhub                       interactive TUI
//	diffhub add <path> [--group]  register a repository
//	diffhub copy                  copy changes from the saved selected repositories
package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"diffhub/internal/clipboard"
	"diffhub/internal/config"
	"diffhub/internal/git"
	"diffhub/internal/tui"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		os.Exit(runTUI())
		return
	}

	switch args[0] {
	case "add":
		os.Exit(runAdd(args[1:]))
	case "copy":
		os.Exit(runCopy())
	case "--help", "-h", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "diffhub: unknown command %q\n\n", args[0])
		printUsage()
		os.Exit(2)
	}
}

// runTUI opens the interactive terminal interface.
func runTUI() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: cannot load configuration: %v\n", err)
		return 1
	}

	program := tea.NewProgram(tui.New(cfg))
	if _, err := program.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: %v\n", err)
		return 1
	}
	return 0
}

// runAdd регистрирует репозиторий через CLI с теми же правилами
// валидации и конфигурации, что и в TUI. Несуществующая группа приводит
// к ошибке вместо автоматического создания.
func runAdd(args []string) int {
	rawPath, groupName, hasGroup, err := parseAddArgs(args)
	if err != nil {
		if errors.Is(err, errHelpRequested) {
			printUsage()
			return 0
		}
		fmt.Fprintf(os.Stderr, "diffhub add: %v\n", err)
		printUsage()
		return 2
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: cannot load configuration: %v\n", err)
		return 1
	}

	root, err := git.Validate(rawPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "diffhub add: %v\n", err)
		return 1
	}

	groupID := ""
	if hasGroup {
		g, ok := cfg.GroupByName(groupName)
		if !ok {
			fmt.Fprintf(os.Stderr, "diffhub add: group %q does not exist\n", groupName)
			return 1
		}
		groupID = g.ID
	}

	if !cfg.AddWithGroup(root, true, groupID) {
		fmt.Fprintf(os.Stderr, "diffhub add: %s is already registered\n", root)
		return 1
	}

	if err := config.Save(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: cannot save configuration: %v\n", err)
		return 1
	}

	if hasGroup {
		g, _ := cfg.GroupByID(groupID)
		fmt.Printf("Added %s to group %s.\n", root, g.Name)
	} else {
		fmt.Printf("Added %s.\n", root)
	}
	return 0
}

var errHelpRequested = errors.New("help requested")

// parseAddArgs разбирает аргументы `diffhub add`, допуская флаг --group
// как до, так и после пути репозитория.
func parseAddArgs(args []string) (rawPath, groupName string, hasGroup bool, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--help" || arg == "-h":
			return "", "", false, errHelpRequested
		case arg == "--group":
			if i+1 >= len(args) {
				return "", "", false, errors.New("--group requires a group name")
			}
			i++
			groupName = strings.TrimSpace(args[i])
			if groupName == "" {
				return "", "", false, errors.New("--group requires a non-empty group name")
			}
			hasGroup = true
		case strings.HasPrefix(arg, "--group="):
			groupName = strings.TrimSpace(strings.TrimPrefix(arg, "--group="))
			if groupName == "" {
				return "", "", false, errors.New("--group requires a non-empty group name")
			}
			hasGroup = true
		case strings.HasPrefix(arg, "-"):
			return "", "", false, fmt.Errorf("unknown flag %q", arg)
		default:
			if rawPath != "" {
				return "", "", false, fmt.Errorf("unexpected extra argument %q", arg)
			}
			rawPath = arg
		}
	}
	if strings.TrimSpace(rawPath) == "" {
		return "", "", false, errors.New("repository path is required")
	}
	return rawPath, groupName, hasGroup, nil
}

// runCopy collects fresh changes from all selected repositories and copies
// the combined diff to the clipboard without opening the TUI.
func runCopy() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: cannot load configuration: %v\n", err)
		return 1
	}

	selected := cfg.Selected()
	if len(selected) == 0 {
		fmt.Println("No repository is selected. Run diffhub and select repositories first.")
		return 1
	}

	roots := make([]string, 0, len(selected))
	for _, r := range selected {
		roots = append(roots, r.Path)
	}

	diffs, err := git.CollectAll(roots)
	if err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: collecting changes failed: %v\n", err)
		return 1
	}

	combined := git.Combine(diffs)
	if combined == "" {
		fmt.Println("No changes to copy.")
		return 0
	}

	if sensitive := sensitivePaths(diffs); len(sensitive) > 0 {
		if !confirmSensitive(sensitive) {
			fmt.Println("Copy cancelled.")
			return 0
		}
	}

	if err := clipboard.Copy(combined); err != nil {
		fmt.Fprintf(os.Stderr, "diffhub: %v\n", err)
		// Подсказка по установке нужна только когда бэкенд не найден.
		if errors.Is(err, clipboard.ErrNoBackend) {
			clipboard.DependencyHelp(os.Stderr)
		}
		return 1
	}

	fmt.Printf("Copied changes from %d repositories to the clipboard.\n", git.IncludeCount(diffs))
	return 0
}

// sensitivePaths gathers obviously sensitive file names from all patches.
func sensitivePaths(diffs []git.RepoDiff) []string {
	var out []string
	for _, d := range diffs {
		out = append(out, git.SensitiveFiles(d.ChangedPaths)...)
	}
	return out
}

// confirmSensitive warns about obvious secret carriers and asks the user
// whether to copy anyway. Paths are sanitized for display only; the
// actual repository content is never modified.
func confirmSensitive(paths []string) bool {
	fmt.Println("Warning: the diff contains files that often hold secrets:")
	show := paths
	if len(show) > 10 {
		show = show[:10]
	}
	for _, p := range show {
		fmt.Println("  " + displayPath(p))
	}
	if rest := len(paths) - 10; rest > 0 {
		fmt.Printf("  …and %d more\n", rest)
	}
	fmt.Print("Copy anyway? [y/N] ")

	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// displayPath готовит путь к показу в терминале: удаляет
// escape-последовательности и управляющие символы. Сам путь
// в конфигурации и патче остаётся неизменным.
func displayPath(p string) string {
	clean := ansi.Strip(p)
	var b strings.Builder
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// printUsage writes the CLI help.
func printUsage() {
	fmt.Print(`DiffHub - collect uncommitted changes from several Git repositories

Usage:
  diffhub                          open the interactive TUI
  diffhub add <path> [--group G]   register a repository (optional existing group)
  diffhub copy                     copy changes from the saved selected repositories
  diffhub --help                   show this help

The configuration is stored in
  <user config dir>/diffhub/config.json
`)
}

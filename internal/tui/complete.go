package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"diffhub/internal/git"
)

// completionEntry описывает один вариант каталога в списке выбора.
// Name хранит относительное имя, Path — полный путь с сохранением
// стиля ввода (абсолютный, относительный или ~).
type completionEntry struct {
	Name      string
	Path      string
	IsParent  bool
	IsGitRepo bool
}

// completionResult содержит подходящие подкаталоги, общий префикс
// и пункт перехода в родительский каталог (..), если мы не в корне.
type completionResult struct {
	BaseDir     string
	Entries     []completionEntry // все пункты списка (включая "../" вне корня)
	MatchCount  int               // количество реальных совпадений без "../"
	Common      string            // общий префикс реальных совпадений
	DefaultIdx  int               // начальный индекс курсора
	SingleMatch string            // путь при единственном реальном совпадении
}

// completeDirs читает только один целевой каталог и возвращает подходящие
// подкаталоги без рекурсивного сканирования. Для каждого найденного каталога
// проверяется наличие .git (файл или каталог) без запуска процесса git.
func completeDirs(raw string) (completionResult, error) {
	trimmed := strings.TrimSpace(raw)
	home := ""
	if h, err := os.UserHomeDir(); err == nil {
		home = h
	}

	// Явный ввод ".." раскрывается как переход в родительский каталог.
	if trimmed == ".." {
		trimmed = "../"
	}

	expanded := trimmed
	useTilde := false
	if home != "" && (trimmed == "~" || strings.HasPrefix(trimmed, "~/")) {
		useTilde = true
		expanded = git.ExpandHome(trimmed)
		// filepath.Join внутри ExpandHome удаляет завершающий слэш — возвращаем
		// его, чтобы пути вроде "~/" и "~/projects/" читали содержимое каталога.
		if strings.HasSuffix(trimmed, "/") && !strings.HasSuffix(expanded, "/") {
			expanded += "/"
		}
	}

	var dirToRead, prefix, displayDir string
	switch {
	case expanded == "":
		dirToRead = "."
		prefix = ""
		displayDir = ""
	case strings.HasSuffix(expanded, "/"):
		dirToRead = expanded
		prefix = ""
		displayDir = trimmed
	default:
		dirToRead = filepath.Dir(expanded)
		prefix = filepath.Base(expanded)
		if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
			displayDir = trimmed[:idx+1]
		} else {
			displayDir = ""
		}
	}

	// Отдельный случай: ровно "~" — показываем содержимое домашнего каталога.
	if trimmed == "~" && home != "" {
		dirToRead = home
		prefix = ""
		displayDir = "~/"
	}

	entries, err := os.ReadDir(dirToRead)
	if err != nil {
		return completionResult{}, err
	}

	showHidden := strings.HasPrefix(prefix, ".")
	var realPaths []string
	var realEntries []completionEntry

	for _, entry := range entries {
		name := entry.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		isDir := entry.IsDir()
		if !isDir && entry.Type()&os.ModeSymlink != 0 {
			if info, statErr := os.Stat(filepath.Join(dirToRead, name)); statErr == nil && info.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}

		candidate := displayDir + name + "/"
		if useTilde && displayDir == "" {
			candidate = "~/" + name + "/"
		}
		fullDir := filepath.Join(dirToRead, name)
		realPaths = append(realPaths, candidate)
		realEntries = append(realEntries, completionEntry{
			Name:      name + "/",
			Path:      candidate,
			IsGitRepo: hasDotGit(fullDir),
		})
	}

	sort.Slice(realEntries, func(i, j int) bool {
		return realEntries[i].Name < realEntries[j].Name
	})
	sort.Strings(realPaths)

	res := completionResult{
		BaseDir:    displayDir,
		MatchCount: len(realEntries),
		Common:     commonPrefix(realPaths),
	}

	if len(realEntries) == 1 {
		res.SingleMatch = realEntries[0].Path
	}

	// Пункт "../" доступен всегда, кроме корня файловой системы —
	// даже в пустом каталоге или при отсутствии совпадений.
	if parentPath, ok := computeParentPath(dirToRead, home, useTilde); ok {
		res.Entries = append(res.Entries, completionEntry{
			Name:     "../",
			Path:     parentPath,
			IsParent: true,
		})
		if len(realEntries) > 0 {
			res.DefaultIdx = 1
		}
	}
	res.Entries = append(res.Entries, realEntries...)
	if res.DefaultIdx >= len(res.Entries) {
		res.DefaultIdx = 0
	}
	return res, nil
}

// hasDotGit проверяет наличие файла или каталога .git (включая worktree),
// не запуская внешний процесс Git.
func hasDotGit(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// computeParentPath вычисляет путь к родительскому каталогу для пункта "../",
// сохраняя префикс ~ внутри домашнего каталога.
func computeParentPath(dirToRead, home string, useTilde bool) (string, bool) {
	abs, err := filepath.Abs(dirToRead)
	if err != nil {
		return "", false
	}
	abs = filepath.Clean(abs)
	parent := filepath.Dir(abs)
	if parent == abs {
		return "", false
	}
	if useTilde && home != "" {
		cleanHome := filepath.Clean(home)
		if parent == cleanHome {
			return "~/", true
		}
		if strings.HasPrefix(parent, cleanHome+"/") {
			rel := strings.TrimPrefix(parent, cleanHome+"/")
			return "~/" + rel + "/", true
		}
	}
	if parent == "/" {
		return "/", true
	}
	return parent + "/", true
}

// initialAddPath возвращает начальный путь для диалога добавления
// (домашний каталог пользователя в компактной записи "~/").
func initialAddPath() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return "~/"
	}
	return "/"
}

// commonPrefix возвращает наибольший общий префикс непустого списка строк
// с учётом границ UTF-8 рун.
func commonPrefix(items []string) string {
	if len(items) == 0 {
		return ""
	}
	prefix := []rune(items[0])
	for _, item := range items[1:] {
		r := []rune(item)
		limit := len(prefix)
		if len(r) < limit {
			limit = len(r)
		}
		i := 0
		for i < limit && prefix[i] == r[i] {
			i++
		}
		prefix = prefix[:i]
		if len(prefix) == 0 {
			return ""
		}
	}
	return string(prefix)
}

// sanitizePastedPath удаляет переводы строк и управляющие символы из
// вставленного текста, не меняя пробелы внутри пути.
func sanitizePastedPath(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
